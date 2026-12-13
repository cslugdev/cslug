// Package config is the app's configuration, read from the environment (and .env in development).
package config

import "github.com/cslugdev/cslug/app"

type Config struct {
	app.Config

	// The three sites. *.localhost reaches this machine in browsers without editing /etc/hosts.
	MainHost string `env:"MAIN_HOST" default:"cslugapp.localhost"`
	ProHost  string `env:"PRO_HOST" default:"pro.cslugapp.localhost"`
	AdmHost  string `env:"ADM_HOST" default:"adm.cslugapp.localhost"`
}
