package mail

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net"
	"net/smtp"
	"net/textproto"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

// SMTP sends through an SMTP server (Mailpit in development). One connection per message.
type SMTP struct {
	Host       string
	Port       int
	Username   string
	Password   string
	Encryption string // "": plain (STARTTLS when offered), "starttls": required, "tls": implicit TLS (port 465)
	// Timeout bounds the whole exchange (default 30s).
	Timeout time.Duration
}

func (s *SMTP) Send(ctx context.Context, m *Message) error {
	raw, err := Encode(m, time.Now())
	if err != nil {
		return err
	}
	timeout := s.Timeout
	if timeout == 0 {
		timeout = 30 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	addr := net.JoinHostPort(s.Host, strconv.Itoa(s.Port))
	tlsCfg := &tls.Config{ServerName: s.Host, MinVersion: tls.VersionTLS12}
	var conn net.Conn
	if s.Encryption == "tls" {
		conn, err = (&tls.Dialer{Config: tlsCfg}).DialContext(ctx, "tcp", addr)
	} else {
		conn, err = (&net.Dialer{}).DialContext(ctx, "tcp", addr)
	}
	if err != nil {
		return fmt.Errorf("smtp: %w", err)
	}
	if dl, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(dl)
	}
	c, err := smtp.NewClient(conn, s.Host)
	if err != nil {
		conn.Close()
		return fmt.Errorf("smtp: %w", err)
	}
	defer c.Close()
	if s.Encryption != "tls" {
		if ok, _ := c.Extension("STARTTLS"); ok {
			if err := c.StartTLS(tlsCfg); err != nil {
				return fmt.Errorf("smtp: starttls: %w", err)
			}
		} else if s.Encryption == "starttls" {
			return errors.New("smtp: the server does not offer STARTTLS")
		}
	}
	if s.Username != "" {
		if err := c.Auth(smtp.PlainAuth("", s.Username, s.Password, s.Host)); err != nil {
			return fmt.Errorf("smtp: auth: %w", err)
		}
	}
	if err := c.Mail(m.From.Email); err != nil {
		return fmt.Errorf("smtp: %w", err)
	}
	for _, r := range m.Recipients() {
		if err := c.Rcpt(r); err != nil {
			return fmt.Errorf("smtp: %s: %w", r, err)
		}
	}
	w, err := c.Data()
	if err != nil {
		return fmt.Errorf("smtp: %w", err)
	}
	if _, err := w.Write(raw); err != nil {
		return fmt.Errorf("smtp: %w", err)
	}
	if err := w.Close(); err != nil {
		return fmt.Errorf("smtp: %w", err)
	}
	return c.Quit()
}

// Encode writes m as a MIME message (RFC 5322): text and HTML as alternatives, attachments around them. Bcc is not
// written.
func Encode(m *Message, now time.Time) ([]byte, error) {
	var buf bytes.Buffer
	h := func(k, v string) {
		if v != "" {
			buf.WriteString(k + ": " + v + "\r\n")
		}
	}
	list := func(as []Address) string {
		parts := make([]string, len(as))
		for i, a := range as {
			parts[i] = a.String()
		}
		return strings.Join(parts, ", ")
	}
	id := make([]byte, 12)
	_, _ = rand.Read(id)
	domain := "localhost"
	if i := strings.LastIndexByte(m.From.Email, '@'); i >= 0 {
		domain = m.From.Email[i+1:]
	}
	h("From", m.From.String())
	h("To", list(m.To))
	h("Cc", list(m.Cc))
	h("Reply-To", list(m.ReplyTo))
	h("Subject", mime.QEncoding.Encode("utf-8", m.Subject))
	h("Date", now.Format(time.RFC1123Z))
	h("Message-ID", "<"+hex.EncodeToString(id)+"@"+domain+">")
	h("MIME-Version", "1.0")
	keys := make([]string, 0, len(m.Headers))
	for k := range m.Headers {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		if strings.ContainsAny(k+m.Headers[k], "\r\n") {
			return nil, errors.New("mail: line break in a header")
		}
		h(textproto.CanonicalMIMEHeaderKey(k), mime.QEncoding.Encode("utf-8", m.Headers[k]))
	}

	mixed := multipart.NewWriter(&buf)
	if len(m.Attachments) > 0 {
		h("Content-Type", `multipart/mixed; boundary="`+mixed.Boundary()+`"`)
		buf.WriteString("\r\n")
		alt := multipart.NewWriter(nil)
		part, _ := mixed.CreatePart(textproto.MIMEHeader{"Content-Type": {`multipart/alternative; boundary="` + alt.Boundary() + `"`}})
		writeAlternative(part, alt.Boundary(), m)
		for _, a := range m.Attachments {
			hdr := textproto.MIMEHeader{}
			hdr.Set("Content-Type", contentType(a))
			hdr.Set("Content-Transfer-Encoding", "base64")
			hdr.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": a.Name}))
			p, _ := mixed.CreatePart(hdr)
			enc := base64.StdEncoding.EncodeToString(a.Data)
			for len(enc) > 76 {
				p.Write([]byte(enc[:76] + "\r\n"))
				enc = enc[76:]
			}
			p.Write([]byte(enc + "\r\n"))
		}
		mixed.Close()
		return buf.Bytes(), nil
	}
	alt := multipart.NewWriter(nil)
	h("Content-Type", `multipart/alternative; boundary="`+alt.Boundary()+`"`)
	buf.WriteString("\r\n")
	writeAlternative(&buf, alt.Boundary(), m)
	return buf.Bytes(), nil
}

type writer interface{ Write([]byte) (int, error) }

func writeAlternative(w writer, boundary string, m *Message) {
	alt := multipart.NewWriter(w)
	_ = alt.SetBoundary(boundary)
	for _, body := range []struct{ ct, s string }{{"text/plain; charset=utf-8", m.Text}, {"text/html; charset=utf-8", m.HTML}} {
		if body.s == "" {
			continue
		}
		p, _ := alt.CreatePart(textproto.MIMEHeader{"Content-Type": {body.ct}, "Content-Transfer-Encoding": {"quoted-printable"}})
		qp := quotedprintable.NewWriter(p)
		qp.Write([]byte(body.s))
		qp.Close()
	}
	alt.Close()
}

func contentType(a Attachment) string {
	if a.ContentType != "" {
		return a.ContentType
	}
	if t := mime.TypeByExtension(filepath.Ext(a.Name)); t != "" {
		return t
	}
	return "application/octet-stream"
}
