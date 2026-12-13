package auth

import (
	"context"
	"net/http"
	"sync"

	"github.com/cslugdev/cslug/web"
)

// Gate decides what users may do. Abilities are named; an undefined ability is denied.
//
//	gate := auth.NewGate()
//	auth.Rule(gate, "reports.view", func(ctx context.Context, s *Staff) bool { return s.Role == "admin" })
//	auth.Ability(gate, "booking.cancel", func(ctx context.Context, t *Traveller, b *Booking) bool { return b.TravellerID == t.ID })
//	if err := gate.Authorize(ctx, user, "booking.cancel", booking); err != nil { return err }   // 403
type Gate struct {
	mu        sync.RWMutex
	abilities map[string]func(ctx context.Context, user any, args []any) bool
	before    []func(ctx context.Context, user any, ability string) (allow, decided bool)
}

// NewGate makes an empty gate.
func NewGate() *Gate {
	return &Gate{abilities: map[string]func(context.Context, any, []any) bool{}}
}

// Define adds an ability over any user and arguments.
func (g *Gate) Define(ability string, fn func(ctx context.Context, user any, args []any) bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if _, dup := g.abilities[ability]; dup {
		panic("auth: ability " + ability + " defined twice")
	}
	g.abilities[ability] = fn
}

// Before runs ahead of every check: decided=true settles it (a super-admin), else the ability decides.
func (g *Gate) Before(fn func(ctx context.Context, user any, ability string) (allow, decided bool)) {
	g.mu.Lock()
	g.before = append(g.before, fn)
	g.mu.Unlock()
}

// Rule adds an ability about the user alone. Other kinds of user are denied.
func Rule[U any](g *Gate, ability string, fn func(ctx context.Context, u U) bool) {
	g.Define(ability, func(ctx context.Context, user any, _ []any) bool {
		u, ok := user.(U)
		return ok && fn(ctx, u)
	})
}

// Ability adds an ability about the user and one subject (a booking). Other kinds of user or subject are denied.
func Ability[U, T any](g *Gate, ability string, fn func(ctx context.Context, u U, subject T) bool) {
	g.Define(ability, func(ctx context.Context, user any, args []any) bool {
		u, ok := user.(U)
		if !ok || len(args) != 1 {
			return false
		}
		t, ok := args[0].(T)
		return ok && fn(ctx, u, t)
	})
}

// Allows reports whether user may do ability (with args).
func (g *Gate) Allows(ctx context.Context, user any, ability string, args ...any) bool {
	g.mu.RLock()
	before := g.before
	fn := g.abilities[ability]
	g.mu.RUnlock()
	for _, b := range before {
		if allow, decided := b(ctx, user, ability); decided {
			return allow
		}
	}
	return fn != nil && fn(ctx, user, args)
}

// Authorize is Allows as an error: a 403 for the handler to return.
func (g *Gate) Authorize(ctx context.Context, user any, ability string, args ...any) error {
	if g.Allows(ctx, user, ability, args...) {
		return nil
	}
	return web.Error{Status: http.StatusForbidden, Reason: "not allowed: " + ability}
}
