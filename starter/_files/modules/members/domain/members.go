// Package domain is what members are and do, without HTTP: finding them, mailing a sign-in link, recording a sign-in.
package domain

import (
	"context"
	"strings"
	"time"

	"github.com/cslugdev/cslug/app"
	"github.com/cslugdev/cslug/auth"
	"github.com/cslugdev/cslug/ids"
	"github.com/cslugdev/cslug/mail"

	"cslugapp/config"
	"cslugapp/modules/members/views/mails"
)

// Member is someone with an account on the main site.
type Member struct {
	ID     string
	Email  string
	Locale string
}

// Members finds members and signs them in.
type Members struct {
	a     *app.App
	cfg   *config.Config
	Links *auth.Links
}

func NewMembers(a *app.App, cfg *config.Config) *Members {
	return &Members{a: a, cfg: cfg, Links: &auth.Links{Crypt: a.Crypt, DB: a.DB, Clock: a.Clock}}
}

// Find is the member with this id.
func (s *Members) Find(ctx context.Context, id string) (*Member, error) {
	var u Member
	err := s.a.DB.QueryRow(ctx, "select id, email, locale from members where id = $1", id).Scan(&u.ID, &u.Email, &u.Locale)
	return &u, err
}

// LinkURL is where sign-in links point.
func (s *Members) LinkURL() string { return s.cfg.SiteURL(s.cfg.MainHost, "/login/link") }

// SendLink mails a sign-in link, making the account on first use. At most 3 links per address per 10 minutes, so
// nobody's inbox gets flooded: past that, nothing is sent (the visitor is told the same either way).
func (s *Members) SendLink(ctx context.Context, email, locale string) error {
	email = strings.ToLower(email)
	if res, err := s.a.Limiter.Hit(ctx, "member-link-mail:"+email, 3, 10*time.Minute); err != nil || !res.Allowed {
		return err
	}
	return s.a.DB.Tx(ctx, func(ctx context.Context) error {
		now := s.a.Clock.Now()
		var u Member
		err := s.a.DB.QueryRow(ctx, `insert into members (id, email, locale, created_at) values ($1, $2, $3, $4)
			on conflict (lower(email)) do update set email = members.email
			returning id, email, locale`, ids.NewAt(now), email, locale, now).Scan(&u.ID, &u.Email, &u.Locale)
		if err != nil {
			return err
		}
		msg, err := s.a.Mail.Compose(ctx, u.Locale, mail.Address{Email: u.Email}, s.a.I18n.T(u.Locale, "members.mail_subject"),
			mails.SignIn(s.Links.Make(s.LinkURL(), u.ID)))
		if err != nil {
			return err
		}
		return s.a.Mail.Queue(ctx, msg) // sent once the transaction commits
	})
}

// SignedIn records a sign-in.
func (s *Members) SignedIn(ctx context.Context, u *Member) error {
	_, err := s.a.DB.Exec(ctx, "update members set last_login_at = $2 where id = $1", u.ID, s.a.Clock.Now())
	return err
}
