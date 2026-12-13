package testkit

import (
	"net/http"
	"net/url"
	"regexp"
	"strings"

	"github.com/cslugdev/cslug/auth"
	"github.com/cslugdev/cslug/mail"
	"github.com/cslugdev/cslug/storage"
)

// Mail is the fake every test app sends to (unless the app chose its own transport).
func (a *App) Mail() *mail.Fake {
	a.T.Helper()
	f, ok := a.App.Mail.Transport.(*mail.Fake)
	if !ok {
		a.T.Fatalf("testkit: the app's mail transport is %T, not a *mail.Fake", a.App.Mail.Transport)
	}
	return f
}

// Disk is the in-memory disk every test app stores files on.
func (a *App) Disk() *storage.Memory {
	a.T.Helper()
	d, ok := a.App.Storage.(*storage.Memory)
	if !ok {
		a.T.Fatalf("testkit: the app's disk is %T, not a *storage.Memory", a.App.Storage)
	}
	return d
}

// RunJobs runs the due jobs (queued mail included) and returns how many ran.
func (a *App) RunJobs() int {
	a.T.Helper()
	n, err := a.Queue.Drain(a.Ctx, 0)
	if err != nil {
		a.T.Fatalf("testkit: running jobs: %v", err)
	}
	return n
}

// AssertQueued fails unless n jobs of kind are waiting.
func (a *App) AssertQueued(kind string, n int) {
	a.T.Helper()
	a.AssertCount(n, "cslug_jobs", "kind = $1", kind)
}

// AssertMailed fails unless a message went to email whose subject or text contains each of texts; it returns the
// last such message.
func (a *App) AssertMailed(email string, texts ...string) *mail.Message {
	a.T.Helper()
	sent := a.Mail().SentTo(email)
	for i := len(sent) - 1; i >= 0; i-- {
		m := sent[i]
		ok := true
		for _, t := range texts {
			if !strings.Contains(m.Subject, t) && !strings.Contains(m.Text, t) && !strings.Contains(m.HTML, t) {
				ok = false
				break
			}
		}
		if ok {
			return m
		}
	}
	a.T.Fatalf("testkit: no mail to %s containing %q (%d sent to them)", email, texts, len(sent))
	return nil
}

// AssertNotMailed fails if anything went to email.
func (a *App) AssertNotMailed(email string) {
	a.T.Helper()
	if n := len(a.Mail().SentTo(email)); n > 0 {
		a.T.Fatalf("testkit: %d mail sent to %s", n, email)
	}
}

var reHref = regexp.MustCompile(`href\s*=\s*"([^"]+)"`)

// LinkIn returns the first link in a message's HTML (else its text) that contains part.
func LinkIn(m *mail.Message, part string) string {
	for _, h := range reHref.FindAllStringSubmatch(m.HTML, -1) {
		if u := strings.ReplaceAll(h[1], "&amp;", "&"); strings.Contains(u, part) {
			return u
		}
	}
	for _, f := range strings.Fields(m.Text) {
		f = strings.Trim(f, "()<>.,")
		if strings.Contains(f, part) && strings.Contains(f, "://") {
			return f
		}
	}
	return ""
}

// WithSession starts a session on the host of baseURL ("http://adm.example.test") holding values, replacing the
// client's session there.
func (c *Client) WithSession(baseURL string, values map[string]any) *Client {
	c.a.T.Helper()
	u, err := url.Parse(baseURL)
	if err != nil || u.Host == "" {
		c.a.T.Fatalf("testkit: WithSession wants an absolute URL, got %q", baseURL)
	}
	ck, err := c.a.Sessions.Create(c.a.Ctx, values)
	if err != nil {
		c.a.T.Fatalf("testkit: %v", err)
	}
	c.jar.SetCookies(&url.URL{Scheme: u.Scheme, Host: u.Host, Path: "/"}, []*http.Cookie{ck})
	return c
}

// ActingAs signs user in with guard on the host of baseURL: the next requests there are theirs.
func ActingAs[U any](c *Client, baseURL string, guard *auth.Guard[U], user U) *Client {
	c.a.T.Helper()
	return c.WithSession(baseURL, guard.SessionValues(user))
}
