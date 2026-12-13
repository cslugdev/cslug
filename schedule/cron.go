package schedule

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Spec says when a task is due, at minute precision.
type Spec interface {
	// Due reports whether the task runs at minute t (t is truncated to the minute, in the task's location).
	Due(t time.Time) bool
}

// cron is a parsed five-field expression: minute hour day-of-month month day-of-week.
type cron struct {
	minute, hour, dom, month, dow uint64 // bit sets
	domAny, dowAny                bool
}

// every is "@every 15m": due at the minutes divisible by the interval since the Unix epoch.
type every struct{ minutes int64 }

func (e every) Due(t time.Time) bool { return (t.Unix()/60)%e.minutes == 0 }

// Parse reads a spec: five cron fields ("30 3 * * 1-5", with lists, ranges and steps; day-of-week 0 or 7 is Sunday),
// "@hourly", "@daily", "@weekly", "@monthly", "@yearly", or "@every <duration>" (whole minutes).
func Parse(spec string) (Spec, error) {
	spec = strings.TrimSpace(spec)
	switch spec {
	case "@yearly", "@annually":
		spec = "0 0 1 1 *"
	case "@monthly":
		spec = "0 0 1 * *"
	case "@weekly":
		spec = "0 0 * * 0"
	case "@daily", "@midnight":
		spec = "0 0 * * *"
	case "@hourly":
		spec = "0 * * * *"
	}
	if d, ok := strings.CutPrefix(spec, "@every "); ok {
		dur, err := time.ParseDuration(strings.TrimSpace(d))
		if err != nil || dur < time.Minute || dur%time.Minute != 0 {
			return nil, fmt.Errorf("schedule: %q: @every takes whole minutes", spec)
		}
		return every{int64(dur / time.Minute)}, nil
	}
	f := strings.Fields(spec)
	if len(f) != 5 {
		return nil, fmt.Errorf("schedule: %q: want five fields (minute hour day month weekday)", spec)
	}
	var c cron
	var err error
	if c.minute, err = field(f[0], 0, 59); err != nil {
		return nil, fmt.Errorf("schedule: %q: minute: %w", spec, err)
	}
	if c.hour, err = field(f[1], 0, 23); err != nil {
		return nil, fmt.Errorf("schedule: %q: hour: %w", spec, err)
	}
	if c.dom, err = field(f[2], 1, 31); err != nil {
		return nil, fmt.Errorf("schedule: %q: day of month: %w", spec, err)
	}
	if c.month, err = field(f[3], 1, 12); err != nil {
		return nil, fmt.Errorf("schedule: %q: month: %w", spec, err)
	}
	if c.dow, err = field(f[4], 0, 7); err != nil {
		return nil, fmt.Errorf("schedule: %q: day of week: %w", spec, err)
	}
	if c.dow&(1<<7) != 0 {
		c.dow |= 1 // 7 is Sunday too
	}
	c.domAny, c.dowAny = f[2] == "*", f[4] == "*"
	return c, nil
}

// MustParse is Parse that panics.
func MustParse(spec string) Spec {
	s, err := Parse(spec)
	if err != nil {
		panic(err)
	}
	return s
}

func field(s string, lo, hi int) (uint64, error) {
	var bits uint64
	for part := range strings.SplitSeq(s, ",") {
		rng, stepStr, hasStep := strings.Cut(part, "/")
		step := 1
		if hasStep {
			n, err := strconv.Atoi(stepStr)
			if err != nil || n < 1 {
				return 0, fmt.Errorf("bad step %q", stepStr)
			}
			step = n
		}
		from, to := lo, hi
		switch {
		case rng == "*":
		case strings.Contains(rng, "-"):
			a, b, _ := strings.Cut(rng, "-")
			var err1, err2 error
			from, err1 = strconv.Atoi(a)
			to, err2 = strconv.Atoi(b)
			if err1 != nil || err2 != nil || from > to {
				return 0, fmt.Errorf("bad range %q", rng)
			}
		default:
			n, err := strconv.Atoi(rng)
			if err != nil {
				return 0, fmt.Errorf("bad value %q", rng)
			}
			from, to = n, n
			if hasStep {
				to = hi
			}
		}
		if from < lo || to > hi {
			return 0, errors.New("out of range " + strconv.Itoa(lo) + "-" + strconv.Itoa(hi))
		}
		for i := from; i <= to; i += step {
			bits |= 1 << i
		}
	}
	return bits, nil
}

func (c cron) Due(t time.Time) bool {
	if c.minute&(1<<t.Minute()) == 0 || c.hour&(1<<t.Hour()) == 0 || c.month&(1<<int(t.Month())) == 0 {
		return false
	}
	return c.dayOK(t)
}

// Next is the first minute after t when spec is due, in loc (zero if none within five years).
func Next(spec Spec, t time.Time, loc *time.Location) time.Time {
	t = t.In(loc)
	t = time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), t.Minute()+1, 0, 0, loc)
	end := t.AddDate(5, 0, 0)
	for t.Before(end) {
		if spec.Due(t) {
			return t
		}
		if c, ok := spec.(cron); ok {
			// skip whole days and hours that cannot match
			if c.month&(1<<int(t.Month())) == 0 || !c.dayOK(t) {
				t = time.Date(t.Year(), t.Month(), t.Day()+1, 0, 0, 0, 0, loc)
				continue
			}
			if c.hour&(1<<t.Hour()) == 0 {
				t = time.Date(t.Year(), t.Month(), t.Day(), t.Hour()+1, 0, 0, 0, loc)
				continue
			}
		}
		t = t.Add(time.Minute)
	}
	return time.Time{}
}

// dayOK: classic cron, when both day fields are restricted, either one matching is enough.
func (c cron) dayOK(t time.Time) bool {
	domOK := c.dom&(1<<t.Day()) != 0
	dowOK := c.dow&(1<<int(t.Weekday())) != 0
	if !c.domAny && !c.dowAny {
		return domOK || dowOK
	}
	return domOK && dowOK
}
