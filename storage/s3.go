package storage

import (
	"bytes"
	"cmp"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/cslugdev/cslug/clock"
)

// S3 keeps files in an S3-compatible bucket, signing requests itself (AWS Signature Version 4): no SDK.
type S3 struct {
	Endpoint  string // https://s3.eu-west-1.amazonaws.com, https://<account>.r2.cloudflarestorage.com, …
	Region    string // "auto" where the service has none
	Bucket    string
	AccessKey string
	SecretKey string
	// PathStyle puts the bucket in the path (endpoint/bucket/key) rather than the host (bucket.endpoint/key).
	PathStyle bool
	// MaxPut caps a file's size (Put reads it into memory to sign it; default 64 MB).
	MaxPut int64
	Client *http.Client // default: 60s timeout
	Clock  clock.Clock
}

// objectURL is the object's URL (escaped).
func (s *S3) objectURL(key string) (*url.URL, error) {
	key, err := Clean(key)
	if err != nil {
		return nil, err
	}
	u, err := url.Parse(strings.TrimSuffix(s.Endpoint, "/"))
	if err != nil || u.Host == "" {
		return nil, fmt.Errorf("storage: bad S3 endpoint %q", s.Endpoint)
	}
	p := "/" + key
	if s.PathStyle {
		p = "/" + s.Bucket + p
	} else {
		u.Host = s.Bucket + "." + u.Host
	}
	u.Path = p
	u.RawPath = awsEscapePath(p)
	return u, nil
}

func (s *S3) now() time.Time {
	if s.Clock == nil {
		return time.Now()
	}
	return s.Clock.Now()
}

func (s *S3) do(ctx context.Context, method, key string, body []byte, header http.Header) (*http.Response, error) {
	u, err := s.objectURL(key)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, method, u.String(), bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.ContentLength = int64(len(body))
	if body == nil {
		req.Body = http.NoBody
	}
	for k, v := range header {
		req.Header[k] = v
	}
	sum := sha256.Sum256(body)
	s.sign(req, hex.EncodeToString(sum[:]), s.now())
	client := s.Client
	if client == nil {
		client = &http.Client{Timeout: 60 * time.Second}
	}
	return client.Do(req)
}

func s3Error(res *http.Response, op, key string) error {
	msg, _ := io.ReadAll(io.LimitReader(res.Body, 1024))
	return fmt.Errorf("storage: s3 %s %s: %s: %s", op, key, res.Status, strings.TrimSpace(string(msg)))
}

func (s *S3) Put(ctx context.Context, key string, r io.Reader, o PutOptions) error {
	limit := cmp.Or(s.MaxPut, 64<<20)
	body, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return err
	}
	if int64(len(body)) > limit {
		return fmt.Errorf("storage: %s is larger than %d bytes", key, limit)
	}
	ct := o.ContentType
	if ct == "" {
		ct = cmp.Or(mime.TypeByExtension(path.Ext(key)), "application/octet-stream")
	}
	res, err := s.do(ctx, "PUT", key, body, http.Header{"Content-Type": {ct}})
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode >= 300 {
		return s3Error(res, "put", key)
	}
	return nil
}

func (s *S3) Get(ctx context.Context, key string) (io.ReadCloser, error) {
	res, err := s.do(ctx, "GET", key, nil, nil)
	if err != nil {
		return nil, err
	}
	if res.StatusCode == http.StatusNotFound {
		res.Body.Close()
		return nil, ErrNotFound
	}
	if res.StatusCode >= 300 {
		defer res.Body.Close()
		return nil, s3Error(res, "get", key)
	}
	return res.Body, nil
}

func (s *S3) Exists(ctx context.Context, key string) (bool, error) {
	res, err := s.do(ctx, "HEAD", key, nil, nil)
	if err != nil {
		return false, err
	}
	defer res.Body.Close()
	switch {
	case res.StatusCode == http.StatusNotFound:
		return false, nil
	case res.StatusCode >= 300:
		return false, s3Error(res, "head", key)
	}
	return true, nil
}

func (s *S3) Delete(ctx context.Context, key string) error {
	res, err := s.do(ctx, "DELETE", key, nil, nil)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode >= 300 && res.StatusCode != http.StatusNotFound {
		return s3Error(res, "delete", key)
	}
	return nil
}

// TemporaryURL is a presigned GET URL (at most 7 days, S3's limit).
func (s *S3) TemporaryURL(_ context.Context, key string, ttl time.Duration, o URLOptions) (string, error) {
	u, err := s.objectURL(key)
	if err != nil {
		return "", err
	}
	q := url.Values{}
	if o.Download != "" {
		q.Set("response-content-disposition", mime.FormatMediaType("attachment", map[string]string{"filename": o.Download}))
	}
	return s.presign("GET", u, q, ttl, s.now()), nil
}

