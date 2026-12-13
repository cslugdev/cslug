package tests

import (
	"strings"
	"testing"
	"time"

	"github.com/cslugdev/cslug/testkit"

	"cslugapp/tests/support"
)

func TestThreeSites(t *testing.T) {
	a := testkit.Start(t, support.Boot)
	c := a.Client()
	c.Get(support.Main+"/").AssertOK().AssertSee("Welcome to cslugapp", "No messages yet")
	c.Get(support.Pro + "/").AssertOK().AssertSee("The provider area")
	c.Get(support.Adm + "/login").AssertOK().AssertSee("Team sign-in")
	c.Header("Accept-Language", "fr").Get(support.Main + "/").AssertSee("Bienvenue sur cslugapp")
}

func TestTheIslandHasAFallbackAndItsMessages(t *testing.T) {
	a := testkit.Start(t, support.Boot)
	res := a.Client().Get(support.Main + "/").AssertOK()
	if !strings.Contains(res.Body, `data-island="ui/click-counter"`) || !strings.Contains(res.Body, `"home.clicks"`) {
		t.Fatal(res.Body)
	}
}

func TestSendingAMessage(t *testing.T) {
	a := testkit.Start(t, support.Boot)
	c := a.Client()
	c.Get(support.Main + "/")
	c.Post(support.Main+"/messages", testkit.Form{"body": ""}).AssertRedirect("/").AssertInvalid("body=validation.required").
		Follow().AssertSee("This field is required.")
	c.Post(support.Main+"/messages", testkit.Form{"body": "Hello"}).AssertRedirect("/").Follow().
		AssertSee("Thanks, your message was sent.", "1 message")
	a.AssertCount(1, "messages")
}

func TestOldMessagesArePrunedAtNight(t *testing.T) {
	a := testkit.Start(t, support.Boot)
	a.DB.Exec(a.Ctx, "insert into messages (id, body, created_at) values (gen_random_uuid(), 'old', $1), (gen_random_uuid(), 'new', $2)",
		a.Clock.Now().AddDate(0, 0, -91), a.Clock.Now())
	at := time.Date(2027, 3, 2, 4, 0, 0, 0, time.UTC)
	if err := a.Scheduler.RunDue(a.Ctx, at.Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}
	a.AssertCount(2, "messages")
	if err := a.Scheduler.RunDue(a.Ctx, at); err != nil {
		t.Fatal(err)
	}
	a.AssertCount(1, "messages")
}
