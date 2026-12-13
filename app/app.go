// Package app ties cslug together: configuration, logger, database, translations, sessions, router and views, the
// app's modules, and the commands its binary answers (serve, migrate, …).
//
//	func main() {
//	    var cfg config.Config                      // embeds app.Config
//	    a := app.Must(app.New(&cfg, app.Options{Lang: lang.FS, Locales: i18n.Config{Locales: []string{"en", "fr"}}}))
//	    a.Mount(site.New(a), pro.New(a))
//	    os.Exit(a.Run(os.Args[1:]))
//	}
package app

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"strings"
	"time"

	"github.com/a-h/templ"
	"github.com/cslugdev/cslug/clock"
	"github.com/cslugdev/cslug/crypt"
	"github.com/cslugdev/cslug/db"
	"github.com/cslugdev/cslug/env"
	"github.com/cslugdev/cslug/i18n"
	"github.com/cslugdev/cslug/mail"
	"github.com/cslugdev/cslug/queue"
	"github.com/cslugdev/cslug/ratelimit"
	"github.com/cslugdev/cslug/schedule"
	"github.com/cslugdev/cslug/session"
	"github.com/cslugdev/cslug/storage"
	"github.com/cslugdev/cslug/view"
	"github.com/cslugdev/cslug/web"
)

// Config is the configuration every app has. Embed it in the app's own config struct.
type Config struct {
	Name string `env:"APP_NAME" default:"cslug"`
	Env  string `env:"APP_ENV" default:"development"` // development, test, staging, production
	URL  string `env:"APP_URL" default:"http://localhost:3000"`
	Key  string `env:"APP_KEY,secret"`
	// PreviousKeys still decrypt and verify (rotation): comma-separated.
	PreviousKeys []string `env:"APP_PREVIOUS_KEYS,secret"`
	Port         int      `env:"PORT" default:"3000"`
	// TLSCert and TLSKey make serve speak HTTPS (development with mkcert; production sits behind the platform's TLS).
	TLSCert     string `env:"TLS_CERT_FILE"`
	TLSKey      string `env:"TLS_KEY_FILE"`
	DatabaseURL string `env:"DATABASE_URL,required,secret"`
	DBMaxConns  int32  `env:"DB_MAX_CONNS" default:"10"`
	LogLevel    string `env:"LOG_LEVEL" default:"info"`
	LogFormat   string `env:"LOG_FORMAT"` // json or text; default: json except in development
	ProxyHops   int    `env:"PROXY_HOPS" default:"0"`
	Timezone    string `env:"APP_TIMEZONE" default:"UTC"`
	Debug       bool   `env:"APP_DEBUG"`
	// QueueWorkers is how many job workers serve runs (0: none, for a web-only process).
	QueueWorkers int `env:"QUEUE_WORKERS" default:"2"`

	Mail    mail.Config
	Storage storage.Config
}

// Production reports whether the app runs in production (or staging, which behaves the same).
func (c Config) Production() bool { return c.Env == "production" || c.Env == "staging" }

// Base returns the embedded Config (so New can read it from the app's own struct).
func (c *Config) Base() *Config { return c }

// Configurable is the app's config struct: anything embedding Config.
type Configurable interface{ Base() *Config }

// Options are the parts that come from the app's code rather than its environment.
type Options struct {
	Lang      fs.FS       // the lang/ folder (an embed.FS rooted above it); nil: no translations
	LangDir   string      // folder inside Lang (default "lang")
	Locales   i18n.Config // the locales offered
	PublicDir string      // served at "/" (default "public")
	Clock     clock.Clock // default: the system clock
	EnvFiles  []string    // default: .env (development only)
	Session   session.Config
	ErrorPage func(c *web.Ctx, status int) templ.Component
	Shared    func(c *web.Ctx) map[string]any // data every island gets
	CSP       string
	Logger    *slog.Logger // default: from LOG_LEVEL and LOG_FORMAT
	// TrustedOrigins may post across origins (CSRF); CSRFExempt patterns skip the check.
	TrustedOrigins []string
	CSRFExempt     []string
	// Queue tunes the job workers (QUEUE_WORKERS sets their number).
	Queue queue.Config
	// MailTransport and Disk replace the ones the configuration names (tests get a mail.Fake and a
	// storage.Memory without asking).
	MailTransport mail.Transport
	Disk          storage.Disk
}

// App is a running application.
type App struct {
	Config   *Config
	Log      *slog.Logger
	DB       *db.DB
	I18n     *i18n.Translator
	Clock    clock.Clock
	Sessions *session.Manager
	Router   *web.Router
	View     *view.Config
	Assets   *view.Assets

	Crypt        *crypt.Crypter
	Limiter      *ratelimit.Limiter
	Queue        *queue.Queue
	Scheduler    *schedule.Scheduler
	Mail         *mail.Mailer
	MailPreviews *mail.Previews
	Storage      storage.Disk
	Location     *time.Location // APP_TIMEZONE

	opts       Options
	modules    []Module
	background []func(ctx context.Context) error
	commands   map[string]Command

	fallbackMounted bool
}

