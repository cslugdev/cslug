// Package crypt encrypts and signs with the app's key (APP_KEY), and keeps reading what older keys made
// (APP_PREVIOUS_KEYS), so a key can be rotated without losing data or signing everyone out.
//
//	c, _ := crypt.New(cfg.Key, cfg.PreviousKeys...)
//	box, _ := c.EncryptString(totpSecret)          // store box
//	secret, _ := c.DecryptString(box)
//	link := c.SignURL("/login/link?uid=42", clk.Now().Add(15*time.Minute))
//	err := c.VerifyURL(r.URL, clk.Now())
//
// Each purpose gets its own subkey (HMAC-SHA256 of the key and the purpose), so a value signed for one use is never
// accepted for another.
package crypt

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Errors the package returns.
var (
	ErrInvalid = errors.New("crypt: invalid or tampered value")
	ErrExpired = errors.New("crypt: expired")
)

// keyIDLen is how many bytes of a key's fingerprint prefix a ciphertext, so decryption picks the key directly.
const keyIDLen = 4

type key struct {
	id     [keyIDLen]byte
	secret []byte // 32 bytes, derived from the configured string
	aead   cipher.AEAD
}

// Crypter encrypts with the current key and decrypts and verifies with the current or a previous one.
type Crypter struct {
	keys []key // keys[0] is current
}

// New makes a Crypter from the current key and the previous ones. Keys are strings of at least 32 characters
// (any text: they are hashed to 32 bytes); "base64:" prefixes a base64-encoded key.
func New(current string, previous ...string) (*Crypter, error) {
	c := &Crypter{}
	for i, s := range append([]string{current}, previous...) {
		s = strings.TrimSpace(s)
		if s == "" && i > 0 {
			continue
		}
		raw := []byte(s)
		if b64, ok := strings.CutPrefix(s, "base64:"); ok {
			var err error
			if raw, err = base64.StdEncoding.DecodeString(b64); err != nil {
				return nil, errors.New("crypt: a base64: key does not decode")
			}
		}
		if len(raw) < 32 {
			return nil, errors.New("crypt: keys must be at least 32 bytes")
		}
		sum := sha256.Sum256(raw)
		k := key{secret: sum[:]}
		id := hmacSum(k.secret, "cslug:key-id", nil)
		copy(k.id[:], id)
		block, _ := aes.NewCipher(derive(k.secret, "cslug:encrypt"))
		k.aead, _ = cipher.NewGCM(block)
		c.keys = append(c.keys, k)
	}
	return c, nil
}

// MustNew is New that panics (for tests and constants).
func MustNew(current string, previous ...string) *Crypter {
	c, err := New(current, previous...)
	if err != nil {
		panic(err)
	}
	return c
}

// GenerateKey returns a new random key, written as "base64:…" (for APP_KEY).
func GenerateKey() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	return "base64:" + base64.StdEncoding.EncodeToString(b)
}

func derive(secret []byte, purpose string) []byte { return hmacSum(secret, purpose, nil) }

func hmacSum(secret []byte, purpose string, msg []byte) []byte {
	m := hmac.New(sha256.New, secret)
	m.Write([]byte(purpose))
	m.Write([]byte{0})
	m.Write(msg)
	return m.Sum(nil)
}

var b64 = base64.RawURLEncoding

// Encrypt seals plain with the current key. aad, if given, must be given again to decrypt (bind a ciphertext to its
// row: the user's id, say, so it cannot be copied to another row).
func (c *Crypter) Encrypt(plain []byte, aad ...string) []byte {
	k := c.keys[0]
	nonce := make([]byte, k.aead.NonceSize())
	_, _ = rand.Read(nonce)
	out := make([]byte, 0, keyIDLen+len(nonce)+len(plain)+k.aead.Overhead())
	out = append(out, k.id[:]...)
	out = append(out, nonce...)
	return k.aead.Seal(out, nonce, plain, []byte(strings.Join(aad, "\x00")))
}

