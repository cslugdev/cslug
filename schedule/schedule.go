// Package schedule runs tasks at set times, like cron, inside the app's serve command. When several processes run,
// one of them leads (it holds a Postgres advisory lock) and only it runs the tasks; another takes over if it stops.
//
//	s := a.Scheduler
//	s.Add("reminders", "0 8 * * *", reminders.Send).In("Indian/Antananarivo")
//	s.Add("prune exports", "@hourly", exports.Prune)
//
// A minute missed while no process ran is not run later. Each task runs at most once at a time: a run still going
// when the task is due again makes that turn be skipped.
package schedule

import (
	"context"
	"fmt"
	"log/slog"
	"runtime/debug"
	"sync"
	"sync/atomic"
	"time"

	"github.com/cslugdev/cslug/clock"
	"github.com/cslugdev/cslug/db"
)

// lockName is the advisory lock the leader holds.
const lockName = "cslug:scheduler"

// Task is a scheduled function.
type Task struct {
	Name    string
	Spec    string
	spec    Spec
	loc     *time.Location
	fn      func(ctx context.Context) error
	running atomic.Bool
}

// In sets the task's time zone (an IANA name); the default is the scheduler's.
func (t *Task) In(zone string) *Task {
	loc, err := time.LoadLocation(zone)
	if err != nil {
		panic(fmt.Sprintf("schedule: task %s: %v", t.Name, err))
	}
	t.loc = loc
	return t
}

// Location is the task's time zone.
func (t *Task) Location() *time.Location { return t.loc }

// Scheduler holds the tasks.
type Scheduler struct {
	db      *db.DB
	clock   clock.Clock
	log     *slog.Logger
	loc     *time.Location
	mu      sync.Mutex
	tasks   []*Task
	wg      sync.WaitGroup
	leading atomic.Bool
	// Retry is how often a follower tries to become the leader (default 30s).
	Retry time.Duration
}

// New makes a scheduler whose tasks run in loc (UTC when nil).
func New(d *db.DB, clk clock.Clock, log *slog.Logger, loc *time.Location) *Scheduler {
	if clk == nil {
		clk = clock.System{}
	}
	if log == nil {
		log = slog.Default()
	}
	if loc == nil {
		loc = time.UTC
	}
	return &Scheduler{db: d, clock: clk, log: log, loc: loc, Retry: 30 * time.Second}
}

// Add schedules fn (see Parse for spec). It panics on a bad spec or a name used twice: both are programming errors.
func (s *Scheduler) Add(name, spec string, fn func(ctx context.Context) error) *Task {
	parsed, err := Parse(spec)
	if err != nil {
		panic(err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, t := range s.tasks {
		if t.Name == name {
			panic("schedule: two tasks are named " + name)
		}
	}
	t := &Task{Name: name, Spec: spec, spec: parsed, loc: s.loc, fn: fn}
	s.tasks = append(s.tasks, t)
	return t
}

// Tasks lists the tasks in the order they were added.
func (s *Scheduler) Tasks() []*Task {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]*Task(nil), s.tasks...)
}

// Next is when a task runs next after now.
func (s *Scheduler) Next(t *Task) time.Time { return Next(t.spec, s.clock.Now(), t.loc) }

// Due lists the tasks due at the minute of at.
func (s *Scheduler) Due(at time.Time) []*Task {
	var out []*Task
	for _, t := range s.Tasks() {
		local := at.In(t.loc)
		local = time.Date(local.Year(), local.Month(), local.Day(), local.Hour(), local.Minute(), 0, 0, t.loc)
		if t.spec.Due(local) {
			out = append(out, t)
		}
	}
	return out
}

// RunDue runs the tasks due at the minute of at, one after the other, and waits (tests; serve starts them in
// goroutines instead). It returns the first error.
func (s *Scheduler) RunDue(ctx context.Context, at time.Time) error {
	var first error
	for _, t := range s.Due(at) {
		if err := s.run(ctx, t); err != nil && first == nil {
			first = err
		}
	}
	return first
}

// RunNow runs a task by name, now (the schedule:run command).
func (s *Scheduler) RunNow(ctx context.Context, name string) error {
	for _, t := range s.Tasks() {
		if t.Name == name {
			return s.run(ctx, t)
		}
	}
	return fmt.Errorf("schedule: no task named %q", name)
}

func (s *Scheduler) run(ctx context.Context, t *Task) (err error) {
	if !t.running.CompareAndSwap(false, true) {
		s.log.Warn("schedule.skipped", "task", t.Name, "reason", "still running")
		return nil
	}
	defer t.running.Store(false)
	start := time.Now()
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("panic: %v\n%s", p, debug.Stack())
		}
		if err != nil {
			s.log.Error("schedule.failed", "task", t.Name, "error", err.Error())
		} else {
			s.log.Info("schedule.done", "task", t.Name, "ms", time.Since(start).Milliseconds())
		}
	}()
	return t.fn(ctx)
}

// Run takes part in leader election and, while leading, runs due tasks every minute until ctx is cancelled; then it
// waits for running tasks.
func (s *Scheduler) Run(ctx context.Context) error {
	defer s.wg.Wait()
	for {
		release, ok, err := s.db.TryAdvisoryLock(ctx, lockName)
		if err != nil && ctx.Err() == nil {
			s.log.Error("schedule.lock_failed", "error", err)
		}
		if ok {
			s.log.Info("schedule.leading", "tasks", len(s.Tasks()))
			s.leading.Store(true)
			s.lead(ctx)
			s.leading.Store(false)
			release()
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(s.Retry):
		}
	}
}

// Leading reports whether this process runs the tasks.
func (s *Scheduler) Leading() bool { return s.leading.Load() }

// lead ticks at the start of each minute.
func (s *Scheduler) lead(ctx context.Context) {
	last := time.Time{}
	for {
		now := time.Now()
		wait := now.Truncate(time.Minute).Add(time.Minute).Sub(now)
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		minute := s.clock.Now().Truncate(time.Minute)
		if !minute.After(last) {
			continue
		}
		last = minute
		for _, t := range s.Due(minute) {
			s.wg.Go(func() { _ = s.run(ctx, t) })
		}
	}
}
