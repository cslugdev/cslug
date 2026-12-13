package auth

import (
	"testing"
	"time"
)

// RFC 6238 appendix B, SHA-1, eight digits.
func TestTOTPVectors(t *testing.T) {
	key, err := decodeSecret("GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ") // "12345678901234567890"
	if err != nil {
		t.Fatal(err)
	}
	for unix, want := range map[int64]string{59: "94287082", 1111111109: "07081804", 1111111111: "14050471",
		1234567890: "89005924", 2000000000: "69279037", 20000000000: "65353130"} {
		if got := hotp(key, uint64(unix/30), 8); got != want {
			t.Errorf("T=%d: %s, want %s", unix, got, want)
		}
	}
	if code, _ := TOTPCode("GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ", time.Unix(59, 0)); code != "287082" {
		t.Fatal("six digits:", code)
	}
}

func TestOldArgonCostsAskForARehash(t *testing.T) {
	h, _ := hashWith("hunter2-but-longer", Argon2Params{Memory: 8 * 1024, Time: 1, Threads: 1})
	if ok, rehash := CheckPassword(h, "hunter2-but-longer"); !ok || !rehash {
		t.Fatal(ok, rehash)
	}
}
