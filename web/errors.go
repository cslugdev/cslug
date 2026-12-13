package web

import (
	"errors"
	"fmt"
	"net/http"
	"runtime/debug"
	"strings"

	"github.com/cslugdev/cslug/validate"
)

// Error is an HTTP error a handler returns: web.Error{Status: 404}. Reason is logged, never shown.
type Error struct {
	Status int
	Reason string
}

func (e Error) Error() string {
	if e.Reason != "" {
		return fmt.Sprintf("%d %s: %s", e.Status, http.StatusText(e.Status), e.Reason)
	}
	return fmt.Sprintf("%d %s", e.Status, http.StatusText(e.Status))
}

// NotFound is a 404.
func NotFound() error { return Error{Status: http.StatusNotFound} }

// Forbidden is a 403.
func Forbidden() error { return Error{Status: http.StatusForbidden} }

// Unauthorized is a 401.
func Unauthorized() error { return Error{Status: http.StatusUnauthorized} }

// Abort is any status.
func Abort(status int, reason ...string) error {
	return Error{Status: status, Reason: strings.Join(reason, " ")}
}

// Flash keys under which a failed form's errors and input are kept.
const (
	FlashErrors = "_errors"
	FlashOld    = "_old"
)

// Fail turns err into the response: validate.Errors go back to the form (or 422 JSON), web.Error gets its status,
// anything else is logged and becomes a 500.
func (c *Ctx) Fail(err error) {
	var verrs validate.Errors
	if errors.As(err, &verrs) {
		c.failValidation(verrs)
		return
	}
	status := http.StatusInternalServerError
	var he Error
	if errors.As(err, &he) {
		status = he.Status
	}
	log := c.router.cfg.Logger
	if status >= 500 {
		log.Error("request.failed", "error", err.Error(), "method", c.R.Method, "host", c.R.Host, "path", c.R.URL.Path, "request_id", RequestID(c.R.Context()))
	}
	if c.w.wrote {
		return // too late for an error page
	}
	c.w.Header().Del("Location")
	if c.WantsJSON() {
		body := map[string]any{"message": http.StatusText(status)}
		if c.router.cfg.Debug && status >= 500 {
			body["error"] = err.Error()
		}
		_ = c.JSON(status, body)
		return
	}
	if page := c.router.cfg.ErrorPage; page != nil {
		c.w.status = status
		if rerr := c.Render(page(c, status)); rerr == nil {
			return
		} else {
			log.Error("error_page.failed", "error", rerr.Error())
		}
	}
	msg := http.StatusText(status)
	if c.router.cfg.Debug && status >= 500 {
		msg += "\n\n" + err.Error()
	}
	_ = c.Text(status, msg)
}

func (c *Ctx) failValidation(errs validate.Errors) {
	if c.WantsJSON() || c.session == nil {
		out := map[string]string{}
		for f, p := range errs {
			out[f] = c.T(p.Key, toArgs(p.Params)...)
		}
		_ = c.JSON(http.StatusUnprocessableEntity, map[string]any{"message": c.T("validation.invalid"), "errors": out})
		return
	}
	c.session.Flash(FlashErrors, errs)
	old := map[string]string{}
	for k, v := range c.FormValues() {
		lk := strings.ToLower(k)
		if len(v) == 0 || strings.Contains(lk, "password") || strings.Contains(lk, "token") || strings.Contains(lk, "secret") || strings.Contains(lk, "code") {
			continue
		}
		old[strings.TrimSuffix(k, "[]")] = strings.Join(v, "\x1f")
	}
	c.session.Flash(FlashOld, old)
	target := c.BackURL("/")
	if f := c.FormValues().Get("_back"); strings.HasPrefix(f, "/") && !strings.HasPrefix(f, "//") {
		target = f // a form may name the page it is on (when Referer is stripped)
	}
	_ = c.Redirect(target)
}

func toArgs(params map[string]any) []any {
	args := make([]any, 0, len(params)*2)
	for k, v := range params {
		args = append(args, k, v)
	}
	return args
}

func stack() string {
	lines := strings.Split(string(debug.Stack()), "\n")
	if len(lines) > 30 {
		lines = lines[:30]
	}
	return strings.Join(lines, "\n")
}
