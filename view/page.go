package view

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"slices"
	"strings"
	"sync"

	"github.com/a-h/templ"
	"github.com/cslugdev/cslug/i18n"
	"github.com/cslugdev/cslug/validate"
	"github.com/cslugdev/cslug/web"
)

// Config is what pages need from the app; Middleware puts it in each request.
type Config struct {
	Assets   *Assets
	Timezone string // IANA zone islands show instants in ("" = UTC)
	// Shared is data every page's islands get (never secrets).
	Shared func(c *web.Ctx) map[string]any
}

type stateKey struct{}

// page is one render's state: the islands it used, the namespaces they need.
type page struct {
	cfg     *Config
	mu      sync.Mutex
	islands []string
	lang    []string
}

// Middleware makes Config available to the pages of a request.
func Middleware(cfg *Config) web.Middleware {
	return func(next web.Handler) web.Handler {
		return func(c *web.Ctx) error {
			c.Set(stateKey{}, &page{cfg: cfg})
			return next(c)
		}
	}
}

func state(ctx context.Context) *page {
	if c := web.From(ctx); c != nil {
		if p, ok := web.Value[*page](c, stateKey{}); ok {
			return p
		}
	}
	return nil
}

// Hydration says when an island mounts.
type Hydration string

const (
	Load    Hydration = "load"
	Idle    Hydration = "idle"
	Visible Hydration = "visible"
)

// Media mounts an island when a media query matches.
func Media(query string) Hydration { return Hydration("media:" + query) }

// IslandOption configures an island.
type IslandOption func(*island)

type island struct {
	hydrate Hydration
	lang    []string
}

// Hydrate sets when the island mounts (default: Load).
func Hydrate(h Hydration) IslandOption { return func(i *island) { i.hydrate = h } }

// Lang names the translation namespaces the island uses (sent once per page).
func Lang(namespaces ...string) IslandOption {
	return func(i *island) { i.lang = append(i.lang, namespaces...) }
}

// Island renders a Vue island: its children are the server-rendered fallback, replaced when the component mounts.
//
//	@view.Island("ui/date-picker", DatePickerProps{Name: "start"}, view.Hydrate(view.Visible), view.Lang("calendar")) {
//	    <input type="date" name="start"/>
//	}
func Island(id string, props any, opts ...IslandOption) templ.Component {
	return templ.ComponentFunc(func(ctx context.Context, w io.Writer) error {
		in := island{hydrate: Load}
		for _, o := range opts {
			o(&in)
		}
		if p := state(ctx); p != nil {
			p.mu.Lock()
			if !slices.Contains(p.islands, id) {
				p.islands = append(p.islands, id)
			}
			for _, l := range in.lang {
				if !slices.Contains(p.lang, l) {
					p.lang = append(p.lang, l)
				}
			}
			p.mu.Unlock()
		}
		if props == nil {
			props = map[string]any{}
		}
		raw, err := json.Marshal(props)
		if err != nil {
			return fmt.Errorf("view: island %s props: %w", id, err)
		}
		_, err = fmt.Fprintf(w, `<cslug-island data-island="%s" data-hydrate="%s" data-ssr="false" data-props="%s">`,
			html.EscapeString(id), html.EscapeString(string(in.hydrate)), html.EscapeString(string(raw)))
		if err != nil {
			return err
		}
		if children := templ.GetChildren(ctx); children != nil {
			if err := children.Render(templ.ClearChildren(ctx), w); err != nil {
				return err
			}
		}
		_, err = io.WriteString(w, "</cslug-island>")
		return err
	})
}

// Styles links the stylesheets (in <head>, on every page) and, in development, loads the Vite client.
func Styles() templ.Component {
	return templ.ComponentFunc(func(ctx context.Context, w io.Writer) error {
		p := state(ctx)
		if p == nil || p.cfg.Assets == nil {
			return nil
		}
		a := p.cfg.Assets
		var b strings.Builder
		b.WriteString("<style>cslug-island{display:contents}</style>")
		// linked, so the page paints styled, in development too
		for _, css := range a.Stylesheets() {
			fmt.Fprintf(&b, `<link rel="stylesheet" href="%s">`, html.EscapeString(css))
		}
		if a.Dev() {
			url, _ := a.URL("@vite/client")
			entry, _ := a.URL(a.Entry)
			fmt.Fprintf(&b, `<script type="module" src="%s"></script><script type="module" src="%s"></script>`, html.EscapeString(url), html.EscapeString(entry))
		}
		_, err := io.WriteString(w, b.String())
		return err
	})
}

