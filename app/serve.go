package app

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"path"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/cslugdev/cslug/web"
	"golang.org/x/sync/errgroup"
)

// registerBuiltins adds the health check and the built assets.
func (a *App) registerBuiltins() {
	a.Router.Handle("GET /_health", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		if err := a.DB.Pool().Ping(ctx); err != nil {
			http.Error(w, "database unreachable", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "text/plain")
		_, _ = w.Write([]byte("ok"))
	}))
	public := a.Assets.PublicDir
	build := http.StripPrefix("/build/", http.FileServer(http.Dir(filepath.Join(public, "build"))))
	a.Router.Handle("GET /build/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/build/.vite/") {
			http.NotFound(w, r)
			return
		}
		// file names carry their content hash: cache them for good
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		build.ServeHTTP(w, r)
	}))
}

// mountFallback answers what no route matched: a file of public/ (favicon.ico, robots.txt), else the 404 page.
func (a *App) mountFallback() {
	if a.fallbackMounted {
		return
	}
	a.fallbackMounted = true
	public := a.Assets.PublicDir
	files := http.FileServer(http.Dir(public))
	a.Router.Group("", func(g *web.Group) {
		g.Handle("GET", "/{path...}", func(c *web.Ctx) error {
			p := path.Clean("/" + c.Param("path"))
			if p != "/" && !strings.HasPrefix(p, "/build/") {
				if st, err := os.Stat(filepath.Join(public, filepath.FromSlash(p))); err == nil && !st.IsDir() {
					c.Writer().Header().Set("Cache-Control", "public, max-age=3600")
					files.ServeHTTP(c.Writer(), c.R)
					return nil
				}
			}
			return web.NotFound()
		})
	})
}

// Serve runs the web server and the background tasks until SIGINT or SIGTERM, then shuts down gracefully.
func (a *App) Serve(ctx context.Context) error {
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	srv := &http.Server{
		Addr:              fmt.Sprintf(":%d", a.Config.Port),
		Handler:           a.Router,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       60 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    64 << 10,
	}
	g, gctx := errgroup.WithContext(ctx)
	g.Go(func() error {
		if a.Config.TLSCert != "" {
			a.Log.Info("http.listening", "url", fmt.Sprintf("https://localhost:%d/", a.Config.Port), "env", a.Config.Env)
			if err := srv.ListenAndServeTLS(a.Config.TLSCert, a.Config.TLSKey); err != nil && !errors.Is(err, http.ErrServerClosed) {
				return err
			}
			return nil
		}
		a.Log.Info("http.listening", "url", fmt.Sprintf("http://localhost:%d/", a.Config.Port), "env", a.Config.Env)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			return err
		}
		return nil
	})
	for _, fn := range a.background {
		g.Go(func() error { return fn(gctx) })
	}
	g.Go(func() error {
		<-gctx.Done()
		a.Log.Info("http.shutting_down")
		sctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		return srv.Shutdown(sctx)
	})
	return g.Wait()
}
