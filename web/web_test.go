package web_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/a-h/templ"
	"github.com/cslugdev/cslug/session"
	"github.com/cslugdev/cslug/validate"
	"github.com/cslugdev/cslug/web"
)

type signup struct {
	Email    string `form:"email"`
	Password string `form:"password"`
}

func (in *signup) Validate(v *validate.V) {
	validate.String(v, "email", in.Email).Required().Email()
	validate.String(v, "password", in.Password).Required().MinLen(8)
}

func page(s string) templ.Component {
	return templ.ComponentFunc(func(ctx context.Context, w io.Writer) error {
		_, err := io.WriteString(w, s)
		return err
	})
}

func newApp(t *testing.T) (*httptest.Server, *http.Client) {
	t.Helper()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	r := web.New(web.Config{Logger: logger, Sessions: session.NewManager(&session.MemoryStore{}, session.Config{}, nil), ProxyHops: 1})
	trace := func(name string) web.Middleware {
		return func(next web.Handler) web.Handler {
			return func(c *web.Ctx) error {
				c.Writer().Header().Add("X-Trace", name)
				return next(c)
			}
		}
	}
	r.Host("pro.test", func(g *web.Group) {
		g.Get("/", func(c *web.Ctx) error { return c.Render(page("pro home")) })
		g.Group("/fleet", func(g *web.Group) {
			g.Get("/{id}", func(c *web.Ctx) error { return c.Text(200, "vehicle "+c.Param("id")) }, trace("route"))
		}, trace("group"))
	}, trace("host"))
	r.Host("www.test", func(g *web.Group) {
		g.Get("/", func(c *web.Ctx) error { return c.Render(page("site home")) })
		g.Get("/signup", func(c *web.Ctx) error {
			var errs validate.Errors
			var old map[string]string
			c.Flashed(web.FlashErrors, &errs)
			c.Flashed(web.FlashOld, &old)
			var done bool
			c.Flashed("signed_up", &done)
			return c.Text(200, "errors="+errs["email"].Key+","+errs["password"].Key+" old="+old["email"]+"|"+old["password"]+" done="+map[bool]string{true: "yes"}[done])
		})
		g.Post("/signup", func(c *web.Ctx) error {
			var in signup
			if err := c.Bind(&in); err != nil {
				return err
			}
			c.Flash("signed_up", true)
			return c.Redirect("/signup")
		})
		g.Post("/code", func(c *web.Ctx) error {
			if c.FormValues().Get("code") != "123456" {
				return validate.Fail("code", "auth.code_invalid")
			}
			c.Flash("welcome", "Fanja")
			return c.Redirect("/code")
		})
		g.Get("/code", func(c *web.Ctx) error {
			var errs validate.Errors
			c.Flashed(web.FlashErrors, &errs)
			name, ok := c.FlashedString("welcome")
			return c.Text(200, "error="+errs["code"].Key+" welcome="+name+map[bool]string{true: "!"}[ok])
		})
		g.Get("/boom", func(c *web.Ctx) error { panic("kaboom") })
		g.Get("/missing", func(c *web.Ctx) error { return web.NotFound() })
		g.Get("/fail", func(c *web.Ctx) error { return errors.New("db down") })
		g.Get("/ip", func(c *web.Ctx) error { return c.Text(200, c.IP()) })
	})
	srv := httptest.NewServer(r)
	t.Cleanup(srv.Close)
	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar, Transport: hostTransport{srv.URL}}
	return srv, client
}

// hostTransport sends every request to the test server, keeping the Host it was made for.
type hostTransport struct{ base string }

func (h hostTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	u, _ := url.Parse(h.base)
	req = req.Clone(req.Context())
	req.Host = req.URL.Host
	req.URL.Scheme, req.URL.Host = u.Scheme, u.Host
	return http.DefaultTransport.RoundTrip(req)
}

func body(t *testing.T, res *http.Response) string {
	t.Helper()
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return string(b)
}

