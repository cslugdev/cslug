package handlers

import (
	"github.com/cslugdev/cslug/web"

	"cslugapp/modules/members/views"
)

// Account is the signed-in member's page.
func (h *Handlers) Account(c *web.Ctx) error { return c.Render(views.Account(h.Guard.MustUser(c))) }
