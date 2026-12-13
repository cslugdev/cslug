// Package queue runs background jobs from a Postgres table: workers take due jobs with FOR UPDATE SKIP LOCKED, wake
// on LISTEN/NOTIFY as soon as a job is committed (and poll for delayed ones), retry failures with backoff and keep
// the jobs that failed for good in cslug_failed_jobs. Workers are goroutines of the app's serve command.
//
//	queue.Register(a.Queue, "invoices.send", func(ctx context.Context, p SendInvoice) error { ... })
//
//	err := a.DB.Tx(ctx, func(ctx context.Context) error {
//	    ...                                                    // the job is committed with the rest, or not at all
//	    return a.Queue.Dispatch(ctx, "invoices.send", SendInvoice{ID: id}, queue.Delay(time.Minute))
//	})
//
// In tests, Drain runs the due jobs right away, inside the test's transaction.
package queue

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"runtime/debug"
	"sort"
	"sync"
	"time"

	"github.com/cslugdev/cslug/clock"
	"github.com/cslugdev/cslug/db"
)

// channel is the NOTIFY channel; its payload is the queue's name.
const channel = "cslug_jobs"

// Config tunes the workers. Zero values take the defaults.
type Config struct {
	Workers     int           // goroutines taking jobs (default 2)
	Queues      []string      // the queues they serve (default: "default")
	Poll        time.Duration // how often idle workers look for delayed jobs (default 3s)
	MaxAttempts int           // default for jobs (3)
	Timeout     time.Duration // default for jobs (60s)
	// Backoff is the wait before attempt n+1 after attempt n failed (default 10s, 1m, 5m, 30m, then 2h).
	Backoff func(attempt int) time.Duration
}

// Queue dispatches and runs jobs.
type Queue struct {
	db       *db.DB
	clock    clock.Clock
	log      *slog.Logger
	cfg      Config
	mu       sync.RWMutex
	handlers map[string]func(ctx context.Context, payload []byte) error
}

// New makes a queue over the cslug_jobs table.
func New(d *db.DB, clk clock.Clock, log *slog.Logger, cfg Config) *Queue {
	cfg.Workers = cmp.Or(cfg.Workers, 2)
	if len(cfg.Queues) == 0 {
		cfg.Queues = []string{"default"}
	}
	cfg.Poll = cmp.Or(cfg.Poll, 3*time.Second)
	cfg.MaxAttempts = cmp.Or(cfg.MaxAttempts, 3)
	cfg.Timeout = cmp.Or(cfg.Timeout, 60*time.Second)
	if cfg.Backoff == nil {
		cfg.Backoff = DefaultBackoff
	}
	if clk == nil {
		clk = clock.System{}
	}
	if log == nil {
		log = slog.Default()
	}
	return &Queue{db: d, clock: clk, log: log, cfg: cfg, handlers: map[string]func(context.Context, []byte) error{}}
}

// DefaultBackoff waits 10s, 1m, 5m, 30m, then 2h between attempts.
func DefaultBackoff(attempt int) time.Duration {
	steps := []time.Duration{10 * time.Second, time.Minute, 5 * time.Minute, 30 * time.Minute, 2 * time.Hour}
	return steps[min(max(attempt, 1), len(steps))-1]
}

// Register makes fn handle the jobs of kind; their payload is decoded into P.
func Register[P any](q *Queue, kind string, fn func(ctx context.Context, p P) error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if _, dup := q.handlers[kind]; dup {
		panic("queue: " + kind + " is registered twice")
	}
	q.handlers[kind] = func(ctx context.Context, raw []byte) error {
		var p P
		if err := json.Unmarshal(raw, &p); err != nil {
			return Permanent(fmt.Errorf("payload does not decode: %w", err))
		}
		return fn(ctx, p)
	}
}

