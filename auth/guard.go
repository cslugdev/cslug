package auth

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/cslugdev/cslug/db"
	"github.com/cslugdev/cslug/web"
)

// Config describes one kind of user.
type Config[U any] struct {
	// Name keys the session ("auth.<name>") and the request's cache: "traveller", "provider", "staff".
	Name string
	// Find loads a user by id. A not-found error (db.IsNotFound or ErrNoUser) signs the visitor out.
	Find func(ctx context.Context, id string) (U, error)
	// ID is a user's id, as Find takes it.
	ID func(u U) string
	// Fingerprint, if set, changes when the user's credentials do (password hash, 2FA secret): sessions signed in
	// with another fingerprint end, so changing a password signs out the other devices.
	Fingerprint func(u U) string
	// SignIn is where Require sends guests; Home is where Guest sends signed-in users and Intended's fallback.
	SignIn string
	Home   string
	// PendingTTL is how long a first factor waits for the second (default 10 minutes).
	PendingTTL time.Duration
	// Now is the clock (default time.Now).
	Now func() time.Time
}

// ErrNoUser is what Find returns (or wraps) when there is no such user.
var ErrNoUser = errors.New("auth: no such user")

// Guard signs one kind of user in and out, and guards routes.
type Guard[U any] struct{ cfg Config[U] }

