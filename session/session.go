// Package session keeps per-visitor data between requests: an opaque cookie names a row in a store (Postgres in
// production), whose key is the SHA-256 of the cookie value, so a database dump holds no usable session.
//
// A session is loaded lazily, written only when changed (or to push its idle expiry forward), and flash values last
// exactly one following request.
package session

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"sync"
	"time"
)

// Store persists sessions. Keys are already hashed.
type Store interface {
	Load(ctx context.Context, key string) (data []byte, expiresAt time.Time, found bool, err error)
	Save(ctx context.Context, key string, data []byte, expiresAt time.Time) error
	Delete(ctx context.Context, key string) error
}

// Config tunes the cookie and lifetimes.
type Config struct {
	Cookie   string        // cookie name ("session")
	Idle     time.Duration // expires after this long without a request (default 2h)
	Absolute time.Duration // and at most this long after it was created (default 7 days)
	Secure   bool          // Secure cookie (true behind HTTPS)
	SameSite http.SameSite // default Lax
	Path     string        // default "/"
}

// Manager reads and writes sessions for requests.
type Manager struct {
	cfg   Config
	store Store
	now   func() time.Time
}

// NewManager makes a manager. now is the clock (time.Now when nil).
func NewManager(store Store, cfg Config, now func() time.Time) *Manager {
	if cfg.Cookie == "" {
		cfg.Cookie = "session"
	}
	if cfg.Idle == 0 {
		cfg.Idle = 2 * time.Hour
	}
	if cfg.Absolute == 0 {
		cfg.Absolute = 7 * 24 * time.Hour
	}
	if cfg.SameSite == 0 {
		cfg.SameSite = http.SameSiteLaxMode
	}
	if cfg.Path == "" {
		cfg.Path = "/"
	}
	if now == nil {
		now = time.Now
	}
	return &Manager{cfg: cfg, store: store, now: now}
}

// Session is one visitor's data for one request. Safe for concurrent use.
type Session struct {
	m       *Manager
	r       *http.Request
	mu      sync.Mutex
	loaded  bool
	token   string // the cookie value ("" when none yet)
	old     string // a token replaced by Regenerate or Destroy, to delete
	values  map[string]json.RawMessage
	flashIn map[string]json.RawMessage // flashed by the previous request
	created time.Time
	expires time.Time
	dirty   bool
	cleared bool // destroyed: delete the cookie
	err     error
}

type stored struct {
	Values  map[string]json.RawMessage `json:"v"`
	Flash   map[string]json.RawMessage `json:"f,omitempty"`
	Created time.Time                  `json:"c"`
}

// Start begins a request's session (nothing is read yet).
func (m *Manager) Start(r *http.Request) *Session { return &Session{m: m, r: r} }

func hashKey(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func newToken() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

func (s *Session) load() {
	if s.loaded {
		return
	}
	s.loaded = true
	s.values = map[string]json.RawMessage{}
	s.flashIn = map[string]json.RawMessage{}
	c, err := s.r.Cookie(s.m.cfg.Cookie)
	if err != nil || len(c.Value) < 40 {
		return
	}
	data, expires, found, err := s.m.store.Load(s.r.Context(), hashKey(c.Value))
	if err != nil {
		s.err = err
		return
	}
	now := s.m.now()
	if !found || !expires.After(now) {
		return
	}
	var st stored
	if json.Unmarshal(data, &st) != nil {
		return
	}
	if st.Created.Add(s.m.cfg.Absolute).Before(now) {
		s.old = c.Value
		s.dirty = true
		return
	}
	s.token, s.created, s.expires = c.Value, st.Created, expires
	if st.Values != nil {
		s.values = st.Values
	}
	if len(st.Flash) > 0 {
		s.flashIn = st.Flash
		s.dirty = true // the flash is used up: save without it
	}
}

// Err is the store's error, if loading failed.
func (s *Session) Err() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.load()
	return s.err
}

// ID identifies the session (a hash of the cookie value; "" while there is no session).
func (s *Session) ID() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.load()
	if s.token == "" {
		return ""
	}
	return hashKey(s.token)[:16]
}

// Get decodes the value under key into dst; false when absent.
func (s *Session) Get(key string, dst any) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.load()
	raw, ok := s.values[key]
	if !ok {
		raw, ok = s.flashIn[key]
	}
	return ok && json.Unmarshal(raw, dst) == nil
}

// String is the string under key ("" when absent).
func (s *Session) String(key string) string {
	var v string
	s.Get(key, &v)
	return v
}

// Has reports whether key is set (or flashed by the previous request).
func (s *Session) Has(key string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.load()
	_, ok := s.values[key]
	if !ok {
		_, ok = s.flashIn[key]
	}
	return ok
}

