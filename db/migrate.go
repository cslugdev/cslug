package db

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"slices"
	"strings"
	"time"
)

// A Migration is one .sql file: `-- migrate:up` then the statements, optionally `-- migrate:down` then the reverse.
// Files run in name order (name them YYYYMMDD_HHMMSS_what.sql); their name is their identity.
type Migration struct {
	Module string
	Name   string // file name without .sql
	Up     string
	Down   string
}

// Source is one module's migrations folder (usually an embed.FS).
type Source struct {
	Module string
	FS     fs.FS
	Dir    string // folder inside FS ("migrations"); "" or "." for the root
}

// LoadMigrations reads the sources, in module order, each folder sorted by name.
func LoadMigrations(sources ...Source) ([]Migration, error) {
	var out []Migration
	seen := map[string]string{}
	for _, s := range sources {
		dir := s.Dir
		if dir == "" {
			dir = "."
		}
		entries, err := fs.ReadDir(s.FS, dir)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			return nil, err
		}
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".sql") {
				continue
			}
			body, err := fs.ReadFile(s.FS, path.Join(dir, e.Name()))
			if err != nil {
				return nil, err
			}
			name := strings.TrimSuffix(e.Name(), ".sql")
			if other, dup := seen[name]; dup {
				return nil, fmt.Errorf("migration %s is in both %s and %s", name, other, s.Module)
			}
			seen[name] = s.Module
			up, down, err := splitMigration(string(body))
			if err != nil {
				return nil, fmt.Errorf("%s/%s: %w", s.Module, e.Name(), err)
			}
			out = append(out, Migration{Module: s.Module, Name: name, Up: up, Down: down})
		}
	}
	return out, nil
}

func splitMigration(body string) (up, down string, err error) {
	// "-- migrate:up" is dbmate's marker, which sqlc understands; "-- cslug:up" is the older spelling
	for _, m := range [][2]string{{"-- migrate:up", "-- migrate:down"}, {"-- cslug:up", "-- cslug:down"}} {
		i := strings.Index(body, m[0])
		if i < 0 {
			continue
		}
		rest := body[i+len(m[0]):]
		if j := strings.Index(rest, m[1]); j >= 0 {
			return strings.TrimSpace(rest[:j]), strings.TrimSpace(rest[j+len(m[1]):]), nil
		}
		return strings.TrimSpace(rest), "", nil
	}
	return "", "", errors.New("missing `-- migrate:up`")
}

// Migrator applies and rolls back migrations, recorded in cslug_migrations, one run at a time (advisory lock).
type Migrator struct {
	DB         *DB
	Migrations []Migration
	// Log, if set, is told each migration applied or rolled back.
	Log func(action string, m Migration, took time.Duration)
}

// Status is one migration and whether it ran.
type Status struct {
	Migration
	Batch     int // 0: pending
	AppliedAt time.Time
}

const migrationsTable = `create table if not exists cslug_migrations (
	name text primary key,
	module text not null,
	batch int not null,
	applied_at timestamptz not null default now()
)`

func (m *Migrator) withLock(ctx context.Context, fn func(ctx context.Context, conn DBTX) error) error {
	c, err := m.DB.pool.Acquire(ctx)
	if err != nil {
		return err
	}
	defer c.Release()
	key := LockKey("cslug:migrations")
	if _, err := c.Exec(ctx, "select pg_advisory_lock($1)", key); err != nil {
		return err
	}
	defer c.Exec(context.WithoutCancel(ctx), "select pg_advisory_unlock($1)", key)
	if _, err := c.Exec(ctx, migrationsTable); err != nil {
		return err
	}
	return fn(ctx, c)
}

func applied(ctx context.Context, conn DBTX) (map[string]Status, error) {
	rows, err := conn.Query(ctx, "select name, batch, applied_at from cslug_migrations")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]Status{}
	for rows.Next() {
		var s Status
		if err := rows.Scan(&s.Name, &s.Batch, &s.AppliedAt); err != nil {
			return nil, err
		}
		out[s.Name] = s
	}
	return out, rows.Err()
}

