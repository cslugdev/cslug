// Package handlers answers the home module's requests: bind the input, call the domain, render a view or redirect.
package handlers

import (
	"github.com/cslugdev/cslug/web"

	"cslugapp/modules/home/domain"
	"cslugapp/modules/home/inputs"
	"cslugapp/modules/home/views"
)

// Handlers holds what the handlers need.
type Handlers struct {
	Messages *domain.Messages
}

// Home is the main site's home page.
func (h *Handlers) Home(c *web.Ctx) error {
	count, err := h.Messages.Count(c.Context())
	if err != nil {
		return err
	}
	return c.Render(views.Home(count))
}

// SendMessage saves the home page's form.
func (h *Handlers) SendMessage(c *web.Ctx) error {
	var in inputs.Message
	if err := c.Bind(&in); err != nil {
		return err
	}
	if err := h.Messages.Add(c.Context(), in.Body); err != nil {
		return err
	}
	c.Flash("sent", true)
	return c.Redirect("/")
}

// ProHome is the provider site's home page.
func (h *Handlers) ProHome(c *web.Ctx) error { return c.Render(views.Site(c.T("home.pro"))) }
