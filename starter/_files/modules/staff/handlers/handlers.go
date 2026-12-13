// Package handlers answers the team's sign-in and console requests: bind the input, call the domain, render or
// redirect.
package handlers

import (
	"errors"

	"github.com/cslugdev/cslug/auth"
	"github.com/cslugdev/cslug/web"

	"cslugapp/modules/staff/domain"
)

// Handlers holds what the handlers need.
type Handlers struct {
	Accounts *domain.Accounts
	Guard    *auth.Guard[*domain.Staff]
	AppName  string // shown in the authenticator app
}

func orLogin(c *web.Ctx, err error) error {
	if err != nil && !errors.Is(err, auth.ErrNoUser) {
		return err
	}
	return c.Redirect("/login")
}
