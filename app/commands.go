package app

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"

	"github.com/cslugdev/cslug/crypt"
)

// Command is something the app's binary does: `app <name> [args]`.
type Command struct {
	Name  string
	Usage string
	Run   func(ctx context.Context, args []string) error
}

// Command adds a command to the binary.
func (a *App) Command(c Command) { a.commands[c.Name] = c }

// Run runs the command named by args[0] (serve when none) and returns the exit code.
func (a *App) Run(args []string) int {
	defer a.Close()
	name := "serve"
	if len(args) > 0 {
		name, args = args[0], args[1:]
	}
	cmd, ok := a.commands[name]
	if !ok {
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n", name)
		a.usage(os.Stderr)
		return 2
	}
	if err := cmd.Run(context.Background(), args); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		return 1
	}
	return 0
}

func (a *App) usage(w io.Writer) {
	names := make([]string, 0, len(a.commands))
	for n := range a.commands {
		names = append(names, n)
	}
	slices.Sort(names)
	tw := tabwriter.NewWriter(w, 0, 2, 2, ' ', 0)
	fmt.Fprintln(tw, "commands:")
	for _, n := range names {
		fmt.Fprintf(tw, "  %s\t%s\n", n, a.commands[n].Usage)
	}
	tw.Flush()
}

func (a *App) registerCommands() {
	a.Command(Command{Name: "help", Usage: "list the commands", Run: func(context.Context, []string) error {
		a.usage(os.Stdout)
		return nil
	}})
	a.Command(Command{Name: "serve", Usage: "run the web server, workers and scheduler (--migrate: migrate first)", Run: func(ctx context.Context, args []string) error {
		fs := flag.NewFlagSet("serve", flag.ContinueOnError)
		migrate := fs.Bool("migrate", false, "apply pending migrations first")
		if err := fs.Parse(args); err != nil {
			return err
		}
		if *migrate {
			if err := a.migrate(ctx); err != nil {
				return err
			}
		}
		return a.Serve(ctx)
	}})
	a.Command(Command{Name: "migrate", Usage: "apply pending migrations", Run: func(ctx context.Context, _ []string) error {
		return a.migrate(ctx)
	}})
	a.Command(Command{Name: "rollback", Usage: "roll back the last batch (or: rollback <batches>)", Run: func(ctx context.Context, args []string) error {
		n := 1
		if len(args) > 0 {
			var err error
			if n, err = strconv.Atoi(args[0]); err != nil || n < 1 {
				return errors.New("rollback: give a number of batches")
			}
		}
		m, err := a.Migrator()
		if err != nil {
			return err
		}
		done, err := m.Rollback(ctx, n)
		if len(done) == 0 && err == nil {
			fmt.Println("nothing to roll back")
		}
		return err
	}})
	a.Command(Command{Name: "migrate:status", Usage: "list migrations and whether they ran", Run: func(ctx context.Context, _ []string) error {
		m, err := a.Migrator()
		if err != nil {
			return err
		}
		st, err := m.Status(ctx)
		if err != nil {
			return err
		}
		tw := tabwriter.NewWriter(os.Stdout, 0, 2, 2, ' ', 0)
		fmt.Fprintln(tw, "MODULE\tMIGRATION\tBATCH")
		for _, s := range st {
			batch := "pending"
			if s.Batch > 0 {
				batch = strconv.Itoa(s.Batch)
			}
			fmt.Fprintf(tw, "%s\t%s\t%s\n", s.Module, s.Name, batch)
		}
		return tw.Flush()
	}})
	a.Command(Command{Name: "fresh", Usage: "drop everything, migrate (--seed: then seed); never in production", Run: func(ctx context.Context, args []string) error {
		if a.Config.Production() {
			return errors.New("fresh is refused in production")
		}
		if err := a.DB.Fresh(ctx); err != nil {
			return err
		}
		if err := a.migrate(ctx); err != nil {
			return err
		}
		if slices.Contains(args, "--seed") {
			return a.Seed(ctx, "")
		}
		return nil
	}})
	a.Command(Command{Name: "seed", Usage: "fill the database with development data (or: seed <module>)", Run: func(ctx context.Context, args []string) error {
		if a.Config.Env == "production" {
			return errors.New("seed is refused in production")
		}
		only := ""
		if len(args) > 0 {
			only = args[0]
		}
		return a.Seed(ctx, only)
	}})
	a.Command(Command{Name: "routes", Usage: "list the routes", Run: func(context.Context, []string) error {
		tw := tabwriter.NewWriter(os.Stdout, 0, 2, 2, ' ', 0)
		fmt.Fprintln(tw, "HOST\tMETHOD\tPATH")
		for _, r := range a.Router.Routes() {
			host := r.Host
			if host == "" {
				host = "*"
			}
			fmt.Fprintf(tw, "%s\t%s\t%s\n", host, r.Method, r.Path)
		}
		return tw.Flush()
	}})
	a.Command(Command{Name: "queue:work", Usage: "run the job workers without the web server (--once: run due jobs, then exit)", Run: func(ctx context.Context, args []string) error {
		if slices.Contains(args, "--once") {
			n, err := a.Queue.Drain(ctx, 0)
			fmt.Printf("%d jobs run\n", n)
			return err
		}
		ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
		defer stop()
		return a.Queue.Run(ctx)
	}})
	a.Command(Command{Name: "queue:failed", Usage: "list the jobs that failed for good", Run: func(ctx context.Context, _ []string) error {
		failed, err := a.Queue.Failed(ctx, 100)
		if err != nil {
			return err
		}
		tw := tabwriter.NewWriter(os.Stdout, 0, 2, 2, ' ', 0)
		fmt.Fprintln(tw, "ID\tKIND\tQUEUE\tATTEMPTS\tFAILED AT\tERROR")
		for _, f := range failed {
			msg, _, _ := strings.Cut(f.Error, "\n")
			fmt.Fprintf(tw, "%d\t%s\t%s\t%d\t%s\t%s\n", f.ID, f.Kind, f.Queue, f.Attempts, f.FailedAt.In(a.Location).Format(time.DateTime), msg)
		}
		return tw.Flush()
	}})
	a.Command(Command{Name: "queue:retry", Usage: "queue:retry <id>|all: put failed jobs back on their queue", Run: func(ctx context.Context, args []string) error {
		if len(args) != 1 {
			return errors.New("usage: queue:retry <id>|all")
		}
		var id int64
		if args[0] != "all" {
			var err error
			if id, err = strconv.ParseInt(args[0], 10, 64); err != nil || id < 1 {
				return errors.New("usage: queue:retry <id>|all")
			}
		}
		n, err := a.Queue.Retry(ctx, id)
		fmt.Printf("%d jobs queued again\n", n)
		return err
	}})
	a.Command(Command{Name: "schedule:list", Usage: "list the scheduled tasks and their next run", Run: func(context.Context, []string) error {
		tw := tabwriter.NewWriter(os.Stdout, 0, 2, 2, ' ', 0)
		fmt.Fprintln(tw, "TASK\tSCHEDULE\tZONE\tNEXT RUN")
		for _, t := range a.Scheduler.Tasks() {
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", t.Name, t.Spec, t.Location(), a.Scheduler.Next(t).Format("2006-01-02 15:04 MST"))
		}
		return tw.Flush()
	}})
	a.Command(Command{Name: "schedule:run", Usage: "schedule:run <task>: run a scheduled task now", Run: func(ctx context.Context, args []string) error {
		if len(args) != 1 {
			return errors.New("usage: schedule:run <task>")
		}
		return a.Scheduler.RunNow(ctx, args[0])
	}})
	a.Command(Command{Name: "key:generate", Usage: "print a new APP_KEY", Run: func(context.Context, []string) error {
		fmt.Println(crypt.GenerateKey())
		return nil
	}})
	a.Command(Command{Name: "make:migration", Usage: "make:migration <module> <name>: a new migration file", Run: func(_ context.Context, args []string) error {
		if len(args) != 2 {
			return errors.New("usage: make:migration <module> <name>")
		}
		path, err := MakeMigration("modules", args[0], args[1], a.Clock.Now().UTC().Format("20060102_150405"))
		if err == nil {
			fmt.Println("created", path)
		}
		return err
	}})
}

