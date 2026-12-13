package mail

import (
	"bytes"
	"cmp"
	"context"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"strings"
	"time"
)

// Mailgun sends through Mailgun's HTTP API (no SMTP connection to keep open).
type Mailgun struct {
	Domain   string
	Secret   string
	Endpoint string       // https://api.mailgun.net (EU: https://api.eu.mailgun.net)
	Client   *http.Client // default: 30s timeout
}

func (g *Mailgun) Send(ctx context.Context, m *Message) error {
	var body bytes.Buffer
	w := multipart.NewWriter(&body)
	field := func(k, v string) {
		if v != "" {
			_ = w.WriteField(k, v)
		}
	}
	field("from", m.From.String())
	for _, list := range []struct {
		name  string
		addrs []Address
	}{{"to", m.To}, {"cc", m.Cc}, {"bcc", m.Bcc}} {
		for _, a := range list.addrs {
			field(list.name, a.String())
		}
	}
	field("subject", m.Subject)
	field("text", m.Text)
	field("html", m.HTML)
	if len(m.ReplyTo) > 0 {
		parts := make([]string, len(m.ReplyTo))
		for i, a := range m.ReplyTo {
			parts[i] = a.String()
		}
		field("h:Reply-To", strings.Join(parts, ", "))
	}
	for k, v := range m.Headers {
		field("h:"+k, v)
	}
	for _, t := range m.Tags {
		field("o:tag", t)
	}
	for _, a := range m.Attachments {
		h := textproto.MIMEHeader{}
		h.Set("Content-Disposition", fmt.Sprintf(`form-data; name="attachment"; filename=%q`, a.Name))
		h.Set("Content-Type", contentType(a))
		part, err := w.CreatePart(h)
		if err != nil {
			return err
		}
		if _, err := part.Write(a.Data); err != nil {
			return err
		}
	}
	if err := w.Close(); err != nil {
		return err
	}
	endpoint := strings.TrimSuffix(cmp.Or(g.Endpoint, "https://api.mailgun.net"), "/")
	req, err := http.NewRequestWithContext(ctx, "POST", endpoint+"/v3/"+g.Domain+"/messages", &body)
	if err != nil {
		return err
	}
	req.SetBasicAuth("api", g.Secret)
	req.Header.Set("Content-Type", w.FormDataContentType())
	client := g.Client
	if client == nil {
		client = &http.Client{Timeout: 30 * time.Second}
	}
	res, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("mailgun: %w", err)
	}
	defer res.Body.Close()
	if res.StatusCode >= 300 {
		msg, _ := io.ReadAll(io.LimitReader(res.Body, 2048))
		return fmt.Errorf("mailgun: %s: %s", res.Status, strings.TrimSpace(string(msg)))
	}
	_, _ = io.Copy(io.Discard, res.Body)
	return nil
}
