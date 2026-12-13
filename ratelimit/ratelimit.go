// Package ratelimit counts hits per key in fixed windows, in Postgres (an UNLOGGED table: fast, and shared by every
// process of the app), and refuses requests over a limit with the Throttle middleware.
//
//	lim := ratelimit.New(a.DB, a.Clock)
//	g.Post("/login", signIn.Send, ratelimit.Throttle(lim, "login", 10, time.Minute, nil))
//
//	res, err := lim.Hit(ctx, "password:"+email, 5, 15*time.Minute)   // by hand: lockouts, per-account limits
//	if !res.Allowed { ... res.RetryAfter ... }
package ratelimit

import (
	"context"
	"math"
	"net/http"
	"strconv"
	"time"

	"github.com/cslugdev/cslug/clock"
	"github.com/cslugdev/cslug/db"
	"github.com/cslugdev/cslug/web"
)

// Limiter counts hits in the cslug_rate_limits table.
type Limiter struct {
	DB    *db.DB
	Clock clock.Clock
}

// New makes a limiter.
func New(d *db.DB, clk clock.Clock) *Limiter {
	if clk == nil {
		clk = clock.System{}
	}
	return &Limiter{DB: d, Clock: clk}
}

// Result is the state of a key after a hit.
type Result struct {
	Allowed    bool          // the hit was within the limit
	Hits       int           // hits in the current window, this one included
	Remaining  int           // hits left in the window
	RetryAfter time.Duration // until the window resets
	ResetAt    time.Time
}

// Hit counts one hit on key and reports whether it is within max per window.
func (l *Limiter) Hit(ctx context.Context, key string, max int, window time.Duration) (Result, error) {
	return l.HitN(ctx, key, 1, max, window)
}

// HitN counts n hits at once.
func (l *Limiter) HitN(ctx context.Context, key string, n, max int, window time.Duration) (Result, error) {
	now := l.Clock.Now()
	var hits int
	var reset time.Time
	err := l.DB.QueryRow(ctx, `insert into cslug_rate_limits (key, hits, reset_at) values ($1, $2, $3)
		on conflict (key) do update set
		  hits = case when cslug_rate_limits.reset_at <= $4 then $2 else cslug_rate_limits.hits + $2 end,
		  reset_at = case when cslug_rate_limits.reset_at <= $4 then $3 else cslug_rate_limits.reset_at end
		returning hits, reset_at`, key, n, now.Add(window), now).Scan(&hits, &reset)
	if err != nil {
		return Result{}, err
	}
	return result(hits, max, reset, now), nil
}

// Peek reports the state of key without counting a hit (Allowed: one more hit would be within max).
func (l *Limiter) Peek(ctx context.Context, key string, max int) (Result, error) {
	now := l.Clock.Now()
	var hits int
	var reset time.Time
	err := l.DB.QueryRow(ctx, "select hits, reset_at from cslug_rate_limits where key = $1 and reset_at > $2", key, now).Scan(&hits, &reset)
	if db.IsNotFound(err) {
		return Result{Allowed: max > 0, Remaining: max}, nil
	}
	if err != nil {
		return Result{}, err
	}
	r := result(hits, max, reset, now)
	r.Allowed = hits < max
	return r, nil
}

// Clear forgets key (after a successful sign-in, say).
func (l *Limiter) Clear(ctx context.Context, key string) error {
	_, err := l.DB.Exec(ctx, "delete from cslug_rate_limits where key = $1", key)
	return err
}

// Prune deletes the keys whose window is over (scheduled by the app).
func (l *Limiter) Prune(ctx context.Context) (int64, error) {
	tag, err := l.DB.Exec(ctx, "delete from cslug_rate_limits where reset_at <= $1", l.Clock.Now())
	return tag.RowsAffected(), err
}

func result(hits, limit int, reset, now time.Time) Result {
	return Result{
		Allowed:    hits <= limit,
		Hits:       hits,
		Remaining:  max(0, limit-hits),
		RetryAfter: reset.Sub(now),
		ResetAt:    reset,
	}
}

// Throttle is middleware allowing max requests per window for each value of by (nil: the client's IP), per route
// name. Over the limit it answers 429 with Retry-After. If the database fails, the request goes through (and the
// error is logged): a broken limiter must not take the site down.
func Throttle(l *Limiter, name string, max int, window time.Duration, by func(c *web.Ctx) string) web.Middleware {
	if by == nil {
		by = func(c *web.Ctx) string { return c.IP() }
	}
	return func(next web.Handler) web.Handler {
		return func(c *web.Ctx) error {
			res, err := l.Hit(c.Context(), "throttle:"+name+":"+by(c), max, window)
			if err != nil {
				c.Router().Config().Logger.Error("ratelimit.failed", "error", err, "name", name)
				return next(c)
			}
			h := c.Writer().Header()
			h.Set("X-RateLimit-Limit", strconv.Itoa(max))
			h.Set("X-RateLimit-Remaining", strconv.Itoa(res.Remaining))
			if !res.Allowed {
				h.Set("Retry-After", strconv.Itoa(int(math.Ceil(res.RetryAfter.Seconds()))))
				return web.Error{Status: http.StatusTooManyRequests, Reason: "rate limit " + name}
			}
			return next(c)
		}
	}
}
