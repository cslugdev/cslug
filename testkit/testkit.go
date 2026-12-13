// Package testkit runs an app's feature tests: the app is built once per test package, each test runs inside its
// own database transaction (rolled back afterwards), with a fake clock, and requests go straight through the router
// (no server), carrying cookies per host like a browser.
//
//	var boot = testkit.Once(func(clk clock.Clock) (*app.App, error) { return seringit.New(app.Options{Clock: clk}) })
//
//	func TestLogin(t *testing.T) {
//	    a := testkit.Start(t, boot)
//	    c := a.Client()
//	    c.Get("http://pro.seringit.test/login").AssertOK().AssertSee("Sign in")
//	    c.Post("http://pro.seringit.test/login", testkit.Form{"email": "nope"}).AssertInvalid("email")
//	}
//
// Tests that share one booted app must not call t.Parallel.
package testkit

import (
	"context"
	"fmt"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/cslugdev/cslug/app"
	"github.com/cslugdev/cslug/clock"
	"github.com/cslugdev/cslug/db"
	"github.com/cslugdev/cslug/env"
	"github.com/cslugdev/cslug/mail"
	"github.com/cslugdev/cslug/storage"
)

// Boot builds the app once for a test package.
type Boot struct {
	build func(clk clock.Clock) (*app.App, error)
	once  sync.Once
	app   *app.App
	clock *clock.Fake
	err   error
	mu    sync.Mutex // one test at a time per app
}

// Epoch is where every test's clock starts: a fixed instant, so tests do not depend on today.
var Epoch = time.Date(2027, time.March, 1, 9, 0, 0, 0, time.UTC)

// Once prepares the app for the package's tests: build gets the fake clock to pass as app.Options.Clock.
func Once(build func(clk clock.Clock) (*app.App, error)) *Boot { return &Boot{build: build} }

func (b *Boot) start() (*app.App, *clock.Fake, error) {
	b.once.Do(func() {
		os.Setenv("APP_ENV", "test")
		if u := testDatabaseURL(); u != "" {
			os.Setenv("DATABASE_URL", u)
		}
		b.clock = clock.NewFake(Epoch)
		b.app, b.err = b.build(b.clock)
		if b.err != nil {
			return
		}
		var m *db.Migrator
		if m, b.err = b.app.Migrator(); b.err == nil {
			_, b.err = m.Up(context.Background())
		}
	})
	return b.app, b.clock, b.err
}

// testDatabaseURL is TEST_DATABASE_URL, from the environment or .env.test (looked for up to 3 folders up, since
// go test runs in the package's folder).
func testDatabaseURL() string {
	if u := os.Getenv("TEST_DATABASE_URL"); u != "" {
		return u
	}
	dir := "."
	for range 4 {
		if vals, err := env.ReadFile(dir + "/.env.test"); err == nil {
			if u := vals["TEST_DATABASE_URL"]; u != "" {
				return u
			}
			if u := vals["DATABASE_URL"]; u != "" {
				return u
			}
		}
		dir += "/.."
	}
	return ""
}

// App is the booted app inside one test.
type App struct {
	*app.App
	T     testing.TB
	Clock *clock.Fake
	Ctx   context.Context
}

// Start gives the test the app, inside a transaction rolled back when the test ends, with the clock at Epoch.
func Start(t testing.TB, b *Boot) *App {
	t.Helper()
	a, clk, err := b.start()
	if err != nil {
		t.Fatalf("testkit: cannot boot the app: %v", err)
	}
	b.mu.Lock()
	ctx := context.Background()
	tx, err := a.DB.Pool().Begin(ctx)
	if err != nil {
		b.mu.Unlock()
		t.Fatalf("testkit: %v", err)
	}
	pinned := db.NewPinned(tx)
	a.DB.Pin(pinned)
	clk.Set(Epoch)
	if f, ok := a.Mail.Transport.(*mail.Fake); ok {
		f.Reset()
	}
	if d, ok := a.Storage.(*storage.Memory); ok {
		d.Reset()
	}
	t.Cleanup(func() {
		_ = pinned.Rollback(context.Background())
		a.DB.Pin(nil)
		b.mu.Unlock()
	})
	return &App{App: a, T: t, Clock: clk, Ctx: ctx}
}

// Travel moves the clock.
func (a *App) Travel(d time.Duration) { a.Clock.Advance(d) }

// Count is the number of rows of table matching an optional where clause ("status = $1", "approved").
func (a *App) Count(table string, where ...any) int {
	a.T.Helper()
	q := "select count(*) from " + table
	var args []any
	if len(where) > 0 {
		q += " where " + fmt.Sprint(where[0])
		args = where[1:]
	}
	var n int
	if err := a.DB.QueryRow(a.Ctx, q, args...).Scan(&n); err != nil {
		a.T.Fatalf("testkit: count %s: %v", table, err)
	}
	return n
}

// AssertCount fails unless table has n matching rows.
func (a *App) AssertCount(n int, table string, where ...any) {
	a.T.Helper()
	if got := a.Count(table, where...); got != n {
		a.T.Errorf("expected %d rows in %s %v, found %d", n, table, where, got)
	}
}
