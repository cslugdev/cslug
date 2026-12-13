// Package web is cslug's HTTP layer: a router over net/http's ServeMux with host groups and middleware, a request
// context (Ctx) with sessions, flash, locale, form binding and rendering, and the error handling around handlers.
//
//	r := web.New(web.Config{Sessions: sessions, I18n: translator, Logger: log})
//	r.Host("pro.seringit.com", func(g *web.Group) {
//	    g.Get("/login", signIn.Show)
//	    g.Post("/login", signIn.Send, throttle)
//	    g.Group("/fleet", func(g *web.Group) {
//	        g.Post("/vehicles", fleet.AddVehicle)
//	    }, members)
//	})
//	http.ListenAndServe(":3000", r)
//
// Paths use ServeMux syntax: /checks/{id}/approve, /files/{path...}.
package web

import (
	"cmp"
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/a-h/templ"
	"github.com/cslugdev/cslug/i18n"
	"github.com/cslugdev/cslug/session"
)

// Handler handles a request; a returned error is turned into a response (see Ctx.Fail).
type Handler func(c *Ctx) error

// Middleware wraps a handler.
type Middleware func(next Handler) Handler

// Config is what the router needs. Only Logger is required.
type Config struct {
	Logger   *slog.Logger
	Sessions *session.Manager    // nil: no sessions (Ctx.Session panics)
	I18n     *i18n.Translator    // nil: T returns keys
	Locale   func(c *Ctx) string // picks the request's locale; default: DefaultLocale
	// ErrorPage renders an error response (status 4xx/5xx) as a page; nil: plain text.
	ErrorPage func(c *Ctx, status int) templ.Component
	Debug     bool // show error details in responses
	// MaxBodyBytes caps request bodies (default 32 MB); MemoryBytes is how much of a multipart form stays in memory
	// (default 8 MB; the rest goes to temporary files).
	MaxBodyBytes int64
	MemoryBytes  int64
	// ProxyHops is how many proxies in front of the app append to X-Forwarded-For (Railway: 1). 0: use RemoteAddr.
	ProxyHops int
	// TrustedOrigins may post across origins (scheme://host[:port]); CSRFExempt patterns skip the check (webhooks).
	TrustedOrigins []string
	CSRFExempt     []string
	// Secure adds HSTS; CSP sets Content-Security-Policy (empty: none).
	Secure bool
	CSP    string
}

// RouteInfo describes a registered route (for `cslug routes`).
type RouteInfo struct {
	Method, Host, Path string
}

// Router holds the routes. It is an http.Handler (the full stack: request id, logging, security headers, CSRF).
type Router struct {
	cfg     Config
	mux     *http.ServeMux
	routes  []RouteInfo
	handler http.Handler
	global  []Middleware
}

// New makes a router.
func New(cfg Config) *Router {
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	cfg.MaxBodyBytes = cmp.Or(cfg.MaxBodyBytes, 32<<20)
	cfg.MemoryBytes = cmp.Or(cfg.MemoryBytes, 8<<20)
	if cfg.Locale == nil {
		cfg.Locale = DefaultLocale
	}
	r := &Router{cfg: cfg, mux: http.NewServeMux()}
	return r
}

// Use adds middleware run around every route registered afterwards, on every host.
func (r *Router) Use(mw ...Middleware) { r.global = append(r.global, mw...) }

// Host registers routes answered only on host (no port).
func (r *Router) Host(host string, fn func(g *Group), mw ...Middleware) {
	g := &Group{r: r, host: host, mw: slices.Concat(r.global, mw)}
	fn(g)
}

// Group registers routes under prefix on any host.
func (r *Router) Group(prefix string, fn func(g *Group), mw ...Middleware) {
	g := &Group{r: r, prefix: strings.TrimSuffix(prefix, "/"), mw: slices.Concat(r.global, mw)}
	fn(g)
}

// Handle registers a plain http.Handler (static files, health checks) for a ServeMux pattern.
func (r *Router) Handle(pattern string, h http.Handler) { r.mux.Handle(pattern, h) }

// Routes lists the routes, sorted by host then path.
func (r *Router) Routes() []RouteInfo {
	out := slices.Clone(r.routes)
	slices.SortFunc(out, func(a, b RouteInfo) int {
		return cmp.Or(cmp.Compare(a.Host, b.Host), cmp.Compare(a.Path, b.Path), cmp.Compare(a.Method, b.Method))
	})
	return out
}

// Config is the router's configuration.
func (r *Router) Config() Config { return r.cfg }

func (r *Router) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	if r.handler == nil {
		r.handler = r.stack()
	}
	r.handler.ServeHTTP(w, req)
}

