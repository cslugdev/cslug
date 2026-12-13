// Package staff is the team console's accounts: a password, then a code from an authenticator app (required: set
// up at the first sign-in), with backup codes; five wrong passwords lock the account for 15 minutes.
package staff

import (
	"context"
	"crypto/rand"
	"embed"
	"encoding/base64"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"strings"
	"time"

	"github.com/cslugdev/cslug/app"
	"github.com/cslugdev/cslug/auth"
	"github.com/cslugdev/cslug/db"
	"github.com/cslugdev/cslug/ids"
	"github.com/cslugdev/cslug/ratelimit"
	"github.com/cslugdev/cslug/validate"
	"github.com/cslugdev/cslug/web"

	"cslugapp/config"
)

//go:embed migrations/*.sql
var migrations embed.FS

// Staff is a member of the team.
type Staff struct {
	ID           string
	Email        string
	Name         string
	PasswordHash string
	TOTPSecret   string // encrypted; "" until set up
	TOTPLastStep int64
	BackupCodes  []string
}

// Module is the staff module.
type Module struct {
	a       *app.App
	cfg     *config.Config
	Guard   *auth.Guard[*Staff]
	lockout auth.Lockout
}

// New makes the module.
func New(a *app.App, cfg *config.Config) *Module {
	m := &Module{a: a, cfg: cfg, lockout: auth.Lockout{Limiter: a.Limiter}}
	m.Guard = auth.NewGuard(auth.Config[*Staff]{
		Name: "staff", Find: m.find, ID: func(s *Staff) string { return s.ID },
		// a new password or authenticator signs the other devices out
		Fingerprint: func(s *Staff) string { return s.PasswordHash + s.TOTPSecret },
		SignIn:      "/login", Home: "/", Now: a.Clock.Now,
	})
	return m
}

func (m *Module) Name() string      { return "staff" }
func (m *Module) Migrations() fs.FS { return migrations }

const columns = "id, email, name, password_hash, coalesce(totp_secret, ''), totp_last_step, backup_codes"

func (m *Module) scan(ctx context.Context, where string, arg any) (*Staff, error) {
	var s Staff
	err := m.a.DB.QueryRow(ctx, "select "+columns+" from staff where "+where, arg).
		Scan(&s.ID, &s.Email, &s.Name, &s.PasswordHash, &s.TOTPSecret, &s.TOTPLastStep, &s.BackupCodes)
	return &s, err
}

func (m *Module) find(ctx context.Context, id string) (*Staff, error) {
	return m.scan(ctx, "id = $1", id)
}

func (m *Module) Routes(a *app.App) {
	throttle := ratelimit.Throttle(a.Limiter, "staff-login", 20, time.Minute, nil)
	a.Router.Host(m.cfg.AdmHost, func(g *web.Group) {
		g.Get("/login", func(c *web.Ctx) error { return c.Render(Login()) }, m.Guard.Guest())
		g.Post("/login", m.password, throttle)
		g.Get("/login/setup", m.showSetup)
		g.Post("/login/setup", m.setup, throttle)
		g.Get("/login/code", m.showCode)
		g.Post("/login/code", m.code, throttle)
		g.Group("", func(g *web.Group) {
			g.Get("/", func(c *web.Ctx) error { return c.Render(Console(m.Guard.MustUser(c))) })
			g.Post("/logout", func(c *web.Ctx) error { m.Guard.Logout(c); return c.Redirect("/login") })
		}, m.Guard.Require())
	})
}

// LoginInput is the password form.
type LoginInput struct {
	Email    string `form:"email"`
	Password string `form:"password"`
}

func (in *LoginInput) Validate(v *validate.V) {
	validate.String(v, "email", in.Email).Required().Email()
	validate.String(v, "password", in.Password).Required()
}

func failed(key string, params ...any) error {
	v := validate.New()
	v.Add("email", key, params...)
	return v.Err()
}

func (m *Module) password(c *web.Ctx) error {
	var in LoginInput
	if err := c.Bind(&in); err != nil {
		return err
	}
	ctx := c.Context()
	key := "staff:" + strings.ToLower(in.Email)
	if locked, retry, err := m.lockout.Locked(ctx, key); err != nil {
		return err
	} else if locked {
		return failed("staff.locked", "minutes", int(math.Ceil(retry.Minutes())))
	}
	s, err := m.scan(ctx, "lower(email) = lower($1)", in.Email)
	hash := ""
	if err == nil {
		hash = s.PasswordHash
	} else if !isNotFound(err) {
		return err
	}
	ok, rehash := auth.CheckPassword(hash, in.Password) // as slow for unknown addresses
	if !ok {
		if locked, err := m.lockout.Fail(ctx, key); err != nil {
			return err
		} else if locked {
			return failed("staff.locked", "minutes", 15)
		}
		return failed("staff.failed")
	}
	if err := m.lockout.Clear(ctx, key); err != nil {
		return err
	}
	if rehash {
		if s.PasswordHash, err = auth.HashPassword(in.Password); err != nil {
			return err
		}
		if _, err := m.a.DB.Exec(ctx, "update staff set password_hash = $2 where id = $1", s.ID, s.PasswordHash); err != nil {
			return err
		}
	}
	m.Guard.LoginPending(c, s)
	if s.TOTPSecret == "" {
		return c.Redirect("/login/setup")
	}
	return c.Redirect("/login/code")
}

const setupKey = "staff.totp_setup"

// showSetup shows a new authenticator secret to a staff member who passed the password and has none yet.
func (m *Module) showSetup(c *web.Ctx) error {
	s, ok, err := m.Guard.Pending(c)
	if err != nil || !ok || s.TOTPSecret != "" {
		return orLogin(c, err)
	}
	secret := c.Session().String(setupKey)
	if secret == "" {
		secret = auth.NewTOTPSecret()
		c.Session().Put(setupKey, secret)
	}
	return c.Render(Setup(secret, auth.TOTPURL(m.a.Config.Name, s.Email, secret)))
}

