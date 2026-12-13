package auth

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"net/url"
	"time"

	"github.com/cslugdev/cslug/clock"
	"github.com/cslugdev/cslug/crypt"
	"github.com/cslugdev/cslug/db"
)

// Errors from sign-in links and codes.
var (
	ErrLinkInvalid = errors.New("auth: invalid link")
	ErrLinkExpired = errors.New("auth: expired link")
	ErrLinkUsed    = errors.New("auth: link already used")
)

// Links makes and checks one-time sign-in links: signed URLs carrying the user's id, valid for TTL, usable once.
//
// Mail scanners open links before people do, so the link's GET should show a page whose button POSTs the same URL;
// Check it on GET, Consume it on POST.
type Links struct {
	Crypt *crypt.Crypter
	DB    *db.DB
	Clock clock.Clock
	TTL   time.Duration // default 15 minutes
}

func (l *Links) ttl() time.Duration {
	if l.TTL == 0 {
		return 15 * time.Minute
	}
	return l.TTL
}

// Make signs a link to target (the absolute URL of the app's link route: "https://seringit.com/login/link") for
// userID.
func (l *Links) Make(target, userID string) string {
	nonce := make([]byte, 12)
	_, _ = rand.Read(nonce)
	u, err := url.Parse(target)
	if err != nil {
		panic("auth: Links.Make: " + err.Error())
	}
	q := u.Query()
	q.Set("uid", userID)
	q.Set("n", base64.RawURLEncoding.EncodeToString(nonce))
	u.RawQuery = q.Encode()
	return l.Crypt.SignURL(u.String(), l.Clock.Now().Add(l.ttl()))
}

// Check verifies a link without using it up, and returns its user id.
func (l *Links) Check(ctx context.Context, u *url.URL) (string, error) {
	switch err := l.Crypt.VerifyURL(u, l.Clock.Now()); {
	case errors.Is(err, crypt.ErrExpired):
		return "", ErrLinkExpired
	case err != nil:
		return "", ErrLinkInvalid
	}
	used, err := l.used(ctx, u)
	if err != nil {
		return "", err
	}
	if used {
		return "", ErrLinkUsed
	}
	return u.Query().Get("uid"), nil
}

func (l *Links) tokenHash(u *url.URL) string {
	return l.Crypt.Hash("auth:link", u.Query().Get("signature"))
}

func (l *Links) used(ctx context.Context, u *url.URL) (bool, error) {
	var one int
	err := l.DB.QueryRow(ctx, "select 1 from cslug_used_tokens where hash = $1", l.tokenHash(u)).Scan(&one)
	if db.IsNotFound(err) {
		return false, nil
	}
	return err == nil, err
}

// Consume verifies a link and uses it up: a second Consume fails with ErrLinkUsed.
func (l *Links) Consume(ctx context.Context, u *url.URL) (string, error) {
	uid, err := l.Check(ctx, u)
	if err != nil {
		return "", err
	}
	exp := l.Clock.Now().Add(l.ttl())
	tag, err := l.DB.Exec(ctx, "insert into cslug_used_tokens (hash, expires_at) values ($1, $2) on conflict do nothing", l.tokenHash(u), exp)
	if err != nil {
		return "", err
	}
	if tag.RowsAffected() == 0 {
		return "", ErrLinkUsed // used by a concurrent request
	}
	return uid, nil
}

// PruneUsedTokens deletes the records of used links that have expired anyway (scheduled by the app).
func PruneUsedTokens(ctx context.Context, d *db.DB, now time.Time) (int64, error) {
	tag, err := d.Exec(ctx, "delete from cslug_used_tokens where expires_at < $1", now)
	return tag.RowsAffected(), err
}
