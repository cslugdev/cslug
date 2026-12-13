// Package config is the app's configuration, read from the environment (and .env in development).
package config

import (
	"net/url"

	"github.com/cslugdev/cslug/app"
)

type Config struct {
	app.Config

	// The three sites. *.localhost reaches this machine in browsers without editing /etc/hosts.
	MainHost string `env:"MAIN_HOST" default:"cslugapp.localhost"`
	ProHost  string `env:"PRO_HOST" default:"pro.cslugapp.localhost"`
	AdmHost  string `env:"ADM_HOST" default:"adm.cslugapp.localhost"`
}

// SiteURL is the absolute URL of path on host, with APP_URL's scheme and port (for links in mail).
func (c *Config) SiteURL(host, path string) string {
	u, err := url.Parse(c.URL)
	if err != nil {
		u = &url.URL{Scheme: "http"}
	}
	out := url.URL{Scheme: u.Scheme, Host: host, Path: path}
	if p := u.Port(); p != "" {
		out.Host += ":" + p
	}
	return out.String()
}
