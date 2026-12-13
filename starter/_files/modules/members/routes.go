package members

import (
	"context"
	"time"

	"github.com/cslugdev/cslug/app"
	"github.com/cslugdev/cslug/mail"
	"github.com/cslugdev/cslug/ratelimit"
	"github.com/cslugdev/cslug/web"

	"cslugapp/modules/members/views/mails"
)

// Routes: signing in by emailed link, and the account behind it (main site); the mail's preview.
func (m *Module) Routes(a *app.App) {
	h := m.h
	a.Router.Host(m.cfg.MainHost, func(g *web.Group) {
		g.Get("/login", h.ShowLogin, m.Guard.Guest())
		g.Post("/login", h.SendLink, ratelimit.Throttle(a.Limiter, "member-login", 10, time.Minute, nil))
		g.Get("/login/link", h.ShowLink)
		g.Post("/login/link", h.UseLink, ratelimit.Throttle(a.Limiter, "member-link", 10, time.Minute, nil))
		g.Group("", func(g *web.Group) {
			g.Get("/account", h.Account)
			g.Post("/logout", h.Logout)
		}, m.Guard.Require())
	})
	a.MailPreviews.Add("members/sign-in-link", func(ctx context.Context) (*mail.Message, error) {
		return a.Mail.Compose(ctx, "en", mail.Address{Email: "ada@example.com"}, "Your sign-in link", mails.SignIn(m.Members.LinkURL()+"?example"))
	})
}