// Decrypt opens what Encrypt sealed, with whichever key sealed it.
func (c *Crypter) Decrypt(box []byte, aad ...string) ([]byte, error) {
	if len(box) < keyIDLen {
		return nil, ErrInvalid
	}
	for _, k := range c.keys {
		if string(k.id[:]) != string(box[:keyIDLen]) {
			continue
		}
		ns := k.aead.NonceSize()
		rest := box[keyIDLen:]
		if len(rest) < ns+k.aead.Overhead() {
			return nil, ErrInvalid
		}
		plain, err := k.aead.Open(nil, rest[:ns], rest[ns:], []byte(strings.Join(aad, "\x00")))
		if err != nil {
			return nil, ErrInvalid
		}
		return plain, nil
	}
	return nil, ErrInvalid
}

// EncryptString is Encrypt for text, as URL-safe base64 (store it in a text column).
func (c *Crypter) EncryptString(plain string, aad ...string) string {
	return b64.EncodeToString(c.Encrypt([]byte(plain), aad...))
}

// DecryptString opens what EncryptString made.
func (c *Crypter) DecryptString(box string, aad ...string) (string, error) {
	raw, err := b64.DecodeString(box)
	if err != nil {
		return "", ErrInvalid
	}
	plain, err := c.Decrypt(raw, aad...)
	return string(plain), err
}

// NeedsReencrypt reports whether box was sealed by a previous key (re-encrypt it to finish a rotation).
func (c *Crypter) NeedsReencrypt(box []byte) bool {
	return len(box) >= keyIDLen && string(box[:keyIDLen]) != string(c.keys[0].id[:])
}

// Sign is an HMAC-SHA256 of msg for purpose, with the current key, as URL-safe base64.
func (c *Crypter) Sign(purpose string, msg []byte) string {
	return b64.EncodeToString(hmacSum(derive(c.keys[0].secret, "cslug:sign"), purpose, msg))
}

// Verify checks a signature made by Sign with any of the keys, in constant time.
func (c *Crypter) Verify(purpose string, msg []byte, sig string) bool {
	raw, err := b64.DecodeString(sig)
	if err != nil {
		return false
	}
	for _, k := range c.keys {
		if hmac.Equal(raw, hmacSum(derive(k.secret, "cslug:sign"), purpose, msg)) {
			return true
		}
	}
	return false
}

// Hash is a keyed hash of a value for lookups (a token's row id, an email's blind index): the same input always gives
// the same output, which is useless without the key. It uses the current key only, so rotating the key changes it.
func (c *Crypter) Hash(purpose, value string) string {
	return b64.EncodeToString(hmacSum(derive(c.keys[0].secret, "cslug:hash"), purpose, []byte(value)))
}

// Token signs a value with an expiry: "value.expires.signature" (for links and cookies that carry their own data).
func (c *Crypter) Token(purpose, value string, expires time.Time) string {
	body := b64.EncodeToString([]byte(value)) + "." + strconv.FormatInt(expires.Unix(), 10)
	return body + "." + c.Sign(purpose, []byte(body))
}

// ReadToken checks a Token and returns its value.
func (c *Crypter) ReadToken(purpose, token string, now time.Time) (string, error) {
	i := strings.LastIndexByte(token, '.')
	if i < 0 {
		return "", ErrInvalid
	}
	body, sig := token[:i], token[i+1:]
	if !c.Verify(purpose, []byte(body), sig) {
		return "", ErrInvalid
	}
	enc, exp, ok := strings.Cut(body, ".")
	if !ok {
		return "", ErrInvalid
	}
	unix, err := strconv.ParseInt(exp, 10, 64)
	if err != nil {
		return "", ErrInvalid
	}
	if !now.Before(time.Unix(unix, 0)) {
		return "", ErrExpired
	}
	v, err := b64.DecodeString(enc)
	if err != nil {
		return "", ErrInvalid
	}
	return string(v), nil
}

// sortedKeys is a map's keys in order.
func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}
