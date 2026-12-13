package members_test

import (
	"strings"
	"testing"
	"time"

	"github.com/cslugdev/cslug/app"
	"github.com/cslugdev/cslug/clock"
	"github.com/cslugdev/cslug/testkit"

	"cslugapp/bootstrap"
	"cslugapp/config"
	"cslugapp/modules/members"
)

var cfg *config.Config

var boot = testkit.Once(func(clk clock.Clock) (*app.App, error) {
	a, c, err := bootstrap.New(app.Options{Clock: clk})
	cfg = c
	return a, err
})

const main = "http://cslugapp.localhost"

func TestSignInByEmailedLink(t *testing.T) {
	a := testkit.Start(t, boot)
	c := a.Client()
	c.Get(main + "/account").AssertRedirect("/login")
	c.Get(main + "/login").AssertOK().AssertSee("Email me a sign-in link")
	c.Post(main+"/login", testkit.Form{"email": "not an email"}).AssertInvalid("email")
	c.Post(main+"/login", testkit.Form{"email": "Ada@Example.com"}).AssertRedirect("/login").Follow().
		AssertSee("If ada@example.com can sign in, a link is on its way.")

	// the mail is queued, and sent by a worker
	a.AssertQueued("cslug.mail", 1)
	a.AssertNotMailed("ada@example.com")
	if n := a.RunJobs(); n != 1 {
		t.Fatal("jobs run:", n)
	}
	msg := a.AssertMailed("ada@example.com", "Your sign-in link")
	link := testkit.LinkIn(msg, "/login/link")
	if !strings.HasPrefix(link, "http://cslugapp.localhost:3000/login/link?") {
		t.Fatal("link:", link, msg.HTML)
	}
	link = strings.Replace(link, ":3000", "", 1)

	// opening the link shows a button (mail scanners do not press it); pressing it signs in
	c.Get(link).AssertOK().AssertSee("Continue to your account")
	c.Post(link, nil).AssertRedirect("/account").Follow().AssertSee("Signed in as ada@example.com.")
	c.Get(main + "/login").AssertRedirect("/account")

	// a link works once
	other := a.Client()
	other.Get(link).AssertStatus(400).AssertSee("This sign-in link was already used.")

	c.Post(main+"/logout", nil).AssertRedirect("/")
	c.Get(main + "/account").AssertRedirect("/login")
	a.AssertCount(1, "members")
}

func TestLinksExpireAndCannotBeForged(t *testing.T) {
	a := testkit.Start(t, boot)
	c := a.Client()
	c.Post(main+"/login", testkit.Form{"email": "bob@example.com"})
	a.RunJobs()
	link := strings.Replace(testkit.LinkIn(a.AssertMailed("bob@example.com"), "/login/link"), ":3000", "", 1)
	c.Get(strings.Replace(link, "uid=", "uid=0", 1)).AssertStatus(400).AssertSee("This sign-in link is not valid.")
	a.Travel(15 * time.Minute)
	c.Get(link).AssertStatus(400).AssertSee("This sign-in link has expired.")
}

func TestAtMostThreeLinksPerAddress(t *testing.T) {
	a := testkit.Start(t, boot)
	c := a.Client()
	for range 5 {
		c.Post(main+"/login", testkit.Form{"email": "eve@example.com"}).AssertRedirect("/login")
	}
	a.AssertQueued("cslug.mail", 3)
}

func TestFrenchMail(t *testing.T) {
	a := testkit.Start(t, boot)
	c := a.Client().Header("Accept-Language", "fr")
	c.Post(main+"/login", testkit.Form{"email": "zoe@example.com"})
	a.RunJobs()
	a.AssertMailed("zoe@example.com", "Votre lien de connexion", "Se connecter")
}

func TestActingAs(t *testing.T) {
	a := testkit.Start(t, boot)
	m := members.New(a.App, cfg)
	var id string
	if err := a.DB.QueryRow(a.Ctx, "insert into members (id, email, created_at) values (gen_random_uuid(), 'kim@example.com', now()) returning id").Scan(&id); err != nil {
		t.Fatal(err)
	}
	c := testkit.ActingAs(a.Client(), main, m.Guard, &members.Member{ID: id, Email: "kim@example.com"})
	c.Get(main + "/account").AssertOK().AssertSee("Signed in as kim@example.com.")
}