// NewGuard makes a guard.
func NewGuard[U any](cfg Config[U]) *Guard[U] {
	if cfg.Name == "" || cfg.Find == nil || cfg.ID == nil {
		panic("auth: a guard needs Name, Find and ID")
	}
	if cfg.SignIn == "" {
		cfg.SignIn = "/login"
	}
	if cfg.Home == "" {
		cfg.Home = "/"
	}
	if cfg.PendingTTL == 0 {
		cfg.PendingTTL = 10 * time.Minute
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	return &Guard[U]{cfg: cfg}
}

// Name is the guard's name.
func (g *Guard[U]) Name() string { return g.cfg.Name }

type stored struct {
	ID          string    `json:"id"`
	Fingerprint string    `json:"fp,omitempty"`
	At          time.Time `json:"at"` // when signed in (or when the first factor passed, for pending)
}

func (g *Guard[U]) key() string        { return "auth." + g.cfg.Name }
func (g *Guard[U]) pendingKey() string { return "auth." + g.cfg.Name + ".pending" }

const intendedKey = "auth.intended"

type cacheKey struct{ name string }

type cached[U any] struct {
	user U
	ok   bool
	err  error
}

func (g *Guard[U]) fingerprint(u U) string {
	if g.cfg.Fingerprint == nil {
		return ""
	}
	sum := sha256.Sum256([]byte(g.cfg.Fingerprint(u)))
	return hex.EncodeToString(sum[:8])
}

func isNoUser(err error) bool { return errors.Is(err, ErrNoUser) || db.IsNotFound(err) }

// load reads the signed-in user once per request.
func (g *Guard[U]) load(c *web.Ctx) (U, bool, error) {
	if v, ok := web.Value[cached[U]](c, cacheKey{g.cfg.Name}); ok {
		return v.user, v.ok, v.err
	}
	var res cached[U]
	var st stored
	if c.HasSessions() && c.Session().Get(g.key(), &st) && st.ID != "" {
		u, err := g.cfg.Find(c.Context(), st.ID)
		switch {
		case isNoUser(err):
			c.Session().Delete(g.key())
		case err != nil:
			res.err = err
		case g.cfg.Fingerprint != nil && g.fingerprint(u) != st.Fingerprint:
			c.Session().Delete(g.key()) // credentials changed since this session signed in
		default:
			res.user, res.ok = u, true
		}
	}
	c.Set(cacheKey{g.cfg.Name}, res)
	return res.user, res.ok, res.err
}

// User is the signed-in user (false for guests; also false, after logging, if loading failed).
func (g *Guard[U]) User(c *web.Ctx) (U, bool) {
	u, ok, err := g.load(c)
	if err != nil {
		c.Router().Config().Logger.Error("auth.load_failed", "guard", g.cfg.Name, "error", err)
	}
	return u, ok
}

// MustUser is the signed-in user, for handlers behind Require (it panics for guests).
func (g *Guard[U]) MustUser(c *web.Ctx) U {
	u, ok := g.User(c)
	if !ok {
		panic("auth: MustUser on a guest; put the route behind Require")
	}
	return u
}

// Check reports whether someone is signed in.
func (g *Guard[U]) Check(c *web.Ctx) bool { _, ok := g.User(c); return ok }

// Login signs u in, fully: a new session id (against fixation), and any pending first factor is cleared.
func (g *Guard[U]) Login(c *web.Ctx, u U) {
	s := c.Session()
	s.Regenerate()
	s.Delete(g.pendingKey())
	s.Put(g.key(), stored{ID: g.cfg.ID(u), Fingerprint: g.fingerprint(u), At: g.cfg.Now()})
	c.Set(cacheKey{g.cfg.Name}, cached[U]{user: u, ok: true})
}

// LoginPending records that u passed the first factor (password, link) and must now give the second (TOTP, an
// emailed code). The user is not signed in until CompletePending.
func (g *Guard[U]) LoginPending(c *web.Ctx, u U) {
	s := c.Session()
	s.Regenerate()
	s.Put(g.pendingKey(), stored{ID: g.cfg.ID(u), Fingerprint: g.fingerprint(u), At: g.cfg.Now()})
}

// Pending is the user who passed the first factor, if it was less than PendingTTL ago.
func (g *Guard[U]) Pending(c *web.Ctx) (U, bool, error) {
	var zero U
	var st stored
	if !c.Session().Get(g.pendingKey(), &st) || st.ID == "" {
		return zero, false, nil
	}
	if g.cfg.Now().Sub(st.At) > g.cfg.PendingTTL {
		c.Session().Delete(g.pendingKey())
		return zero, false, nil
	}
	u, err := g.cfg.Find(c.Context(), st.ID)
	if isNoUser(err) || (err == nil && g.fingerprint(u) != st.Fingerprint) {
		c.Session().Delete(g.pendingKey())
		return zero, false, nil
	}
	if err != nil {
		return zero, false, err
	}
	return u, true, nil
}

// CompletePending signs in the pending user (call it once the second factor is checked).
func (g *Guard[U]) CompletePending(c *web.Ctx) (U, error) {
	u, ok, err := g.Pending(c)
	if err != nil {
		return u, err
	}
	if !ok {
		return u, ErrNoUser
	}
	g.Login(c, u)
	return u, nil
}

// CancelPending forgets the pending first factor.
func (g *Guard[U]) CancelPending(c *web.Ctx) { c.Session().Delete(g.pendingKey()) }

// Logout signs the user out of this guard (other guards' users stay) and renews the session id.
func (g *Guard[U]) Logout(c *web.Ctx) {
	s := c.Session()
	s.Delete(g.key())
	s.Delete(g.pendingKey())
	s.Regenerate()
	c.Set(cacheKey{g.cfg.Name}, cached[U]{})
}

// Require lets signed-in users through. Guests are sent to SignIn (a GET remembers its URL for Intended); a JSON
// request gets 401.
func (g *Guard[U]) Require() web.Middleware {
	return func(next web.Handler) web.Handler {
		return func(c *web.Ctx) error {
			_, ok, err := g.load(c)
			if err != nil {
				return err
			}
			if ok {
				return next(c)
			}
			if c.WantsJSON() {
				return web.Unauthorized()
			}
			if c.R.Method == http.MethodGet {
				c.Session().Put(intendedKey, c.R.URL.RequestURI())
			}
			return c.Redirect(g.cfg.SignIn)
		}
	}
}

// Guest lets only guests through (sign-in pages); signed-in users go Home.
func (g *Guard[U]) Guest() web.Middleware {
	return func(next web.Handler) web.Handler {
		return func(c *web.Ctx) error {
			if _, ok, err := g.load(c); err != nil {
				return err
			} else if ok {
				return c.Redirect(g.cfg.Home)
			}
			return next(c)
		}
	}
}

// Intended redirects to the page Require sent the visitor away from, else Home.
func (g *Guard[U]) Intended(c *web.Ctx) error {
	var to string
	c.Session().Pull(intendedKey, &to)
	if u, err := url.Parse(to); err != nil || u.Host != "" || !strings.HasPrefix(to, "/") || strings.HasPrefix(to, "//") {
		to = g.cfg.Home
	}
	return c.Redirect(to)
}

// SessionValues are the session values that sign u in (testkit's ActingAs).
func (g *Guard[U]) SessionValues(u U) map[string]any {
	return map[string]any{g.key(): stored{ID: g.cfg.ID(u), Fingerprint: g.fingerprint(u), At: g.cfg.Now()}}
}
