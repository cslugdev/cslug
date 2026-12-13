package staff

import (
	"time"

	"github.com/cslugdev/cslug/app"
	"github.com/cslugdev/cslug/ratelimit"
	"github.com/cslugdev/cslug/web"
)

// Routes: the team's sign-in (password, then code) and the console behind it.
func (m *Module) Routes(a *app.App) {
	h := m.h
	throttle := ratelimit.Throttle(a.Limiter, "staff-login", 20, time.Minute, nil)
	a.Router.Host(m.cfg.AdmHost, func(g *web.Group) {
		g.Get("/login", h.ShowLogin, m.Guard.Guest())
		g.Post("/login", h.Login, throttle)
		g.Get("/login/setup", h.ShowSetup)
		g.Post("/login/setup", h.Setup, throttle)
		g.Get("/login/code", h.ShowCode)
		g.Post("/login/code", h.Code, throttle)
		g.Group("", func(g *web.Group) {
			g.Get("/", h.Console)
			g.Post("/logout", h.Logout)
		}, m.Guard.Require())
	})
}
