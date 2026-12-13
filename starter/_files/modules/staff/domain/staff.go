// Package domain is the team's accounts, without HTTP: a password, then a code from an authenticator app (set up at
// the first sign-in), with backup codes; five wrong passwords lock the account for 15 minutes, five wrong codes too.
package domain

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"

	"github.com/cslugdev/cslug/app"
	"github.com/cslugdev/cslug/auth"
	"github.com/cslugdev/cslug/db"
	"github.com/cslugdev/cslug/ids"
	"github.com/cslugdev/cslug/validate"
)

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

// ErrLocked: too many wrong codes; the sign-in starts over.
var ErrLocked = errors.New("staff: too many wrong codes")

// Accounts finds staff and checks what they sign in with.
type Accounts struct {
	a       *app.App
	lockout auth.Lockout
}

func NewAccounts(a *app.App) *Accounts {
	return &Accounts{a: a, lockout: auth.Lockout{Limiter: a.Limiter}}
}

const columns = "id, email, name, password_hash, coalesce(totp_secret, ''), totp_last_step, backup_codes"

func (s *Accounts) scan(ctx context.Context, where string, arg any) (*Staff, error) {
	var st Staff
	err := s.a.DB.QueryRow(ctx, "select "+columns+" from staff where "+where, arg).
		Scan(&st.ID, &st.Email, &st.Name, &st.PasswordHash, &st.TOTPSecret, &st.TOTPLastStep, &st.BackupCodes)
	return &st, err
}

// Find is the staff member with this id.
func (s *Accounts) Find(ctx context.Context, id string) (*Staff, error) {
	return s.scan(ctx, "id = $1", id)
}

// Authenticate checks a password. Unknown addresses take as long; a hash made with older parameters is redone.
func (s *Accounts) Authenticate(ctx context.Context, email, password string) (*Staff, error) {
	key := "staff:" + strings.ToLower(email)
	if locked, retry, err := s.lockout.Locked(ctx, key); err != nil {
		return nil, err
	} else if locked {
		return nil, validate.Fail("email", "staff.locked", "minutes", int(math.Ceil(retry.Minutes())))
	}
	st, err := s.scan(ctx, "lower(email) = lower($1)", email)
	hash := ""
	if err == nil {
		hash = st.PasswordHash
	} else if !db.IsNotFound(err) {
		return nil, err
	}
	ok, rehash := auth.CheckPassword(hash, password)
	if !ok {
		if locked, err := s.lockout.Fail(ctx, key); err != nil {
			return nil, err
		} else if locked {
			return nil, validate.Fail("email", "staff.locked", "minutes", 15)
		}
		return nil, validate.Fail("email", "staff.failed")
	}
	if err := s.lockout.Clear(ctx, key); err != nil {
		return nil, err
	}
	if rehash {
		if st.PasswordHash, err = auth.HashPassword(password); err != nil {
			return nil, err
		}
		if _, err := s.a.DB.Exec(ctx, "update staff set password_hash = $2 where id = $1", st.ID, st.PasswordHash); err != nil {
			return nil, err
		}
	}
	return st, nil
}

// SetUpAuthenticator keeps the secret once a code from the app matches it, and returns the backup codes (shown once).
func (s *Accounts) SetUpAuthenticator(ctx context.Context, st *Staff, secret, code string) ([]string, error) {
	step, ok := auth.VerifyTOTP(secret, code, s.a.Clock.Now(), 0)
	if !ok {
		return nil, validate.Fail("code", "staff.wrong_code")
	}
	codes, hashes := auth.NewBackupCodes(10)
	st.TOTPSecret = s.a.Crypt.EncryptString(secret, st.ID)
	_, err := s.a.DB.Exec(ctx, "update staff set totp_secret = $2, totp_last_step = $3, backup_codes = $4 where id = $1",
		st.ID, st.TOTPSecret, step, hashes)
	return codes, err
}

// CheckCode checks an authenticator code, or a backup code (used up). locked reports that this sign-in must start
// over: after the fifth wrong code (err is then "wrong code"), or already (err is ErrLocked).
func (s *Accounts) CheckCode(ctx context.Context, st *Staff, code string) (locked bool, err error) {
	key := "staff-code:" + st.ID
	if locked, _, err := s.lockout.Locked(ctx, key); err != nil {
		return false, err
	} else if locked {
		return true, ErrLocked
	}
	wrong := func() (bool, error) {
		locked, err := s.lockout.Fail(ctx, key)
		if err != nil {
			return false, err
		}
		return locked, validate.Fail("code", "staff.wrong_code")
	}
	if strings.ContainsAny(code, "-abcdefghjkmnpqrstuvwxyzABCDEFGHJKMNPQRSTUVWXYZ") {
		remaining, ok := auth.UseBackupCode(st.BackupCodes, code)
		if !ok {
			return wrong()
		}
		if _, err := s.a.DB.Exec(ctx, "update staff set backup_codes = $2 where id = $1", st.ID, remaining); err != nil {
			return false, err
		}
	} else {
		secret, err := s.a.Crypt.DecryptString(st.TOTPSecret, st.ID)
		if err != nil {
			return false, fmt.Errorf("staff %s: totp secret: %w", st.ID, err)
		}
		step, ok := auth.VerifyTOTP(secret, code, s.a.Clock.Now(), st.TOTPLastStep)
		if !ok {
			return wrong()
		}
		// conditional: two requests with the same code cannot both succeed
		tag, err := s.a.DB.Exec(ctx, "update staff set totp_last_step = $2 where id = $1 and totp_last_step < $2", st.ID, step)
		if err != nil {
			return false, err
		}
		if tag.RowsAffected() == 0 {
			return wrong()
		}
	}
	return false, s.lockout.Clear(ctx, key)
}

// Create adds a staff member (the staff:create command, seeders, tests).
func (s *Accounts) Create(ctx context.Context, email, name, password string) (*Staff, error) {
	hash, err := auth.HashPassword(password)
	if err != nil {
		return nil, err
	}
	now := s.a.Clock.Now()
	st := &Staff{ID: ids.NewAt(now), Email: email, Name: name, PasswordHash: hash}
	_, err = s.a.DB.Exec(ctx, "insert into staff (id, email, name, password_hash, created_at) values ($1, $2, $3, $4, $5)",
		st.ID, email, name, hash, now)
	return st, err
}
