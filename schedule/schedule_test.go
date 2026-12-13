package schedule_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/cslugdev/cslug/clock"
	"github.com/cslugdev/cslug/internal/dbtest"
	"github.com/cslugdev/cslug/schedule"
)

func at(s string, loc *time.Location) time.Time {
	t, err := time.ParseInLocation("2006-01-02 15:04", s, loc)
	if err != nil {
		panic(err)
	}
	return t
}

func TestParseAndDue(t *testing.T) {
	cases := []struct {
		spec string
		at   string
		due  bool
	}{
		{"30 3 * * *", "2027-03-01 03:30", true},
		{"30 3 * * *", "2027-03-01 03:31", false},
		{"*/15 * * * *", "2027-03-01 10:45", true},
		{"*/15 * * * *", "2027-03-01 10:46", false},
		{"0 9 * * 1-5", "2027-03-01 09:00", true},  // a Monday
		{"0 9 * * 1-5", "2027-03-06 09:00", false}, // a Saturday
		{"0 0 * * 7", "2027-03-07 00:00", true},    // 7 is Sunday
		{"0 0 1,15 * *", "2027-03-15 00:00", true},
		{"0 0 13 * 5", "2027-03-05 00:00", true}, // a Friday: day fields are OR'ed
		{"0 0 13 * 5", "2027-03-13 00:00", true},
		{"0 0 13 * 5", "2027-03-14 00:00", false},
		{"5/20 * * * *", "2027-03-01 10:45", true},
		{"@hourly", "2027-03-01 10:00", true},
		{"@daily", "2027-03-01 00:00", true},
		{"@every 10m", "2027-03-01 10:20", true},
		{"@every 10m", "2027-03-01 10:25", false},
	}
	for _, c := range cases {
		s, err := schedule.Parse(c.spec)
		if err != nil {
			t.Fatal(c.spec, err)
		}
		if got := s.Due(at(c.at, time.UTC)); got != c.due {
			t.Errorf("%q at %s: due %v, want %v", c.spec, c.at, got, c.due)
		}
	}
	for _, bad := range []string{"* * * *", "60 * * * *", "* 24 * * *", "5-1 * * * *", "*/0 * * * *", "@every 30s", "x * * * *"} {
		if _, err := schedule.Parse(bad); err == nil {
			t.Errorf("%q parsed", bad)
		}
	}
}

func TestNextInATimeZone(t *testing.T) {
	tana, _ := time.LoadLocation("Indian/Antananarivo") // UTC+3
	spec := schedule.MustParse("0 6 * * *")
	next := schedule.Next(spec, at("2027-03-01 05:00", time.UTC), tana)
	if !next.Equal(at("2027-03-02 06:00", tana)) || next.UTC().Hour() != 3 {
		t.Fatal(next)
	}
	kolkata, _ := time.LoadLocation("Asia/Kolkata") // UTC+5:30
	if n := schedule.Next(schedule.MustParse("0 10 * * *"), at("2027-03-01 00:00", time.UTC), kolkata); !n.Equal(at("2027-03-01 10:00", kolkata)) {
		t.Fatal(n)
	}
	if n := schedule.Next(schedule.MustParse("0 0 29 2 *"), at("2027-03-01 00:00", time.UTC), time.UTC); !n.Equal(at("2028-02-29 00:00", time.UTC)) {
		t.Fatal(n)
	}
}

func TestRunDueAndRunNow(t *testing.T) {
	clk := clock.NewFake(at("2027-03-01 02:59", time.UTC))
	s := schedule.New(nil, clk, nil, nil)
	var ran []string
	s.Add("daily report", "0 6 * * *", func(ctx context.Context) error { ran = append(ran, "report"); return nil }).In("Indian/Antananarivo")
	s.Add("prune", "@hourly", func(ctx context.Context) error { ran = append(ran, "prune"); return errors.New("oops") })
	s.Add("panics", "0 0 1 1 *", func(ctx context.Context) error { panic("boom") })
	if err := s.RunDue(context.Background(), at("2027-03-01 03:00", time.UTC)); err == nil || len(ran) != 2 {
		t.Fatal(ran, err)
	}
	if err := s.RunDue(context.Background(), at("2027-03-01 06:00", time.UTC)); len(ran) != 3 || ran[2] != "prune" || err == nil {
		t.Fatal("06:00 UTC is not 06:00 in Antananarivo:", ran)
	}
	if err := s.RunNow(context.Background(), "panics"); err == nil {
		t.Fatal("a panic was not turned into an error")
	}
	if err := s.RunNow(context.Background(), "nope"); err == nil {
		t.Fatal("an unknown task ran")
	}
	if next := s.Next(s.Tasks()[0]); !next.Equal(at("2027-03-01 03:00", time.UTC)) {
		t.Fatal(next)
	}
}

func TestOneLeader(t *testing.T) {
	d := dbtest.Open(t, "schedule")
	ctx1, stop1 := context.WithCancel(context.Background())
	ctx2, stop2 := context.WithCancel(context.Background())
	defer stop1()
	defer stop2()
	s1, s2 := schedule.New(d, nil, nil, nil), schedule.New(d, nil, nil, nil)
	s1.Retry, s2.Retry = 20*time.Millisecond, 20*time.Millisecond
	done1 := make(chan struct{})
	go func() { s1.Run(ctx1); close(done1) }()
	waitFor(t, s1.Leading)
	go s2.Run(ctx2)
	time.Sleep(100 * time.Millisecond)
	if s2.Leading() {
		t.Fatal("two leaders")
	}
	stop1()
	<-done1
	waitFor(t, s2.Leading)
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	for range 250 {
		if cond() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("timed out")
}
