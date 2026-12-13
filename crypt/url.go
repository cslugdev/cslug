package crypt

import (
	"net/url"
	"strconv"
	"strings"
	"time"
)

// SignURL adds "expires" and "signature" to a URL (absolute or "/path?query"). The signature covers the path and the
// whole query, not the host, so one link works on whichever host serves the route; a zero expires never expires.
func (c *Crypter) SignURL(raw string, expires time.Time) string {
	u, err := url.Parse(raw)
	if err != nil {
		panic("crypt: SignURL: " + err.Error())
	}
	q := u.Query()
	q.Del("signature")
	q.Del("expires")
	if !expires.IsZero() {
		q.Set("expires", strconv.FormatInt(expires.Unix(), 10))
	}
	q.Set("signature", c.Sign("cslug:url", []byte(canonical(u.EscapedPath(), q))))
	u.RawQuery = q.Encode()
	return u.String()
}

// VerifyURL checks a URL made by SignURL: ErrInvalid when it was changed, ErrExpired when its time is up.
func (c *Crypter) VerifyURL(u *url.URL, now time.Time) error {
	q := u.Query()
	sig := q.Get("signature")
	if sig == "" {
		return ErrInvalid
	}
	q.Del("signature")
	if !c.Verify("cslug:url", []byte(canonical(u.EscapedPath(), q)), sig) {
		return ErrInvalid
	}
	if exp := q.Get("expires"); exp != "" {
		unix, err := strconv.ParseInt(exp, 10, 64)
		if err != nil {
			return ErrInvalid
		}
		if !now.Before(time.Unix(unix, 0)) {
			return ErrExpired
		}
	}
	return nil
}

// canonical is the path and the query sorted by key (url.Values.Encode sorts), so reordering parameters does not
// break a signature.
func canonical(path string, q url.Values) string {
	var b strings.Builder
	b.WriteString(path)
	b.WriteByte('?')
	for i, k := range sortedKeys(q) {
		for j, v := range q[k] {
			if i > 0 || j > 0 {
				b.WriteByte('&')
			}
			b.WriteString(url.QueryEscape(k))
			b.WriteByte('=')
			b.WriteString(url.QueryEscape(v))
		}
	}
	return b.String()
}
