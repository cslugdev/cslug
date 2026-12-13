package i18n_test

import (
	"testing"
	"testing/fstest"

	"github.com/cslugdev/cslug/i18n"
)

func load(t *testing.T) *i18n.Translator {
	fsys := fstest.MapFS{
		"lang/en/common.json": {Data: []byte(`{"days": "{count, plural, =0 {no days} one {# day} other {# days}}", "nav": {"home": "Home"}, "hi": "Hello {name}", "unit": "{unit, select, night {per night} other {per day}}", "place": "{n, selectordinal, one {#st} two {#nd} few {#rd} other {#th}}", "quoted": "Use '{name}' literally, it''s fine", "only_en": "English"}`)},
		"lang/fr/common.json": {Data: []byte(`{"days": "{count, plural, one {# jour} other {# jours}}", "nav": {"home": "Accueil"}}`)},
		"lang/ru/common.json": {Data: []byte(`{"days": "{count, plural, one {# день} few {# дня} many {# дней} other {# дня}}"}`)},
	}
	tr, err := i18n.Load(fsys, "lang", i18n.Config{Default: "en", Locales: []string{"en", "fr", "ru"}})
	if err != nil {
		t.Fatal(err)
	}
	return tr
}

func TestTranslate(t *testing.T) {
	tr := load(t)
	cases := []struct {
		locale, key, want string
		args              []any
	}{
		{"en", "common.days", "no days", []any{"count", 0}},
		{"en", "common.days", "1 day", []any{"count", 1}},
		{"en", "common.days", "1,200 days", []any{"count", 1200}},
		{"fr", "common.days", "0 jour", []any{"count", 0}},
		{"fr", "common.days", "1\u00a0200 jours", []any{"count", 1200}},
		{"ru", "common.days", "2 дня", []any{"count", 2}},
		{"ru", "common.days", "5 дней", []any{"count", 5}},
		{"ru", "common.days", "21 день", []any{"count", 21}},
		{"fr", "common.nav.home", "Accueil", nil},
		{"fr", "common.only_en", "English", nil},
		{"en", "common.hi", "Hello Rova", []any{"name", "Rova"}},
		{"en", "common.hi", "Hello {name}", nil},
		{"en", "common.unit", "per night", []any{"unit", "night"}},
		{"en", "common.unit", "per day", []any{"unit", "week"}},
		{"en", "common.place", "22nd", []any{"n", 22}},
		{"en", "common.quoted", "Use {name} literally, it's fine", nil},
		{"en", "common.missing", "common.missing", nil},
	}
	for _, c := range cases {
		if got := tr.T(c.locale, c.key, c.args...); got != c.want {
			t.Errorf("%s %s %v: got %q, want %q", c.locale, c.key, c.args, got, c.want)
		}
	}
}

func TestNegotiateAndPick(t *testing.T) {
	tr := load(t)
	if got := tr.Negotiate("fr-FR,fr;q=0.9,en;q=0.8"); got != "fr" {
		t.Error(got)
	}
	if got := tr.Negotiate("de"); got != "en" {
		t.Error(got)
	}
	if got := tr.Pick(map[string]string{"en": "Tour", "fr": "Circuit"}, "fr"); got != "Circuit" {
		t.Error(got)
	}
	if got := tr.Pick(map[string]string{"fr": "Circuit"}, "ru"); got != "Circuit" {
		t.Error(got)
	}
}
