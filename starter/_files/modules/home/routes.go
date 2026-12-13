package home

import (
	"github.com/cslugdev/cslug/app"
	"github.com/cslugdev/cslug/web"
)

// Routes: the home page and its form on the main site, a page on the provider site.
func (m *Module) Routes(a *app.App) {
	h := m.h
	a.Router.Host(m.cfg.MainHost, func(g *web.Group) {
		g.Get("/", h.Home)
		g.Post("/messages", h.SendMessage)
	})
	a.Router.Host(m.cfg.ProHost, func(g *web.Group) {
		g.Get("/", h.ProHome)
	})
}
