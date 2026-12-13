package home_test

import (
	"strings"
	"testing"

	"github.com/cslugdev/cslug/app"
	"github.com/cslugdev/cslug/clock"
	"github.com/cslugdev/cslug/testkit"

	"cslugapp/bootstrap"
)

var boot = testkit.Once(func(clk clock.Clock) (*app.App, error) {
	a, _, err := bootstrap.New(app.Options{Clock: clk})
	return a, err
})

const (
	main = "http://cslugapp.localhost"
	pro  = "http://pro.cslugapp.localhost"
	adm  = "http://adm.cslugapp.localhost"
)

func TestThreeSites(t *testing.T) {
	a := testkit.Start(t, boot)
	c := a.Client()
	c.Get(main+"/").AssertOK().AssertSee("Welcome to cslugapp", "No messages yet")
	c.Get(pro + "/").AssertOK().AssertSee("The provider area")
	c.Get(adm + "/").AssertOK().AssertSee("The team console")
	c.Header("Accept-Language", "fr").Get(main + "/").AssertSee("Bienvenue sur cslugapp")
}

func TestTheIslandHasAFallbackAndItsMessages(t *testing.T) {
	a := testkit.Start(t, boot)
	res := a.Client().Get(main + "/").AssertOK()
	if !strings.Contains(res.Body, `data-island="ui/click-counter"`) || !strings.Contains(res.Body, `"home.clicks"`) {
		t.Fatal(res.Body)
	}
}

func TestSendingAMessage(t *testing.T) {
	a := testkit.Start(t, boot)
	c := a.Client()
	c.Get(main + "/")
	c.Post(main+"/messages", testkit.Form{"body": ""}).AssertRedirect("/").AssertInvalid("body=validation.required").
		Follow().AssertSee("This field is required.")
	c.Post(main+"/messages", testkit.Form{"body": "Hello"}).AssertRedirect("/").Follow().
		AssertSee("Thanks, your message was sent.", "1 message")
	a.AssertCount(1, "messages")
}
