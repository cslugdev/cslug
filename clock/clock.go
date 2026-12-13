// Package clock is where time comes from: the system clock in production, a fake one in tests.
package clock

import (
	"sync"
	"time"
)

// Clock tells the time. Code that needs "now" takes a Clock, never time.Now.
type Clock interface {
	Now() time.Time
}

// System is the real clock.
type System struct{}

func (System) Now() time.Time { return time.Now() }

// Today is the date (YYYY-MM-DD) in loc, shifted by days.
func Today(c Clock, loc *time.Location, days int) string {
	return c.Now().In(loc).AddDate(0, 0, days).Format(time.DateOnly)
}

// Fake is a clock tests move by hand. Safe for concurrent use.
type Fake struct {
	mu  sync.Mutex
	now time.Time
}

// NewFake starts a fake clock at t (the real now when zero).
func NewFake(t time.Time) *Fake {
	if t.IsZero() {
		t = time.Now()
	}
	return &Fake{now: t}
}

func (f *Fake) Now() time.Time {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.now
}

// Advance moves the clock forward.
func (f *Fake) Advance(d time.Duration) {
	f.mu.Lock()
	f.now = f.now.Add(d)
	f.mu.Unlock()
}

// Set moves the clock to t.
func (f *Fake) Set(t time.Time) {
	f.mu.Lock()
	f.now = t
	f.mu.Unlock()
}
