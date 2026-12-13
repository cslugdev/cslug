package tests

import (
	"regexp"
	"testing"
	"time"

	"github.com/cslugdev/cslug/auth"
	"github.com/cslugdev/cslug/testkit"

	"cslugapp/modules/staff"
	"cslugapp/tests/support"
)

var (
	reSecret = regexp.MustCompile(`<code id="secret">([A-Z2-7]+)</code>`)
	reBackup = regexp.MustCompile(`<li><code>([a-z0-9-]{9})</code></li>`)
)

func newStaff(t *testing.T, a *testkit.App) *staff.Module {
	m := staff.New(a.App, support.Config)
	if _, err := m.Create(a.Ctx, "ada@example.com", "Ada", "correct horse battery"); err != nil {
		t.Fatal(err)
	}
	return m
}

func code(t *testing.T, a *testkit.App, secret string) string {
	c, err := auth.TOTPCode(secret, a.Clock.Now())
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestPasswordThenAuthenticatorSetupThenCode(t *testing.T) {
	a := testkit.Start(t, support.Boot)
	newStaff(t, a)
	c := a.Client()
	c.Get(support.Adm + "/").AssertRedirect("/login")
	c.Get(support.Adm + "/login").AssertOK()
	c.Post(support.Adm+"/login", testkit.Form{"email": "ada@example.com", "password": "wrong"}).AssertInvalid("email=staff.failed")
	c.Post(support.Adm+"/login", testkit.Form{"email": "ada@example.com", "password": "correct horse battery"}).AssertRedirect("/login/setup")
	c.Get(support.Adm + "/").AssertRedirect("/login") // the password alone is not enough

	// first sign-in: set up the authenticator
	page := c.Get(support.Adm + "/login/setup").AssertOK().AssertSee("otpauth://totp/")
	secret := reSecret.FindStringSubmatch(page.Body)[1]
	c.Post(support.Adm+"/login/setup", testkit.Form{"code": "000000"}).AssertInvalid("code=staff.wrong_code")
	done := c.Post(support.Adm+"/login/setup", testkit.Form{"code": code(t, a, secret)}).AssertOK().AssertSee("Your backup codes")
	backups := reBackup.FindAllStringSubmatch(done.Body, -1)
	if len(backups) != 10 {
		t.Fatal(done.Body)
	}
	c.Get(support.Adm + "/").AssertOK().AssertSee("Hello Ada.")
	c.Post(support.Adm+"/logout", nil).AssertRedirect("/login")
	c.Get(support.Adm + "/").AssertRedirect("/login")

	// next sign-ins: password, then a code; the same code works only once
	used := code(t, a, secret)
	c.Post(support.Adm+"/login", testkit.Form{"email": "ada@example.com", "password": "correct horse battery"}).AssertRedirect("/login/code")
	c.Post(support.Adm+"/login/code", testkit.Form{"code": used}).AssertInvalid("code=staff.wrong_code")
	a.Travel(30 * time.Second)
	c.Post(support.Adm+"/login/code", testkit.Form{"code": code(t, a, secret)}).AssertRedirect("/").Follow().AssertSee("Hello Ada.")
	c.Post(support.Adm+"/logout", nil)

	// or a backup code, once
	c.Post(support.Adm+"/login", testkit.Form{"email": "ada@example.com", "password": "correct horse battery"})
	c.Post(support.Adm+"/login/code", testkit.Form{"code": backups[0][1]}).AssertRedirect("/")
	c.Post(support.Adm+"/logout", nil)
	c.Post(support.Adm+"/login", testkit.Form{"email": "ada@example.com", "password": "correct horse battery"})
	c.Post(support.Adm+"/login/code", testkit.Form{"code": backups[0][1]}).AssertInvalid("code")

	// the secret is stored encrypted
	var stored string
	a.DB.QueryRow(a.Ctx, "select totp_secret from staff").Scan(&stored)
	if stored == "" || stored == secret {
		t.Fatal("the TOTP secret is not encrypted:", stored)
	}
}

func TestLockoutAfterFiveWrongPasswords(t *testing.T) {
	a := testkit.Start(t, support.Boot)
	newStaff(t, a)
	c := a.Client()
	c.Get(support.Adm + "/login")
	for i := 1; i <= 4; i++ {
		c.Post(support.Adm+"/login", testkit.Form{"email": "ada@example.com", "password": "wrong"}).AssertInvalid("email=staff.failed")
	}
	c.Post(support.Adm+"/login", testkit.Form{"email": "ada@example.com", "password": "wrong"}).AssertInvalid("email=staff.locked")
	c.Post(support.Adm+"/login", testkit.Form{"email": "ADA@example.com", "password": "correct horse battery"}).AssertInvalid("email=staff.locked").
		Follow().AssertSee("Too many attempts: try again in 15 minutes.")
	a.Travel(15 * time.Minute)
	c.Post(support.Adm+"/login", testkit.Form{"email": "ada@example.com", "password": "correct horse battery"}).AssertRedirect("/login/setup")
}

func TestUnknownAddressesFailTheSameWay(t *testing.T) {
	a := testkit.Start(t, support.Boot)
	c := a.Client()
	c.Get(support.Adm + "/login")
	c.Post(support.Adm+"/login", testkit.Form{"email": "nobody@example.com", "password": "x"}).AssertInvalid("email=staff.failed")
}

func TestActingAsStaff(t *testing.T) {
	a := testkit.Start(t, support.Boot)
	m := newStaff(t, a)
	var s staff.Staff
	a.DB.QueryRow(a.Ctx, "select id, name, password_hash from staff").Scan(&s.ID, &s.Name, &s.PasswordHash)
	c := testkit.ActingAs(a.Client(), support.Adm, m.Guard, &s)
	c.Get(support.Adm + "/").AssertOK().AssertSee("Hello Ada.")
	// the staff session is the console's only: the main site has its own cookie
	c.Get("http://cslugapp.localhost/account").AssertRedirect("/login")
}
