// Package staff is the team console's accounts: a password, then a code from an authenticator app (required: set
// up at the first sign-in), with backup codes; five wrong passwords lock the account for 15 minutes.
package staff

import (
	"context"
	"embed"
	"io/fs"

	"github.com/cslugdev/cslug/app"
	"github.com/cslugdev/cslug/auth"

	"cslugapp/config"
	"cslugapp/modules/staff/domain"
	"cslugapp/modules/staff/handlers"
)

//go:embed migrations/*.sql
var migrations embed.FS

// Staff is a member of the team.
type Staff = domain.Staff

// Module is the staff module.
type Module struct {
	cfg *config.Config
	*domain.Accounts
	Guard *auth.Guard[*Staff]
	h     *handlers.Handlers
}

// New makes the module.
func New(a *app.App, cfg *config.Config) *Module {
	m := &Module{cfg: cfg, Accounts: domain.NewAccounts(a)}
	m.Guard = auth.NewGuard(auth.Config[*Staff]{
		Name: "staff", Find: m.Find, ID: func(s *Staff) string { return s.ID },
		// a new password or authenticator signs the other devices out
		Fingerprint: func(s *Staff) string { return s.PasswordHash + s.TOTPSecret },
		SignIn:      "/login", Home: "/", Now: a.Clock.Now,
	})
	m.h = &handlers.Handlers{Accounts: m.Accounts, Guard: m.Guard, AppName: a.Config.Name}
	return m
}

func (m *Module) Name() string      { return "staff" }
func (m *Module) Migrations() fs.FS { return migrations }

// Seed adds admin@example.com with the password "password" (development only).
func (m *Module) Seed(ctx context.Context) error {
	_, err := m.Create(ctx, "admin@example.com", "Admin", "password")
	return err
}
