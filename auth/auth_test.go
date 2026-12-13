package auth_test

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cslugdev/cslug/auth"
	"github.com/cslugdev/cslug/clock"
	"github.com/cslugdev/cslug/crypt"
	"github.com/cslugdev/cslug/internal/dbtest"
	"github.com/cslugdev/cslug/ratelimit"
	"github.com/cslugdev/cslug/session"
	"github.com/cslugdev/cslug/web"
)

var epoch = time.Date(2027, 3, 1, 9, 0, 0, 0, time.UTC)

func TestPasswords(t *testing.T) {
	h, err := auth.HashPassword("correct horse battery staple")
	if err != nil || !strings.HasPrefix(h, "$argon2id$v=19$m=19456,t=2,p=1$") {
		t.Fatal(h, err)
	}
	if ok, rehash := auth.CheckPassword(h, "correct horse battery staple"); !ok || rehash {
		t.Fatal(ok, rehash)
	}
	if ok, _ := auth.CheckPassword(h, "Correct horse battery staple"); ok {
		t.Fatal("a wrong password matched")
	}
	if ok, _ := auth.CheckPassword("", ""); ok {
		t.Fatal("an empty hash matched")
	}
	if ok, _ := auth.CheckPassword("$2y$10$bcrypt", "x"); ok {
		t.Fatal("a foreign hash matched")
	}
	h2, _ := auth.HashPassword("correct horse battery staple")
	if h == h2 {
		t.Fatal("no salt")
	}
}

func TestTOTPAndBackupCodes(t *testing.T) {
	secret := auth.NewTOTPSecret()
	if len(secret) != 32 {
		t.Fatal(secret)
	}
	now := epoch
	code, _ := auth.TOTPCode(secret, now)
	step, ok := auth.VerifyTOTP(secret, code, now, 0)
	if !ok {
		t.Fatal("the current code was refused")
	}
	if _, ok := auth.VerifyTOTP(secret, code, now, step); ok {
		t.Fatal("a code was accepted twice")
	}
	prev, _ := auth.TOTPCode(secret, now.Add(-30*time.Second))
	if _, ok := auth.VerifyTOTP(secret, prev, now, 0); !ok {
		t.Fatal("the previous step (clock drift) was refused")
	}
	old, _ := auth.TOTPCode(secret, now.Add(-90*time.Second))
	if _, ok := auth.VerifyTOTP(secret, old, now, 0); ok && old != code {
		t.Fatal("a code three steps old was accepted")
	}
	if u := auth.TOTPURL("Séringit Admin", "ada@seringit.test", secret); !strings.HasPrefix(u, "otpauth://totp/S%C3%A9ringit%20Admin:ada@seringit.test?") || !strings.Contains(u, "secret="+secret) {
		t.Fatal(u)
	}

	codes, hashes := auth.NewBackupCodes(10)
	if len(codes) != 10 || len(codes[0]) != 9 || codes[0][4] != '-' {
		t.Fatal(codes)
	}
	remaining, ok := auth.UseBackupCode(hashes, strings.ToUpper(strings.ReplaceAll(codes[3], "-", " ")))
	if !ok || len(remaining) != 9 {
		t.Fatal("a backup code was refused")
	}
	if _, ok := auth.UseBackupCode(remaining, codes[3]); ok {
		t.Fatal("a backup code was used twice")
	}
}