// Kinds lists the registered kinds.
func (q *Queue) Kinds() []string {
	q.mu.RLock()
	defer q.mu.RUnlock()
	out := make([]string, 0, len(q.handlers))
	for k := range q.handlers {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

type options struct {
	queue    string
	runAt    time.Time
	delay    time.Duration
	attempts int
	timeout  time.Duration
}

// Option changes how a job is dispatched.
type Option func(*options)

// Delay runs the job no sooner than d from now.
func Delay(d time.Duration) Option { return func(o *options) { o.delay = d } }

// At runs the job no sooner than t.
func At(t time.Time) Option { return func(o *options) { o.runAt = t } }

// On puts the job on a named queue (workers serve Config.Queues).
func On(queue string) Option { return func(o *options) { o.queue = queue } }

// Tries sets how many attempts the job gets.
func Tries(n int) Option { return func(o *options) { o.attempts = n } }

// Timeout sets how long one attempt may take.
func Timeout(d time.Duration) Option { return func(o *options) { o.timeout = d } }

// Dispatch adds a job. Inside db.Tx, it is committed (and workers are woken) with the transaction.
func (q *Queue) Dispatch(ctx context.Context, kind string, payload any, opts ...Option) error {
	q.mu.RLock()
	_, ok := q.handlers[kind]
	q.mu.RUnlock()
	if !ok {
		return fmt.Errorf("queue: no handler registered for %q", kind)
	}
	o := options{queue: "default", attempts: q.cfg.MaxAttempts, timeout: q.cfg.Timeout}
	for _, fn := range opts {
		fn(&o)
	}
	now := q.clock.Now()
	runAt := o.runAt
	if runAt.IsZero() {
		runAt = now.Add(o.delay)
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("queue: %s payload: %w", kind, err)
	}
	_, err = q.db.Exec(ctx, `insert into cslug_jobs (queue, kind, payload, max_attempts, timeout_seconds, run_at, created_at)
		values ($1, $2, $3, $4, $5, $6, $7)`, o.queue, kind, raw, max(o.attempts, 1), max(int(o.timeout.Seconds()), 1), runAt, now)
	if err != nil {
		return err
	}
	_, err = q.db.Exec(ctx, "select pg_notify($1, $2)", channel, o.queue)
	return err
}

// permanent marks an error that must not be retried.
type permanent struct{ err error }

func (p permanent) Error() string { return p.err.Error() }
func (p permanent) Unwrap() error { return p.err }

// Permanent wraps err so the job fails for good instead of being retried.
func Permanent(err error) error { return permanent{err} }

// Job is a reserved job.
type Job struct {
	ID          int64
	Queue       string
	Kind        string
	Payload     json.RawMessage
	Attempt     int // this attempt, from 1
	MaxAttempts int
	Timeout     time.Duration
}

type jobKey struct{}

// Current is the job being run (in a handler's context).
func Current(ctx context.Context) (Job, bool) { j, ok := ctx.Value(jobKey{}).(Job); return j, ok }

// reserve takes the oldest due job of the queues, or none.
func (q *Queue) reserve(ctx context.Context, queues []string) (Job, bool, error) {
	now := q.clock.Now()
	var j Job
	var timeout int
	err := q.db.QueryRow(ctx, `update cslug_jobs set attempts = attempts + 1,
		  reserved_until = $2::timestamptz + make_interval(secs => timeout_seconds)
		where id = (
		  select id from cslug_jobs
		  where queue = any($1) and run_at <= $2 and (reserved_until is null or reserved_until <= $2)
		  order by run_at, id limit 1 for update skip locked)
		returning id, queue, kind, payload, attempts, max_attempts, timeout_seconds`, queues, now).
		Scan(&j.ID, &j.Queue, &j.Kind, &j.Payload, &j.Attempt, &j.MaxAttempts, &timeout)
	if db.IsNotFound(err) {
		return Job{}, false, nil
	}
	j.Timeout = time.Duration(timeout) * time.Second
	return j, err == nil, err
}

// Work runs one due job of the configured queues, if there is one, and reports whether it did. The job's own
// failure is handled (retried or moved to the failed jobs), not returned: the error is the queue's.
func (q *Queue) Work(ctx context.Context) (bool, error) { return q.work(ctx, q.cfg.Queues) }

func (q *Queue) work(ctx context.Context, queues []string) (bool, error) {
	j, ok, err := q.reserve(ctx, queues)
	if err != nil || !ok {
		return false, err
	}
	start := time.Now()
	runErr := q.run(ctx, j)
	// the outcome is recorded even if the worker is shutting down
	ctx = context.WithoutCancel(ctx)
	if runErr == nil {
		q.log.Info("job.done", "job", j.ID, "kind", j.Kind, "attempt", j.Attempt, "ms", time.Since(start).Milliseconds())
		_, err := q.db.Exec(ctx, "delete from cslug_jobs where id = $1", j.ID)
		return true, err
	}
	var perm permanent
	if j.Attempt >= j.MaxAttempts || errors.As(runErr, &perm) {
		q.log.Error("job.failed", "job", j.ID, "kind", j.Kind, "attempt", j.Attempt, "error", runErr.Error())
		return true, q.db.Tx(ctx, func(ctx context.Context) error {
			if _, err := q.db.Exec(ctx, `insert into cslug_failed_jobs (queue, kind, payload, attempts, error, failed_at)
				select queue, kind, payload, attempts, $2, $3 from cslug_jobs where id = $1`, j.ID, runErr.Error(), q.clock.Now()); err != nil {
				return err
			}
			_, err := q.db.Exec(ctx, "delete from cslug_jobs where id = $1", j.ID)
			return err
		})
	}
	wait := q.cfg.Backoff(j.Attempt)
	q.log.Warn("job.retry", "job", j.ID, "kind", j.Kind, "attempt", j.Attempt, "in", wait.String(), "error", runErr.Error())
	_, err = q.db.Exec(ctx, "update cslug_jobs set run_at = $2, reserved_until = null, last_error = $3 where id = $1",
		j.ID, q.clock.Now().Add(wait), runErr.Error())
	return true, err
}

// run calls the job's handler with its timeout, turning a panic into an error.
func (q *Queue) run(ctx context.Context, j Job) (err error) {
	q.mu.RLock()
	h, ok := q.handlers[j.Kind]
	q.mu.RUnlock()
	if !ok {
		return Permanent(fmt.Errorf("no handler registered for %q", j.Kind))
	}
	// a shutdown lets the running job finish (within its timeout)
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), j.Timeout)
	defer cancel()
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("panic: %v\n%s", p, debug.Stack())
		}
	}()
	return h(context.WithValue(ctx, jobKey{}, j), j.Payload)
}

