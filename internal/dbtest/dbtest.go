// Package dbtest gives cslug's own package tests a database: a schema per package on the test database (packages
// test in parallel on one database), with cslug's migrations applied.
package dbtest

import (
	"context"
	"os"
	"sync"
	"testing"

	"github.com/cslugdev/cslug/db"
	"github.com/cslugdev/cslug/internal/schema"
)

// URL is cslug's own test database (docker-compose.yml).
func URL() string {
	if u := os.Getenv("CSLUG_TEST_DATABASE_URL"); u != "" {
		return u
	}
	return "postgres://cslug:cslug@localhost:5434/cslug_test?sslmode=disable"
}

var (
	mu       sync.Mutex
	migrated = map[string]bool{}
)

// Open connects to the schema cslug_<name>_test (made and migrated on first use) and skips the test when there is no
// test database. The connection is closed when the test ends.
func Open(t testing.TB, name string) *db.DB {
	t.Helper()
	ctx := context.Background()
	s := "cslug_" + name + "_test"
	mu.Lock()
	defer mu.Unlock()
	if !migrated[s] {
		admin, err := db.Open(ctx, URL(), db.Options{MaxConns: 1})
		if err != nil {
			t.Skip("no test database: ", err)
		}
		_, err = admin.Exec(ctx, "drop schema if exists "+s+" cascade; create schema "+s)
		admin.Close()
		if err != nil {
			t.Fatal(err)
		}
	}
	d, err := db.Open(ctx, URL()+"&search_path="+s, db.Options{MaxConns: 8})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	if !migrated[s] {
		migs, err := db.LoadMigrations(db.Source{Module: "cslug", FS: schema.FS})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := (&db.Migrator{DB: d, Migrations: migs}).Up(ctx); err != nil {
			t.Fatal(err)
		}
		migrated[s] = true
	}
	return d
}

// Pin runs the rest of the test inside a transaction rolled back at its end (what testkit does for apps).
func Pin(t testing.TB, d *db.DB) {
	t.Helper()
	tx, err := d.Pool().Begin(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	p := db.NewPinned(tx)
	d.Pin(p)
	t.Cleanup(func() {
		_ = p.Rollback(context.Background())
		d.Pin(nil)
	})
}
