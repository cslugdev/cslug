package session

import (
	"context"
	"sync"
	"time"

	"github.com/cslugdev/cslug/db"
)

// PGStore keeps sessions in the cslug_sessions table (created by cslug's own migrations).
type PGStore struct{ DB *db.DB }

func (p PGStore) Load(ctx context.Context, key string) ([]byte, time.Time, bool, error) {
	var data []byte
	var expires time.Time
	err := p.DB.QueryRow(ctx, "select data, expires_at from cslug_sessions where id = $1", key).Scan(&data, &expires)
	if db.IsNotFound(err) {
		return nil, time.Time{}, false, nil
	}
	return data, expires, err == nil, err
}

func (p PGStore) Save(ctx context.Context, key string, data []byte, expiresAt time.Time) error {
	_, err := p.DB.Exec(ctx, `insert into cslug_sessions (id, data, expires_at) values ($1, $2, $3)
		on conflict (id) do update set data = excluded.data, expires_at = excluded.expires_at`, key, data, expiresAt)
	return err
}

func (p PGStore) Delete(ctx context.Context, key string) error {
	_, err := p.DB.Exec(ctx, "delete from cslug_sessions where id = $1", key)
	return err
}

// Prune deletes expired sessions (scheduled daily by the app).
func (p PGStore) Prune(ctx context.Context, now time.Time) (int64, error) {
	tag, err := p.DB.Exec(ctx, "delete from cslug_sessions where expires_at < $1", now)
	return tag.RowsAffected(), err
}

// MemoryStore keeps sessions in memory (tests, single-process tools).
type MemoryStore struct {
	mu   sync.Mutex
	rows map[string]memRow
}

type memRow struct {
	data    []byte
	expires time.Time
}

func (m *MemoryStore) Load(_ context.Context, key string) ([]byte, time.Time, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.rows[key]
	return r.data, r.expires, ok, nil
}

func (m *MemoryStore) Save(_ context.Context, key string, data []byte, expiresAt time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.rows == nil {
		m.rows = map[string]memRow{}
	}
	m.rows[key] = memRow{data, expiresAt}
	return nil
}

func (m *MemoryStore) Delete(_ context.Context, key string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.rows, key)
	return nil
}

// Len is the number of sessions stored.
func (m *MemoryStore) Len() int { m.mu.Lock(); defer m.mu.Unlock(); return len(m.rows) }
