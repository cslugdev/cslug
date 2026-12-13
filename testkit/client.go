package testkit

import (
	"bytes"
	"context"
	"encoding/json"
	"html"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"

	"github.com/cslugdev/cslug/session"
	"github.com/cslugdev/cslug/validate"
	"github.com/cslugdev/cslug/web"
)

// Client is a browser: cookies per host, requests by absolute URL ("http://pro.example.test/login").
type Client struct {
	a       *App
	jar     http.CookieJar
	headers http.Header
	last    string // the last page visited (Referer for the next form)
}

// Client makes a new browser.
func (a *App) Client() *Client {
	jar, _ := cookiejar.New(nil)
	return &Client{a: a, jar: jar, headers: http.Header{}}
}

// Header sets a header on every following request.
func (c *Client) Header(k, v string) *Client { c.headers.Set(k, v); return c }

// Form is a posted form; a []string value posts several values.
type Form map[string]any

func (f Form) values() url.Values {
	v := url.Values{}
	for k, val := range f {
		switch val := val.(type) {
		case []string:
			v[k] = val
		default:
			v.Set(k, toString(val))
		}
	}
	return v
}

func toString(v any) string {
	switch v := v.(type) {
	case string:
		return v
	case bool:
		if v {
			return "1"
		}
		return ""
	}
	b, _ := json.Marshal(v)
	return strings.Trim(string(b), `"`)
}

// File is an uploaded file in a multipart form.
type File struct {
	Name    string
	Content []byte
}

// Get visits a page.
func (c *Client) Get(u string) *Response { return c.Do(c.request("GET", u, nil, "")) }

// Post sends a form (urlencoded), from the last page visited (Referer).
func (c *Client) Post(u string, form Form) *Response {
	return c.Do(c.request("POST", u, strings.NewReader(form.values().Encode()), "application/x-www-form-urlencoded"))
}

// PostMultipart sends a form with files.
func (c *Client) PostMultipart(u string, form Form, files map[string]File) *Response {
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	for k, vals := range form.values() {
		for _, v := range vals {
			_ = w.WriteField(k, v)
		}
	}
	for field, f := range files {
		fw, _ := w.CreateFormFile(field, f.Name)
		_, _ = fw.Write(f.Content)
	}
	_ = w.Close()
	return c.Do(c.request("POST", u, &buf, w.FormDataContentType()))
}

// PostJSON sends JSON and asks for JSON.
func (c *Client) PostJSON(u string, body any) *Response {
	b, _ := json.Marshal(body)
	req := c.request("POST", u, bytes.NewReader(b), "application/json")
	req.Header.Set("Accept", "application/json")
	return c.Do(req)
}

func (c *Client) request(method, u string, body io.Reader, contentType string) *http.Request {
	c.a.T.Helper()
	parsed, err := url.Parse(u)
	if err != nil || parsed.Host == "" {
		c.a.T.Fatalf("testkit: use absolute URLs (http://host/path), got %q", u)
	}
	req := httptest.NewRequestWithContext(context.Background(), method, u, body)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	for k, v := range c.headers {
		req.Header[k] = v
	}
	if method != "GET" && c.last != "" && req.Header.Get("Referer") == "" {
		req.Header.Set("Referer", c.last)
	}
	return req
}

// Do sends a request through the app's router.
func (c *Client) Do(req *http.Request) *Response {
	for _, ck := range c.jar.Cookies(req.URL) {
		req.AddCookie(ck)
	}
	w := httptest.NewRecorder()
	c.a.Router.ServeHTTP(w, req)
	res := w.Result()
	if cks := res.Cookies(); len(cks) > 0 {
		c.jar.SetCookies(req.URL, cks)
	}
	if req.Method == "GET" && res.StatusCode == 200 {
		c.last = req.URL.String()
	}
	b, _ := io.ReadAll(res.Body)
	return &Response{c: c, Req: req, Res: res, Body: string(b)}
}

// sessionCookie is the session cookie's value for host.
func (c *Client) sessionCookie(u *url.URL) string {
	for _, ck := range c.jar.Cookies(u) {
		if ck.Name == "session" {
			return ck.Value
		}
	}
	return ""
}

// Flashed decodes what the session of host has flashed for the next request (false when nothing).
func (c *Client) Flashed(host, key string, dst any) bool {
	u, _ := url.Parse("http://" + host + "/")
	_, flash, err := session.Peek(context.Background(), session.PGStore{DB: c.a.DB}, c.sessionCookie(u))
	if err != nil || flash == nil {
		return false
	}
	raw, ok := flash[key]
	return ok && json.Unmarshal(raw, dst) == nil
}

// Response is what the app answered.
type Response struct {
	c    *Client
	Req  *http.Request
	Res  *http.Response
	Body string
}

func (r *Response) fail(format string, args ...any) {
	r.c.a.T.Helper()
	body := r.Body
	if len(body) > 2000 {
		body = body[:2000] + "…"
	}
	args = append(args, r.Req.Method, r.Req.URL, r.Res.StatusCode, body)
	r.c.a.T.Fatalf(format+"\n(%s %s → %d)\n%s", args...)
}

