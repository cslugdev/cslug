// Package mail sends email through a transport: Mailgun's HTTP API in production, SMTP in development (Mailpit),
// the log, or a fake that tests read. Bodies are templ components; the plain-text part is made from the HTML when
// not given. Queue sends through the job queue, rendered now (in the recipient's locale) and delivered by a worker.
//
//	msg, err := a.Mail.Compose(ctx, "fr", mail.Address{Email: u.Email}, "Votre lien de connexion", SignInMail(link))
//	err = a.Mail.Queue(ctx, msg)
package mail

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/mail"
	"strings"
	"sync"

	"github.com/a-h/templ"
	"github.com/cslugdev/cslug/i18n"
	"github.com/cslugdev/cslug/queue"
	"github.com/cslugdev/cslug/view"
)

// Address is a mailbox.
type Address struct {
	Name  string `json:"name,omitempty"`
	Email string `json:"email"`
}

// String formats the address for a header ("Name <email>", the name encoded when needed).
func (a Address) String() string { return (&mail.Address{Name: a.Name, Address: a.Email}).String() }

// ParseAddress reads "Name <email>" or "email".
func ParseAddress(s string) (Address, error) {
	a, err := mail.ParseAddress(s)
	if err != nil {
		return Address{}, err
	}
	return Address{Name: a.Name, Email: a.Address}, nil
}

// Attachment is a file sent with a message.
type Attachment struct {
	Name        string `json:"name"`
	ContentType string `json:"content_type,omitempty"` // default: from the name's extension
	Data        []byte `json:"data"`
}

// Message is one email.
type Message struct {
	From        Address           `json:"from"`
	ReplyTo     []Address         `json:"reply_to,omitempty"`
	To          []Address         `json:"to"`
	Cc          []Address         `json:"cc,omitempty"`
	Bcc         []Address         `json:"bcc,omitempty"`
	Subject     string            `json:"subject"`
	HTML        string            `json:"html,omitempty"`
	Text        string            `json:"text,omitempty"`
	Headers     map[string]string `json:"headers,omitempty"`
	Attachments []Attachment      `json:"attachments,omitempty"`
	Tags        []string          `json:"tags,omitempty"` // Mailgun tags (analytics)
}

// Recipients are every To, Cc and Bcc address.
func (m *Message) Recipients() []string {
	var out []string
	for _, list := range [][]Address{m.To, m.Cc, m.Bcc} {
		for _, a := range list {
			out = append(out, a.Email)
		}
	}
	return out
}

func (m *Message) check() error {
	if m.From.Email == "" {
		return errors.New("mail: no sender")
	}
	if len(m.Recipients()) == 0 {
		return errors.New("mail: no recipient")
	}
	if m.HTML == "" && m.Text == "" {
		return errors.New("mail: empty body")
	}
	for _, r := range append(m.Recipients(), m.From.Email) {
		if strings.ContainsAny(r, "\r\n") {
			return errors.New("mail: line break in an address")
		}
	}
	if strings.ContainsAny(m.Subject, "\r\n") {
		return errors.New("mail: line break in the subject")
	}
	return nil
}

// Transport delivers messages.
type Transport interface {
	Send(ctx context.Context, m *Message) error
}

// Mailer fills in the sender and the text part, and sends now or through the queue.
type Mailer struct {
	Transport Transport
	From      Address
	I18n      *i18n.Translator
	queue     *queue.Queue
}

// New makes a mailer.
func New(t Transport, from Address, tr *i18n.Translator) *Mailer {
	return &Mailer{Transport: t, From: from, I18n: tr}
}

// jobKind is the queue job that delivers a queued message.
const jobKind = "cslug.mail"

// UseQueue lets Queue send through q (it registers the delivery job).
func (m *Mailer) UseQueue(q *queue.Queue) {
	m.queue = q
	queue.Register(q, jobKind, func(ctx context.Context, msg Message) error { return m.Send(ctx, &msg) })
}

// Render renders a templ component to HTML in locale (view.T and view.Locale use it).
func (m *Mailer) Render(ctx context.Context, locale string, body templ.Component) (string, error) {
	var buf bytes.Buffer
	if err := body.Render(view.WithLocale(ctx, m.I18n, locale), &buf); err != nil {
		return "", err
	}
	return buf.String(), nil
}

// Compose makes a message to one recipient whose HTML body is a templ component rendered in locale.
func (m *Mailer) Compose(ctx context.Context, locale string, to Address, subject string, body templ.Component) (*Message, error) {
	html, err := m.Render(ctx, locale, body)
	if err != nil {
		return nil, err
	}
	return &Message{To: []Address{to}, Subject: subject, HTML: html}, nil
}

