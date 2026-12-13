// Package members is the main site's accounts: visitors sign in with a link sent by email (no password). The mail
// goes through the job queue.
package members

import (
	"embed"
	"io/fs"

	"github.com/cslugdev/cslug/app"
	"github.com/cslugdev/cslug/auth"

	"cslugapp/config"
	"cslugapp/modules/members/domain"
	"cslugapp/modules/members/handlers"
)

//go:embed migrations/*.sql
var migrations embed.FS

// Member is someone with an account on the main site.
type Member = domain.Member

// Module is the members module.
type Module struct {
	cfg     *config.Config
	Members *domain.Members
	Guard   *auth.Guard[*Member]
	h       *handlers.Handlers
}

// New makes the module.
func New(a *app.App, cfg *config.Config) *Module {
	m := &Module{cfg: cfg, Members: domain.NewMembers(a, cfg)}
	m.Guard = auth.NewGuard(auth.Config[*Member]{
		Name: "member", Find: m.Members.Find, ID: func(u *Member) string { return u.ID },
		SignIn: "/login", Home: "/account", Now: a.Clock.Now,
	})
	m.h = &handlers.Handlers{Members: m.Members, Guard: m.Guard}
	return m
}

func (m *Module) Name() string      { return "members" }
func (m *Module) Migrations() fs.FS { return migrations }
