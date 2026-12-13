package db_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/cslugdev/cslug/db"
)

// testURL is cslug's own test database (docker-compose.yml).
func testURL() string {
	if u := os.Getenv("CSLUG_TEST_DATABASE_URL"); u != "" {
		return u
	}
	return "postgres://cslug:cslug@localhost:5434/cslug_test?sslmode=disable"
}

// open connects with search_path set to a schema of the db tests' own, so other packages' tests (which run at the
// same time on the same database) never see their tables.
func open(t *testing.T) *db.DB {
	t.Helper()
	ctx := context.Background()
	admin, err := db.Open(ctx, testURL(), db.Options{MaxConns: 1})
	if err != nil {
		t.Skip("no test database: ", err)
	}
	admin.Exec(ctx, "create schema if not exists cslug_db_test")
	admin.Close()
	d, err := db.Open(ctx, testURL()+"&search_path=cslug_db_test", db.Options{MaxConns: 4})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	return d
}

func TestMigrateUpRollbackAndStatus(t *testing.T) {
	ctx := context.Background()
	d := open(t)
	d.Exec(ctx, "drop table if exists cslug_migrations, widgets, gadgets")
	src := fstest.MapFS{
		"migrations/20260101_000000_widgets.sql": {Data: []byte("-- cslug:up\ncreate table widgets (id int);\ninsert into widgets values (1);\n-- cslug:down\ndrop table widgets;")},
		"migrations/20260102_000000_gadgets.sql": {Data: []byte("-- migrate:up\ncreate table gadgets (id int);\n-- migrate:down\ndrop table gadgets;")},
	}
	migs, err := db.LoadMigrations(db.Source{Module: "shop", FS: src, Dir: "migrations"})
	if err != nil || len(migs) != 2 {
		t.Fatal(migs, err)
	}
	m := &db.Migrator{DB: d, Migrations: migs}
	ran, err := m.Up(ctx)
	if err != nil || len(ran) != 2 {
		t.Fatal(ran, err)
	}
	if ran, _ := m.Up(ctx); len(ran) != 0 {
		t.Fatal("second Up ran again")
	}
	var n int
	d.QueryRow(ctx, "select count(*) from widgets").Scan(&n)
	if n != 1 {
		t.Fatal("widgets not seeded")
	}
	st, _ := m.Status(ctx)
	if st[0].Batch != 1 || st[1].Batch != 1 {
		t.Fatal(st)
	}
	back, err := m.Rollback(ctx, 1)
	if err != nil || len(back) != 2 || back[0].Name != "20260102_000000_gadgets" {
		t.Fatal(back, err)
	}
	if err := d.QueryRow(ctx, "select count(*) from widgets").Scan(&n); err == nil {
		t.Fatal("widgets still there")
	}
}

func TestFailedMigrationLeavesNothing(t *testing.T) {
	ctx := context.Background()
	d := open(t)
	d.Exec(ctx, "drop table if exists cslug_migrations, half")
	src := fstest.MapFS{"m/1_bad.sql": {Data: []byte("-- cslug:up\ncreate table half (id int);\nselect nope;")}}
	migs, _ := db.LoadMigrations(db.Source{Module: "x", FS: src, Dir: "m"})
	if _, err := (&db.Migrator{DB: d, Migrations: migs}).Up(ctx); err == nil {
		t.Fatal("want an error")
	}
	var exists bool
	d.QueryRow(ctx, "select to_regclass('half') is not null").Scan(&exists)
	if exists {
		t.Fatal("half-applied migration")
	}
}

func TestTxCommitsRollsBackAndNests(t *testing.T) {
	ctx := context.Background()
	d := open(t)
	d.Exec(ctx, "drop table if exists notes; create table notes (body text)")
	boom := errors.New("boom")
	err := d.Tx(ctx, func(ctx context.Context) error {
		if !db.InTx(ctx) {
			t.Fatal("not in tx")
		}
		d.Exec(ctx, "insert into notes values ('kept')")
		_ = d.Tx(ctx, func(ctx context.Context) error { // savepoint
			d.Exec(ctx, "insert into notes values ('inner')")
			return boom
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := d.Tx(ctx, func(ctx context.Context) error {
		d.Exec(ctx, "insert into notes values ('lost')")
		return boom
	}); !errors.Is(err, boom) {
		t.Fatal(err)
	}
	var bodies []string
	rows, _ := d.Query(ctx, "select body from notes order by 1")
	for rows.Next() {
		var b string
		rows.Scan(&b)
		bodies = append(bodies, b)
	}
	if len(bodies) != 1 || bodies[0] != "kept" {
		t.Fatal(bodies)
	}
}

func TestPinnedTransactionIsSharedAndRolledBack(t *testing.T) {
	ctx := context.Background()
	d := open(t)
	d.Exec(ctx, "drop table if exists pins; create table pins (n int)")
	tx, err := d.Pool().Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	p := db.NewPinned(tx)
	d.Pin(p)
	var wg sync.WaitGroup
	for i := range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			d.Exec(ctx, "insert into pins values ($1)", i)
			var n int
			d.QueryRow(ctx, "select count(*) from pins").Scan(&n)
			_ = d.Tx(ctx, func(ctx context.Context) error {
				_, err := d.Exec(ctx, "insert into pins values (-1)")
				return err
			})
		}()
	}
	wg.Wait()
	var n int
	d.QueryRow(ctx, "select count(*) from pins").Scan(&n)
	if n != 40 {
		t.Fatalf("got %d rows", n)
	}
	p.Rollback(ctx)
	d.Pin(nil)
	d.QueryRow(ctx, "select count(*) from pins").Scan(&n)
	if n != 0 {
		t.Fatalf("rows survived: %d", n)
	}
}

func TestAQueryOutsideTheTransactionPanicsInsteadOfHanging(t *testing.T) {
	ctx := context.Background()
	d := open(t)
	tx, err := d.Pool().Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	p := db.NewPinned(tx)
	d.Pin(p)
	defer func() { p.Rollback(ctx); d.Pin(nil) }()
	old := db.PinnedWait
	db.PinnedWait = 50 * time.Millisecond
	defer func() { db.PinnedWait = old }()
	defer func() {
		if r := recover(); r == nil || !strings.Contains(fmt.Sprint(r), "does not carry the transaction") {
			t.Fatal("no panic:", r)
		}
	}()
	d.Tx(ctx, func(txCtx context.Context) error {
		var one int
		return d.QueryRow(ctx, "select 1").Scan(&one) // ctx, not txCtx
	})
}
