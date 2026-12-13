package auth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base32"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"net/url"
	"strings"
	"time"
)

// TOTP (RFC 6238) as authenticator apps implement it: SHA-1, 6 digits, 30-second steps.
const (
	totpDigits = 6
	totpStep   = 30
)

var b32 = base32.StdEncoding.WithPadding(base32.NoPadding)

// NewTOTPSecret is a random 160-bit secret in base32 (store it encrypted: crypt.EncryptString).
func NewTOTPSecret() string {
	b := make([]byte, 20)
	_, _ = rand.Read(b)
	return b32.EncodeToString(b)
}

// TOTPURL is the otpauth:// URL an authenticator app reads (as a QR code, or typed).
func TOTPURL(issuer, account, secret string) string {
	label := url.PathEscape(issuer + ":" + account)
	q := url.Values{"secret": {secret}, "issuer": {issuer}, "algorithm": {"SHA1"}, "digits": {"6"}, "period": {"30"}}
	return "otpauth://totp/" + label + "?" + q.Encode()
}

func decodeSecret(secret string) ([]byte, error) {
	s := strings.ToUpper(strings.ReplaceAll(strings.TrimRight(secret, "="), " ", ""))
	return b32.DecodeString(s)
}

func hotp(key []byte, counter uint64, digits int) string {
	var msg [8]byte
	binary.BigEndian.PutUint64(msg[:], counter)
	m := hmac.New(sha1.New, key)
	m.Write(msg[:])
	sum := m.Sum(nil)
	off := sum[len(sum)-1] & 0x0f
	code := binary.BigEndian.Uint32(sum[off:off+4]) & 0x7fffffff
	mod := uint32(1)
	for range digits {
		mod *= 10
	}
	return fmt.Sprintf("%0*d", digits, code%mod)
}

// TOTPCode is the code an authenticator app shows at t (for tests).
func TOTPCode(secret string, t time.Time) (string, error) {
	key, err := decodeSecret(secret)
	if err != nil {
		return "", err
	}
	return hotp(key, uint64(t.Unix()/totpStep), totpDigits), nil
}

// VerifyTOTP checks a code against the steps around now (one before and one after, for clock drift). A code is
// accepted only for a step after lastStep, the one stored when the user last signed in with a code: so a code
// cannot be used twice. Store the returned step.
func VerifyTOTP(secret, code string, now time.Time, lastStep int64) (step int64, ok bool) {
	key, err := decodeSecret(secret)
	code = strings.ReplaceAll(strings.TrimSpace(code), " ", "")
	if err != nil || len(code) != totpDigits {
		return 0, false
	}
	cur := now.Unix() / totpStep
	for _, s := range []int64{cur - 1, cur, cur + 1} {
		if s <= lastStep {
			continue
		}
		if subtle.ConstantTimeCompare([]byte(hotp(key, uint64(s), totpDigits)), []byte(code)) == 1 {
			return s, true
		}
	}
	return 0, false
}

// backupAlphabet has no look-alike characters (0/o, 1/l/i).
const backupAlphabet = "23456789abcdefghjkmnpqrstuvwxyz"

// NewBackupCodes makes n single-use recovery codes ("k7m2-x9qp"): show the codes once, store the hashes.
func NewBackupCodes(n int) (codes, hashes []string) {
	for range n {
		b := make([]byte, 8)
		_, _ = rand.Read(b)
		var s strings.Builder
		for i, c := range b {
			if i == 4 {
				s.WriteByte('-')
			}
			s.WriteByte(backupAlphabet[int(c)%len(backupAlphabet)])
		}
		codes = append(codes, s.String())
		hashes = append(hashes, hashBackup(s.String()))
	}
	return codes, hashes
}

func normalizeBackup(code string) string {
	code = strings.ToLower(code)
	return strings.Map(func(r rune) rune {
		if r == '-' || r == ' ' {
			return -1
		}
		return r
	}, code)
}

func hashBackup(code string) string {
	sum := sha256.Sum256([]byte(normalizeBackup(code)))
	return hex.EncodeToString(sum[:])
}

// UseBackupCode checks code against the stored hashes; when it matches, remaining is the hashes without it (store
// them). Spaces, dashes and case do not matter.
func UseBackupCode(hashes []string, code string) (remaining []string, ok bool) {
	h := hashBackup(code)
	found := -1
	for i, x := range hashes {
		if subtle.ConstantTimeCompare([]byte(x), []byte(h)) == 1 {
			found = i
		}
	}
	if found < 0 || len(normalizeBackup(code)) != 8 {
		return hashes, false
	}
	remaining = append(append([]string(nil), hashes[:found]...), hashes[found+1:]...)
	return remaining, true
}
