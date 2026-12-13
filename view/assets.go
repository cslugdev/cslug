// Package view is what templ pages use from cslug: the browser assets built by Vite, islands (Vue components mounted
// in the browser over server-rendered fallback HTML), the page data they read, and helpers for translations, old
// input and errors.
package view

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
)

// Assets locates the browser build: Vite's manifest in production, the Vite dev server in development.
type Assets struct {
	// PublicDir is the folder served at "/" ("public"); Vite builds into PublicDir/build.
	PublicDir string
	// Base is the URL prefix of built files ("/build/").
	Base string
	// Entry is the client entry in the manifest ("ui/client.ts").
	Entry string

	mu       sync.RWMutex
	manifest map[string]chunk
	devURL   string
	// devStyles are the stylesheet entries the dev server named in the hot file.
	devStyles []string
	loaded    bool
	// Reload re-reads the manifest on each request (development).
	Reload bool
	// Fallback answers Base+source for every file when there is no build (tests need no Vite build).
	Fallback bool
}

type chunk struct {
	File    string   `json:"file"`
	CSS     []string `json:"css"`
	Imports []string `json:"imports"`
	IsEntry bool     `json:"isEntry"`
}

// NewAssets reads the manifest (or the dev server's "hot" file) from publicDir.
func NewAssets(publicDir string) *Assets {
	return &Assets{PublicDir: publicDir, Base: "/build/", Entry: "ui/client.ts"}
}

func (a *Assets) load() error {
	a.mu.RLock()
	if a.loaded && !a.Reload {
		a.mu.RUnlock()
		return nil
	}
	a.mu.RUnlock()
	a.mu.Lock()
	defer a.mu.Unlock()
	a.loaded = true
	a.devURL, a.devStyles = "", nil
	// the dev server writes its URL to build/hot while it runs (the cslug Vite plugin), then one stylesheet entry
	// a line
	if b, err := os.ReadFile(filepath.Join(a.PublicDir, "build", "hot")); err == nil {
		lines := strings.Fields(string(b))
		if len(lines) > 0 {
			a.devURL = strings.TrimRight(lines[0], "/")
			a.devStyles = lines[1:]
		}
		return nil
	}
	b, err := os.ReadFile(filepath.Join(a.PublicDir, "build", ".vite", "manifest.json"))
	if err != nil {
		a.manifest = nil
		if a.Fallback {
			return nil
		}
		return fmt.Errorf("view: no Vite build (run `npm run build`): %w", err)
	}
	var m map[string]chunk
	if err := json.Unmarshal(b, &m); err != nil {
		return fmt.Errorf("view: bad manifest: %w", err)
	}
	a.manifest = m
	return nil
}

// Dev reports whether the Vite dev server is running.
func (a *Assets) Dev() bool { _ = a.load(); a.mu.RLock(); defer a.mu.RUnlock(); return a.devURL != "" }

// URL is the browser URL of a source file (a manifest key like "ui/client.ts").
func (a *Assets) URL(src string) (string, error) {
	if err := a.load(); err != nil {
		return "", err
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	if a.devURL != "" {
		return a.devURL + "/" + src, nil
	}
	if a.manifest == nil && a.Fallback {
		return a.Base + src, nil
	}
	c, ok := a.manifest[src]
	if !ok {
		return "", fmt.Errorf("view: %s is not in the Vite manifest", src)
	}
	return a.Base + c.File, nil
}

// CSS are the stylesheets of a source file and the chunks it imports (none in development: Vite injects them).
func (a *Assets) CSS(src string) []string {
	if a.load() != nil {
		return nil
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	if a.devURL != "" {
		return nil
	}
	var out []string
	seen := map[string]bool{}
	var walk func(key string)
	walk = func(key string) {
		if seen[key] {
			return
		}
		seen[key] = true
		c := a.manifest[key]
		for _, css := range c.CSS {
			out = append(out, a.Base+css)
		}
		for _, imp := range c.Imports {
			walk(imp)
		}
	}
	walk(src)
	return out
}

// Stylesheets are the URLs of the stylesheet entries (the Vite plugin's styles, ui/styles/app.css by default): from
// the dev server in development, so they load before the page paints, else from the build. Then the client
// entry's own CSS (stylesheets imported from scripts).
func (a *Assets) Stylesheets() []string {
	if a.load() != nil {
		return nil
	}
	a.mu.RLock()
	if a.devURL != "" {
		out := make([]string, len(a.devStyles))
		for i, src := range a.devStyles {
			out[i] = a.devURL + "/" + src
		}
		a.mu.RUnlock()
		return out
	}
	var keys []string
	for key, c := range a.manifest {
		if c.IsEntry && isStylesheet(key) {
			keys = append(keys, key)
		}
	}
	slices.Sort(keys)
	var out []string
	for _, key := range keys {
		out = append(out, a.Base+a.manifest[key].File)
	}
	a.mu.RUnlock()
	return append(out, a.CSS(a.Entry)...)
}

func isStylesheet(src string) bool {
	switch filepath.Ext(src) {
	case ".css", ".scss", ".sass", ".less", ".styl", ".stylus":
		return true
	}
	return false
}

// Preloads are the JS chunks a source file imports (for modulepreload).
func (a *Assets) Preloads(src string) []string {
	if a.load() != nil {
		return nil
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	if a.devURL != "" {
		return nil
	}
	var out []string
	seen := map[string]bool{}
	var walk func(key string)
	walk = func(key string) {
		for _, imp := range a.manifest[key].Imports {
			if !seen[imp] {
				seen[imp] = true
				out = append(out, a.Base+a.manifest[imp].File)
				walk(imp)
			}
		}
	}
	walk(src)
	return out
}

// IslandSource maps an island id to its component file: "ui/date-picker" → ui/components/date-picker.vue,
// "bookings/trip-form" → modules/bookings/components/trip-form.vue.
func IslandSource(id string) string {
	mod, name, ok := strings.Cut(id, "/")
	if !ok {
		return id
	}
	if mod == "ui" {
		return "ui/components/" + name + ".vue"
	}
	return "modules/" + mod + "/components/" + name + ".vue"
}