func TestEmailedCodes(t *testing.T) {
	store := &session.MemoryStore{}
	now := epoch
	m := session.NewManager(store, session.Config{}, func() time.Time { return now })
	s := m.Start(httptest.NewRequest("GET", "/", nil))
	codes := auth.Codes{Now: func() time.Time { return now }, MaxAttempts: 3}
	code := codes.Issue(s, "provider-login")
	if len(code) != 6 {
		t.Fatal(code)
	}
	wrong := "000000"
	if code == wrong {
		wrong = "111111"
	}
	if err := codes.Check(s, "provider-login", wrong); !errors.Is(err, auth.ErrCodeInvalid) {
		t.Fatal(err)
	}
	if err := codes.Check(s, "other", code); !errors.Is(err, auth.ErrCodeExpired) {
		t.Fatal("a code for another purpose:", err)
	}
	if err := codes.Check(s, "provider-login", code); err != nil {
		t.Fatal(err)
	}
	if err := codes.Check(s, "provider-login", code); err == nil {
		t.Fatal("a code was used twice")
	}
	code = codes.Issue(s, "provider-login")
	codes.Check(s, "provider-login", wrong)
	codes.Check(s, "provider-login", wrong)
	if err := codes.Check(s, "provider-login", wrong); !errors.Is(err, auth.ErrCodeAttempts) {
		t.Fatal("the third wrong code:", err)
	}
	if err := codes.Check(s, "provider-login", code); !errors.Is(err, auth.ErrCodeAttempts) {
		t.Fatal("the right code after too many tries:", err)
	}
	code = codes.Issue(s, "provider-login")
	now = now.Add(10 * time.Minute)
	if err := codes.Check(s, "provider-login", code); !errors.Is(err, auth.ErrCodeExpired) {
		t.Fatal(err)
	}
}

func TestLinksAndLockout(t *testing.T) {
	d := dbtest.Open(t, "auth")
	dbtest.Pin(t, d)
	ctx := context.Background()
	clk := clock.NewFake(epoch)
	links := &auth.Links{Crypt: crypt.MustNew("a-key-that-is-at-least-32-characters-long"), DB: d, Clock: clk}
	link := links.Make("https://seringit.test/login/link", "user-42")
	u, _ := url.Parse(link)
	if uid, err := links.Check(ctx, u); err != nil || uid != "user-42" {
		t.Fatal(uid, err)
	}
	if uid, err := links.Consume(ctx, u); err != nil || uid != "user-42" {
		t.Fatal(uid, err)
	}
	if _, err := links.Consume(ctx, u); !errors.Is(err, auth.ErrLinkUsed) {
		t.Fatal("a link was used twice:", err)
	}
	other, _ := url.Parse(links.Make("https://seringit.test/login/link", "user-42"))
	forged, _ := url.Parse(strings.Replace(other.String(), "user-42", "user-43", 1))
	if _, err := links.Check(ctx, forged); !errors.Is(err, auth.ErrLinkInvalid) {
		t.Fatal(err)
	}
	clk.Advance(15 * time.Minute)
	if _, err := links.Consume(ctx, other); !errors.Is(err, auth.ErrLinkExpired) {
		t.Fatal(err)
	}
	if n, _ := auth.PruneUsedTokens(ctx, d, clk.Now().Add(time.Second)); n != 1 {
		t.Fatal("prune:", n)
	}

	lock := auth.Lockout{Limiter: ratelimit.New(d, clk)}
	for i := 1; i <= 5; i++ {
		locked, err := lock.Fail(ctx, "staff:ada")
		if err != nil || locked != (i == 5) {
			t.Fatal(i, locked, err)
		}
	}
	if locked, retry, _ := lock.Locked(ctx, "staff:ada"); !locked || retry != 15*time.Minute {
		t.Fatal(locked, retry)
	}
	if locked, _, _ := lock.Locked(ctx, "staff:bob"); locked {
		t.Fatal("another account is locked")
	}
	clk.Advance(15 * time.Minute)
	if locked, _, _ := lock.Locked(ctx, "staff:ada"); locked {
		t.Fatal("still locked after the window")
	}
	lock.Fail(ctx, "staff:ada")
	lock.Clear(ctx, "staff:ada")
	if locked, _, _ := lock.Locked(ctx, "staff:ada"); locked {
		t.Fatal("Clear")
	}
}