// CodeInput is the form of both code pages.
type CodeInput struct {
	Code string `form:"code"`
}

func (in *CodeInput) Validate(v *validate.V) {
	validate.String(v, "code", in.Code).Required().MaxLen(20)
}

func (m *Module) setup(c *web.Ctx) error {
	s, ok, err := m.Guard.Pending(c)
	secret := c.Session().String(setupKey)
	if err != nil || !ok || s.TOTPSecret != "" || secret == "" {
		return orLogin(c, err)
	}
	var in CodeInput
	if err := c.Bind(&in); err != nil {
		return err
	}
	step, ok := auth.VerifyTOTP(secret, in.Code, m.a.Clock.Now(), 0)
	if !ok {
		v := validate.New()
		v.Add("code", "staff.wrong_code")
		return v.Err()
	}
	codes, hashes := auth.NewBackupCodes(10)
	s.TOTPSecret = m.a.Crypt.EncryptString(secret, s.ID)
	if _, err := m.a.DB.Exec(c.Context(), "update staff set totp_secret = $2, totp_last_step = $3, backup_codes = $4 where id = $1",
		s.ID, s.TOTPSecret, step, hashes); err != nil {
		return err
	}
	c.Session().Delete(setupKey)
	m.Guard.Login(c, s) // the pending session's fingerprint predates the secret
	return c.Render(BackupCodes(codes))
}

func (m *Module) showCode(c *web.Ctx) error {
	if _, ok, err := m.Guard.Pending(c); err != nil || !ok {
		return orLogin(c, err)
	}
	return c.Render(Code())
}

// code checks the authenticator code (or a backup code) of a staff member who passed the password.
func (m *Module) code(c *web.Ctx) error {
	s, ok, err := m.Guard.Pending(c)
	if err != nil || !ok || s.TOTPSecret == "" {
		return orLogin(c, err)
	}
	var in CodeInput
	if err := c.Bind(&in); err != nil {
		return err
	}
	ctx := c.Context()
	key := "staff-code:" + s.ID
	wrong := func() error {
		v := validate.New()
		if locked, err := m.lockout.Fail(ctx, key); err != nil {
			return err
		} else if locked {
			m.Guard.CancelPending(c)
		}
		v.Add("code", "staff.wrong_code")
		return v.Err()
	}
	if locked, _, err := m.lockout.Locked(ctx, key); err != nil {
		return err
	} else if locked {
		m.Guard.CancelPending(c)
		return c.Redirect("/login")
	}
	if strings.ContainsAny(in.Code, "-abcdefghjkmnpqrstuvwxyzABCDEFGHJKMNPQRSTUVWXYZ") {
		remaining, ok := auth.UseBackupCode(s.BackupCodes, in.Code)
		if !ok {
			return wrong()
		}
		if _, err := m.a.DB.Exec(ctx, "update staff set backup_codes = $2 where id = $1", s.ID, remaining); err != nil {
			return err
		}
	} else {
		secret, err := m.a.Crypt.DecryptString(s.TOTPSecret, s.ID)
		if err != nil {
			return fmt.Errorf("staff %s: totp secret: %w", s.ID, err)
		}
		step, ok := auth.VerifyTOTP(secret, in.Code, m.a.Clock.Now(), s.TOTPLastStep)
		if !ok {
			return wrong()
		}
		// conditional: two requests with the same code cannot both succeed
		tag, err := m.a.DB.Exec(ctx, "update staff set totp_last_step = $2 where id = $1 and totp_last_step < $2", s.ID, step)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return wrong()
		}
	}
	if err := m.lockout.Clear(ctx, key); err != nil {
		return err
	}
	if _, err := m.Guard.CompletePending(c); err != nil {
		return orLogin(c, err)
	}
	return m.Guard.Intended(c)
}

func orLogin(c *web.Ctx, err error) error {
	if err != nil && !errors.Is(err, auth.ErrNoUser) {
		return err
	}
	return c.Redirect("/login")
}

func isNotFound(err error) bool { return db.IsNotFound(err) }

// Create adds a staff member (the staff:create command, seeders, tests).
func (m *Module) Create(ctx context.Context, email, name, password string) (*Staff, error) {
	hash, err := auth.HashPassword(password)
	if err != nil {
		return nil, err
	}
	now := m.a.Clock.Now()
	s := &Staff{ID: ids.NewAt(now), Email: email, Name: name, PasswordHash: hash}
	_, err = m.a.DB.Exec(ctx, "insert into staff (id, email, name, password_hash, created_at) values ($1, $2, $3, $4, $5)",
		s.ID, email, name, hash, now)
	return s, err
}

func (m *Module) Commands() []app.Command {
	return []app.Command{{Name: "staff:create", Usage: "staff:create <email> <name>: add a staff member (prints their password)",
		Run: func(ctx context.Context, args []string) error {
			if len(args) != 2 {
				return errors.New("usage: staff:create <email> <name>")
			}
			b := make([]byte, 15)
			_, _ = rand.Read(b)
			password := base64.RawURLEncoding.EncodeToString(b)
			if _, err := m.Create(ctx, args[0], args[1], password); err != nil {
				return err
			}
			fmt.Printf("%s can sign in with the password %s\nand will set up an authenticator app at the first sign-in.\n", args[0], password)
			return nil
		}}}
}

// Seed adds admin@example.com with the password "password" (development only).
func (m *Module) Seed(ctx context.Context) error {
	_, err := m.Create(ctx, "admin@example.com", "Admin", "password")
	return err
}