// Status lists every known migration with its batch (0: pending).
func (m *Migrator) Status(ctx context.Context) ([]Status, error) {
	var out []Status
	err := m.withLock(ctx, func(ctx context.Context, conn DBTX) error {
		done, err := applied(ctx, conn)
		if err != nil {
			return err
		}
		for _, mig := range m.Migrations {
			s := done[mig.Name]
			s.Migration = mig
			out = append(out, s)
		}
		return nil
	})
	return out, err
}

// Up applies every pending migration, each in its own transaction, as one new batch. It returns those applied.
func (m *Migrator) Up(ctx context.Context) ([]Migration, error) {
	var ran []Migration
	err := m.withLock(ctx, func(ctx context.Context, conn DBTX) error {
		done, err := applied(ctx, conn)
		if err != nil {
			return err
		}
		batch := 1
		for _, s := range done {
			batch = max(batch, s.Batch+1)
		}
		for _, mig := range m.Migrations {
			if _, ok := done[mig.Name]; ok {
				continue
			}
			start := time.Now()
			if err := runInTx(ctx, conn, mig.Up, "insert into cslug_migrations (name, module, batch) values ($1, $2, $3)", mig.Name, mig.Module, batch); err != nil {
				return fmt.Errorf("migration %s: %w", mig.Name, err)
			}
			ran = append(ran, mig)
			if m.Log != nil {
				m.Log("migrated", mig, time.Since(start))
			}
		}
		return nil
	})
	return ran, err
}

// Rollback reverts the last `batches` batches (newest migration first). It returns those rolled back.
func (m *Migrator) Rollback(ctx context.Context, batches int) ([]Migration, error) {
	var ran []Migration
	err := m.withLock(ctx, func(ctx context.Context, conn DBTX) error {
		done, err := applied(ctx, conn)
		if err != nil {
			return err
		}
		var batchNos []int
		for _, s := range done {
			if !slices.Contains(batchNos, s.Batch) {
				batchNos = append(batchNos, s.Batch)
			}
		}
		slices.Sort(batchNos)
		if len(batchNos) == 0 {
			return nil
		}
		floor := batchNos[max(0, len(batchNos)-batches)]
		for i := len(m.Migrations) - 1; i >= 0; i-- {
			mig := m.Migrations[i]
			s, ok := done[mig.Name]
			if !ok || s.Batch < floor {
				continue
			}
			start := time.Now()
			if err := runInTx(ctx, conn, mig.Down, "delete from cslug_migrations where name = $1", mig.Name); err != nil {
				return fmt.Errorf("rollback %s: %w", mig.Name, err)
			}
			ran = append(ran, mig)
			if m.Log != nil {
				m.Log("rolled back", mig, time.Since(start))
			}
		}
		for name := range done {
			if !slices.ContainsFunc(m.Migrations, func(mig Migration) bool { return mig.Name == name }) && done[name].Batch >= floor {
				return fmt.Errorf("migration %s was applied but its file is gone", name)
			}
		}
		return nil
	})
	return ran, err
}

func runInTx(ctx context.Context, conn DBTX, body, record string, args ...any) error {
	b, ok := conn.(beginner)
	if !ok {
		return errors.New("db: connection cannot begin")
	}
	tx, err := b.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(context.WithoutCancel(ctx))
	if strings.TrimSpace(body) != "" {
		// simple protocol: several statements in one Exec
		if _, err := tx.Conn().PgConn().Exec(ctx, body).ReadAll(); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(ctx, record, args...); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// Fresh drops everything in the public schema (tables, types, functions) and recreates it. Never in production: the
// caller checks.
func (d *DB) Fresh(ctx context.Context) error {
	_, err := d.pool.Exec(ctx, "drop schema public cascade; create schema public")
	return err
}
