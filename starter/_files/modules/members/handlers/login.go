package handlers

import (
	"errors"
	"strings"

	"github.com/cslugdev/cslug/auth"
	"github.com/cslugdev/cslug/db"
	"github.com/cslugdev/cslug/web"

	"cslugapp/modules/members/inputs"
	"cslugapp/modules/members/views"
)

// ShowLogin is the sign-in form (and, after it, "a link is on its way").
func (h *Handlers) ShowLogin(c *web.Ctx) error {
	sent, _ := c.FlashedString("link_sent")
	return c.Render(views.Login(sent))
}

// SendLink mails a sign-in link. The answer is the same whether the address had an account or not.
func (h *Handlers) SendLink(c *web.Ctx) error {
	var in inputs.Login
	if err := c.Bind(&in); err != nil {
		return err
	}
	if err := h.Members.SendLink(c.Context(), in.Email, c.Locale()); err != nil {
		return err
	}
	c.Flash("link_sent", strings.ToLower(in.Email))
	return c.Redirect("/login")
}

// ShowLink asks for a click before using the link: mail scanners open links, but do not post forms.
func (h *Handlers) ShowLink(c *web.Ctx) error {
	if _, err := h.Members.Links.Check(c.Context(), c.R.URL); err != nil {
		return h.badLink(c, err)
	}
	return c.Render(views.ConfirmLink(c.R.URL.RequestURI()))
}

// UseLink signs in with the link (once) and goes where the member was going.
func (h *Handlers) UseLink(c *web.Ctx) error {
	id, err := h.Members.Links.Consume(c.Context(), c.R.URL)
	if err != nil {
		return h.badLink(c, err)
	}
	u, err := h.Members.Find(c.Context(), id)
	if db.IsNotFound(err) {
		return h.badLink(c, auth.ErrLinkInvalid)
	} else if err != nil {
		return err
	}
	if err := h.Members.SignedIn(c.Context(), u); err != nil {
		return err
	}
	h.Guard.Login(c, u)
	return h.Guard.Intended(c)
}

func (h *Handlers) badLink(c *web.Ctx, err error) error {
	key := "members.link_invalid"
	switch {
	case errors.Is(err, auth.ErrLinkExpired):
		key = "members.link_expired"
	case errors.Is(err, auth.ErrLinkUsed):
		key = "members.link_used"
	case !errors.Is(err, auth.ErrLinkInvalid):
		return err
	}
	return c.Status(400).Render(views.BadLink(c.T(key)))
}

// Logout signs out.
func (h *Handlers) Logout(c *web.Ctx) error {
	h.Guard.Logout(c)
	return c.Redirect("/")
}
