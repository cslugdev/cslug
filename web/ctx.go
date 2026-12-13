package web

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"mime/multipart"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/a-h/templ"
	"github.com/cslugdev/cslug/i18n"
	"github.com/cslugdev/cslug/session"
	"github.com/cslugdev/cslug/validate"
)

// Ctx is one request: the request itself (R), helpers to read it and to answer. It is also in R.Context(), so code
// given only a context (templ components, services) can reach it with From.
type Ctx struct {
	R       *http.Request
	w       *responseWriter
	router  *Router
	session *session.Session
	started time.Time

	mu       sync.Mutex
	locale   string
	values   map[any]any
	formRead bool
}

// From returns the request's Ctx from a context (nil outside a request).
func From(ctx context.Context) *Ctx { c, _ := ctx.Value(ctxKey{}).(*Ctx); return c }

// Context is the request's context.
func (c *Ctx) Context() context.Context { return c.R.Context() }

// Writer is the response writer (for streaming and other uses the helpers do not cover).
func (c *Ctx) Writer() http.ResponseWriter { return c.w }

// Router is the router serving this request.
func (c *Ctx) Router() *Router { return c.router }

// Set stores a value for the rest of the request (middleware → handlers: the signed-in user…).
func (c *Ctx) Set(key, v any) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.values == nil {
		c.values = map[any]any{}
	}
	c.values[key] = v
}

// Get reads a value stored with Set.
func (c *Ctx) Get(key any) any {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.values[key]
}

// Value reads a value stored with Set, typed.
func Value[T any](c *Ctx, key any) (T, bool) { v, ok := c.Get(key).(T); return v, ok }

// Param is a path parameter ({id}).
func (c *Ctx) Param(name string) string { return c.R.PathValue(name) }

// Query is a query-string value.
func (c *Ctx) Query(name string) string { return c.R.URL.Query().Get(name) }

// Host is the request's host without port.
func (c *Ctx) Host() string {
	h := c.R.Host
	if hh, _, err := net.SplitHostPort(h); err == nil {
		return hh
	}
	return h
}

// IP is the client's address: from X-Forwarded-For when the router trusts proxies (Config.ProxyHops), else the
// connection's.
func (c *Ctx) IP() string {
	if hops := c.router.cfg.ProxyHops; hops > 0 {
		if xff := c.R.Header.Values("X-Forwarded-For"); len(xff) > 0 {
			parts := strings.Split(strings.Join(xff, ","), ",")
			if i := len(parts) - hops; i >= 0 {
				if ip := strings.TrimSpace(parts[i]); net.ParseIP(ip) != nil {
					return ip
				}
			}
		}
	}
	host, _, err := net.SplitHostPort(c.R.RemoteAddr)
	if err != nil {
		return c.R.RemoteAddr
	}
	return host
}

// WantsJSON reports whether the client asked for JSON (Accept, or a fetch with X-Requested-With).
func (c *Ctx) WantsJSON() bool {
	a := c.R.Header.Get("Accept")
	return strings.Contains(a, "application/json") || c.R.Header.Get("X-Requested-With") == "XMLHttpRequest"
}

// Session is the visitor's session.
func (c *Ctx) Session() *session.Session {
	if c.session == nil {
		panic("web: no sessions configured (Config.Sessions)")
	}
	return c.session
}

// HasSessions reports whether sessions are configured.
func (c *Ctx) HasSessions() bool { return c.session != nil }

// Locale is the request's locale (decided once, by Config.Locale).
func (c *Ctx) Locale() string {
	c.mu.Lock()
	l := c.locale
	c.mu.Unlock()
	if l != "" {
		return l
	}
	l = c.router.cfg.Locale(c)
	c.mu.Lock()
	c.locale = l
	c.mu.Unlock()
	return l
}

// SetLocale changes the locale for the rest of the request.
func (c *Ctx) SetLocale(l string) { c.mu.Lock(); c.locale = l; c.mu.Unlock() }

// I18n is the translator (nil if none).
func (c *Ctx) I18n() *i18n.Translator { return c.router.cfg.I18n }

// T translates key in the request's locale.
func (c *Ctx) T(key string, args ...any) string {
	if c.router.cfg.I18n == nil {
		return key
	}
	return c.router.cfg.I18n.T(c.Locale(), key, args...)
}

// DefaultLocale picks the session's "locale", then the "locale" cookie, then Accept-Language.
func DefaultLocale(c *Ctx) string {
	tr := c.router.cfg.I18n
	if tr == nil {
		return "en"
	}
	if c.session != nil {
		if l := c.session.String("locale"); tr.Supports(l) {
			return l
		}
	}
	if ck, err := c.R.Cookie("locale"); err == nil && tr.Supports(ck.Value) {
		return ck.Value
	}
	return tr.Negotiate(c.R.Header.Get("Accept-Language"))
}