func TestHostsAndMiddlewareOrder(t *testing.T) {
	_, c := newApp(t)
	res, _ := c.Get("http://pro.test/")
	if got := body(t, res); got != "pro home" {
		t.Fatal(got)
	}
	res, _ = c.Get("http://www.test/")
	if got := body(t, res); got != "site home" {
		t.Fatal(got)
	}
	res, _ = c.Get("http://pro.test/fleet/42")
	if got := body(t, res); got != "vehicle 42" || strings.Join(res.Header.Values("X-Trace"), ",") != "host,group,route" {
		t.Fatal(got, res.Header.Values("X-Trace"))
	}
	res, _ = c.Get("http://www.test/fleet/42")
	if res.StatusCode != 404 {
		t.Fatal("pro route answered on www:", res.StatusCode)
	}
	res, _ = c.Get("http://www.test/nothing")
	if res.StatusCode != 404 {
		t.Fatal("/ matched a subtree:", res.StatusCode)
	}
}

func TestInvalidFormGoesBackWithErrorsAndInputButNoPassword(t *testing.T) {
	_, c := newApp(t)
	req, _ := http.NewRequest("POST", "http://www.test/signup", strings.NewReader("email=nope&password=short"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Referer", "http://www.test/signup")
	res, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if got := body(t, res); got != "errors=validation.email,validation.min_length old=nope| done=" {
		t.Fatal(got)
	}
	res, _ = c.Get("http://www.test/signup")
	if got := body(t, res); got != "errors=, old=| done=" {
		t.Fatal("flash outlived its request:", got)
	}
	res, _ = c.PostForm("http://www.test/signup", url.Values{"email": {"a@b.mg"}, "password": {"long enough"}})
	if got := body(t, res); got != "errors=, old=| done=yes" {
		t.Fatal(got)
	}
}

func TestErrorsPanicsAndJSON(t *testing.T) {
	_, c := newApp(t)
	for path, want := range map[string]int{"/boom": 500, "/missing": 404, "/fail": 500} {
		res, _ := c.Get("http://www.test" + path)
		b := body(t, res)
		if res.StatusCode != want || strings.Contains(b, "db down") || strings.Contains(b, "kaboom") {
			t.Errorf("%s: %d %q", path, res.StatusCode, b)
		}
	}
	req, _ := http.NewRequest("POST", "http://www.test/signup", strings.NewReader("email=x"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	res, _ := c.Do(req)
	if b := body(t, res); res.StatusCode != 422 || !strings.Contains(b, `"email":"validation.email"`) {
		t.Fatal(res.StatusCode, b)
	}
}

func TestCrossOriginPostIsRefused(t *testing.T) {
	_, c := newApp(t)
	req, _ := http.NewRequest("POST", "http://www.test/signup", strings.NewReader("email=a@b.mg&password=12345678"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	res, _ := c.Do(req)
	if res.StatusCode != 403 {
		t.Fatal(res.StatusCode)
	}
	req, _ = http.NewRequest("POST", "http://www.test/signup", strings.NewReader("email=a@b.mg&password=12345678"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", "http://evil.test")
	res, _ = c.Do(req)
	if res.StatusCode != 403 {
		t.Fatal("Origin mismatch passed:", res.StatusCode)
	}
}

func TestClientIPBehindOneProxy(t *testing.T) {
	_, c := newApp(t)
	req, _ := http.NewRequest("GET", "http://www.test/ip", nil)
	req.Header.Set("X-Forwarded-For", "6.6.6.6, 41.204.1.2")
	res, _ := c.Do(req)
	if got := body(t, res); got != "41.204.1.2" {
		t.Fatal("spoofable IP:", got)
	}
}

func TestFailAndFlashedString(t *testing.T) {
	_, c := newApp(t)
	req, _ := http.NewRequest("POST", "http://www.test/code", strings.NewReader("code=000000"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Referer", "http://www.test/code")
	res, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if got := body(t, res); got != "error=auth.code_invalid welcome=" {
		t.Fatal(got)
	}
	res, _ = c.PostForm("http://www.test/code", url.Values{"code": {"123456"}})
	if got := body(t, res); got != "error= welcome=Fanja!" {
		t.Fatal(got)
	}
}
