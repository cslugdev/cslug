package ui

import (
	"net/http"

	"github.com/a-h/templ"
	"github.com/cslugdev/cslug/web"
)

// ErrorPage renders 4xx and 5xx responses (app.Options.ErrorPage).
func ErrorPage(c *web.Ctx, status int) templ.Component {
	return errorPage(status, http.StatusText(status))
}
