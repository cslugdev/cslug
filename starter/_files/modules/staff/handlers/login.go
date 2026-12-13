package handlers

import (
	"errors"

	"github.com/cslugdev/cslug/auth"
	"github.com/cslugdev/cslug/web"

	"cslugapp/modules/staff/domain"
	"cslugapp/modules/staff/inputs"
	"cslugapp/modules/staff/views"
)

const setupKey = "staff.totp_setup"

// ShowLogin is the password form.
func (h *Handlers) ShowLogin(c *web.Ctx) error { return c.Render(views.Login()) }

// Login checks the password, then asks for a code (or to set up the authenticator, the first time).
func (h *Handlers) Login(c *web.Ctx) error {
	var in inputs.Login
	if err := c.Bind(&in); err != nil {
		return err
	}
	s, err := h.Accounts.Authenticate(c.Context(), in.Email, in.Password)
	if err != nil {
		return err
	}
	h.Guard.LoginPending(c, s)
	if s.TOTPSecret == "" {
		return c.Redirect("/login/setup")
	}
	return c.Redirect("/login/code")
}

// ShowSetup shows a new authenticator secret to a staff member who passed the password and has none yet.
func (h *Handlers) ShowSetup(c *web.Ctx) error {
	s, ok, err := h.Guard.Pending(c)
	if err != nil || !ok || s.TOTPSecret != "" {
		return orLogin(c, err)
	}
	secret := c.Session().String(setupKey)
	if secret == "" {
		secret = auth.NewTOTPSecret()
		c.Session().Put(setupKey, secret)
	}
	return c.Render(views.Setup(secret, auth.TOTPURL(h.AppName, s.Email, secret)))
}

// Setup keeps the secret once a code matches, signs in and shows the backup codes.
func (h *Handlers) Setup(c *web.Ctx) error {
	s, ok, err := h.Guard.Pending(c)
	secret := c.Session().String(setupKey)
	if err != nil || !ok || s.TOTPSecret != "" || secret == "" {
		return orLogin(c, err)
	}
	var in inputs.Code
	if err := c.Bind(&in); err != nil {
		return err
	}
	codes, err := h.Accounts.SetUpAuthenticator(c.Context(), s, secret, in.Code)
	if err != nil {
		return err
	}
	c.Session().Delete(setupKey)
	h.Guard.Login(c, s) // the pending session's fingerprint predates the secret
	return c.Render(views.BackupCodes(codes))
}

// ShowCode asks for the authenticator's code.
func (h *Handlers) ShowCode(c *web.Ctx) error {
	if _, ok, err := h.Guard.Pending(c); err != nil || !ok {
		return orLogin(c, err)
	}
	return c.Render(views.Code())
}

// Code checks the code (or a backup code) of a staff member who passed the password.
func (h *Handlers) Code(c *web.Ctx) error {
	s, ok, err := h.Guard.Pending(c)
	if err != nil || !ok || s.TOTPSecret == "" {
		return orLogin(c, err)
	}
	var in inputs.Code
	if err := c.Bind(&in); err != nil {
		return err
	}
	locked, err := h.Accounts.CheckCode(c.Context(), s, in.Code)
	if locked {
		h.Guard.CancelPending(c)
	}
	if errors.Is(err, domain.ErrLocked) {
		return c.Redirect("/login")
	} else if err != nil {
		return err
	}
	if _, err := h.Guard.CompletePending(c); err != nil {
		return orLogin(c, err)
	}
	return h.Guard.Intended(c)
}

// Logout signs out.
func (h *Handlers) Logout(c *web.Ctx) error {
	h.Guard.Logout(c)
	return c.Redirect("/login")
}