// Drain runs due jobs of every queue until none is left (tests, the queue:work --once command), up to limit jobs
// (0: 1000), and returns how many ran.
func (q *Queue) Drain(ctx context.Context, limit int) (int, error) {
	if limit <= 0 {
		limit = 1000
	}
	queues, err := q.queues(ctx)
	if err != nil {
		return 0, err
	}
	n := 0
	for n < limit {
		ok, err := q.work(ctx, queues)
		if err != nil || !ok {
			return n, err
		}
		n++
	}
	return n, nil
}

func (q *Queue) queues(ctx context.Context) ([]string, error) {
	rows, err := q.db.Query(ctx, "select distinct queue from cslug_jobs")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// Run starts the workers and blocks until ctx is cancelled, then waits for the running jobs to finish.
func (q *Queue) Run(ctx context.Context) error {
	wake := make(chan struct{}, q.cfg.Workers)
	var wg sync.WaitGroup
	wg.Go(func() { q.listen(ctx, wake) })
	for range q.cfg.Workers {
		wg.Go(func() { q.worker(ctx, wake) })
	}
	q.log.Info("queue.started", "workers", q.cfg.Workers, "queues", q.cfg.Queues)
	wg.Wait()
	return nil
}

func (q *Queue) worker(ctx context.Context, wake <-chan struct{}) {
	timer := time.NewTimer(0)
	defer timer.Stop()
	for {
		ran, err := q.Work(ctx)
		if err != nil && ctx.Err() == nil {
			q.log.Error("queue.error", "error", err)
		}
		if ran && err == nil {
			continue // there may be more
		}
		timer.Reset(q.cfg.Poll)
		select {
		case <-ctx.Done():
			return
		case <-wake:
		case <-timer.C:
		}
	}
}

// listen wakes workers when a job is committed, reconnecting if the connection drops (workers keep polling meanwhile).
func (q *Queue) listen(ctx context.Context, wake chan<- struct{}) {
	for ctx.Err() == nil {
		err := q.listenOnce(ctx, wake)
		if ctx.Err() != nil {
			return
		}
		q.log.Warn("queue.listen_lost", "error", err)
		select {
		case <-ctx.Done():
		case <-time.After(5 * time.Second):
		}
	}
}

func (q *Queue) listenOnce(ctx context.Context, wake chan<- struct{}) error {
	conn, err := q.db.Pool().Acquire(ctx)
	if err != nil {
		return err
	}
	defer conn.Release()
	if _, err := conn.Exec(ctx, "listen "+channel); err != nil {
		return err
	}
	defer func() { _, _ = conn.Exec(context.Background(), "unlisten "+channel) }()
	for {
		n, err := conn.Conn().WaitForNotification(ctx)
		if err != nil {
			return err
		}
		for _, name := range q.cfg.Queues {
			if name == n.Payload {
				for range cap(wake) {
					select {
					case wake <- struct{}{}:
					default:
					}
				}
				break
			}
		}
	}
}

// FailedJob is a job that failed for good.
type FailedJob struct {
	ID       int64
	Queue    string
	Kind     string
	Payload  json.RawMessage
	Attempts int
	Error    string
	FailedAt time.Time
}

// Failed lists the failed jobs, newest first.
func (q *Queue) Failed(ctx context.Context, limit int) ([]FailedJob, error) {
	rows, err := q.db.Query(ctx, `select id, queue, kind, payload, attempts, error, failed_at from cslug_failed_jobs
		order by id desc limit $1`, cmp.Or(limit, 100))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []FailedJob
	for rows.Next() {
		var f FailedJob
		if err := rows.Scan(&f.ID, &f.Queue, &f.Kind, &f.Payload, &f.Attempts, &f.Error, &f.FailedAt); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// Retry puts a failed job back on its queue (id 0: all of them) and returns how many.
func (q *Queue) Retry(ctx context.Context, id int64) (int64, error) {
	var n int64
	err := q.db.Tx(ctx, func(ctx context.Context) error {
		now := q.clock.Now()
		tag, err := q.db.Exec(ctx, `with moved as (
			  delete from cslug_failed_jobs where $1 = 0 or id = $1 returning queue, kind, payload)
			insert into cslug_jobs (queue, kind, payload, max_attempts, timeout_seconds, run_at, created_at)
			select queue, kind, payload, $2, $3, $4, $4 from moved`, id, q.cfg.MaxAttempts, int(q.cfg.Timeout.Seconds()), now)
		n = tag.RowsAffected()
		if err == nil && n > 0 {
			_, err = q.db.Exec(ctx, "select pg_notify($1, queue) from (select distinct queue from cslug_jobs) s", channel)
		}
		return err
	})
	return n, err
}

// Pending is the number of jobs waiting or running, per kind (tests, status pages).
func (q *Queue) Pending(ctx context.Context, kind string) (int, error) {
	var n int
	err := q.db.QueryRow(ctx, "select count(*) from cslug_jobs where $1 = '' or kind = $1", kind).Scan(&n)
	return n, err
}
