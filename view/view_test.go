package view_test

import (
	"context"
	"io"
	"log/slog"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/a-h/templ"
	"github.com/cslugdev/cslug/i18n"
	"github.com/cslugdev/cslug/view"
	"github.com/cslugdev/cslug/web"
)

const manifest = `{
 "ui/client.ts": {"file": "assets/client-1a.js", "isEntry": true, "css": ["assets/client-2b.css"], "imports": ["_vue-3c.js"]},
 "ui/styles/app.scss": {"file": "assets/app-6f.css", "isEntry": true},
 "_vue-3c.js": {"file": "assets/vue-3c.js"},
 "ui/components/date-picker.vue": {"file": "assets/date-picker-4d.js", "imports": ["_vue-3c.js"], "css": ["assets/date-picker-5e.css"]}
}`

func html(s string) templ.Component {
	return templ.ComponentFunc(func(_ context.Context, w io.Writer) error { _, err := io.WriteString(w, s); return err })
}

func layout(body templ.Component) templ.Component {
	return templ.ComponentFunc(func(ctx context.Context, w io.Writer) error {
		io.WriteString(w, "<head>")
		view.Styles().Render(ctx, w)
		io.WriteString(w, "</head><body>")
		body.Render(ctx, w)
		view.Scripts().Render(ctx, w)
		_, err := io.WriteString(w, "</body>")
		return err
	})
}

func render(t *testing.T, body templ.Component) string {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "build", ".vite"), 0o755)
	os.WriteFile(filepath.Join(dir, "build", ".vite", "manifest.json"), []byte(manifest), 0o644)
	tr, _ := i18n.Load(fstest.MapFS{
		"lang/en/calendar.json": {Data: []byte(`{"next": "Next </script>"}`)},
		"lang/en/other.json":    {Data: []byte(`{"x": "X"}`)},
	}, "lang", i18n.Config{})
	cfg := &view.Config{Assets: view.NewAssets(dir), Timezone: "Indian/Antananarivo"}
	r := web.New(web.Config{Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), I18n: tr})
	r.Group("", func(g *web.Group) {
		g.Get("/", func(c *web.Ctx) error { return c.Render(layout(body)) })
	}, view.Middleware(cfg))
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	return w.Body.String()
}

func TestPageWithAnIsland(t *testing.T) {
	island := view.Island("ui/date-picker", map[string]any{"name": "start", "note": `"quoted"`}, view.Hydrate(view.Visible), view.Lang("calendar"))
	out := render(t, templ.ComponentFunc(func(ctx context.Context, w io.Writer) error {
		return island.Render(templ.WithChildren(ctx, html(`<input name="start">`)), w)
	}))
	for _, want := range []string{
		`<link rel="stylesheet" href="/build/assets/app-6f.css"><link rel="stylesheet" href="/build/assets/client-2b.css">`,
		`<cslug-island data-island="ui/date-picker" data-hydrate="visible" data-ssr="false" data-props="{&#34;name&#34;:&#34;start&#34;,&#34;note&#34;:&#34;\&#34;quoted\&#34;&#34;}"><input name="start"></cslug-island>`,
		`"islands":{"ui/date-picker":"/build/assets/date-picker-4d.js"}`,
		`"calendar.next":"Next \u003c/script\u003e"`,
		`"timezone":"Indian/Antananarivo"`,
		`<link rel="modulepreload" href="/build/assets/vue-3c.js">`,
		`<script type="module" src="/build/assets/client-1a.js"></script>`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %s\nin %s", want, out)
		}
	}
	if strings.Contains(out, "other.x") {
		t.Error("sent messages the island did not ask for")
	}
}

func TestPageWithoutIslandsShipsNoScript(t *testing.T) {
	out := render(t, html("<p>hello</p>"))
	if strings.Contains(out, "<script") {
		t.Fatal(out)
	}
}

func TestDevServer(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "build"), 0o755)
	os.WriteFile(filepath.Join(dir, "build", "hot"), []byte("http://localhost:5173\nui/styles/app.scss"), 0o644)
	a := view.NewAssets(dir)
	if u, _ := a.URL("ui/components/date-picker.vue"); u != "http://localhost:5173/ui/components/date-picker.vue" || !a.Dev() {
		t.Fatal(u)
	}
	// linked from the dev server, so the page paints styled before the scripts run
	if got := a.Stylesheets(); len(got) != 1 || got[0] != "http://localhost:5173/ui/styles/app.scss" {
		t.Fatal(got)
	}
}