// New loads the configuration into cfg (a pointer to the app's config struct, which embeds Config) and opens the
// database.
func New(cfg Configurable, opts Options) (*App, error) {
	files := opts.EnvFiles
	if files == nil {
		files = []string{".env"}
	}
	if os.Getenv("APP_ENV") == "production" || os.Getenv("APP_ENV") == "staging" {
		files = nil // production reads the real environment only
	}
	if err := env.Load(cfg, env.Files(files...)); err != nil {
		return nil, err
	}
	base := cfg.Base()
	a := &App{Config: base, opts: opts, commands: map[string]Command{}}
	a.Log = opts.Logger
	if a.Log == nil {
		a.Log = newLogger(base)
	}
	a.Clock = opts.Clock
	if a.Clock == nil {
		a.Clock = clock.System{}
	}
	if base.Production() && len(base.Key) < 32 {
		return nil, errors.New("APP_KEY must be at least 32 characters in production")
	}
	key := base.Key
	if key == "" {
		// development and tests only (production refused above): a fixed key, so sessions survive restarts
		key = "cslug-insecure-development-key:" + base.Name
		if base.Env == "development" {
			a.Log.Warn("app.no_key", "hint", "set APP_KEY (run: <app> key:generate)")
		}
	}
	var err error
	if a.Crypt, err = crypt.New(key, base.PreviousKeys...); err != nil {
		return nil, fmt.Errorf("APP_KEY: %w", err)
	}
	if a.Location, err = time.LoadLocation(base.Timezone); err != nil {
		return nil, fmt.Errorf("APP_TIMEZONE: %w", err)
	}
	a.DB, err = db.Open(context.Background(), base.DatabaseURL, db.Options{MaxConns: base.DBMaxConns, MaxConnIdleTime: 5 * time.Minute})
	if err != nil {
		return nil, err
	}
	if opts.Lang != nil {
		dir := opts.LangDir
		if dir == "" {
			dir = "lang"
		}
		if a.I18n, err = i18n.Load(opts.Lang, dir, opts.Locales); err != nil {
			return nil, err
		}
	}
	sc := opts.Session
	if base.Production() {
		sc.Secure = true
	}
	a.Sessions = session.NewManager(session.PGStore{DB: a.DB}, sc, a.Clock.Now)
	public := opts.PublicDir
	if public == "" {
		public = "public"
	}
	a.Assets = view.NewAssets(public)
	a.Assets.Reload = !base.Production()
	a.Assets.Fallback = base.Env == "test"
	tz := base.Timezone
	if tz == "UTC" {
		tz = ""
	}
	a.View = &view.Config{Assets: a.Assets, Timezone: tz, Shared: opts.Shared}
	a.Router = web.New(web.Config{
		Logger:         a.Log,
		Sessions:       a.Sessions,
		I18n:           a.I18n,
		ErrorPage:      opts.ErrorPage,
		Debug:          base.Debug && !base.Production(),
		ProxyHops:      base.ProxyHops,
		TrustedOrigins: opts.TrustedOrigins,
		CSRFExempt:     opts.CSRFExempt,
		Secure:         base.Production(),
		CSP:            opts.CSP,
	})
	a.Router.Use(view.Middleware(a.View))
	if err := a.services(); err != nil {
		return nil, err
	}
	a.registerBuiltins()
	a.registerCommands()
	return a, nil
}

// Must exits with the error's message when New failed (for main).
func Must(a *App, err error) *App {
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	return a
}

// Close releases the database.
func (a *App) Close() { a.DB.Close() }

// Background runs fn beside the web server for as long as serve runs (queue workers, scheduler); fn returns when ctx
// is cancelled.
func (a *App) Background(fn func(ctx context.Context) error) { a.background = append(a.background, fn) }

func newLogger(c *Config) *slog.Logger {
	var level slog.Level
	_ = level.UnmarshalText([]byte(strings.ToUpper(c.LogLevel)))
	format := c.LogFormat
	if format == "" {
		format = "json"
		if c.Env == "development" {
			format = "text"
		}
	}
	if c.Env == "test" && level < slog.LevelWarn {
		level = slog.LevelWarn // tests show problems only
	}
	o := &slog.HandlerOptions{Level: level}
	if format == "text" {
		return slog.New(slog.NewTextHandler(os.Stderr, o))
	}
	return slog.New(slog.NewJSONHandler(os.Stderr, o))
}
