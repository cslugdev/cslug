// Package support is what every module's tests share: one app per test binary, its configuration, the sites' URLs.
package support

import (
	"github.com/cslugdev/cslug/app"
	"github.com/cslugdev/cslug/clock"
	"github.com/cslugdev/cslug/testkit"

	"cslugapp/bootstrap"
	"cslugapp/config"
)

// Config is the configuration the app was built with (set once Boot has run).
var Config *config.Config

// Boot builds the app once per test binary: pass it to testkit.Start.
var Boot = testkit.Once(func(clk clock.Clock) (*app.App, error) {
	a, c, err := bootstrap.New(app.Options{Clock: clk})
	Config = c
	return a, err
})

// The three sites, as the tests reach them.
const (
	Main = "http://cslugapp.localhost"
	Pro  = "http://pro.cslugapp.localhost"
	Adm  = "http://adm.cslugapp.localhost"
)
