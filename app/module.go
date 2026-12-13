package app

import (
	"context"
	"io/fs"
	"strings"
	"time"

	"github.com/cslugdev/cslug/db"
	"github.com/cslugdev/cslug/internal/schema"
)

// Module is one feature of the app. Besides its name, a module implements whichever of the interfaces below it needs.
type Module interface{ Name() string }

// Routable modules add routes.
type Routable interface{ Routes(a *App) }

// Migratable modules have migrations: an FS holding a migrations/ folder (usually //go:embed migrations/*.sql).
type Migratable interface{ Migrations() fs.FS }

// Seedable modules fill a development database.
type Seedable interface {
	Seed(ctx context.Context) error
}

// Commander modules add commands to the app's binary.
type Commander interface{ Commands() []Command }

// Starter modules run something beside the web server (see App.Background).
type Starter interface {
	Start(ctx context.Context) error
}

// Schedulable modules add scheduled tasks (a.Scheduler.Add) and job handlers (queue.Register).
type Schedulable interface{ Schedule(a *App) }

// Mount adds modules, in order: routes are registered now; migrations and seeders run in this order.
func (a *App) Mount(modules ...Module) {
	for _, m := range modules {
		a.modules = append(a.modules, m)
		if r, ok := m.(Routable); ok {
			r.Routes(a)
		}
		if c, ok := m.(Commander); ok {
			for _, cmd := range c.Commands() {
				a.commands[cmd.Name] = cmd
			}
		}
		if s, ok := m.(Schedulable); ok {
			s.Schedule(a)
		}
		if s, ok := m.(Starter); ok {
			a.Background(s.Start)
		}
	}
	a.mountFallback()
}

// Modules lists the mounted modules.
func (a *App) Modules() []Module { return a.modules }

// Migrations are cslug's own, then each module's, in mount order.
func (a *App) Migrations() ([]db.Migration, error) {
	sources := []db.Source{{Module: "cslug", FS: schema.FS, Dir: "."}}
	for _, m := range a.modules {
		if mg, ok := m.(Migratable); ok {
			sources = append(sources, db.Source{Module: m.Name(), FS: mg.Migrations(), Dir: "migrations"})
		}
	}
	return db.LoadMigrations(sources...)
}

// Migrator migrates the app's database.
func (a *App) Migrator() (*db.Migrator, error) {
	migs, err := a.Migrations()
	if err != nil {
		return nil, err
	}
	return &db.Migrator{DB: a.DB, Migrations: migs, Log: func(action string, m db.Migration, took time.Duration) {
		a.Log.Info(strings.ReplaceAll(action, " ", "_"), "migration", m.Name, "module", m.Module, "ms", took.Milliseconds())
	}}, nil
}
