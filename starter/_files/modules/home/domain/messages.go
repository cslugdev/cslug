// Package domain is what the home module does, without HTTP: handlers, commands, jobs and tests all call it.
package domain

import (
	"context"
	"time"

	"github.com/cslugdev/cslug/app"
	"github.com/cslugdev/cslug/ids"
)

// Messages are the notes visitors leave on the home page.
type Messages struct{ a *app.App }

func NewMessages(a *app.App) *Messages { return &Messages{a: a} }

// Count is how many messages there are.
func (s *Messages) Count(ctx context.Context) (int, error) {
	var n int
	err := s.a.DB.QueryRow(ctx, "select count(*) from messages").Scan(&n)
	return n, err
}

// Add saves a message.
func (s *Messages) Add(ctx context.Context, body string) error {
	now := s.a.Clock.Now()
	_, err := s.a.DB.Exec(ctx, "insert into messages (id, body, created_at) values ($1, $2, $3)", ids.NewAt(now), body, now)
	return err
}

// Prune deletes the messages older than before.
func (s *Messages) Prune(ctx context.Context, before time.Time) error {
	_, err := s.a.DB.Exec(ctx, "delete from messages where created_at < $1", before)
	return err
}
