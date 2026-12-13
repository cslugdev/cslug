// Package i18n translates messages kept in JSON files, one folder per locale and one file per namespace:
//
//	lang/en/common.json   {"days": "{count, plural, one {# day} other {# days}}", "nav": {"home": "Home"}}
//	t("common.days", "count", 3)  →  "3 days"      t("common.nav.home") → "Home"
//
// Messages use the ICU MessageFormat subset apps need: {arg}, {n, plural, =0 {…} one {…} other {…}} with #,
// {n, selectordinal, …} and {x, select, a {…} other {…}}. A missing key falls back along the locale chain (the
// locale, its configured fallbacks, then the default), and finally to the key itself.
package i18n

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"path"
	"slices"
	"sort"
	"strings"
	"sync"

	"golang.org/x/text/language"
)

// Config names the locales.
type Config struct {
	Default  string            // "en"
	Locales  []string          // the locales offered, Default first
	Fallback map[string]string // e.g. "pt-BR": "pt"
}

// Translator holds every locale's messages. Safe for concurrent use once loaded.
type Translator struct {
	cfg      Config
	messages map[string]map[string]string
	parsed   sync.Map // locale+"\x00"+key → *message
}

// New makes an empty translator.
func New(cfg Config) *Translator {
	if cfg.Default == "" {
		cfg.Default = "en"
	}
	if len(cfg.Locales) == 0 {
		cfg.Locales = []string{cfg.Default}
	}
	return &Translator{cfg: cfg, messages: map[string]map[string]string{}}
}

// Load reads dir/<locale>/<namespace>.json (and dir/<locale>.json, unprefixed) from fsys.
func Load(fsys fs.FS, dir string, cfg Config) (*Translator, error) {
	t := New(cfg)
	entries, err := fs.ReadDir(fsys, dir)
	if err != nil {
		return nil, err
	}
	for _, e := range entries { // ReadDir is sorted: when two files define a key, the later wins
		full := path.Join(dir, e.Name())
		if e.IsDir() {
			files, err := fs.ReadDir(fsys, full)
			if err != nil {
				return nil, err
			}
			for _, f := range files {
				if !strings.HasSuffix(f.Name(), ".json") {
					continue
				}
				if err := t.addFile(fsys, path.Join(full, f.Name()), e.Name(), strings.TrimSuffix(f.Name(), ".json")); err != nil {
					return nil, err
				}
			}
		} else if strings.HasSuffix(e.Name(), ".json") {
			if err := t.addFile(fsys, full, strings.TrimSuffix(e.Name(), ".json"), ""); err != nil {
				return nil, err
			}
		}
	}
	return t, nil
}

func (t *Translator) addFile(fsys fs.FS, file, locale, prefix string) error {
	b, err := fs.ReadFile(fsys, file)
	if err != nil {
		return err
	}
	var tree map[string]any
	if err := json.Unmarshal(b, &tree); err != nil {
		return fmt.Errorf("i18n: %s: %w", file, err)
	}
	t.Add(locale, prefix, tree)
	return nil
}

// Add merges a tree of messages (nested objects become dotted keys) under prefix.
func (t *Translator) Add(locale, prefix string, tree map[string]any) {
	m := t.messages[locale]
	if m == nil {
		m = map[string]string{}
		t.messages[locale] = m
	}
	var walk func(p string, v any)
	walk = func(p string, v any) {
		switch v := v.(type) {
		case map[string]any:
			for k, c := range v {
				if p == "" {
					walk(k, c)
				} else {
					walk(p+"."+k, c)
				}
			}
		case string:
			m[p] = v
		default:
			m[p] = fmt.Sprint(v)
		}
	}
	walk(prefix, tree)
}

// Default is the default locale.
func (t *Translator) Default() string { return t.cfg.Default }

// Locales are the locales offered.
func (t *Translator) Locales() []string { return t.cfg.Locales }

