package mail_test

import (
	"bufio"
	"context"
	"io"
	"mime"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/httptest"
	netmail "net/mail"
	"strings"
	"testing"
	"time"

	"github.com/a-h/templ"
	"github.com/cslugdev/cslug/clock"
	"github.com/cslugdev/cslug/env"
	"github.com/cslugdev/cslug/i18n"
	"github.com/cslugdev/cslug/internal/dbtest"
	"github.com/cslugdev/cslug/mail"
	"github.com/cslugdev/cslug/queue"
	"github.com/cslugdev/cslug/view"
)

func TestHTMLToText(t *testing.T) {
	in := `<!DOCTYPE html><html><head><style>p{color:red}</style><title>x</title></head><body>
		<h1>Hello&nbsp;Ada</h1>
		<p>Your   link:<br><a href="https://ex.test/l?a=1&amp;b=2">Sign in</a></p>
		<ul><li>one</li><li>two</li></ul>
		<p><a href="https://ex.test">https://ex.test</a> <!-- note --></p></body></html>`
	want := "Hello Ada\n\nYour link:\nSign in (https://ex.test/l?a=1&b=2)\n\n- one\n- two\n\nhttps://ex.test"
	if got := mail.HTMLToText(in); got != want {
		t.Fatalf("got:\n%q\nwant:\n%q", got, want)
	}
}

func message() *mail.Message {
	return &mail.Message{
		From:        mail.Address{Name: "Séringit", Email: "hello@seringit.test"},
		To:          []mail.Address{{Name: "Ada", Email: "ada@example.test"}},
		Bcc:         []mail.Address{{Email: "audit@seringit.test"}},
		ReplyTo:     []mail.Address{{Email: "support@seringit.test"}},
		Subject:     "Votre réservation",
		HTML:        "<p>Bonjour, voici votre <b>reçu</b>.</p>",
		Text:        "Bonjour, voici votre reçu.",
		Headers:     map[string]string{"X-Booking": "B-42"},
		Attachments: []mail.Attachment{{Name: "receipt.pdf", Data: []byte("%PDF-1.4 fake")}},
		Tags:        []string{"receipt"},
	}
}

func TestEncode(t *testing.T) {
	raw, err := mail.Encode(message(), time.Unix(1_800_000_000, 0))
	if err != nil {
		t.Fatal(err)
	}
	m, err := netmail.ReadMessage(strings.NewReader(string(raw)))
	if err != nil {
		t.Fatal(err)
	}
	dec := new(mime.WordDecoder)
	if subj, _ := dec.DecodeHeader(m.Header.Get("Subject")); subj != "Votre réservation" {
		t.Fatal("subject:", subj)
	}
	if m.Header.Get("Bcc") != "" || m.Header.Get("X-Booking") != "B-42" || !strings.Contains(m.Header.Get("Message-Id"), "@seringit.test>") {
		t.Fatal(m.Header)
	}
	_, params, _ := mime.ParseMediaType(m.Header.Get("Content-Type"))
	r := multipart.NewReader(m.Body, params["boundary"])
	first, _ := r.NextPart()
	if !strings.HasPrefix(first.Header.Get("Content-Type"), "multipart/alternative") {
		t.Fatal(first.Header)
	}
	_, altParams, _ := mime.ParseMediaType(first.Header.Get("Content-Type"))
	alt := multipart.NewReader(first, altParams["boundary"])
	text, _ := alt.NextPart() // quoted-printable is decoded by NextPart
	body, _ := io.ReadAll(text)
	if string(body) != "Bonjour, voici votre reçu." {
		t.Fatalf("%q", body)
	}
	att, _ := r.NextPart()
	if att.FileName() != "receipt.pdf" || att.Header.Get("Content-Type") != "application/pdf" {
		t.Fatal(att.Header)
	}
}

