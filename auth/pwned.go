package auth

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Breaches tells how often a password appears in known breaches.
type Breaches interface {
	Count(ctx context.Context, password string) (int, error)
}

// Pwned asks Have I Been Pwned's Pwned Passwords range API: only the first five characters of the password's SHA-1
// leave the app (k-anonymity), and responses are padded so their size says nothing either.
type Pwned struct {
	Endpoint string       // default https://api.pwnedpasswords.com/range/
	Client   *http.Client // default: 5s timeout
}

func (p Pwned) Count(ctx context.Context, password string) (int, error) {
	sum := sha1.Sum([]byte(password))
	h := strings.ToUpper(hex.EncodeToString(sum[:]))
	prefix, suffix := h[:5], h[5:]
	endpoint := p.Endpoint
	if endpoint == "" {
		endpoint = "https://api.pwnedpasswords.com/range/"
	}
	req, err := http.NewRequestWithContext(ctx, "GET", endpoint+prefix, nil)
	if err != nil {
		return 0, err
	}
	req.Header.Set("Add-Padding", "true")
	req.Header.Set("User-Agent", "cslug")
	client := p.Client
	if client == nil {
		client = &http.Client{Timeout: 5 * time.Second}
	}
	res, err := client.Do(req)
	if err != nil {
		return 0, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("auth: pwned passwords: %s", res.Status)
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, 4<<20))
	if err != nil {
		return 0, err
	}
	for line := range strings.SplitSeq(string(body), "\n") {
		s, count, ok := strings.Cut(strings.TrimSpace(line), ":")
		if ok && strings.EqualFold(s, suffix) {
			n, _ := strconv.Atoi(count)
			return n, nil // padding lines have a count of 0
		}
	}
	return 0, nil
}

// NoBreaches finds no password breached (tests, offline development).
type NoBreaches struct{}

func (NoBreaches) Count(context.Context, string) (int, error) { return 0, nil }
