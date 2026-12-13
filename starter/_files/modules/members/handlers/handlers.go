// Package handlers answers the members' requests: bind the input, call the domain, render a view or redirect.
package handlers

import (
	"github.com/cslugdev/cslug/auth"

	"cslugapp/modules/members/domain"
)

// Handlers holds what the handlers need.
type Handlers struct {
	Members *domain.Members
	Guard   *auth.Guard[*domain.Member]
}