func (c *Ctx) parseForm() error {
	if c.formRead {
		return nil
	}
	c.formRead = true
	if strings.HasPrefix(c.R.Header.Get("Content-Type"), "multipart/form-data") {
		err := c.R.ParseMultipartForm(c.router.cfg.MemoryBytes)
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			return Error{Status: http.StatusRequestEntityTooLarge}
		}
		return err
	}
	err := c.R.ParseForm()
	var tooBig *http.MaxBytesError
	if errors.As(err, &tooBig) {
		return Error{Status: http.StatusRequestEntityTooLarge}
	}
	return err
}

// Form is a posted form value (trimmed).
func (c *Ctx) Form(name string) string {
	if c.parseForm() != nil {
		return ""
	}
	return strings.TrimSpace(c.R.PostFormValue(name))
}

// FormValues are all posted values.
func (c *Ctx) FormValues() url.Values {
	if c.parseForm() != nil {
		return url.Values{}
	}
	if c.R.MultipartForm != nil {
		return c.R.MultipartForm.Value
	}
	return c.R.PostForm
}

// Bind decodes the posted form (urlencoded or multipart) into dst, then runs dst's Validate if it has one. It
// returns validate.Errors when the input is invalid: return that error from the handler and the visitor is sent
// back to the form with the errors and their input (or gets a 422 JSON answer).
func (c *Ctx) Bind(dst any) error {
	if err := c.parseForm(); err != nil {
		return err
	}
	var files map[string][]*multipart.FileHeader
	if c.R.MultipartForm != nil {
		files = c.R.MultipartForm.File
	}
	errs := validate.Decode(dst, c.FormValues(), files)
	if v, ok := dst.(validate.Validator); ok {
		vv := validate.New()
		for f, p := range errs {
			vv.Add(f, p.Key)
		}
		v.Validate(vv)
		return vv.Err()
	}
	if len(errs) > 0 {
		return errs
	}
	return nil
}

// Flash keeps a value for the next request (notices after a redirect).
func (c *Ctx) Flash(key string, v any) { c.Session().Flash(key, v) }

// Flashed reads what the previous request flashed.
func (c *Ctx) Flashed(key string, dst any) bool {
	if c.session == nil {
		return false
	}
	return c.session.Flashed(key, dst)
}

// FlashedString reads a string the previous request flashed; ok is false when there is none.
func (c *Ctx) FlashedString(key string) (s string, ok bool) {
	ok = c.Flashed(key, &s)
	return s, ok
}

// Status sets the status of what is rendered next.
func (c *Ctx) Status(code int) *Ctx { c.w.status = code; return c }

// Render renders a templ component as the HTML response. It renders into a buffer first, so a failure becomes an
// error page instead of half a page.
func (c *Ctx) Render(component templ.Component) error {
	buf := bufPool.Get().(*bytes.Buffer)
	buf.Reset()
	defer bufPool.Put(buf)
	if err := component.Render(c.R.Context(), buf); err != nil {
		return err
	}
	h := c.w.Header()
	if h.Get("Content-Type") == "" {
		h.Set("Content-Type", "text/html; charset=utf-8")
	}
	c.w.WriteHeader(c.w.status)
	_, err := c.w.Write(buf.Bytes())
	return err
}

var bufPool = sync.Pool{New: func() any { return new(bytes.Buffer) }}

// JSON answers with v as JSON.
func (c *Ctx) JSON(status int, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	c.w.Header().Set("Content-Type", "application/json")
	c.w.WriteHeader(status)
	_, err = c.w.Write(b)
	return err
}

// Text answers with plain text.
func (c *Ctx) Text(status int, s string) error {
	c.w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	c.w.WriteHeader(status)
	_, err := c.w.Write([]byte(s))
	return err
}

// NoContent answers 204.
func (c *Ctx) NoContent() error { c.w.WriteHeader(http.StatusNoContent); return nil }

// Redirect answers 303 See Other (after a form) to url, which must be local ("/…") or an absolute URL the app made.
func (c *Ctx) Redirect(url string) error {
	c.w.Header().Set("Location", url)
	c.w.WriteHeader(http.StatusSeeOther)
	return nil
}

// RedirectPermanent answers 301.
func (c *Ctx) RedirectPermanent(url string) error {
	c.w.Header().Set("Location", url)
	c.w.WriteHeader(http.StatusMovedPermanently)
	return nil
}

// Back redirects to the page the form was on (the Referer, when it is on this host), else fallback.
func (c *Ctx) Back(fallback string) error { return c.Redirect(c.BackURL(fallback)) }

// BackURL is where Back goes.
func (c *Ctx) BackURL(fallback string) string {
	ref, err := url.Parse(c.R.Referer())
	if err != nil || ref.Host == "" || ref.Host != c.R.Host {
		return fallback
	}
	return ref.RequestURI()
}

func (c *Ctx) cleanup() {
	if c.R.MultipartForm != nil {
		_ = c.R.MultipartForm.RemoveAll()
	}
}