func TestPwned(t *testing.T) {
	sum := sha1.Sum([]byte("password123"))
	h := strings.ToUpper(hex.EncodeToString(sum[:]))
	var gotPath, padding string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath, padding = r.URL.Path, r.Header.Get("Add-Padding")
		io.WriteString(w, "0018A45C4D1DEF81644B54AB7F969B88D65:1\r\n"+h[5:]+":251682\r\nAAAA:0\r\n")
	}))
	defer srv.Close()
	p := auth.Pwned{Endpoint: srv.URL + "/range/"}
	if n, err := p.Count(context.Background(), "password123"); err != nil || n != 251682 {
		t.Fatal(n, err)
	}
	if gotPath != "/range/"+h[:5] || padding != "true" {
		t.Fatal("only the 5-character prefix may leave:", gotPath, padding)
	}
	if n, _ := p.Count(context.Background(), "a much rarer passphrase"); n != 0 {
		t.Fatal(n)
	}
}

type staff struct {
	ID, Role, PasswordHash string
}

type booking struct{ Owner string }

func TestGate(t *testing.T) {
	g := auth.NewGate()
	auth.Rule(g, "reports.view", func(ctx context.Context, s *staff) bool { return s.Role == "admin" })
	auth.Ability(g, "booking.cancel", func(ctx context.Context, s *staff, b *booking) bool { return b.Owner == s.ID })
	ctx := context.Background()
	ada, bob := &staff{ID: "ada", Role: "admin"}, &staff{ID: "bob", Role: "agent"}
	if !g.Allows(ctx, ada, "reports.view") || g.Allows(ctx, bob, "reports.view") {
		t.Fatal("Rule")
	}
	if !g.Allows(ctx, bob, "booking.cancel", &booking{Owner: "bob"}) || g.Allows(ctx, ada, "booking.cancel", &booking{Owner: "bob"}) {
		t.Fatal("Ability")
	}
	if g.Allows(ctx, ada, "booking.cancel", "not a booking") || g.Allows(ctx, "a string user", "reports.view") || g.Allows(ctx, ada, "undefined") {
		t.Fatal("wrong types and undefined abilities must be denied")
	}
	var he web.Error
	if err := g.Authorize(ctx, bob, "reports.view"); !errors.As(err, &he) || he.Status != 403 {
		t.Fatal(err)
	}
	g.Before(func(ctx context.Context, user any, ability string) (bool, bool) {
		s, ok := user.(*staff)
		return true, ok && s.ID == "root"
	})
	if !g.Allows(ctx, &staff{ID: "root"}, "undefined") {
		t.Fatal("Before")
	}
}

// site is a staff console: password, then TOTP.
type site struct {
	mu     sync.Mutex
	users  map[string]*staff
	secret string
	now    time.Time
}

func (s *site) find(_ context.Context, id string) (*staff, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if u, ok := s.users[id]; ok {
		cp := *u
		return &cp, nil
	}
	return nil, auth.ErrNoUser
}

