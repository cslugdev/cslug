package web

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net"
	"net/http"
	"time"
)

// responseWriter runs hooks (saving the session) just before the response starts, and remembers the status.
type responseWriter struct {
	http.ResponseWriter
	status int
	wrote  bool
	before []func()
}

func (w *responseWriter) start(code int) {
	if w.wrote {
		return
	}
	w.wrote = true
	w.status = code
	for _, fn := range w.before {
		fn()
	}
}

func (w *responseWriter) WriteHeader(code int) {
	if w.wrote {
		return
	}
	w.start(code)
	w.ResponseWriter.WriteHeader(code)
}

func (w *responseWriter) Write(b []byte) (int, error) {
	if !w.wrote {
		w.WriteHeader(w.status)
	}
	return w.ResponseWriter.Write(b)
}

func (w *responseWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *responseWriter) Flush() {
	if !w.wrote {
		w.WriteHeader(w.status)
	}
	http.NewResponseController(w.ResponseWriter).Flush()
}

func (w *responseWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	return http.NewResponseController(w.ResponseWriter).Hijack()
}

type requestIDKey struct{}

// RequestID is the request's id (also sent as X-Request-Id).
func RequestID(ctx context.Context) string { id, _ := ctx.Value(requestIDKey{}).(string); return id }

// loggingWriter records the status for the access log.
type loggingWriter struct {
	http.ResponseWriter
	status int
	bytes  int
}

func (w *loggingWriter) WriteHeader(code int) {
	if w.status == 0 {
		w.status = code
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *loggingWriter) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	n, err := w.ResponseWriter.Write(b)
	w.bytes += n
	return n, err
}

func (w *loggingWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (r *Router) logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		start := time.Now()
		id := req.Header.Get("X-Request-Id")
		if id == "" || len(id) > 64 {
			b := make([]byte, 8)
			_, _ = rand.Read(b)
			id = hex.EncodeToString(b)
		}
		w.Header().Set("X-Request-Id", id)
		req = req.WithContext(context.WithValue(req.Context(), requestIDKey{}, id))
		lw := &loggingWriter{ResponseWriter: w}
		defer func() {
			if p := recover(); p != nil && !errors.Is(asError(p), http.ErrAbortHandler) {
				r.cfg.Logger.Error("request.panic", "panic", p, "request_id", id)
				if lw.status == 0 {
					http.Error(lw, "Internal Server Error", http.StatusInternalServerError)
				}
			}
			if req.URL.Path == "/_health" {
				return
			}
			status := lw.status
			if status == 0 {
				status = http.StatusOK
			}
			r.cfg.Logger.Info("request", "method", req.Method, "host", req.Host, "path", req.URL.Path, "status", status,
				"ms", time.Since(start).Milliseconds(), "bytes", lw.bytes, "request_id", id)
		}()
		next.ServeHTTP(lw, req)
	})
}

func asError(p any) error {
	if err, ok := p.(error); ok {
		return err
	}
	return nil
}

func securityHeaders(cfg Config, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		if cfg.Secure {
			h.Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
		}
		if cfg.CSP != "" {
			h.Set("Content-Security-Policy", cfg.CSP)
		}
		next.ServeHTTP(w, req)
	})
}
