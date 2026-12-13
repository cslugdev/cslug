package crypt_test

import (
	"errors"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/cslugdev/cslug/crypt"
)

const (
	oldKey = "an-old-key-that-is-at-least-32-characters"
	newKey = "a-new-key-that-is-also-32-characters-long"
)

func TestEncryptDecryptAndRotation(t *testing.T) {
	old := crypt.MustNew(oldKey)
	box := old.EncryptString("JBSWY3DPEHPK3PXP", "user:1")
	if got, err := old.DecryptString(box, "user:1"); err != nil || got != "JBSWY3DPEHPK3PXP" {
		t.Fatal(got, err)
	}
	if _, err := old.DecryptString(box, "user:2"); !errors.Is(err, crypt.ErrInvalid) {
		t.Fatal("the associated data was not checked")
	}
	rotated := crypt.MustNew(newKey, oldKey)
	if got, err := rotated.DecryptString(box, "user:1"); err != nil || got != "JBSWY3DPEHPK3PXP" {
		t.Fatal("a previous key no longer decrypts:", got, err)
	}
	raw := rotated.Encrypt([]byte("x"))
	if rotated.NeedsReencrypt(raw) || !rotated.NeedsReencrypt(old.Encrypt([]byte("x"))) {
		t.Fatal("NeedsReencrypt")
	}
	if _, err := old.Decrypt(raw); err == nil {
		t.Fatal("the old key alone opened a new box")
	}
	tampered := []byte(box)
	tampered[len(tampered)-3] ^= 1
	if _, err := old.DecryptString(string(tampered), "user:1"); err == nil {
		t.Fatal("a tampered box opened")
	}
	if _, err := crypt.New("short"); err == nil {
		t.Fatal("a short key was accepted")
	}
	if _, err := crypt.New(crypt.GenerateKey()); err != nil {
		t.Fatal(err)
	}
}

func TestSignAndTokens(t *testing.T) {
	c := crypt.MustNew(newKey, oldKey)
	old := crypt.MustNew(oldKey)
	sig := old.Sign("reset", []byte("42"))
	if !c.Verify("reset", []byte("42"), sig) || c.Verify("login", []byte("42"), sig) || c.Verify("reset", []byte("43"), sig) {
		t.Fatal("Verify")
	}
	now := time.Unix(1_800_000_000, 0)
	tok := c.Token("invite", "a@b.c", now.Add(time.Hour))
	if v, err := c.ReadToken("invite", tok, now); err != nil || v != "a@b.c" {
		t.Fatal(v, err)
	}
	if _, err := c.ReadToken("invite", tok, now.Add(time.Hour)); !errors.Is(err, crypt.ErrExpired) {
		t.Fatal("expiry", err)
	}
	if _, err := c.ReadToken("other", tok, now); !errors.Is(err, crypt.ErrInvalid) {
		t.Fatal("purpose", err)
	}
	if c.Hash("email", "a@b.c") != c.Hash("email", "a@b.c") || c.Hash("email", "a@b.c") == c.Hash("phone", "a@b.c") {
		t.Fatal("Hash")
	}
}

func TestSignedURLs(t *testing.T) {
	c := crypt.MustNew(newKey)
	now := time.Unix(1_800_000_000, 0)
	signed := c.SignURL("https://pro.example.test/login/link?uid=42&next=%2Ffleet", now.Add(15*time.Minute))
	u, _ := url.Parse(signed)
	if err := c.VerifyURL(u, now); err != nil {
		t.Fatal(signed, err)
	}
	// another host, parameters in another order: still valid
	other, _ := url.Parse("http://localhost:3000/login/link?next=%2Ffleet&signature=" + u.Query().Get("signature") + "&expires=" + u.Query().Get("expires") + "&uid=42")
	if err := c.VerifyURL(other, now); err != nil {
		t.Fatal(err)
	}
	if err := c.VerifyURL(u, now.Add(15*time.Minute)); !errors.Is(err, crypt.ErrExpired) {
		t.Fatal("expiry", err)
	}
	changed, _ := url.Parse(strings.Replace(signed, "uid=42", "uid=43", 1))
	if err := c.VerifyURL(changed, now); !errors.Is(err, crypt.ErrInvalid) {
		t.Fatal("tampering", err)
	}
	path, _ := url.Parse(strings.Replace(signed, "/login/link", "/login/other", 1))
	if err := c.VerifyURL(path, now); !errors.Is(err, crypt.ErrInvalid) {
		t.Fatal("path", err)
	}
	forever, _ := url.Parse(c.SignURL("/files/a.pdf", time.Time{}))
	if err := c.VerifyURL(forever, now.AddDate(10, 0, 0)); err != nil {
		t.Fatal(err)
	}
}
