// Package db is the PostgreSQL connection (pgx): a pool whose queries join the transaction carried by the context, so
// code written against DBTX (sqlc's generated queries, for one) runs inside db.Tx without being told.
//
//	err := app.DB.Tx(ctx, func(ctx context.Context) error {
//	    q := store.New(app.DB)                 // sqlc
//	    order, err := q.CreateOrder(ctx, ...)  // in the transaction
//	    ...
//	})
package db

import (
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// DBTX is what queries need: a pool, a connection or a transaction. It matches the interface sqlc generates for pgx.
type DBTX interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// Options tune the pool.
type Options struct {
	MaxConns        int32
	MinConns        int32
	MaxConnIdleTime time.Duration
	// SlowQuery logs queries slower than this (0: off). Set by the app with its logger.
	SlowQuery time.Duration
}

// DB is the app's database. It implements DBTX: each call runs on the context's transaction, if any, else the pool.
type DB struct {
	pool *pgxpool.Pool
	// pinned replaces the pool (tests: one transaction rolled back after each test).
	mu     sync.RWMutex
	pinned DBTX
}

// Open connects (and pings) the pool.
func Open(ctx context.Context, url string, o Options) (*DB, error) {
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, fmt.Errorf("db: %w", err)
	}
	if o.MaxConns > 0 {
		cfg.MaxConns = o.MaxConns
	} else {
		cfg.MaxConns = 10
	}
	cfg.MinConns = o.MinConns
	if o.MaxConnIdleTime > 0 {
		cfg.MaxConnIdleTime = o.MaxConnIdleTime
	}
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("db: %w", err)
	}
	pingCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := pool.Ping(pingCtx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("db: cannot reach the database: %w", err)
	}
	return &DB{pool: pool}, nil
}

// Pool is the underlying pgx pool.
func (d *DB) Pool() *pgxpool.Pool { return d.pool }

// Close closes the pool.
func (d *DB) Close() { d.pool.Close() }

type txKey struct{}

// Conn is what a query should run on: the context's transaction, else the pinned connection (tests), else the pool.
func (d *DB) Conn(ctx context.Context) DBTX {
	if tx, ok := ctx.Value(txKey{}).(DBTX); ok {
		return tx
	}
	d.mu.RLock()
	defer d.mu.RUnlock()
	if d.pinned != nil {
		return d.pinned
	}
	return d.pool
}

func (d *DB) Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	return d.Conn(ctx).Exec(ctx, sql, args...)
}

func (d *DB) Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error) {
	return d.Conn(ctx).Query(ctx, sql, args...)
}

func (d *DB) QueryRow(ctx context.Context, sql string, args ...any) pgx.Row {
	return d.Conn(ctx).QueryRow(ctx, sql, args...)
}

// beginner is a pool, a pinned test transaction or a transaction: something that starts a (sub)transaction.
type beginner interface {
	Begin(ctx context.Context) (pgx.Tx, error)
}

// Tx runs fn in a transaction, committed if fn returns nil, rolled back otherwise (or on panic). Inside another
// transaction it is a savepoint. fn must use the ctx it is given.
func (d *DB) Tx(ctx context.Context, fn func(ctx context.Context) error) (err error) {
	b, ok := d.Conn(ctx).(beginner)
	if !ok {
		return errors.New("db: cannot begin a transaction here")
	}
	tx, err := b.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() {
		if p := recover(); p != nil {
			_ = tx.Rollback(context.WithoutCancel(ctx))
			panic(p)
		}
		if err != nil {
			_ = tx.Rollback(context.WithoutCancel(ctx))
		}
	}()
	if err = fn(context.WithValue(ctx, txKey{}, DBTX(tx))); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// InTx reports whether ctx carries a transaction.
func InTx(ctx context.Context) bool { _, ok := ctx.Value(txKey{}).(DBTX); return ok }

// Pin makes every query without a context transaction run on conn instead of the pool (tests). Unpin with nil.
func (d *DB) Pin(conn DBTX) {
	d.mu.Lock()
	d.pinned = conn
	d.mu.Unlock()
}

// LockKey turns a name into an advisory lock key.
func LockKey(name string) int64 {
	h := fnv.New64a()
	h.Write([]byte(name))
	return int64(h.Sum64())
}

// TryAdvisoryLock takes a session-level advisory lock on a dedicated connection if it is free; release frees it and
// returns the connection. ok is false when someone else holds it.
func (d *DB) TryAdvisoryLock(ctx context.Context, name string) (release func(), ok bool, err error) {
	conn, err := d.pool.Acquire(ctx)
	if err != nil {
		return nil, false, err
	}
	key := LockKey(name)
	if err := conn.QueryRow(ctx, "select pg_try_advisory_lock($1)", key).Scan(&ok); err != nil || !ok {
		conn.Release()
		return nil, false, err
	}
	return func() {
		_, _ = conn.Exec(context.Background(), "select pg_advisory_unlock($1)", key)
		conn.Release()
	}, true, nil
}

// IsNotFound reports whether err is "no rows".
func IsNotFound(err error) bool { return errors.Is(err, pgx.ErrNoRows) }

// IsUniqueViolation reports whether err is a unique constraint violation (optionally on that constraint).
func IsUniqueViolation(err error, constraint ...string) bool {
	var pg *pgconn.PgError
	if !errors.As(err, &pg) || pg.Code != "23505" {
		return false
	}
	return len(constraint) == 0 || pg.ConstraintName == constraint[0]
}
