package storage

import (
	"bytes"
	"context"
	"io"
	"net/url"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/cslugdev/cslug/clock"
)

// Memory keeps files in memory (tests). Its temporary URLs are memory://path?expires=… and only tell what was asked.
type Memory struct {
	Clock clock.Clock
	mu    sync.Mutex
	files map[string]memFile
}

type memFile struct {
	data        []byte
	contentType string
}

func (m *Memory) Put(_ context.Context, p string, r io.Reader, o PutOptions) error {
	p, err := Clean(p)
	if err != nil {
		return err
	}
	b, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.files == nil {
		m.files = map[string]memFile{}
	}
	m.files[p] = memFile{b, o.ContentType}
	return nil
}

func (m *Memory) Get(_ context.Context, p string) (io.ReadCloser, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	f, ok := m.files[p]
	if !ok {
		return nil, ErrNotFound
	}
	return io.NopCloser(bytes.NewReader(f.data)), nil
}

func (m *Memory) Exists(_ context.Context, p string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, ok := m.files[p]
	return ok, nil
}

func (m *Memory) Delete(_ context.Context, p string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.files, p)
	return nil
}

func (m *Memory) TemporaryURL(_ context.Context, p string, ttl time.Duration, o URLOptions) (string, error) {
	p, err := Clean(p)
	if err != nil {
		return "", err
	}
	now := time.Now()
	if m.Clock != nil {
		now = m.Clock.Now()
	}
	q := url.Values{"expires": {strconv.FormatInt(now.Add(ttl).Unix(), 10)}}
	if o.Download != "" {
		q.Set("download", o.Download)
	}
	return "memory://" + p + "?" + q.Encode(), nil
}

// Paths lists the stored paths (tests).
func (m *Memory) Paths() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]string, 0, len(m.files))
	for p := range m.files {
		out = append(out, p)
	}
	slices.Sort(out)
	return out
}

// Config chooses and configures the disk, from the environment.
type Config struct {
	Disk        string `env:"STORAGE_DISK" default:"local"` // local or s3 (tests use memory)
	Root        string `env:"STORAGE_ROOT" default:"storage/app"`
	S3Endpoint  string `env:"S3_ENDPOINT"`
	S3Region    string `env:"S3_REGION" default:"auto"`
	S3Bucket    string `env:"S3_BUCKET"`
	S3AccessKey string `env:"S3_ACCESS_KEY_ID"`
	S3SecretKey string `env:"S3_SECRET_ACCESS_KEY,secret"`
	S3PathStyle bool   `env:"S3_PATH_STYLE"`
}

// Reset deletes every file (tests).
func (m *Memory) Reset() { m.mu.Lock(); m.files = nil; m.mu.Unlock() }
