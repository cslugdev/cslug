package mail

import (
	"context"
	"html"
	"net/http"
	"slices"
	"strings"
	"sync"
)

// Previews are example messages shown at /_mail in development, so mail can be designed in a browser.
type Previews struct {
	mu    sync.Mutex
	items map[string]func(ctx context.Context) (*Message, error)
}

// Add registers a preview under name ("auth/sign-in-link").
func (p *Previews) Add(name string, fn func(ctx context.Context) (*Message, error)) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.items == nil {
		p.items = map[string]func(context.Context) (*Message, error){}
	}
	p.items[name] = fn
}

// Names lists the previews in order.
func (p *Previews) Names() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := make([]string, 0, len(p.items))
	for n := range p.items {
		out = append(out, n)
	}
	slices.Sort(out)
	return out
}

// Handler serves the list at prefix and each message at prefix/<name> (HTML) and prefix/<name>.txt (text).
func (p *Previews) Handler(prefix string) http.Handler {
	prefix = strings.TrimSuffix(prefix, "/")
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := strings.Trim(strings.TrimPrefix(r.URL.Path, prefix), "/")
		if name == "" {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			var b strings.Builder
			b.WriteString("<!doctype html><title>Mail previews</title><style>body{font:16px system-ui;margin:2rem}li{margin:.4rem 0}</style><h1>Mail previews</h1><ul>")
			for _, n := range p.Names() {
				e := html.EscapeString(n)
				b.WriteString(`<li><a href="` + prefix + "/" + e + `">` + e + `</a> · <a href="` + prefix + "/" + e + `.txt">text</a></li>`)
			}
			b.WriteString("</ul>")
			_, _ = w.Write([]byte(b.String()))
			return
		}
		text := strings.HasSuffix(name, ".txt")
		name = strings.TrimSuffix(name, ".txt")
		p.mu.Lock()
		fn := p.items[name]
		p.mu.Unlock()
		if fn == nil {
			http.NotFound(w, r)
			return
		}
		m, err := fn(r.Context())
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		if text || m.HTML == "" {
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			body := m.Text
			if body == "" {
				body = HTMLToText(m.HTML)
			}
			_, _ = w.Write([]byte("Subject: " + m.Subject + "\n\n" + body))
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(m.HTML))
	})
}
