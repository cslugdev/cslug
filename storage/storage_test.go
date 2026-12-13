package storage

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cslugdev/cslug/clock"
	"github.com/cslugdev/cslug/crypt"
)

func TestClean(t *testing.T) {
	for _, bad := range []string{"", "/etc/passwd", "../x", "a/../../x", "a//b", "a/./b", `a\b`, "a/"} {
		if _, err := Clean(bad); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
	if p, err := Clean("providers/42/licence.pdf"); err != nil || p != "providers/42/licence.pdf" {
		t.Fatal(p, err)
	}
}

// AWS's documented examples (Signature Version 4 for S3): a presigned URL, and a GET signed in headers.
var (
	exampleTime = time.Date(2013, 5, 24, 0, 0, 0, 0, time.UTC)
	example     = &S3{Endpoint: "https://s3.amazonaws.com", Region: "us-east-1", Bucket: "examplebucket",
		AccessKey: "AKIAIOSFODNN7EXAMPLE", SecretKey: "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY"}
)

func TestSigV4PresignVector(t *testing.T) {
	u, _ := example.objectURL("test.txt")
	got := example.presign("GET", u, url.Values{}, 86400*time.Second, exampleTime)
	want := "https://examplebucket.s3.amazonaws.com/test.txt?X-Amz-Algorithm=AWS4-HMAC-SHA256" +
		"&X-Amz-Credential=AKIAIOSFODNN7EXAMPLE%2F20130524%2Fus-east-1%2Fs3%2Faws4_request&X-Amz-Date=20130524T000000Z" +
		"&X-Amz-Expires=86400&X-Amz-Signature=aeeed9bbccd4d02ee5c0109b86d86835f995330da4c265957d157751f604d404&X-Amz-SignedHeaders=host"
	if got != want {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}
}

func TestSigV4HeaderVector(t *testing.T) {
	req, _ := http.NewRequest("GET", "https://examplebucket.s3.amazonaws.com/test.txt", nil)
	req.Header.Set("Range", "bytes=0-9")
	example.sign(req, "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855", exampleTime)
	want := "AWS4-HMAC-SHA256 Credential=AKIAIOSFODNN7EXAMPLE/20130524/us-east-1/s3/aws4_request, " +
		"SignedHeaders=host;range;x-amz-content-sha256;x-amz-date, Signature=f0e8bdb87c964420e857bd35b5d6ed310bd44f0170aba48dd91039c6036bdb41"
	if got := req.Header.Get("Authorization"); got != want {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}
}

// fakeS3 is a bucket that checks requests are signed and routed path-style.
func fakeS3(t *testing.T) *httptest.Server {
	var mu sync.Mutex
	objects := map[string][]byte{}
	types := map[string]string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.Header.Get("Authorization"), "AWS4-HMAC-SHA256 Credential=key/") || r.Header.Get("X-Amz-Content-Sha256") == "" {
			http.Error(w, "unsigned", 403)
			return
		}
		key, ok := strings.CutPrefix(r.URL.Path, "/docs/")
		if !ok {
			http.Error(w, "no bucket", 404)
			return
		}
		mu.Lock()
		defer mu.Unlock()
		switch r.Method {
		case "PUT":
			b, _ := io.ReadAll(r.Body)
			objects[key], types[key] = b, r.Header.Get("Content-Type")
		case "GET", "HEAD":
			b, ok := objects[key]
			if !ok {
				http.Error(w, "<Error><Code>NoSuchKey</Code></Error>", 404)
				return
			}
			w.Header().Set("Content-Type", types[key])
			w.Write(b)
		case "DELETE":
			delete(objects, key)
			w.WriteHeader(204)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestS3AgainstAFakeBucket(t *testing.T) {
	srv := fakeS3(t)
	s := &S3{Endpoint: srv.URL, Region: "auto", Bucket: "docs", AccessKey: "key", SecretKey: "secret", PathStyle: true,
		Clock: clock.NewFake(exampleTime)}
	exercise(t, s)
	link, _ := s.TemporaryURL(context.Background(), "a b/ü.pdf", 10*time.Minute, URLOptions{Download: "licence.pdf"})
	if !strings.HasPrefix(link, srv.URL+"/docs/a%20b/%C3%BC.pdf?") || !strings.Contains(link, "X-Amz-Expires=600") ||
		!strings.Contains(link, "response-content-disposition=attachment%3B%20filename%3Dlicence.pdf") {
		t.Fatal(link)
	}
}

func exercise(t *testing.T, d Disk) {
	t.Helper()
	ctx := context.Background()
	if err := PutBytes(ctx, d, "providers/42/licence.pdf", []byte("%PDF"), PutOptions{}); err != nil {
		t.Fatal(err)
	}
	if b, err := ReadAll(ctx, d, "providers/42/licence.pdf"); err != nil || string(b) != "%PDF" {
		t.Fatal(string(b), err)
	}
	if ok, err := d.Exists(ctx, "providers/42/licence.pdf"); !ok || err != nil {
		t.Fatal("Exists:", ok, err)
	}
	if ok, _ := d.Exists(ctx, "providers/42/other.pdf"); ok {
		t.Fatal("a missing file exists")
	}
	if _, err := d.Get(ctx, "providers/42/other.pdf"); !errors.Is(err, ErrNotFound) {
		t.Fatal("Get missing:", err)
	}
	if err := d.Delete(ctx, "providers/42/licence.pdf"); err != nil {
		t.Fatal(err)
	}
	if err := d.Delete(ctx, "providers/42/licence.pdf"); err != nil {
		t.Fatal("deleting a missing file:", err)
	}
	if ok, _ := d.Exists(ctx, "providers/42/licence.pdf"); ok {
		t.Fatal("deleted file still exists")
	}
	if err := PutBytes(ctx, d, "../escape", []byte("x"), PutOptions{}); err == nil {
		t.Fatal("a path outside the disk was accepted")
	}
}

func TestMemory(t *testing.T) { exercise(t, &Memory{}) }

func TestLocalAndItsSignedURLs(t *testing.T) {
	clk := clock.NewFake(exampleTime)
	l := &Local{Root: t.TempDir(), Crypt: crypt.MustNew("a-key-that-is-at-least-32-characters-long"), Clock: clk}
	exercise(t, l)
	ctx := context.Background()
	PutBytes(ctx, l, "docs/licence.pdf", []byte("%PDF-1.4"), PutOptions{})
	PutBytes(ctx, l, "docs/evil.html", []byte("<script>alert(1)</script>"), PutOptions{})
	h := l.Handler()
	get := func(u string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", u, nil))
		return w
	}
	link, _ := l.TemporaryURL(ctx, "docs/licence.pdf", 10*time.Minute, URLOptions{})
	if w := get(link); w.Code != 200 || w.Body.String() != "%PDF-1.4" || w.Header().Get("Content-Type") != "application/pdf" || w.Header().Get("Content-Disposition") != "" {
		t.Fatal(link, w.Code, w.Header())
	}
	evil, _ := l.TemporaryURL(ctx, "docs/evil.html", time.Minute, URLOptions{})
	if w := get(evil); w.Header().Get("Content-Disposition") != "attachment; filename=evil.html" {
		t.Fatal("HTML served inline:", w.Header())
	}
	named, _ := l.TemporaryURL(ctx, "docs/licence.pdf", time.Minute, URLOptions{Download: "Licence 2027.pdf"})
	if w := get(named); w.Header().Get("Content-Disposition") != `attachment; filename="Licence 2027.pdf"` {
		t.Fatal(w.Header())
	}
	if w := get(strings.Replace(link, "licence.pdf", "evil.html", 1)); w.Code != 403 {
		t.Fatal("another file with the same signature:", w.Code)
	}
	if w := get("/_storage/docs/licence.pdf"); w.Code != 403 {
		t.Fatal("unsigned:", w.Code)
	}
	clk.Advance(10 * time.Minute)
	if w := get(link); w.Code != 403 {
		t.Fatal("expired:", w.Code)
	}
}
