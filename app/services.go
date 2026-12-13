package app

import (
	"context"
	"fmt"

	"github.com/cslugdev/cslug/auth"
	"github.com/cslugdev/cslug/mail"
	"github.com/cslugdev/cslug/queue"
	"github.com/cslugdev/cslug/ratelimit"
	"github.com/cslugdev/cslug/schedule"
	"github.com/cslugdev/cslug/session"
	"github.com/cslugdev/cslug/storage"
)

// services builds the rate limiter, queue, scheduler, mailer and storage, and the routes and tasks they bring.
func (a *App) services() error {
	cfg := a.Config
	a.Limiter = ratelimit.New(a.DB, a.Clock)

	qc := a.opts.Queue
	if qc.Workers == 0 {
		qc.Workers = cfg.QueueWorkers
	}
	a.Queue = queue.New(a.DB, a.Clock, a.Log, qc)
	a.Scheduler = schedule.New(a.DB, a.Clock, a.Log, a.Location)

	transport := a.opts.MailTransport
	if transport == nil && cfg.Env == "test" {
		transport = &mail.Fake{}
	}
	if transport == nil {
		var err error
		if transport, err = mail.NewTransport(cfg.Mail, a.Log); err != nil {
			return err
		}
	}
	a.Mail = mail.New(transport, cfg.Mail.FromAddress(), a.I18n)
	a.Mail.UseQueue(a.Queue)
	a.MailPreviews = &mail.Previews{}

	a.Storage = a.opts.Disk
	if a.Storage == nil && cfg.Env == "test" {
		a.Storage = &storage.Memory{Clock: a.Clock}
	}
	if a.Storage == nil {
		sc := cfg.Storage
		switch sc.Disk {
		case "", "local":
			a.Storage = &storage.Local{Root: sc.Root, Crypt: a.Crypt, Clock: a.Clock}
		case "s3":
			a.Storage = &storage.S3{Endpoint: sc.S3Endpoint, Region: sc.S3Region, Bucket: sc.S3Bucket,
				AccessKey: sc.S3AccessKey, SecretKey: sc.S3SecretKey, PathStyle: sc.S3PathStyle, Clock: a.Clock}
		default:
			return fmt.Errorf("STORAGE_DISK: unknown disk %q (local, s3)", sc.Disk)
		}
	}
	if local, ok := a.Storage.(*storage.Local); ok {
		a.Router.Handle("GET /_storage/", local.Handler())
	}
	if !cfg.Production() {
		a.Router.Handle("GET /_mail/", a.MailPreviews.Handler("/_mail"))
	}

	// cslug's own housekeeping
	a.Scheduler.Add("cslug:prune-sessions", "15 3 * * *", func(ctx context.Context) error {
		_, err := session.PGStore{DB: a.DB}.Prune(ctx, a.Clock.Now())
		return err
	})
	a.Scheduler.Add("cslug:prune-used-tokens", "20 3 * * *", func(ctx context.Context) error {
		_, err := auth.PruneUsedTokens(ctx, a.DB, a.Clock.Now())
		return err
	})
	a.Scheduler.Add("cslug:prune-rate-limits", "@hourly", func(ctx context.Context) error {
		_, err := a.Limiter.Prune(ctx)
		return err
	})

	if qc.Workers > 0 {
		a.Background(a.Queue.Run)
	}
	a.Background(a.Scheduler.Run)
	return nil
}
