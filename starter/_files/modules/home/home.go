// Package home is an example module: a page on each of the three sites, an island, and a form saved to a table.
package home

import (
	"context"
	"embed"
	"io/fs"

	"github.com/cslugdev/cslug/app"
	"github.com/cslugdev/cslug/ids"
	"github.com/cslugdev/cslug/validate"
	"github.com/cslugdev/cslug/web"

	"cslugapp/config"
)

//go:embed migrations/*.sql
var migrations embed.FS

// Module is the home module.
type Module struct {
	a   *app.App
	cfg *config.Config
}

// New makes the module.
func New(a *app.App, cfg *config.Config) *Module { return &Module{a: a, cfg: cfg} }

func (m *Module) Name() string      { return "home" }
func (m *Module) Migrations() fs.FS { return migrations }

func (m *Module) Routes(a *app.App) {
	a.Router.Host(m.cfg.MainHost, func(g *web.Group) {
		g.Get("/", m.show)
		g.Post("/messages", m.send)
	})
	a.Router.Host(m.cfg.ProHost, func(g *web.Group) {
		g.Get("/", func(c *web.Ctx) error { return c.Render(Site(c.T("home.pro"))) })
	})
}

// Schedule prunes messages older than 90 days, every night at 04:00 (APP_TIMEZONE).
func (m *Module) Schedule(a *app.App) {
	a.Scheduler.Add("messages:prune", "0 4 * * *", func(ctx context.Context) error {
		_, err := m.a.DB.Exec(ctx, "delete from messages where created_at < $1", m.a.Clock.Now().AddDate(0, 0, -90))
		return err
	})
}

func (m *Module) show(c *web.Ctx) error {
	var count int
	if err := m.a.DB.QueryRow(c.Context(), "select count(*) from messages").Scan(&count); err != nil {
		return err
	}
	return c.Render(Home(count))
}

// MessageInput is the form on the home page.
type MessageInput struct {
	Body string `form:"body"`
}

func (in *MessageInput) Validate(v *validate.V) {
	validate.String(v, "body", in.Body).Required().MaxLen(500)
}

func (m *Module) send(c *web.Ctx) error {
	var in MessageInput
	if err := c.Bind(&in); err != nil {
		return err
	}
	now := m.a.Clock.Now()
	if _, err := m.a.DB.Exec(c.Context(), "insert into messages (id, body, created_at) values ($1, $2, $3)", ids.NewAt(now), in.Body, now); err != nil {
		return err
	}
	c.Flash("sent", true)
	return c.Redirect("/")
}

// Seed adds an example message (cslugapp seed).
func (m *Module) Seed(ctx context.Context) error {
	now := m.a.Clock.Now()
	_, err := m.a.DB.Exec(ctx, "insert into messages (id, body, created_at) values ($1, $2, $3)", ids.NewAt(now), "Hello from the seeder", now)
	return err
}