// Supports reports whether locale is offered.
func (t *Translator) Supports(locale string) bool { return slices.Contains(t.cfg.Locales, locale) }

// Chain is the locales tried for locale: itself, its fallbacks, then the default.
func (t *Translator) Chain(locale string) []string {
	var out []string
	for l := locale; l != "" && !slices.Contains(out, l); l = t.cfg.Fallback[l] {
		out = append(out, l)
	}
	if !slices.Contains(out, t.cfg.Default) {
		out = append(out, t.cfg.Default)
	}
	return out
}

// Has reports whether some locale in the chain has key.
func (t *Translator) Has(locale, key string) bool {
	for _, l := range t.Chain(locale) {
		if _, ok := t.messages[l][key]; ok {
			return true
		}
	}
	return false
}

// Translate formats key in locale with args given as name, value pairs; ok is false (and the key returned) when no
// locale has it.
func (t *Translator) Translate(locale, key string, args ...any) (s string, ok bool) {
	for _, l := range t.Chain(locale) {
		raw, found := t.messages[l][key]
		if !found {
			continue
		}
		cacheKey := l + "\x00" + key
		var msg *message
		if v, ok := t.parsed.Load(cacheKey); ok {
			msg = v.(*message)
		} else {
			var err error
			if msg, err = parse(raw); err != nil {
				return raw, true // a broken message shows as written rather than failing the page
			}
			t.parsed.Store(cacheKey, msg)
		}
		return msg.format(l, pairs(args)), true
	}
	return key, false
}

// T is Translate without ok.
func (t *Translator) T(locale, key string, args ...any) string {
	s, _ := t.Translate(locale, key, args...)
	return s
}

// For binds a locale: what pages and handlers call as t("key", ...).
func (t *Translator) For(locale string) func(key string, args ...any) string {
	return func(key string, args ...any) string { return t.T(locale, key, args...) }
}

// Messages returns the raw messages under prefix (resolved through the chain), for islands to format in the browser.
func (t *Translator) Messages(locale, prefix string) map[string]string {
	out := map[string]string{}
	chain := t.Chain(locale)
	for i := len(chain) - 1; i >= 0; i-- {
		for k, v := range t.messages[chain[i]] {
			if k == prefix || strings.HasPrefix(k, prefix+".") {
				out[k] = v
			}
		}
	}
	return out
}

// Keys lists one locale's keys, sorted (for checking translations).
func (t *Translator) Keys(locale string) []string {
	keys := make([]string, 0, len(t.messages[locale]))
	for k := range t.messages[locale] {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// Pick chooses the text for locale from translated content ({"fr": …, "en": …}), along the chain, else any.
func (t *Translator) Pick(values map[string]string, locale string) string {
	for _, l := range t.Chain(locale) {
		if v := values[l]; v != "" {
			return v
		}
	}
	keys := make([]string, 0, len(values))
	for k, v := range values {
		if v != "" {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	if len(keys) == 0 {
		return ""
	}
	return values[keys[0]]
}

// Negotiate picks the offered locale that best matches an Accept-Language header, else the default.
func (t *Translator) Negotiate(acceptLanguage string) string {
	tags, _, err := language.ParseAcceptLanguage(acceptLanguage)
	if err != nil || len(tags) == 0 {
		return t.cfg.Default
	}
	offered := make([]language.Tag, len(t.cfg.Locales))
	for i, l := range t.cfg.Locales {
		offered[i] = language.Make(l)
	}
	_, i, conf := language.NewMatcher(offered).Match(tags...)
	if conf == language.No {
		return t.cfg.Default
	}
	return t.cfg.Locales[i]
}

func pairs(args []any) map[string]any {
	if len(args) == 1 {
		if m, ok := args[0].(map[string]any); ok {
			return m
		}
	}
	m := make(map[string]any, len(args)/2)
	for i := 0; i+1 < len(args); i += 2 {
		if k, ok := args[i].(string); ok {
			m[k] = args[i+1]
		}
	}
	return m
}
