// cslug is the framework's command: `cslug new <name>` makes an app, `cslug dev` runs one in development. An app's
// own binary does the rest (serve, migrate, routes, …).
package main

import (
	"errors"
	"flag"
	"fmt"
	"github.com/cslugdev/cslug/crypt"
	"io/fs"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"

	"github.com/cslugdev/cslug/app"
	"github.com/cslugdev/cslug/starter"
)

const version = "0.2.0"

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	var err error
	switch os.Args[1] {
	case "new":
		err = newApp(os.Args[2:])
	case "dev":
		err = dev(os.Args[2:])
	case "key":
		fmt.Println(crypt.GenerateKey())
	case "make:module", "make:handler", "make:input", "make:view", "make:test", "make:migration":
		err = scaffold(os.Args[1], os.Args[2:])
	case "version", "--version", "-v":
		fmt.Println("cslug", version)
	case "help", "--help", "-h":
		usage()
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n", os.Args[1])
		usage()
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Print(`cslug ` + version + `

  cslug new <name> [--local <path to cslug>] [--no-npm]   make an app in ./<name>
  cslug dev                                               run the app: Go (rebuilt on change) and Vite
  cslug key                                               print a new APP_KEY

In an app's folder, files laid out the cslug way (see the README's "Project layout"):
  cslug make:module <name>                                a module: routes, handlers, inputs, domain, views,
                                                          migrations, tests
  cslug make:handler <module> <Name>                      a handler          handlers/<name>.go
  cslug make:input <module> <Name>                        a form and rules   inputs/<name>.go
  cslug make:view <module> <Name>                         a templ page       views/<name>.templ
  cslug make:test <module> <Name>                         a feature test     tests/<name>_test.go
  cslug make:migration <module> <name>                    a migration        migrations/<stamp>_<name>.sql

In an app, its own binary does the rest: go run . help
`)
}

var appName = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)

func newApp(args []string) error {
	fset := flag.NewFlagSet("new", flag.ContinueOnError)
	local := fset.String("local", os.Getenv("CSLUG_LOCAL"), "use a local copy of cslug (replace directive)")
	noNPM := fset.Bool("no-npm", false, "skip npm install")
	// flags may come after the name
	var name string
	rest := args
	for len(rest) > 0 {
		if err := fset.Parse(rest); err != nil {
			return err
		}
		rest = fset.Args()
		if len(rest) > 0 {
			if name != "" {
				return errors.New("usage: cslug new <name>")
			}
			name, rest = rest[0], rest[1:]
		}
	}
	if !appName.MatchString(name) {
		return errors.New("give the app a lowercase name: cslug new shop")
	}
	if _, err := os.Stat(name); err == nil {
		return fmt.Errorf("%s already exists", name)
	}
	dir, _ := filepath.Abs(name)
	err := fs.WalkDir(starter.Files, starter.Root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel := strings.TrimPrefix(strings.TrimPrefix(p, starter.Root), "/")
		if rel == "gitignore" {
			rel = ".gitignore"
		}
		target := filepath.Join(dir, filepath.FromSlash(rel))
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		b, err := starter.Files.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(target, []byte(strings.ReplaceAll(string(b), "cslugapp", name)), 0o644)
	})
	if err != nil {
		return err
	}
	gomod := fmt.Sprintf("module %s\n\ngo 1.27\n\ntool github.com/a-h/templ/cmd/templ\n\nrequire (\n\tgithub.com/a-h/templ %s\n\tgithub.com/cslugdev/cslug v%s\n)\n", name, starter.TemplVersion, version)
	if *local != "" {
		abs, _ := filepath.Abs(*local)
		gomod += fmt.Sprintf("\nreplace github.com/cslugdev/cslug => %s\n", abs)
	}
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte(gomod), 0o644); err != nil {
		return err
	}
	if example, err := os.ReadFile(filepath.Join(dir, ".env.example")); err == nil {
		env := strings.Replace(string(example), "\nAPP_KEY=\n", "\nAPP_KEY="+crypt.GenerateKey()+"\n", 1)
		_ = os.WriteFile(filepath.Join(dir, ".env"), []byte(env), 0o600)
	}
	if *local != "" {
		// until @cslug/client is published, use the local copy
		abs, _ := filepath.Abs(filepath.Join(*local, "client"))
		pkg := filepath.Join(dir, "package.json")
		b, _ := os.ReadFile(pkg)
		_ = os.WriteFile(pkg, []byte(strings.Replace(string(b), `"@cslug/client": "^0.1.0"`, `"@cslug/client": "file:`+abs+`"`, 1)), 0o644)
	}
	steps := [][]string{{"go", "mod", "tidy"}, {"go", "tool", "templ", "generate"}, {"go", "mod", "tidy"}}
	if !*noNPM {
		steps = append(steps, []string{"npm", "install", "--no-audit", "--no-fund"})
	}
	for _, s := range steps {
		fmt.Println("→", strings.Join(s, " "))
		if err := run(dir, s...); err != nil {
			return fmt.Errorf("%s: %w", strings.Join(s, " "), err)
		}
	}
	fmt.Printf("\n%s is ready.\n\n  cd %s\n  # set DATABASE_URL in .env, then:\n  go run . migrate\n  cslug dev\n\n", name, name)
	return nil
}

