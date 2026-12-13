// Package home is an example module: a page on each of the three sites, an island, and a form saved to a table.
//
// A module's folders: routes.go (every route), handlers/ (one per request), inputs/ (forms and their rules),
// domain/ (what the module does, without HTTP), views/ (templ pages), migrations/, tests/.
package home

import (
	"context"
	"embed"
	"io/fs"

	"github.com/cslugdev/cslug/app"

	"cslugapp/config"
	"cslugapp/modules/home/domain"
	"cslugapp/modules/home/handlers"
)

//go:embed migrations/*.sql
var migrations embed.FS

// Module is the home module.
type Module struct {
	cfg      *config.Config
	Messages *domain.Messages
	h        *handlers.Handlers
}

// New makes the module.
func New(a *app.App, cfg *config.Config) *Module {
	m := &Module{cfg: cfg, Messages: domain.NewMessages(a)}
	m.h = &handlers.Handlers{Messages: m.Messages}
	return m
}

func (m *Module) Name() string      { return "home" }
func (m *Module) Migrations() fs.FS { return migrations }

// Schedule prunes messages older than 90 days, every night at 04:00 (APP_TIMEZONE).
func (m *Module) Schedule(a *app.App) {
	a.Scheduler.Add("messages:prune", "0 4 * * *", func(ctx context.Context) error {
		return m.Messages.Prune(ctx, a.Clock.Now().AddDate(0, 0, -90))
	})
}

// Seed adds an example message (cslugapp seed).
func (m *Module) Seed(ctx context.Context) error {
	return m.Messages.Add(ctx, "Hello from the seeder")
}
