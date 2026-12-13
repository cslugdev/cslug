// Package members is the main site's accounts: visitors sign in with a link sent by email (no password). The mail
// goes through the job queue.
package members

import (
	"context"
	"embed"
	"errors"
	"io/fs"
	"strings"
	"time"

	"github.com/cslugdev/cslug/app"
	"github.com/cslugdev/cslug/auth"
	"github.com/cslugdev/cslug/db"
	"github.com/cslugdev/cslug/ids"
	"github.com/cslugdev/cslug/mail"
	"github.com/cslugdev/cslug/ratelimit"
	"github.com/cslugdev/cslug/validate"
	"github.com/cslugdev/cslug/web"

	"cslugapp/config"
)

//go:embed migrations/*.sql
var migrations embed.FS

// Member is someone with an account on the main site.
type Member struct {
	ID     string
	Email  string
	Locale string
}

// Module is the members module.
type Module struct {
	a     *app.App
	cfg   *config.Config
	Guard *auth.Guard[*Member]
	links *auth.Links
}

// New makes the module.
func New(a *app.App, cfg *config.Config) *Module {
	m := &Module{a: a, cfg: cfg, links: &auth.Links{Crypt: a.Crypt, DB: a.DB, Clock: a.Clock}}
	m.Guard = auth.NewGuard(auth.Config[*Member]{
		Name: "member", Find: m.find, ID: func(u *Member) string { return u.ID },
		SignIn: "/login", Home: "/account", Now: a.Clock.Now,
	})
	return m
}

func (m *Module) Name() string      { return "members" }
func (m *Module) Migrations() fs.FS { return migrations }

func (m *Module) find(ctx context.Context, id string) (*Member, error) {
	var u Member
	err := m.a.DB.QueryRow(ctx, "select id, email, locale from members where id = $1", id).Scan(&u.ID, &u.Email, &u.Locale)
	return &u, err
}

func (m *Module) Routes(a *app.App) {
	a.Router.Host(m.cfg.MainHost, func(g *web.Group) {
		g.Get("/login", m.showLogin, m.Guard.Guest())
		g.Post("/login", m.sendLink, ratelimit.Throttle(a.Limiter, "member-login", 10, time.Minute, nil))
		g.Get("/login/link", m.showLink)
		g.Post("/login/link", m.useLink, ratelimit.Throttle(a.Limiter, "member-link", 10, time.Minute, nil))
		g.Group("", func(g *web.Group) {
			g.Get("/account", func(c *web.Ctx) error { return c.Render(Account(m.Guard.MustUser(c))) })
			g.Post("/logout", func(c *web.Ctx) error { m.Guard.Logout(c); return c.Redirect("/") })
		}, m.Guard.Require())
	})
	a.MailPreviews.Add("members/sign-in-link", func(ctx context.Context) (*mail.Message, error) {
		return m.a.Mail.Compose(ctx, "en", mail.Address{Email: "ada@example.com"}, "Your sign-in link",
			SignInMail(m.cfg.SiteURL(m.cfg.MainHost, "/login/link")+"?example"))
	})
}

func (m *Module) showLogin(c *web.Ctx) error {
	var sent string
	c.Flashed("link_sent", &sent)
	return c.Render(Login(sent))
}

// LoginInput is the sign-in form.
type LoginInput struct {
	Email string `form:"email"`
}

func (in *LoginInput) Validate(v *validate.V) {
	validate.String(v, "email", in.Email).Required().Email().MaxLen(254)
}

// sendLink mails a sign-in link, making the account on first use. The answer is the same whether the address had
// an account or not.
func (m *Module) sendLink(c *web.Ctx) error {
	var in LoginInput
	if err := c.Bind(&in); err != nil {
		return err
	}
	email := strings.ToLower(in.Email)
	// at most 3 links per address per 10 minutes: nobody's inbox gets flooded
	if res, err := m.a.Limiter.Hit(c.Context(), "member-link-mail:"+email, 3, 10*time.Minute); err != nil {
		return err
	} else if !res.Allowed {
		c.Flash("link_sent", email)
		return c.Redirect("/login")
	}
	locale := c.Locale() // before Tx: it may read the session, which is outside the transaction
	err := m.a.DB.Tx(c.Context(), func(ctx context.Context) error {
		now := m.a.Clock.Now()
		var u Member
		err := m.a.DB.QueryRow(ctx, `insert into members (id, email, locale, created_at) values ($1, $2, $3, $4)
			on conflict (lower(email)) do update set email = members.email
			returning id, email, locale`, ids.NewAt(now), email, locale, now).Scan(&u.ID, &u.Email, &u.Locale)
		if err != nil {
			return err
		}
		link := m.links.Make(m.cfg.SiteURL(m.cfg.MainHost, "/login/link"), u.ID)
		msg, err := m.a.Mail.Compose(ctx, u.Locale, mail.Address{Email: u.Email}, m.a.I18n.T(u.Locale, "members.mail_subject"), SignInMail(link))
		if err != nil {
			return err
		}
		return m.a.Mail.Queue(ctx, msg) // sent once the transaction commits
	})
	if err != nil {
		return err
	}
	c.Flash("link_sent", email)
	return c.Redirect("/login")
}

// showLink asks for a click before using the link: mail scanners open links, but do not post forms.
func (m *Module) showLink(c *web.Ctx) error {
	if _, err := m.links.Check(c.Context(), c.R.URL); err != nil {
		return m.badLink(c, err)
	}
	return c.Render(ConfirmLink(c.R.URL.RequestURI()))
}

func (m *Module) useLink(c *web.Ctx) error {
	id, err := m.links.Consume(c.Context(), c.R.URL)
	if err != nil {
		return m.badLink(c, err)
	}
	u, err := m.find(c.Context(), id)
	if db.IsNotFound(err) {
		return m.badLink(c, auth.ErrLinkInvalid)
	} else if err != nil {
		return err
	}
	if _, err := m.a.DB.Exec(c.Context(), "update members set last_login_at = $2 where id = $1", u.ID, m.a.Clock.Now()); err != nil {
		return err
	}
	m.Guard.Login(c, u)
	return m.Guard.Intended(c)
}

func (m *Module) badLink(c *web.Ctx, err error) error {
	key := "members.link_invalid"
	switch {
	case errors.Is(err, auth.ErrLinkExpired):
		key = "members.link_expired"
	case errors.Is(err, auth.ErrLinkUsed):
		key = "members.link_used"
	case !errors.Is(err, auth.ErrLinkInvalid):
		return err
	}
	return c.Status(400).Render(BadLink(c.T(key)))
}