func (m *Mailer) prepare(msg *Message) error {
	if msg.From.Email == "" {
		msg.From = m.From
	}
	if msg.Text == "" && msg.HTML != "" {
		msg.Text = HTMLToText(msg.HTML)
	}
	return msg.check()
}

// Send delivers msg now.
func (m *Mailer) Send(ctx context.Context, msg *Message) error {
	if err := m.prepare(msg); err != nil {
		return err
	}
	return m.Transport.Send(ctx, msg)
}

// Queue delivers msg from a worker (retried if the transport fails). Inside db.Tx it is sent only if the
// transaction commits.
func (m *Mailer) Queue(ctx context.Context, msg *Message, opts ...queue.Option) error {
	if m.queue == nil {
		return m.Send(ctx, msg)
	}
	if err := m.prepare(msg); err != nil {
		return err
	}
	return m.queue.Dispatch(ctx, jobKind, msg, append([]queue.Option{queue.Tries(5)}, opts...)...)
}

// Log writes messages to the log instead of sending them (development without Mailpit).
type Log struct{ Logger *slog.Logger }

func (l Log) Send(_ context.Context, m *Message) error {
	log := l.Logger
	if log == nil {
		log = slog.Default()
	}
	log.Info("mail.logged", "to", strings.Join(m.Recipients(), ", "), "subject", m.Subject, "text", m.Text)
	return nil
}

// Fake keeps messages for tests to inspect. Safe for concurrent use.
type Fake struct {
	mu   sync.Mutex
	sent []*Message
	// Err, when set, is returned by Send (to test failures).
	Err error
}

func (f *Fake) Send(_ context.Context, m *Message) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.Err != nil {
		return f.Err
	}
	cp := *m
	f.sent = append(f.sent, &cp)
	return nil
}

// Sent lists the messages sent, in order.
func (f *Fake) Sent() []*Message {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]*Message(nil), f.sent...)
}

// SentTo lists the messages sent to email (To, Cc or Bcc).
func (f *Fake) SentTo(email string) []*Message {
	var out []*Message
	for _, m := range f.Sent() {
		for _, r := range m.Recipients() {
			if strings.EqualFold(r, email) {
				out = append(out, m)
				break
			}
		}
	}
	return out
}

// Last is the last message sent to email (nil if none).
func (f *Fake) Last(email string) *Message {
	if s := f.SentTo(email); len(s) > 0 {
		return s[len(s)-1]
	}
	return nil
}

// Reset forgets the messages.
func (f *Fake) Reset() { f.mu.Lock(); f.sent = nil; f.mu.Unlock() }

// Config chooses and configures the transport, from the environment.
type Config struct {
	Mailer   string `env:"MAIL_MAILER" default:"log"` // log, smtp, mailgun (tests use a fake)
	From     string `env:"MAIL_FROM_ADDRESS" default:"hello@example.com"`
	FromName string `env:"MAIL_FROM_NAME"`

	SMTPHost       string `env:"SMTP_HOST" default:"localhost"`
	SMTPPort       int    `env:"SMTP_PORT" default:"1025"`
	SMTPUsername   string `env:"SMTP_USERNAME"`
	SMTPPassword   string `env:"SMTP_PASSWORD,secret"`
	SMTPEncryption string `env:"SMTP_ENCRYPTION"` // "", starttls or tls

	MailgunDomain     string `env:"MAILGUN_DOMAIN"`
	MailgunSendingKey string `env:"MAILGUN_SENDING_KEY,secret"`                         // a domain sending key (Mailgun > Sending > Domain settings)
	MailgunEndpoint   string `env:"MAILGUN_ENDPOINT" default:"https://api.mailgun.net"` // EU: https://api.eu.mailgun.net
}

// FromAddress is the configured sender.
func (c Config) FromAddress() Address { return Address{Name: c.FromName, Email: c.From} }

// NewTransport makes the transport the config names.
func NewTransport(c Config, log *slog.Logger) (Transport, error) {
	switch c.Mailer {
	case "", "log":
		return Log{Logger: log}, nil
	case "fake":
		return &Fake{}, nil
	case "smtp":
		return &SMTP{Host: c.SMTPHost, Port: c.SMTPPort, Username: c.SMTPUsername, Password: c.SMTPPassword, Encryption: c.SMTPEncryption}, nil
	case "mailgun":
		if c.MailgunDomain == "" || c.MailgunSendingKey == "" {
			return nil, errors.New("mail: MAILGUN_DOMAIN and MAILGUN_SENDING_KEY are required")
		}
		return &Mailgun{Domain: c.MailgunDomain, Secret: c.MailgunSendingKey, Endpoint: c.MailgunEndpoint}, nil
	}
	return nil, fmt.Errorf("mail: unknown MAIL_MAILER %q (log, smtp, mailgun)", c.Mailer)
}
