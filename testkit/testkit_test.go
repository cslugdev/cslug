package testkit_test

import (
	"context"
	"io/fs"
	"testing"
	"testing/fstest"

	"github.com/cslugdev/cslug/app"
	"github.com/cslugdev/cslug/clock"
	"github.com/cslugdev/cslug/i18n"
	"github.com/cslugdev/cslug/ids"
	"github.com/cslugdev/cslug/testkit"
	"github.com/cslugdev/cslug/validate"
	"github.com/cslugdev/cslug/web"
)

// notes is a module: a table, a page on two hosts, a form.
type notes struct{ a *app.App }

func (notes) Name() string { return "notes" }

func (notes) Migrations() fs.FS {
	return fstest.MapFS{"migrations/20270101_000000_create_notes.sql": {Data: []byte(
		"-- cslug:up\ncreate table notes (id uuid primary key, body text not null, created_at timestamptz not null);\n-- cslug:down\ndrop table notes;")}}
}

type noteInput struct {
	Body string `form:"body"`
}

func (in *noteInput) Validate(v *validate.V) {
	validate.String(v, "body", in.Body).Required().MaxLen(20)
}

func (n notes) Routes(a *app.App) {
	a.Router.Host("www.notes.test", func(g *web.Group) {
		g.Get("/", func(c *web.Ctx) error {
			var count int
			if err := a.DB.QueryRow(c.Context(), "select count(*) from notes").Scan(&count); err != nil {
				return err
			}
			var saved bool
			c.Flashed("saved", &saved)
			msg := c.T("notes.count", "count", count)
			if saved {
				msg += " (saved)"
			}
			return c.Text(200, msg)
		})
		g.Post("/notes", func(c *web.Ctx) error {
			var in noteInput
			if err := c.Bind(&in); err != nil {
				return err
			}
			if _, err := a.DB.Exec(c.Context(), "insert into notes values ($1, $2, $3)", ids.NewAt(a.Clock.Now()), in.Body, a.Clock.Now()); err != nil {
				return err
			}
			c.Flash("saved", true)
			return c.Redirect("/")
		})
	})
	a.Router.Host("adm.notes.test", func(g *web.Group) {
		g.Get("/", func(c *web.Ctx) error { return c.Text(200, "admin at "+a.Clock.Now().Format("2006-01-02")) })
	})
}

func (n notes) Seed(ctx context.Context) error {
	_, err := n.a.DB.Exec(ctx, "insert into notes values ($1, 'seeded', now())", ids.New())
	return err
}

var boot = testkit.Once(func(clk clock.Clock) (*app.App, error) {
	a, err := app.New(&app.Config{}, app.Options{
		Clock:    clk,
		EnvFiles: []string{},
		Lang:     fstest.MapFS{"lang/en/notes.json": {Data: []byte(`{"count": "{count, plural, =0 {No notes} one {# note} other {# notes}}"}`)}},
		Locales:  i18n.Config{Default: "en"},
	})
	if err != nil {
		return nil, err
	}
	a.Mount(notes{a})
	return a, nil
})

func TestFormRoundTrip(t *testing.T) {
	a := testkit.Start(t, boot)
	c := a.Client()
	c.Get("http://www.notes.test/").AssertOK().AssertSee("No notes")
	c.Post("http://www.notes.test/notes", testkit.Form{"body": ""}).AssertRedirect("/").AssertInvalid("body=validation.required")
	c.Post("http://www.notes.test/notes", testkit.Form{"body": "remember the milk"}).AssertRedirect("/").AssertValid().AssertFlashed("saved").
		Follow().AssertSee("1 note (saved)")
	c.Get("http://www.notes.test/").AssertSee("1 note").AssertDontSee("saved")
	a.AssertCount(1, "notes", "body = $1", "remember the milk")
}

func TestEachTestStartsClean(t *testing.T) {
	a := testkit.Start(t, boot)
	a.AssertCount(0, "notes")
	if err := a.Seed(a.Ctx, "notes"); err != nil {
		t.Fatal(err)
	}
	a.AssertCount(1, "notes")
}

func TestHostsClockAndFallbacks(t *testing.T) {
	a := testkit.Start(t, boot)
	c := a.Client()
	c.Get("http://adm.notes.test/").AssertOK().AssertSee("admin at 2027-03-01")
	a.Travel(48 * 3600e9)
	c.Get("http://adm.notes.test/").AssertSee("admin at 2027-03-03")
	c.Get("http://www.notes.test/missing").AssertNotFound()
	c.Get("http://adm.notes.test/notes").AssertNotFound()
	c.Get("http://www.notes.test/_health").AssertOK().AssertSee("ok")
}