// Status is the status code.
func (r *Response) Status() int { return r.Res.StatusCode }

// AssertStatus fails unless the status is code.
func (r *Response) AssertStatus(code int) *Response {
	r.c.a.T.Helper()
	if r.Res.StatusCode != code {
		r.fail("expected status %d", code)
	}
	return r
}

// AssertOK expects 200.
func (r *Response) AssertOK() *Response { r.c.a.T.Helper(); return r.AssertStatus(200) }

// AssertNotFound expects 404.
func (r *Response) AssertNotFound() *Response { r.c.a.T.Helper(); return r.AssertStatus(404) }

// AssertForbidden expects 403.
func (r *Response) AssertForbidden() *Response { r.c.a.T.Helper(); return r.AssertStatus(403) }

// AssertSee expects each text in the body, as HTML would show it (the text is HTML-escaped first).
func (r *Response) AssertSee(texts ...string) *Response {
	r.c.a.T.Helper()
	for _, t := range texts {
		if !strings.Contains(r.Body, html.EscapeString(t)) && !strings.Contains(r.Body, t) {
			r.fail("expected to see %q", t)
		}
	}
	return r
}

// AssertDontSee expects none of the texts in the body.
func (r *Response) AssertDontSee(texts ...string) *Response {
	r.c.a.T.Helper()
	for _, t := range texts {
		if strings.Contains(r.Body, html.EscapeString(t)) || strings.Contains(r.Body, t) {
			r.fail("did not expect to see %q", t)
		}
	}
	return r
}

// AssertSeeInOrder expects the texts in this order.
func (r *Response) AssertSeeInOrder(texts ...string) *Response {
	r.c.a.T.Helper()
	at := 0
	for _, t := range texts {
		i := strings.Index(r.Body[at:], html.EscapeString(t))
		if i < 0 {
			r.fail("expected to see %q after position %d", t, at)
		}
		at += i + len(t)
	}
	return r
}

// AssertRedirect expects a redirect to location (a path, or a full URL).
func (r *Response) AssertRedirect(location string) *Response {
	r.c.a.T.Helper()
	if r.Res.StatusCode < 300 || r.Res.StatusCode >= 400 {
		r.fail("expected a redirect to %s", location)
	}
	if got := r.Res.Header.Get("Location"); got != location {
		r.fail("expected a redirect to %s, got %s", location, got)
	}
	return r
}

// Location is where a redirect goes.
func (r *Response) Location() string { return r.Res.Header.Get("Location") }

// Follow visits the redirect's target.
func (r *Response) Follow() *Response {
	r.c.a.T.Helper()
	loc, err := r.Req.URL.Parse(r.Location())
	if err != nil || r.Location() == "" {
		r.fail("no redirect to follow")
	}
	return r.c.Get(loc.String())
}

// AssertInvalid expects the form to have failed on each field (and no others when exact). Pass "field=key" to
// check the message key too ("email=validation.email").
func (r *Response) AssertInvalid(fields ...string) *Response {
	r.c.a.T.Helper()
	var errs validate.Errors
	if strings.Contains(r.Res.Header.Get("Content-Type"), "json") {
		var body struct{ Errors map[string]string }
		_ = json.Unmarshal([]byte(r.Body), &body)
		errs = validate.Errors{}
		for f, m := range body.Errors {
			errs[f] = validate.Problem{Key: m}
		}
	} else if !r.c.Flashed(r.Req.Host, web.FlashErrors, &errs) {
		r.fail("expected validation errors on %v, found none", fields)
	}
	for _, f := range fields {
		name, key, withKey := strings.Cut(f, "=")
		p, ok := errs[name]
		if !ok {
			r.fail("expected a validation error on %q, got %v", name, errs)
		}
		translated := key
		if r.c.a.I18n != nil {
			translated = r.c.a.I18n.T(r.c.a.I18n.Default(), key)
		}
		if withKey && p.Key != key && p.Key != translated {
			r.fail("expected %q on %q, got %q", key, name, p.Key)
		}
	}
	return r
}

// AssertValid expects no validation errors.
func (r *Response) AssertValid() *Response {
	r.c.a.T.Helper()
	var errs validate.Errors
	if r.c.Flashed(r.Req.Host, web.FlashErrors, &errs) && len(errs) > 0 {
		keys := make([]string, 0, len(errs))
		for k := range errs {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		r.fail("expected no validation errors, got %v", keys)
	}
	return r
}

// AssertFlashed expects the response to have flashed key (for the next request).
func (r *Response) AssertFlashed(key string) *Response {
	r.c.a.T.Helper()
	var v json.RawMessage
	if !r.c.Flashed(r.Req.Host, key, &v) {
		r.fail("expected %q to be flashed", key)
	}
	return r
}

// JSON decodes the body.
func (r *Response) JSON(dst any) *Response {
	r.c.a.T.Helper()
	if err := json.Unmarshal([]byte(r.Body), dst); err != nil {
		r.fail("body is not JSON: %v", err)
	}
	return r
}
