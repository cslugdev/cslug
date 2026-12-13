// Package auth signs people in: several kinds of users, each with its own guard (session key, sign-in page, home),
// passwords hashed with argon2id, one-time sign-in links, emailed codes, TOTP with backup codes, lockout after
// wrong passwords, a breached-password check, and a Gate for abilities.
//
//	staff := auth.NewGuard(auth.Config[*Staff]{Name: "staff", Find: q.FindStaff, ID: (*Staff).AuthID,
//	    SignIn: "/login", Home: "/"})
//	a.Router.Host(cfg.AdmHost, func(g *web.Group) {
//	    g.Get("/login", show, staff.Guest())
//	    g.Group("", func(g *web.Group) { ... }, staff.Require())
//	})
//
// Sites on different hosts have different session cookies, so a traveller and a staff member signed in in the same
// browser never share a session.
package auth

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"

	"golang.org/x/crypto/argon2"
)

// Argon2Params are argon2id's costs. The default is OWASP's (19 MiB, 2 passes, 1 lane): about 20 ms a hash.
type Argon2Params struct {
	Memory  uint32 // KiB
	Time    uint32
	Threads uint8
}

// DefaultArgon2 is used by HashPassword.
var DefaultArgon2 = Argon2Params{Memory: 19 * 1024, Time: 2, Threads: 1}

// ErrBadHash is returned for a stored hash that is not argon2id's PHC format.
var ErrBadHash = errors.New("auth: not an argon2id hash")

// HashPassword hashes a password: "$argon2id$v=19$m=19456,t=2,p=1$<salt>$<hash>".
func HashPassword(password string) (string, error) {
	return hashWith(password, DefaultArgon2)
}

func hashWith(password string, p Argon2Params) (string, error) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	key := argon2.IDKey([]byte(password), salt, p.Time, p.Memory, p.Threads, 32)
	enc := base64.RawStdEncoding
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s", argon2.Version, p.Memory, p.Time, p.Threads,
		enc.EncodeToString(salt), enc.EncodeToString(key)), nil
}

type parsedHash struct {
	params    Argon2Params
	salt, key []byte
}

func parseHash(h string) (parsedHash, error) {
	parts := strings.Split(h, "$")
	if len(parts) != 6 || parts[1] != "argon2id" {
		return parsedHash{}, ErrBadHash
	}
	var v int
	if _, err := fmt.Sscanf(parts[2], "v=%d", &v); err != nil || v != argon2.Version {
		return parsedHash{}, ErrBadHash
	}
	var p parsedHash
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &p.params.Memory, &p.params.Time, &p.params.Threads); err != nil {
		return parsedHash{}, ErrBadHash
	}
	var err error
	if p.salt, err = base64.RawStdEncoding.DecodeString(parts[4]); err != nil {
		return parsedHash{}, ErrBadHash
	}
	if p.key, err = base64.RawStdEncoding.DecodeString(parts[5]); err != nil || len(p.key) == 0 {
		return parsedHash{}, ErrBadHash
	}
	return p, nil
}

// dummy is checked when there is no user, so "no such account" takes as long as "wrong password".
const dummy = "$argon2id$v=19$m=19456,t=2,p=1$lWtZD3uvD5PdAXHOF9/nyw$yagH8t2b4QSIImdk+rjiGvdh8robhF8clzAVkPfuDWE" // HashPassword("cslug-dummy-password"), precomputed: hashing at start-up costs 19 MiB

// CheckPassword reports whether password matches hash, in constant time. An empty hash (no such user, or no
// password set) is checked against a dummy and fails, taking the same time. rehash is true when the hash uses
// older costs than DefaultArgon2: hash the password again and store it.
func CheckPassword(hash, password string) (ok, rehash bool) {
	target := hash
	if target == "" {
		target = dummy
	}
	p, err := parseHash(target)
	if err != nil {
		return false, false
	}
	key := argon2.IDKey([]byte(password), p.salt, p.params.Time, p.params.Memory, p.params.Threads, uint32(len(p.key)))
	ok = subtle.ConstantTimeCompare(key, p.key) == 1 && hash != ""
	return ok, ok && p.params != DefaultArgon2
}
