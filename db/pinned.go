package db

import (
	"context"
	"sync"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// Pinned wraps one transaction so that several goroutines can share it (a test's requests, a page loading data in
// parallel): calls take turns, and a Query keeps its turn until its rows are closed.
type Pinned struct {
	mu sync.Mutex
	tx pgx.Tx
}

// NewPinned wraps tx.
func NewPinned(tx pgx.Tx) *Pinned { return &Pinned{tx: tx} }

func (p *Pinned) Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.tx.Exec(ctx, sql, args...)
}

func (p *Pinned) Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error) {
	p.mu.Lock()
	rows, err := p.tx.Query(ctx, sql, args...)
	if err != nil {
		p.mu.Unlock()
		return nil, err
	}
	return &pinnedRows{Rows: rows, unlock: p.mu.Unlock}, nil
}

func (p *Pinned) QueryRow(ctx context.Context, sql string, args ...any) pgx.Row {
	rows, err := p.Query(ctx, sql, args...)
	return &pinnedRow{rows: rows, err: err}
}

// Begin starts a savepoint, which holds the turn until it ends.
func (p *Pinned) Begin(ctx context.Context) (pgx.Tx, error) {
	p.mu.Lock()
	tx, err := p.tx.Begin(ctx)
	if err != nil {
		p.mu.Unlock()
		return nil, err
	}
	return &pinnedTx{Tx: tx, unlock: p.mu.Unlock}, nil
}

// Rollback ends the wrapped transaction.
func (p *Pinned) Rollback(ctx context.Context) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.tx.Rollback(ctx)
}

type pinnedRows struct {
	pgx.Rows
	unlock func()
	once   sync.Once
}

func (r *pinnedRows) Close() {
	r.Rows.Close()
	r.once.Do(r.unlock)
}

func (r *pinnedRows) Next() bool {
	if r.Rows.Next() {
		return true
	}
	r.Close()
	return false
}

type pinnedRow struct {
	rows pgx.Rows
	err  error
}

func (r *pinnedRow) Scan(dest ...any) error {
	if r.err != nil {
		return r.err
	}
	defer r.rows.Close()
	if !r.rows.Next() {
		if err := r.rows.Err(); err != nil {
			return err
		}
		return pgx.ErrNoRows
	}
	if err := r.rows.Scan(dest...); err != nil {
		return err
	}
	r.rows.Close()
	return r.rows.Err()
}

// pinnedTx is a savepoint on the pinned transaction: queries on it run directly (the turn is held).
type pinnedTx struct {
	pgx.Tx
	unlock func()
	once   sync.Once
}

func (t *pinnedTx) Commit(ctx context.Context) error {
	defer t.once.Do(t.unlock)
	return t.Tx.Commit(ctx)
}

func (t *pinnedTx) Rollback(ctx context.Context) error {
	defer t.once.Do(t.unlock)
	return t.Tx.Rollback(ctx)
}
