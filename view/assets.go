// Package view is what templ pages use from cslug: the browser assets built by Vite, islands (Vue components mounted
// in the browser over server-rendered fallback HTML), the page data they read, and helpers for translations, old
// input and errors.
package view

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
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
	loaded   bool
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
	a.devURL = ""
	// the dev server writes its URL to build/hot while it runs (the cslug Vite plugin)
	if b, err := os.ReadFile(filepath.Join(a.PublicDir, "build", "hot")); err == nil {
		a.devURL = strings.TrimRight(strings.TrimSpace(string(b)), "/")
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