// stack is the outer middleware every request goes through, in order.
func (r *Router) stack() http.Handler {
	cop := http.NewCrossOriginProtection()
	for _, o := range r.cfg.TrustedOrigins {
		if err := cop.AddTrustedOrigin(o); err != nil {
			panic(err)
		}
	}
	for _, p := range r.cfg.CSRFExempt {
		cop.AddInsecureBypassPattern(p)
	}
	cop.SetDenyHandler(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		c := r.newCtx(w, req)
		c.Fail(Error{Status: http.StatusForbidden, Reason: "cross-origin request refused"})
	}))
	var h http.Handler = r.mux
	h = cop.Handler(h)
	h = securityHeaders(r.cfg, h)
	h = r.logRequests(h)
	return h
}

// Group is a set of routes sharing a host, a path prefix and middleware.
type Group struct {
	r      *Router
	host   string
	prefix string
	mw     []Middleware
}

// Use adds middleware to the routes registered afterwards in this group.
func (g *Group) Use(mw ...Middleware) { g.mw = append(g.mw, mw...) }

// Group nests a group under prefix with more middleware.
func (g *Group) Group(prefix string, fn func(g *Group), mw ...Middleware) {
	fn(&Group{r: g.r, host: g.host, prefix: g.prefix + strings.TrimSuffix(prefix, "/"), mw: slices.Concat(g.mw, mw)})
}

func (g *Group) Get(path string, h Handler, mw ...Middleware)    { g.Handle("GET", path, h, mw...) }
func (g *Group) Post(path string, h Handler, mw ...Middleware)   { g.Handle("POST", path, h, mw...) }
func (g *Group) Put(path string, h Handler, mw ...Middleware)    { g.Handle("PUT", path, h, mw...) }
func (g *Group) Patch(path string, h Handler, mw ...Middleware)  { g.Handle("PATCH", path, h, mw...) }
func (g *Group) Delete(path string, h Handler, mw ...Middleware) { g.Handle("DELETE", path, h, mw...) }

// Handle registers h for method and path (relative to the group).
func (g *Group) Handle(method, path string, h Handler, mw ...Middleware) {
	full := g.prefix + path
	if full == "" {
		full = "/"
	}
	if path == "/" && g.prefix != "" {
		full = g.prefix // "/providers", not "/providers/" (which would match a whole subtree)
	}
	if strings.HasSuffix(full, "/") && !strings.HasSuffix(full, "{$}") {
		full += "{$}" // an exact path; use {rest...} for a subtree
	}
	chain := h
	all := slices.Concat(g.mw, mw)
	for i := len(all) - 1; i >= 0; i-- {
		chain = all[i](chain)
	}
	pattern := method + " " + g.host + full
	g.r.mux.Handle(pattern, g.r.serve(chain))
	g.r.routes = append(g.r.routes, RouteInfo{Method: method, Host: g.host, Path: strings.TrimSuffix(full, "{$}")})
}

// serve adapts a Handler to net/http, turning errors and panics into responses.
func (r *Router) serve(h Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		c := r.newCtx(w, req)
		defer c.cleanup()
		defer func() {
			if p := recover(); p != nil {
				if p == http.ErrAbortHandler {
					panic(p)
				}
				c.Fail(fmt.Errorf("panic: %v\n%s", p, stack()))
			}
		}()
		if err := h(c); err != nil {
			c.Fail(err)
			return
		}
		// a handler that wrote nothing still saves its session (a redirect-less POST is unusual, but allowed)
		if !c.w.wrote {
			c.w.WriteHeader(http.StatusNoContent)
		}
	})
}

type ctxKey struct{}

func (r *Router) newCtx(w http.ResponseWriter, req *http.Request) *Ctx {
	if existing, ok := req.Context().Value(ctxKey{}).(*Ctx); ok && existing.w.ResponseWriter == w {
		return existing
	}
	rw := &responseWriter{ResponseWriter: w, status: http.StatusOK}
	c := &Ctx{router: r, w: rw, started: time.Now()}
	req.Body = http.MaxBytesReader(rw, req.Body, r.cfg.MaxBodyBytes)
	c.R = req.WithContext(context.WithValue(req.Context(), ctxKey{}, c))
	if r.cfg.Sessions != nil {
		c.session = r.cfg.Sessions.Start(c.R)
		c.R = c.R.WithContext(session.With(c.R.Context(), c.session))
		rw.before = append(rw.before, func() {
			if err := c.session.Commit(rw.ResponseWriter); err != nil {
				r.cfg.Logger.Error("session.commit", "error", err, "request_id", RequestID(c.R.Context()))
			}
		})
	}
	return c
}
