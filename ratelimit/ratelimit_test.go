package ratelimit_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/cslugdev/cslug/clock"
	"github.com/cslugdev/cslug/internal/dbtest"
	"github.com/cslugdev/cslug/ratelimit"
	"github.com/cslugdev/cslug/web"
)

var epoch = time.Date(2027, 3, 1, 9, 0, 0, 0, time.UTC)

func TestHitsWindowsAndClear(t *testing.T) {
	d := dbtest.Open(t, "ratelimit")
	dbtest.Pin(t, d)
	ctx := context.Background()
	clk := clock.NewFake(epoch)
	l := ratelimit.New(d, clk)
	for i := 1; i <= 5; i++ {
		res, err := l.Hit(ctx, "password:a@b.c", 5, 15*time.Minute)
		if err != nil || !res.Allowed || res.Hits != i || res.Remaining != 5-i {
			t.Fatal(i, res, err)
		}
	}
	if p, _ := l.Peek(ctx, "password:a@b.c", 5); p.Allowed || p.Hits != 5 {
		t.Fatal("Peek after 5 hits:", p)
	}
	clk.Advance(5 * time.Minute)
	res, _ := l.Hit(ctx, "password:a@b.c", 5, 15*time.Minute)
	if res.Allowed || res.RetryAfter != 10*time.Minute {
		t.Fatal("the sixth hit:", res)
	}
	if other, _ := l.Hit(ctx, "password:x@y.z", 5, 15*time.Minute); !other.Allowed {
		t.Fatal("keys are not separate")
	}
	clk.Advance(10 * time.Minute)
	if res, _ := l.Hit(ctx, "password:a@b.c", 5, 15*time.Minute); !res.Allowed || res.Hits != 1 {
		t.Fatal("a new window did not start:", res)
	}
	_ = l.Clear(ctx, "password:a@b.c")
	if p, _ := l.Peek(ctx, "password:a@b.c", 5); !p.Allowed || p.Hits != 0 {
		t.Fatal("Clear:", p)
	}
	clk.Advance(time.Hour)
	if n, err := l.Prune(ctx); err != nil || n != 1 {
		t.Fatal("Prune:", n, err)
	}
}

func TestThrottle(t *testing.T) {
	d := dbtest.Open(t, "ratelimit")
	dbtest.Pin(t, d)
	clk := clock.NewFake(epoch)
	l := ratelimit.New(d, clk)
	r := web.New(web.Config{})
	r.Group("", func(g *web.Group) {
		g.Post("/login", func(c *web.Ctx) error { return c.Text(200, "ok") }, ratelimit.Throttle(l, "login", 2, time.Minute, nil))
	})
	post := func(ip string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", "http://example.test/login", nil)
		req.RemoteAddr = ip + ":1234"
		req.Header.Set("Sec-Fetch-Site", "same-origin")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w
	}
	post("10.0.0.1")
	post("10.0.0.1")
	w := post("10.0.0.1")
	if w.Code != http.StatusTooManyRequests || w.Header().Get("Retry-After") != "60" {
		t.Fatal(w.Code, w.Header())
	}
	if w := post("10.0.0.2"); w.Code != 200 || w.Header().Get("X-RateLimit-Remaining") != "1" {
		t.Fatal("another IP:", w.Code, w.Header())
	}
	clk.Advance(time.Minute)
	if w := post("10.0.0.1"); w.Code != 200 {
		t.Fatal("after the window:", w.Code)
	}
}