func (a *App) migrate(ctx context.Context) error {
	m, err := a.Migrator()
	if err != nil {
		return err
	}
	done, err := m.Up(ctx)
	if err == nil && len(done) == 0 {
		a.Log.Info("migrate.nothing_to_do")
	}
	return err
}

// Seed runs the seeders of every module (or only one), in mount order.
func (a *App) Seed(ctx context.Context, only string) error {
	found := only == ""
	for _, m := range a.modules {
		s, ok := m.(Seedable)
		if !ok || (only != "" && m.Name() != only) {
			continue
		}
		found = true
		if err := s.Seed(ctx); err != nil {
			return fmt.Errorf("seed %s: %w", m.Name(), err)
		}
		a.Log.Info("seeded", "module", m.Name())
	}
	if !found {
		return fmt.Errorf("no module %q with seeders", only)
	}
	return nil
}

var migrationName = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

// MakeMigration writes <dir>/<module>/migrations/<stamp>_<name>.sql with the up and down markers.
func MakeMigration(dir, module, name, stamp string) (string, error) {
	if !migrationName.MatchString(name) {
		return "", errors.New("migration names are snake_case: create_orders")
	}
	if st, err := os.Stat(filepath.Join(dir, module)); err != nil || !st.IsDir() {
		return "", fmt.Errorf("no module folder %s", filepath.Join(dir, module))
	}
	folder := filepath.Join(dir, module, "migrations")
	if err := os.MkdirAll(folder, 0o755); err != nil {
		return "", err
	}
	path := filepath.Join(folder, stamp+"_"+name+".sql")
	body := "-- migrate:up\n\n\n-- migrate:down\n\n"
	if strings.HasPrefix(name, "create_") {
		table := strings.TrimPrefix(name, "create_")
		body = fmt.Sprintf("-- migrate:up\ncreate table %s (\n  id uuid primary key, -- UUIDv7, made by the app (ids.New)\n  created_at timestamptz not null default now(),\n  updated_at timestamptz not null default now()\n);\n\n-- migrate:down\ndrop table %s;\n", table, table)
	}
	return path, os.WriteFile(path, []byte(body), 0o644)
}