func TestGuardWithTwoFactors(t *testing.T) {
	hash, _ := auth.HashPassword("s3cret-passphrase")
	st := &site{users: map[string]*staff{"ada": {ID: "ada", Role: "admin", PasswordHash: hash}}, secret: auth.NewTOTPSecret(), now: epoch}
	now := func() time.Time { st.mu.Lock(); defer st.mu.Unlock(); return st.now }
	guard := auth.NewGuard(auth.Config[*staff]{
		Name: "staff", Find: st.find, ID: func(s *staff) string { return s.ID },
		Fingerprint: func(s *staff) string { return s.PasswordHash },
		SignIn:      "/login", Home: "/", Now: now,
	})
	r := web.New(web.Config{Sessions: session.NewManager(&session.MemoryStore{}, session.Config{}, now)})
	r.Group("", func(g *web.Group) {
		g.Get("/login", func(c *web.Ctx) error { return c.Text(200, "sign in") }, guard.Guest())
		g.Post("/login", func(c *web.Ctx) error {
			u, err := st.find(c.Context(), c.Form("id"))
			hash := ""
			if err == nil {
				hash = u.PasswordHash
			}
			if ok, _ := auth.CheckPassword(hash, c.Form("password")); !ok {
				return c.Text(422, "wrong")
			}
			guard.LoginPending(c, u)
			return c.Redirect("/login/code")
		})
		g.Post("/login/code", func(c *web.Ctx) error {
			if _, ok, _ := guard.Pending(c); !ok {
				return c.Redirect("/login")
			}
			if _, ok := auth.VerifyTOTP(st.secret, c.Form("code"), now(), 0); !ok {
				return c.Text(422, "wrong code")
			}
			if _, err := guard.CompletePending(c); err != nil {
				return err
			}
			return guard.Intended(c)
		})
		g.Post("/logout", func(c *web.Ctx) error { guard.Logout(c); return c.Redirect("/login") })
		g.Group("", func(g *web.Group) {
			g.Get("/", func(c *web.Ctx) error { return c.Text(200, "hello "+guard.MustUser(c).ID) })
			g.Get("/reports", func(c *web.Ctx) error { return c.Text(200, "reports") })
		}, guard.Require())
	})
	srv := httptest.NewServer(r)
	defer srv.Close()
	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	do := func(method, path string, form url.Values) (int, string, string) {
		req, _ := http.NewRequest(method, srv.URL+path, strings.NewReader(form.Encode()))
		if form != nil {
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		return res.StatusCode, res.Header.Get("Location"), string(b)
	}

	if code, loc, _ := do("GET", "/reports", nil); code != 303 || loc != "/login" {
		t.Fatal("a guest reached a guarded page:", code, loc)
	}
	if code, _, _ := do("POST", "/login", url.Values{"id": {"ada"}, "password": {"wrong"}}); code != 422 {
		t.Fatal(code)
	}
	if code, loc, _ := do("POST", "/login", url.Values{"id": {"ada"}, "password": {"s3cret-passphrase"}}); code != 303 || loc != "/login/code" {
		t.Fatal(code, loc)
	}
	if code, _, _ := do("GET", "/reports", nil); code != 303 {
		t.Fatal("the first factor alone signed in")
	}
	if code, _, _ := do("POST", "/login/code", url.Values{"code": {"000000x"}}); code != 422 {
		t.Fatal(code)
	}
	totp, _ := auth.TOTPCode(st.secret, now())
	if code, loc, _ := do("POST", "/login/code", url.Values{"code": {totp}}); code != 303 || loc != "/reports" {
		t.Fatal("not sent to the intended page:", code, loc)
	}
	if code, _, body := do("GET", "/", nil); code != 200 || body != "hello ada" {
		t.Fatal(code, body)
	}
	if code, loc, _ := do("GET", "/login", nil); code != 303 || loc != "/" {
		t.Fatal("Guest let a signed-in user in:", code, loc)
	}

	// a new password elsewhere ends this session
	st.mu.Lock()
	st.users["ada"].PasswordHash, _ = auth.HashPassword("a-new-passphrase")
	st.mu.Unlock()
	if code, _, _ := do("GET", "/", nil); code != 303 {
		t.Fatal("the session survived a password change")
	}

	// sign in again, then out; and a pending first factor expires
	st.mu.Lock()
	st.users["ada"].PasswordHash = hash
	st.mu.Unlock()
	do("POST", "/login", url.Values{"id": {"ada"}, "password": {"s3cret-passphrase"}})
	st.mu.Lock()
	st.now = st.now.Add(11 * time.Minute)
	st.mu.Unlock()
	totp, _ = auth.TOTPCode(st.secret, now())
	if code, loc, _ := do("POST", "/login/code", url.Values{"code": {totp}}); code != 303 || loc != "/login" {
		t.Fatal("an expired first factor was completed:", code, loc)
	}
	do("POST", "/login", url.Values{"id": {"ada"}, "password": {"s3cret-passphrase"}})
	do("POST", "/login/code", url.Values{"code": {totp}})
	if code, _, _ := do("GET", "/", nil); code != 200 {
		t.Fatal(code)
	}
	do("POST", "/logout", url.Values{})
	if code, _, _ := do("GET", "/", nil); code != 303 {
		t.Fatal("still signed in after Logout")
	}
}
