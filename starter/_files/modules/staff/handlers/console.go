package handlers

import (
	"github.com/cslugdev/cslug/web"

	"cslugapp/modules/staff/views"
)

// Console is the team's home page.
func (h *Handlers) Console(c *web.Ctx) error { return c.Render(views.Console(h.Guard.MustUser(c))) }
