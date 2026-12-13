package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"time"

	"github.com/cslugdev/cslug/ratelimit"
	"github.com/cslugdev/cslug/session"
)

// Errors from emailed codes.
var (
	ErrCodeInvalid  = errors.New("auth: wrong code")
	ErrCodeExpired  = errors.New("auth: code expired, ask for a new one")
	ErrCodeAttempts = errors.New("auth: too many wrong codes, ask for a new one")
)

// Codes are short one-time codes sent by email (a second factor, or a confirmation), kept hashed in the visitor's
// session with an expiry and a number of tries.
type Codes struct {
	TTL         time.Duration // default 10 minutes
	MaxAttempts int           // default 5
	Now         func() time.Time
}

type storedCode struct {
	Hash     string    `json:"h"`
	Expires  time.Time `json:"e"`
	Attempts int       `json:"a"`
}

func (c Codes) now() time.Time {
	if c.Now == nil {
		return time.Now()
	}
	return c.Now()
}

func codeHash(code string) string {
	sum := sha256.Sum256([]byte(code))
	return hex.EncodeToString(sum[:])
}

// Issue makes a 6-digit code for purpose, replacing any earlier one; send it to the user.
func (c Codes) Issue(s *session.Session, purpose string) string {
	n, _ := rand.Int(rand.Reader, big.NewInt(1_000_000))
	code := fmt.Sprintf("%06d", n.Int64())
	ttl := c.TTL
	if ttl == 0 {
		ttl = 10 * time.Minute
	}
	s.Put("auth.code."+purpose, storedCode{Hash: codeHash(code), Expires: c.now().Add(ttl)})
	return code
}

// Check verifies code for purpose; on success the code is used up.
func (c Codes) Check(s *session.Session, purpose, code string) error {
	key := "auth.code." + purpose
	var st storedCode
	if !s.Get(key, &st) {
		return ErrCodeExpired
	}
	if !c.now().Before(st.Expires) {
		s.Delete(key)
		return ErrCodeExpired
	}
	max := c.MaxAttempts
	if max == 0 {
		max = 5
	}
	if st.Attempts >= max {
		return ErrCodeAttempts
	}
	code = strings.ReplaceAll(strings.TrimSpace(code), " ", "")
	if subtle.ConstantTimeCompare([]byte(codeHash(code)), []byte(st.Hash)) != 1 {
		st.Attempts++
		s.Put(key, st)
		if st.Attempts >= max {
			return ErrCodeAttempts
		}
		return ErrCodeInvalid
	}
	s.Delete(key)
	return nil
}

// Lockout refuses a key (an account, an email) after Max failures within Window: staff sign-in locks after five
// wrong passwords. Failures are counted in the rate-limit table, so every process sees them.
type Lockout struct {
	Limiter *ratelimit.Limiter
	Max     int           // default 5
	Window  time.Duration // default 15 minutes
}

func (l Lockout) max() int {
	if l.Max == 0 {
		return 5
	}
	return l.Max
}

func (l Lockout) window() time.Duration {
	if l.Window == 0 {
		return 15 * time.Minute
	}
	return l.Window
}

// Locked reports whether key is locked, and for how long.
func (l Lockout) Locked(ctx context.Context, key string) (bool, time.Duration, error) {
	r, err := l.Limiter.Peek(ctx, "lockout:"+key, l.max())
	if err != nil {
		return false, 0, err
	}
	return !r.Allowed, r.RetryAfter, nil
}

// Fail counts a failure and reports whether key is now locked.
func (l Lockout) Fail(ctx context.Context, key string) (bool, error) {
	r, err := l.Limiter.Hit(ctx, "lockout:"+key, l.max(), l.window())
	if err != nil {
		return false, err
	}
	return r.Hits >= l.max(), nil
}

// Clear forgets key's failures (after a successful sign-in).
func (l Lockout) Clear(ctx context.Context, key string) error {
	return l.Limiter.Clear(ctx, "lockout:"+key)
}