// Scripts writes, at the end of <body>, what the page's islands need: the page data, the entry script and a
// modulepreload per island chunk. A page without islands gets nothing.
func Scripts() templ.Component {
	return templ.ComponentFunc(func(ctx context.Context, w io.Writer) error {
		p := state(ctx)
		if p == nil || p.cfg.Assets == nil {
			return nil
		}
		p.mu.Lock()
		islands := slices.Clone(p.islands)
		lang := slices.Clone(p.lang)
		p.mu.Unlock()
		if len(islands) == 0 {
			return nil
		}
		a := p.cfg.Assets
		c := web.From(ctx)
		data := map[string]any{"islands": map[string]string{}}
		urls := data["islands"].(map[string]string)
		var preloads []string
		for _, id := range islands {
			src := IslandSource(id)
			url, err := a.URL(src)
			if err != nil {
				return err
			}
			urls[id] = url
			preloads = append(preloads, url)
			preloads = append(preloads, a.Preloads(src)...)
		}
		if c != nil {
			locale := c.Locale()
			data["locale"] = locale
			if tr := c.I18n(); tr != nil {
				data["chain"] = tr.Chain(locale)
				msgs := map[string]string{}
				for _, ns := range lang {
					for k, v := range tr.Messages(locale, ns) {
						msgs[k] = v
					}
				}
				data["messages"] = msgs
			}
			if p.cfg.Shared != nil {
				data["shared"] = p.cfg.Shared(c)
			}
		}
		if p.cfg.Timezone != "" {
			data["timezone"] = p.cfg.Timezone
		}
		raw, err := json.Marshal(data)
		if err != nil {
			return err
		}
		var b strings.Builder
		b.WriteString(`<script type="application/json" id="cslug-data">`)
		b.WriteString(strings.ReplaceAll(string(raw), "<", `<`))
		b.WriteString("</script>")
		if !a.Dev() {
			entry, err := a.URL(a.Entry)
			if err != nil {
				return err
			}
			seen := map[string]bool{}
			for _, u := range preloads {
				if !seen[u] {
					seen[u] = true
					fmt.Fprintf(&b, `<link rel="modulepreload" href="%s">`, html.EscapeString(u))
				}
			}
			fmt.Fprintf(&b, `<script type="module" src="%s"></script>`, html.EscapeString(entry))
		}
		_, err = io.WriteString(w, b.String())
		return err
	})
}

type localeKey struct{}

type localized struct {
	tr     *i18n.Translator
	locale string
}

// WithLocale makes T and Locale use locale (and tr) under ctx, whatever the request's: for mail to someone in their
// own language, and for rendering outside a request (jobs).
func WithLocale(ctx context.Context, tr *i18n.Translator, locale string) context.Context {
	return context.WithValue(ctx, localeKey{}, localized{tr, locale})
}

// T translates key in the request's locale (or the one WithLocale set).
func T(ctx context.Context, key string, args ...any) string {
	if l, ok := ctx.Value(localeKey{}).(localized); ok {
		if l.tr == nil {
			return key
		}
		return l.tr.T(l.locale, key, args...)
	}
	if c := web.From(ctx); c != nil {
		return c.T(key, args...)
	}
	return key
}

// Locale is the request's locale (or the one WithLocale set).
func Locale(ctx context.Context) string {
	if l, ok := ctx.Value(localeKey{}).(localized); ok {
		return l.locale
	}
	if c := web.From(ctx); c != nil {
		return c.Locale()
	}
	return ""
}

func flashed[T any](ctx context.Context, key string) (T, bool) {
	var v T
	c := web.From(ctx)
	if c == nil {
		return v, false
	}
	ok := c.Flashed(key, &v)
	return v, ok
}

// Old is the value a failed form posted for field ("" when none). For several values (checkboxes) use OldList.
func Old(ctx context.Context, field string) string {
	old, _ := flashed[map[string]string](ctx, web.FlashOld)
	v, _, _ := strings.Cut(old[field], "\x1f")
	return v
}

// OldOr is Old, or fallback when the form was not sent back.
func OldOr(ctx context.Context, field, fallback string) string {
	old, ok := flashed[map[string]string](ctx, web.FlashOld)
	if !ok {
		return fallback
	}
	v, _, _ := strings.Cut(old[field], "\x1f")
	return v
}

// OldList is every value a failed form posted for field.
func OldList(ctx context.Context, field string) []string {
	old, _ := flashed[map[string]string](ctx, web.FlashOld)
	if old[field] == "" {
		return nil
	}
	return strings.Split(old[field], "\x1f")
}

// Err is field's error, translated ("" when none).
func Err(ctx context.Context, field string) string {
	errs, _ := flashed[validate.Errors](ctx, web.FlashErrors)
	p, ok := errs[field]
	if !ok {
		return ""
	}
	args := make([]any, 0, len(p.Params)*2)
	for k, v := range p.Params {
		args = append(args, k, v)
	}
	return T(ctx, p.Key, args...)
}

// HasErrors reports whether the previous form failed.
func HasErrors(ctx context.Context) bool {
	errs, _ := flashed[validate.Errors](ctx, web.FlashErrors)
	return len(errs) > 0
}

// Flashed reads a value the previous request flashed.
func Flashed[T any](ctx context.Context, key string) (T, bool) { return flashed[T](ctx, key) }