func TestMailgun(t *testing.T) {
	var form *multipart.Form
	var user, pass string
	var path string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path = r.URL.Path
		user, pass, _ = r.BasicAuth()
		r.ParseMultipartForm(1 << 20)
		form = r.MultipartForm
		w.Write([]byte(`{"id":"<x@mg>","message":"Queued. Thank you."}`))
	}))
	defer srv.Close()
	g := &mail.Mailgun{Domain: "mg.seringit.test", Secret: "key-123", Endpoint: srv.URL}
	if err := g.Send(context.Background(), message()); err != nil {
		t.Fatal(err)
	}
	v := form.Value
	if path != "/v3/mg.seringit.test/messages" || user != "api" || pass != "key-123" {
		t.Fatal(path, user, pass)
	}
	if v["to"][0] != `"Ada" <ada@example.test>` || v["bcc"][0] != "<audit@seringit.test>" || v["h:X-Booking"][0] != "B-42" ||
		v["o:tag"][0] != "receipt" || v["h:Reply-To"][0] != "<support@seringit.test>" || len(form.File["attachment"]) != 1 {
		t.Fatal(v)
	}
	failing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"message":"Forbidden"}`, 401)
	}))
	defer failing.Close()
	g.Endpoint = failing.URL
	if err := g.Send(context.Background(), message()); err == nil || !strings.Contains(err.Error(), "401") {
		t.Fatal(err)
	}
}

// smtpServer accepts one message and returns its envelope and data.
func smtpServer(t *testing.T) (port int, got chan [3]string) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	got = make(chan [3]string, 1)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		r := bufio.NewReader(conn)
		say := func(s string) { conn.Write([]byte(s + "\r\n")) }
		say("220 test ESMTP")
		var from, rcpt, data string
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				return
			}
			line = strings.TrimSpace(line)
			switch {
			case strings.HasPrefix(line, "EHLO"):
				say("250 test")
			case strings.HasPrefix(line, "MAIL FROM:"):
				from = line
				say("250 ok")
			case strings.HasPrefix(line, "RCPT TO:"):
				rcpt += line + ";"
				say("250 ok")
			case line == "DATA":
				say("354 go")
				var b strings.Builder
				for {
					l, _ := r.ReadString('\n')
					if l == ".\r\n" {
						break
					}
					b.WriteString(l)
				}
				data = b.String()
				say("250 queued")
			case line == "QUIT":
				say("221 bye")
				got <- [3]string{from, rcpt, data}
				return
			default:
				say("250 ok")
			}
		}
	}()
	return ln.Addr().(*net.TCPAddr).Port, got
}

func TestSMTP(t *testing.T) {
	port, got := smtpServer(t)
	s := &mail.SMTP{Host: "127.0.0.1", Port: port}
	if err := s.Send(context.Background(), message()); err != nil {
		t.Fatal(err)
	}
	g := <-got
	if !strings.Contains(g[0], "<hello@seringit.test>") || strings.Count(g[1], "RCPT") != 2 || !strings.Contains(g[1], "audit@seringit.test") {
		t.Fatal(g[0], g[1])
	}
	if !strings.Contains(g[2], "Subject: =?utf-8?q?Votre_r=C3=A9servation?=") || strings.Contains(g[2], "Bcc:") {
		t.Fatal(g[2])
	}
}

func TestComposeQueueAndFake(t *testing.T) {
	d := dbtest.Open(t, "mail")
	dbtest.Pin(t, d)
	ctx := context.Background()
	tr := i18n.New(i18n.Config{Default: "en", Locales: []string{"en", "fr"}})
	tr.Add("en", "mail", map[string]any{"hello": "Hello {name}"})
	tr.Add("fr", "mail", map[string]any{"hello": "Bonjour {name}"})
	fake := &mail.Fake{}
	m := mail.New(fake, mail.Address{Name: "App", Email: "app@example.test"}, tr)
	q := queue.New(d, clock.NewFake(time.Unix(1_800_000_000, 0)), nil, queue.Config{})
	m.UseQueue(q)
	body := templ.ComponentFunc(func(ctx context.Context, w io.Writer) error {
		_, err := io.WriteString(w, "<p>"+view.T(ctx, "mail.hello", "name", "Ada")+` <a href="https://x.test/l">link</a></p>`)
		return err
	})
	msg, err := m.Compose(ctx, "fr", mail.Address{Email: "ada@example.test"}, "Lien", body)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Queue(ctx, msg); err != nil {
		t.Fatal(err)
	}
	if len(fake.Sent()) != 0 {
		t.Fatal("sent before the job ran")
	}
	if n, err := q.Drain(ctx, 0); n != 1 || err != nil {
		t.Fatal(n, err)
	}
	last := fake.Last("ADA@example.test")
	if last == nil || last.From.Email != "app@example.test" || last.Text != "Bonjour Ada link (https://x.test/l)" {
		t.Fatalf("%+v", last)
	}
	if err := m.Send(ctx, &mail.Message{To: []mail.Address{{Email: "x@y.z\r\nBcc: evil@z"}}, Text: "hi"}); err == nil {
		t.Fatal("header injection was accepted")
	}
}

func TestPreviews(t *testing.T) {
	var p mail.Previews
	p.Add("auth/link", func(ctx context.Context) (*mail.Message, error) {
		return &mail.Message{Subject: "Your link", HTML: "<p>Click <a href='https://x.test'>here</a></p>"}, nil
	})
	h := p.Handler("/_mail")
	get := func(path string) string {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		return w.Body.String()
	}
	if !strings.Contains(get("/_mail"), `href="/_mail/auth/link"`) || !strings.Contains(get("/_mail/auth/link"), "<p>Click") ||
		get("/_mail/auth/link.txt") != "Subject: Your link\n\nClick here (https://x.test)" {
		t.Fatal(get("/_mail"), get("/_mail/auth/link.txt"))
	}
}

func TestMailgunFromTheEnvironment(t *testing.T) {
	var c mail.Config
	if err := env.Load(&c, env.Map(map[string]string{"MAIL_MAILER": "mailgun", "MAILGUN_DOMAIN": "mg.example.test"})); err != nil {
		t.Fatal(err)
	}
	if _, err := mail.NewTransport(c, nil); err == nil || !strings.Contains(err.Error(), "MAILGUN_SENDING_KEY") {
		t.Fatal("a missing key was not reported:", err)
	}
	if err := env.Load(&c, env.Map(map[string]string{"MAIL_MAILER": "mailgun", "MAILGUN_DOMAIN": "mg.example.test", "MAILGUN_SENDING_KEY": "k"})); err != nil {
		t.Fatal(err)
	}
	tr, err := mail.NewTransport(c, nil)
	if g, ok := tr.(*mail.Mailgun); err != nil || !ok || g.Secret != "k" || g.Endpoint != "https://api.mailgun.net" {
		t.Fatalf("%#v %v", tr, err)
	}
}