// Put sets key.
func (s *Session) Put(key string, v any) {
	raw, err := json.Marshal(v)
	if err != nil {
		panic("session: cannot encode " + key + ": " + err.Error())
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.load()
	s.values[key] = raw
	s.dirty = true
}

// Delete removes key.
func (s *Session) Delete(key string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.load()
	if _, ok := s.values[key]; ok {
		delete(s.values, key)
		s.dirty = true
	}
}

// Pull returns the value under key and removes it.
func (s *Session) Pull(key string, dst any) bool {
	ok := s.Get(key, dst)
	s.Delete(key)
	return ok
}

const flashOut = "_flash"

// Flash keeps v under key for the next request only (read it there with Get or Flashed).
func (s *Session) Flash(key string, v any) {
	raw, err := json.Marshal(v)
	if err != nil {
		panic("session: cannot encode " + key + ": " + err.Error())
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.load()
	out := map[string]json.RawMessage{}
	if prev, ok := s.values[flashOut]; ok {
		_ = json.Unmarshal(prev, &out)
	}
	out[key] = raw
	enc, _ := json.Marshal(out)
	s.values[flashOut] = enc
	s.dirty = true
}

// Flashed decodes what the previous request flashed under key.
func (s *Session) Flashed(key string, dst any) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.load()
	raw, ok := s.flashIn[key]
	return ok && json.Unmarshal(raw, dst) == nil
}

// Reflash keeps this request's flashed values for one more request.
func (s *Session) Reflash() {
	s.mu.Lock()
	in := s.flashIn
	s.mu.Unlock()
	for k, v := range in {
		s.Flash(k, v)
	}
}

// Regenerate gives the session a new cookie value, keeping its data: call it on sign-in and sign-out (fixation).
func (s *Session) Regenerate() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.load()
	if s.token != "" {
		s.old = s.token
	}
	s.token = ""
	s.created = time.Time{}
	s.dirty = true
}

// Destroy empties the session and removes it.
func (s *Session) Destroy() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.load()
	if s.token != "" {
		s.old = s.token
	}
	s.token = ""
	s.values = map[string]json.RawMessage{}
	s.flashIn = map[string]json.RawMessage{}
	s.cleared = true
	s.dirty = false
}

// Commit writes the session if needed and sets (or clears) the cookie on w. Call it before the response is written.
func (s *Session) Commit(w http.ResponseWriter) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.loaded {
		return nil
	}
	ctx := context.WithoutCancel(s.r.Context())
	if s.old != "" {
		if err := s.m.store.Delete(ctx, hashKey(s.old)); err != nil {
			return err
		}
		s.old = ""
	}
	now := s.m.now()
	// a session is extended (written again) when a quarter of its idle time has passed
	stale := s.token != "" && s.expires.Sub(now) < s.m.cfg.Idle*3/4
	if s.cleared && !s.dirty {
		s.cookie(w, "", -1)
		return nil
	}
	if !s.dirty && !stale {
		return nil
	}
	values := map[string]json.RawMessage{}
	var flash map[string]json.RawMessage
	for k, v := range s.values {
		if k == flashOut {
			_ = json.Unmarshal(v, &flash)
			continue
		}
		values[k] = v
	}
	if s.token == "" {
		if len(values) == 0 && len(flash) == 0 {
			return nil // nothing worth a session
		}
		s.token = newToken()
		s.created = now
	}
	data, err := json.Marshal(stored{Values: values, Flash: flash, Created: s.created})
	if err != nil {
		return err
	}
	s.expires = now.Add(s.m.cfg.Idle)
	if hard := s.created.Add(s.m.cfg.Absolute); s.expires.After(hard) {
		s.expires = hard
	}
	if err := s.m.store.Save(ctx, hashKey(s.token), data, s.expires); err != nil {
		return err
	}
	s.values = values
	if flash != nil {
		enc, _ := json.Marshal(flash)
		s.values[flashOut] = enc
	}
	s.dirty = false
	s.cookie(w, s.token, 0)
	return nil
}

func (s *Session) cookie(w http.ResponseWriter, value string, maxAge int) {
	http.SetCookie(w, &http.Cookie{
		Name:     s.m.cfg.Cookie,
		Value:    value,
		Path:     s.m.cfg.Path,
		MaxAge:   maxAge, // 0: a browser-session cookie; the server enforces expiry
		HttpOnly: true,
		Secure:   s.m.cfg.Secure,
		SameSite: s.m.cfg.SameSite,
	})
}

// ErrNoSession is returned by From when the middleware did not run.
var ErrNoSession = errors.New("session: no session in this request")

type ctxKey struct{}

// With puts s in ctx.
func With(ctx context.Context, s *Session) context.Context {
	return context.WithValue(ctx, ctxKey{}, s)
}

// From returns the request's session (nil if none).
func From(ctx context.Context) *Session { s, _ := ctx.Value(ctxKey{}).(*Session); return s }

// Peek reads the session named by a cookie value straight from a store, without a request: its values and what it
// flashed for the next request (tests).
func Peek(ctx context.Context, store Store, cookieValue string) (values, flash map[string]json.RawMessage, err error) {
	data, _, found, err := store.Load(ctx, hashKey(cookieValue))
	if err != nil || !found {
		return nil, nil, err
	}
	var st stored
	if err := json.Unmarshal(data, &st); err != nil {
		return nil, nil, err
	}
	return st.Values, st.Flash, nil
}

// Create stores a new session holding values and returns its cookie (tests sign a browser in with it).
func (m *Manager) Create(ctx context.Context, values map[string]any) (*http.Cookie, error) {
	enc := map[string]json.RawMessage{}
	for k, v := range values {
		raw, err := json.Marshal(v)
		if err != nil {
			return nil, err
		}
		enc[k] = raw
	}
	now := m.now()
	data, err := json.Marshal(stored{Values: enc, Created: now})
	if err != nil {
		return nil, err
	}
	token := newToken()
	if err := m.store.Save(ctx, hashKey(token), data, now.Add(m.cfg.Idle)); err != nil {
		return nil, err
	}
	return &http.Cookie{Name: m.cfg.Cookie, Value: token, Path: m.cfg.Path, HttpOnly: true, Secure: m.cfg.Secure, SameSite: m.cfg.SameSite}, nil
}

// Store is the manager's store.
func (m *Manager) Store() Store { return m.store }