const (
	amzDateFormat = "20060102T150405Z"
	unsigned      = "UNSIGNED-PAYLOAD"
)

func (s *S3) scope(t time.Time) string {
	return t.Format("20060102") + "/" + s.Region + "/s3/aws4_request"
}

func (s *S3) signingKey(t time.Time) []byte {
	k := hmacSHA256([]byte("AWS4"+s.SecretKey), t.Format("20060102"))
	k = hmacSHA256(k, s.Region)
	k = hmacSHA256(k, "s3")
	return hmacSHA256(k, "aws4_request")
}

// sign adds the Authorization header (SigV4), signing host, content-type, range and the x-amz-* headers.
func (s *S3) sign(req *http.Request, payloadHash string, now time.Time) {
	now = now.UTC()
	req.Header.Set("X-Amz-Date", now.Format(amzDateFormat))
	req.Header.Set("X-Amz-Content-Sha256", payloadHash)
	headers := map[string]string{"host": req.URL.Host}
	for k, v := range req.Header {
		lk := strings.ToLower(k)
		if lk == "content-type" || lk == "range" || strings.HasPrefix(lk, "x-amz-") {
			headers[lk] = strings.TrimSpace(strings.Join(v, ","))
		}
	}
	names := make([]string, 0, len(headers))
	for k := range headers {
		names = append(names, k)
	}
	slices.Sort(names)
	var canonHeaders strings.Builder
	for _, k := range names {
		canonHeaders.WriteString(k + ":" + headers[k] + "\n")
	}
	signed := strings.Join(names, ";")
	creq := strings.Join([]string{req.Method, req.URL.EscapedPath(), awsQuery(req.URL.Query()), canonHeaders.String(), signed, payloadHash}, "\n")
	sig := s.signature(creq, now)
	req.Header.Set("Authorization", fmt.Sprintf("AWS4-HMAC-SHA256 Credential=%s/%s, SignedHeaders=%s, Signature=%s", s.AccessKey, s.scope(now), signed, sig))
}

// presign makes a query-signed URL.
func (s *S3) presign(method string, u *url.URL, q url.Values, ttl time.Duration, now time.Time) string {
	now = now.UTC()
	secs := int(ttl.Seconds())
	secs = min(max(secs, 1), 7*24*3600)
	q.Set("X-Amz-Algorithm", "AWS4-HMAC-SHA256")
	q.Set("X-Amz-Credential", s.AccessKey+"/"+s.scope(now))
	q.Set("X-Amz-Date", now.Format(amzDateFormat))
	q.Set("X-Amz-Expires", strconv.Itoa(secs))
	q.Set("X-Amz-SignedHeaders", "host")
	creq := strings.Join([]string{method, u.EscapedPath(), awsQuery(q), "host:" + u.Host + "\n", "host", unsigned}, "\n")
	q.Set("X-Amz-Signature", s.signature(creq, now))
	out := *u
	out.RawQuery = awsQuery(q)
	return out.String()
}

func (s *S3) signature(canonicalRequest string, now time.Time) string {
	sum := sha256.Sum256([]byte(canonicalRequest))
	toSign := "AWS4-HMAC-SHA256\n" + now.Format(amzDateFormat) + "\n" + s.scope(now) + "\n" + hex.EncodeToString(sum[:])
	return hex.EncodeToString(hmacSHA256(s.signingKey(now), toSign))
}

func hmacSHA256(key []byte, msg string) []byte {
	m := hmac.New(sha256.New, key)
	m.Write([]byte(msg))
	return m.Sum(nil)
}

// awsEscape is SigV4's URI encoding: everything but A-Z a-z 0-9 - _ . ~ is %XX.
func awsEscape(s string, keepSlash bool) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case 'A' <= c && c <= 'Z', 'a' <= c && c <= 'z', '0' <= c && c <= '9', c == '-', c == '_', c == '.', c == '~':
			b.WriteByte(c)
		case c == '/' && keepSlash:
			b.WriteByte(c)
		default:
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

func awsEscapePath(p string) string { return awsEscape(p, true) }

// awsQuery is the canonical query string: keys sorted, keys and values encoded.
func awsQuery(q url.Values) string {
	keys := make([]string, 0, len(q))
	for k := range q {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	var parts []string
	for _, k := range keys {
		vals := slices.Clone(q[k])
		slices.Sort(vals)
		for _, v := range vals {
			parts = append(parts, awsEscape(k, false)+"="+awsEscape(v, false))
		}
	}
	return strings.Join(parts, "&")
}