func copyFile(from, to string) error {
	b, err := os.ReadFile(from)
	if err != nil {
		return err
	}
	return os.WriteFile(to, b, 0o600)
}

func run(dir string, args ...string) error {
	cmd := exec.Command(args[0], args[1:]...)
	cmd.Dir = dir
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	return cmd.Run()
}

// dev runs Vite and templ's watcher, which regenerates templates and restarts the app when Go or templ files change.
func dev(args []string) error {
	if _, err := os.Stat("go.mod"); err != nil {
		return errors.New("run cslug dev in an app's folder")
	}
	serveArgs := append([]string{"serve"}, args...)
	procs := []*exec.Cmd{
		exec.Command("npx", "vite"),
		exec.Command("go", "tool", "templ", "generate", "--watch", "--cmd", "go run . "+strings.Join(serveArgs, " ")),
	}
	for _, p := range procs {
		p.Stdout, p.Stderr, p.Stdin = os.Stdout, os.Stderr, nil
		p.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		if err := p.Start(); err != nil {
			stopAll(procs)
			return fmt.Errorf("%s: %w", strings.Join(p.Args, " "), err)
		}
	}
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	done := make(chan error, len(procs))
	for _, p := range procs {
		go func() { done <- p.Wait() }()
	}
	var err error
	select {
	case <-sig:
	case err = <-done:
	}
	stopAll(procs)
	return err
}

func stopAll(procs []*exec.Cmd) {
	for _, p := range procs {
		if p.Process != nil {
			_ = syscall.Kill(-p.Process.Pid, syscall.SIGTERM) // the whole group: go run's child too
		}
	}
}

// scaffold runs the make: commands, which write files from the app's folder (no database, no build).
func scaffold(cmd string, args []string) error {
	stamp := time.Now().UTC().Format("20060102_150405")
	s, err := app.NewScaffold(".", stamp)
	if err != nil {
		return err
	}
	if cmd == "make:module" {
		if len(args) != 1 {
			return errors.New("usage: cslug make:module <name>")
		}
		paths, err := s.MakeModule(args[0])
		for _, p := range paths {
			fmt.Println("created", p)
		}
		if err == nil {
			fmt.Printf("\nMount it in bootstrap: a.Mount(…, %s.New(a)), then: go tool templ generate && go run . migrate\n", args[0])
		}
		return err
	}
	if len(args) != 2 {
		return fmt.Errorf("usage: cslug %s <module> <Name>", cmd)
	}
	var path string
	switch cmd {
	case "make:handler":
		path, err = s.MakeHandler(args[0], args[1])
	case "make:input":
		path, err = s.MakeInput(args[0], args[1])
	case "make:view":
		path, err = s.MakeView(args[0], args[1])
	case "make:test":
		path, err = s.MakeTest(args[0], args[1])
	case "make:migration":
		path, err = app.MakeMigration("modules", args[0], args[1], stamp)
	}
	if err == nil {
		fmt.Println("created", path)
	}
	return err
}
