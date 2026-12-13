package queue_test

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cslugdev/cslug/clock"
	"github.com/cslugdev/cslug/internal/dbtest"
	"github.com/cslugdev/cslug/queue"
)

var epoch = time.Date(2027, 3, 1, 9, 0, 0, 0, time.UTC)

type greet struct {
	Name string `json:"name"`
}

func TestDispatchAndDrain(t *testing.T) {
	d := dbtest.Open(t, "queue")
	dbtest.Pin(t, d)
	ctx := context.Background()
	clk := clock.NewFake(epoch)
	q := queue.New(d, clk, nil, queue.Config{})
	var got []string
	queue.Register(q, "greet", func(ctx context.Context, p greet) error {
		j, _ := queue.Current(ctx)
		got = append(got, p.Name+"@"+j.Queue)
		return nil
	})
	if err := q.Dispatch(ctx, "nope", nil); err == nil {
		t.Fatal("an unregistered kind was dispatched")
	}
	_ = q.Dispatch(ctx, "greet", greet{"Ada"})
	_ = q.Dispatch(ctx, "greet", greet{"Bob"}, queue.On("mail"))
	_ = q.Dispatch(ctx, "greet", greet{"Cy"}, queue.Delay(time.Hour))
	if n, _ := q.Pending(ctx, "greet"); n != 3 {
		t.Fatal("pending:", n)
	}
	if n, err := q.Drain(ctx, 0); err != nil || n != 2 || strings.Join(got, ",") != "Ada@default,Bob@mail" {
		t.Fatal(n, err, got)
	}
	clk.Advance(time.Hour)
	if n, _ := q.Drain(ctx, 0); n != 1 || got[2] != "Cy@default" {
		t.Fatal("the delayed job:", got)
	}
	if n, _ := q.Pending(ctx, ""); n != 0 {
		t.Fatal("jobs left:", n)
	}
}

func TestRetriesBackoffAndFailedJobs(t *testing.T) {
	d := dbtest.Open(t, "queue")
	dbtest.Pin(t, d)
	ctx := context.Background()
	clk := clock.NewFake(epoch)
	q := queue.New(d, clk, nil, queue.Config{})
	calls := 0
	queue.Register(q, "flaky", func(ctx context.Context, p greet) error {
		calls++
		return errors.New("smtp down")
	})
	queue.Register(q, "broken", func(ctx context.Context, p greet) error { return queue.Permanent(errors.New("no such user")) })
	queue.Register(q, "panics", func(ctx context.Context, p greet) error { panic("boom") })
	_ = q.Dispatch(ctx, "flaky", greet{"Ada"}, queue.Tries(3))
	q.Drain(ctx, 0)
	if calls != 1 {
		t.Fatal("calls:", calls)
	}
	clk.Advance(9 * time.Second)
	if q.Drain(ctx, 0); calls != 1 {
		t.Fatal("retried before the backoff")
	}
	clk.Advance(time.Second)
	q.Drain(ctx, 0)
	clk.Advance(time.Minute)
	q.Drain(ctx, 0)
	if calls != 3 {
		t.Fatal("calls:", calls)
	}
	_ = q.Dispatch(ctx, "broken", greet{"Bob"}, queue.Tries(5))
	_ = q.Dispatch(ctx, "panics", greet{"Cy"}, queue.Tries(1))
	q.Drain(ctx, 0)
	failed, err := q.Failed(ctx, 0)
	if err != nil || len(failed) != 3 {
		t.Fatal(failed, err)
	}
	if failed[0].Kind != "panics" || !strings.Contains(failed[0].Error, "panic: boom") || failed[1].Attempts != 1 || failed[2].Attempts != 3 {
		t.Fatal(failed)
	}
	if n, _ := q.Pending(ctx, ""); n != 0 {
		t.Fatal("failed jobs are still pending")
	}
	if n, err := q.Retry(ctx, failed[2].ID); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	q.Drain(ctx, 0)
	if calls != 4 {
		t.Fatal("the retried job did not run")
	}
	if n, _ := q.Retry(ctx, 0); n != 2 {
		t.Fatal("retry all:", n)
	}
}

// TestWorkersWakeOnNotify runs real workers on committed jobs: with a poll of a minute, only NOTIFY can wake them.
func TestWorkersWakeOnNotify(t *testing.T) {
	d := dbtest.Open(t, "queue_live")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	d.Exec(ctx, "delete from cslug_jobs")
	q := queue.New(d, clock.System{}, nil, queue.Config{Poll: time.Minute, Workers: 3})
	var ran atomic.Int32
	done := make(chan struct{}, 10)
	queue.Register(q, "ping", func(ctx context.Context, p greet) error { ran.Add(1); done <- struct{}{}; return nil })
	stopped := make(chan struct{})
	go func() { q.Run(ctx); close(stopped) }()
	time.Sleep(200 * time.Millisecond) // the listener connects
	for i := range 5 {
		if err := d.Tx(ctx, func(ctx context.Context) error { return q.Dispatch(ctx, "ping", greet{string(rune('a' + i))}) }); err != nil {
			t.Fatal(err)
		}
	}
	for range 5 {
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatalf("only %d of 5 jobs ran", ran.Load())
		}
	}
	cancel()
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not stop")
	}
}
