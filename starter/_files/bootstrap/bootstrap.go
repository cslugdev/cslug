// Package bootstrap builds the app: main and the tests both start here.
package bootstrap

import (
	"github.com/cslugdev/cslug/app"
	"github.com/cslugdev/cslug/i18n"

	"cslugapp/config"
	"cslugapp/lang"
	"cslugapp/modules/home"
	"cslugapp/modules/members"
	"cslugapp/modules/staff"
	"cslugapp/ui"
)

// New loads the configuration, builds the app and mounts its modules, in order.
func New(opts app.Options) (*app.App, *config.Config, error) {
	cfg := &config.Config{}
	opts.Lang, opts.LangDir = lang.FS, "."
	opts.Locales = i18n.Config{Default: "en", Locales: []string{"en", "fr"}}
	opts.ErrorPage = ui.ErrorPage
	a, err := app.New(cfg, opts)
	if err != nil {
		return nil, nil, err
	}
	a.Mount(
		home.New(a, cfg),
		members.New(a, cfg),
		staff.New(a, cfg),
	)
	return a, cfg, nil
}
