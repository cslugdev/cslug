package session_test

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/cslugdev/cslug/clock"
	"github.com/cslugdev/cslug/session"
)

type browser struct {
	t       *testing.T
	m       *session.Manager
	cookies []*http.Cookie
}

// visit runs fn as one request, carrying the cookies like a browser.
func (b *browser) visit(fn func(s *session.Session)) {
	r := httptest.NewRequest("GET", "/", nil)
	for _, c := range b.cookies {
		r.AddCookie(c)
	}
	s := b.m.Start(r)
	fn(s)
	w := httptest.NewRecorder()
	if err := s.Commit(w); err != nil {
		b.t.Fatal(err)
	}
	for _, c := range w.Result().Cookies() {
		if c.MaxAge < 0 {
			b.cookies = nil
		} else {
			b.cookies = []*http.Cookie{c}
		}
	}
}

func TestValuesPersistAndFlashLastsOneRequest(t *testing.T) {
	store := &session.MemoryStore{}
	b := &browser{t: t, m: session.NewManager(store, session.Config{}, nil)}
	b.visit(func(s *session.Session) {
		if s.Has("x") {
			t.Fatal("empty session has x")
		}
	})
	if store.Len() != 0 || len(b.cookies) != 0 {
		t.Fatal("an untouched session was saved")
	}
	b.visit(func(s *session.Session) { s.Put("user", "u1"); s.Flash("notice", "saved") })
	b.visit(func(s *session.Session) {
		var notice string
		if s.String("user") != "u1" || !s.Flashed("notice", &notice) || notice != "saved" {
			t.Fatal("lost values", s.String("user"), notice)
		}
	})
	b.visit(func(s *session.Session) {
		if s.Has("notice") || s.String("user") != "u1" {
			t.Fatal("flash outlived its request")
		}
	})
}

func TestRegenerateChangesTheCookieAndDestroyClearsIt(t *testing.T) {
	store := &session.MemoryStore{}
	b := &browser{t: t, m: session.NewManager(store, session.Config{}, nil)}
	b.visit(func(s *session.Session) { s.Put("cart", 2) })
	before := b.cookies[0].Value
	b.visit(func(s *session.Session) { s.Regenerate() })
	if b.cookies[0].Value == before || store.Len() != 1 {
		t.Fatal("not regenerated")
	}
	b.visit(func(s *session.Session) {
		var n int
		if !s.Get("cart", &n) || n != 2 {
			t.Fatal("data lost on regenerate")
		}
		s.Destroy()
	})
	if store.Len() != 0 || b.cookies != nil {
		t.Fatal("not destroyed")
	}
}

func TestIdleAndAbsoluteExpiry(t *testing.T) {
	clk := clock.NewFake(time.Date(2027, 1, 1, 9, 0, 0, 0, time.UTC))
	b := &browser{t: t, m: session.NewManager(&session.MemoryStore{}, session.Config{Idle: time.Hour, Absolute: 3 * time.Hour}, clk.Now)}
	b.visit(func(s *session.Session) { s.Put("k", 1) })
	for range 5 { // keep it alive every 40 minutes...
		clk.Advance(40 * time.Minute)
		b.visit(func(s *session.Session) {})
	}
	// ...until 3h20 have passed: past the absolute limit
	b.visit(func(s *session.Session) {
		if s.Has("k") {
			t.Fatal("outlived the absolute limit")
		}
	})
	b.visit(func(s *session.Session) { s.Put("k", 1) })
	clk.Advance(61 * time.Minute)
	b.visit(func(s *session.Session) {
		if s.Has("k") {
			t.Fatal("outlived the idle limit")
		}
	})
}
