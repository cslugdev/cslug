package storage

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/cslugdev/cslug/clock"
	"github.com/cslugdev/cslug/crypt"
)

// Local keeps files in a folder. Its temporary URLs are signed with the app's key and served by Handler, mounted at
// Prefix on every host.
type Local struct {
	Root   string
	Prefix string // URL path the handler is mounted at (default "/_storage")
	Crypt  *crypt.Crypter
	Clock  clock.Clock
}

func (l *Local) file(p string) (string, error) {
	p, err := Clean(p)
	if err != nil {
		return "", err
	}
	return filepath.Join(l.Root, filepath.FromSlash(p)), nil
}

// Put writes the file atomically (a temporary file renamed into place).
func (l *Local) Put(_ context.Context, p string, r io.Reader, _ PutOptions) error {
	full, err := l.file(p)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(full), 0o750); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(full), ".upload-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := io.Copy(tmp, r); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), full)
}

func (l *Local) Get(_ context.Context, p string) (io.ReadCloser, error) {
	full, err := l.file(p)
	if err != nil {
		return nil, err
	}
	f, err := os.Open(full)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, ErrNotFound
	}
	return f, err
}

func (l *Local) Exists(_ context.Context, p string) (bool, error) {
	full, err := l.file(p)
	if err != nil {
		return false, err
	}
	st, err := os.Stat(full)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return err == nil && !st.IsDir(), err
}

func (l *Local) Delete(_ context.Context, p string) error {
	full, err := l.file(p)
	if err != nil {
		return err
	}
	if err := os.Remove(full); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

func (l *Local) prefix() string {
	if l.Prefix == "" {
		return "/_storage"
	}
	return strings.TrimSuffix(l.Prefix, "/")
}

// TemporaryURL is a signed path on the app ("/_storage/…?expires=…&signature=…"): it works on any of the app's
// hosts; prefix it with one for an absolute URL (in mail).
func (l *Local) TemporaryURL(_ context.Context, p string, ttl time.Duration, o URLOptions) (string, error) {
	p, err := Clean(p)
	if err != nil {
		return "", err
	}
	u := l.prefix() + "/" + (&url.URL{Path: p}).EscapedPath()
	if o.Download != "" {
		u += "?download=" + url.QueryEscape(o.Download)
	}
	return l.Crypt.SignURL(u, l.Clock.Now().Add(ttl)), nil
}

// Handler serves files named by valid temporary URLs (403 otherwise).
func (l *Local) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := l.Crypt.VerifyURL(r.URL, l.Clock.Now()); err != nil {
			http.Error(w, "Forbidden", http.StatusForbidden)
			return
		}
		p := strings.TrimPrefix(r.URL.Path, l.prefix()+"/")
		full, err := l.file(p)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		f, err := os.Open(full)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		defer f.Close()
		st, err := f.Stat()
		if err != nil || st.IsDir() {
			http.NotFound(w, r)
			return
		}
		h := w.Header()
		h.Set("Cache-Control", "private, no-store")
		ct := mime.TypeByExtension(path.Ext(p))
		if ct == "" {
			ct = "application/octet-stream"
		}
		h.Set("Content-Type", ct)
		name := r.URL.Query().Get("download")
		if name == "" && !Inline(ct) {
			name = path.Base(p) // HTML, SVG… on the app's origin could run scripts: download them instead
		}
		if name != "" {
			h.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
		}
		http.ServeContent(w, r, "", st.ModTime(), f)
	})
}

// Inline reports whether a content type is safe to show in the browser on the app's origin: images (not SVG), PDF,
// plain text, audio and video.
func Inline(contentType string) bool {
	ct, _, _ := mime.ParseMediaType(contentType)
	switch {
	case ct == "image/svg+xml":
		return false
	case strings.HasPrefix(ct, "image/"), strings.HasPrefix(ct, "audio/"), strings.HasPrefix(ct, "video/"):
		return true
	}
	return ct == "application/pdf" || ct == "text/plain"
}
