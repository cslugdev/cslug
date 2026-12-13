package app

import (
	"bytes"
	"errors"
	"fmt"
	"go/format"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"text/template"
	"unicode"
)

// The make: commands write the files of a module laid out the cslug way:
//
//	modules/<name>/
//	  module.go     the Module: New, Name, Migrations (wiring only)
//	  routes.go     every route of the module, its middleware and its handler
//	  domain/       what the module does, without HTTP (handlers, commands, jobs and tests call it)
//	  inputs/       the forms: their fields and rules (c.Bind fills one and runs its Validate)
//	  handlers/     one method per request: bind the input, call the domain, render a view or redirect
//	  views/        templ pages (and views/mails/ for mail bodies, which the domain sends)
//	  migrations/   SQL, up and down
//	  tests/        feature tests over HTTP (testkit), with the app's tests/support
//
// Imports go one way: the module imports handlers; handlers import inputs, domain and views; views import domain.

var (
	moduleName = regexp.MustCompile(`^[a-z][a-z0-9]*$`)
	typeName   = regexp.MustCompile(`^[A-Z][A-Za-z0-9]*$`)
)

// Scaffold is where the make: commands write: the app's folder and its Go module path (from go.mod).
type Scaffold struct {
	Root   string // the app's folder
	Module string // its Go module path
	Stamp  string // migration timestamp, 20060102_150405
}

// NewScaffold reads the module path from root/go.mod.
func NewScaffold(root, stamp string) (*Scaffold, error) {
	b, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil {
		return nil, fmt.Errorf("run make: commands in the app's folder: %w", err)
	}
	for line := range strings.SplitSeq(string(b), "\n") {
		if f := strings.Fields(line); len(f) == 2 && f[0] == "module" {
			return &Scaffold{Root: root, Module: f[1], Stamp: stamp}, nil
		}
	}
	return nil, errors.New("go.mod has no module line")
}

type scaffoldData struct {
	App, Name, Title, Type, File string
	Layout                       bool // the app's ui package has Layout(title string)
}

func (s *Scaffold) data(module, typ string) scaffoldData {
	layout, _ := os.ReadFile(filepath.Join(s.Root, "ui", "layout.templ"))
	return scaffoldData{App: s.Module, Name: module, Title: upperFirst(module), Type: typ, File: snake(typ),
		Layout: bytes.Contains(layout, []byte("templ Layout(title string)"))}
}

func (s *Scaffold) dir(module string) string { return filepath.Join(s.Root, "modules", module) }

// MakeModule writes a new module with one page, its form, a table and a test. It returns the files written.
func (s *Scaffold) MakeModule(name string) ([]string, error) {
	if !moduleName.MatchString(name) {
		return nil, errors.New("module names are lowercase letters and digits: blog")
	}
	if _, err := os.Stat(s.dir(name)); err == nil {
		return nil, fmt.Errorf("%s already exists", s.dir(name))
	}
	d := s.data(name, "Index")
	files := []struct{ path, tmpl string }{
		{"module.go", tmplModule},
		{"routes.go", tmplRoutes},
		{"domain/" + name + ".go", tmplDomain},
		{"inputs/inputs.go", tmplInputsDoc},
		{"handlers/handlers.go", tmplHandlers},
		{"handlers/index.go", tmplIndex},
		{"views/index.templ", tmplIndexView},
		{"tests/" + name + "_test.go", tmplModuleTest},
	}
	var written []string
	for _, f := range files {
		p, err := s.write(filepath.Join(s.dir(name), f.path), f.tmpl, d)
		if err != nil {
			return written, err
		}
		written = append(written, p)
	}
	p, err := MakeMigration(filepath.Join(s.Root, "modules"), name, "create_"+name+"_items", s.Stamp)
	if err != nil {
		return written, err
	}
	return append(written, p), nil
}

// MakeHandler adds handlers/<name>.go to a module: one handler method.
func (s *Scaffold) MakeHandler(module, typ string) (string, error) {
	return s.makeIn(module, typ, "handlers", ".go", tmplHandler)
}

// MakeInput adds inputs/<name>.go to a module: a form and its rules.
func (s *Scaffold) MakeInput(module, typ string) (string, error) {
	return s.makeIn(module, typ, "inputs", ".go", tmplInput)
}

// MakeView adds views/<name>.templ to a module: a page.
func (s *Scaffold) MakeView(module, typ string) (string, error) {
	return s.makeIn(module, typ, "views", ".templ", tmplView)
}

// MakeTest adds tests/<name>_test.go to a module: a feature test.
func (s *Scaffold) MakeTest(module, typ string) (string, error) {
	return s.makeIn(module, typ, "tests", "_test.go", tmplTest)
}

func (s *Scaffold) makeIn(module, typ, folder, ext, tmpl string) (string, error) {
	if !moduleName.MatchString(module) {
		return "", errors.New("module names are lowercase letters and digits: blog")
	}
	if st, err := os.Stat(s.dir(module)); err != nil || !st.IsDir() {
		return "", fmt.Errorf("no module folder %s (make:module %s)", s.dir(module), module)
	}
	if !typeName.MatchString(typ) {
		return "", errors.New("names are CamelCase: ShowPost")
	}
	d := s.data(module, typ)
	path := filepath.Join(s.dir(module), folder, d.File+ext)
	if _, err := os.Stat(path); err == nil {
		return "", fmt.Errorf("%s already exists", path)
	}
	return s.write(path, tmpl, d)
}

func (s *Scaffold) write(path, tmpl string, d scaffoldData) (string, error) {
	var buf bytes.Buffer
	if err := template.Must(template.New("").Parse(tmpl)).Execute(&buf, d); err != nil {
		return "", err
	}
	out := buf.Bytes()
	if strings.HasSuffix(path, ".go") {
		formatted, err := format.Source(out)
		if err != nil {
			return "", fmt.Errorf("%s: %w", path, err)
		}
		out = formatted
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return "", err
	}
	return path, os.WriteFile(path, out, 0o644)
}

func upperFirst(s string) string {
	r := []rune(s)
	r[0] = unicode.ToUpper(r[0])
	return string(r)
}

// snake turns ShowPost into show_post.
func snake(s string) string {
	var b strings.Builder
	for i, r := range s {
		if unicode.IsUpper(r) {
			if i > 0 {
				b.WriteByte('_')
			}
			r = unicode.ToLower(r)
		}
		b.WriteRune(r)
	}
	return b.String()
}

const tmplModule = `// Package {{.Name}} is …
package {{.Name}}

import (
	"embed"
	"io/fs"

	"github.com/cslugdev/cslug/app"

	"{{.App}}/modules/{{.Name}}/domain"
	"{{.App}}/modules/{{.Name}}/handlers"
)

//go:embed migrations/*.sql
var migrations embed.FS

// Module is the {{.Name}} module. Mount it in bootstrap: a.Mount(…, {{.Name}}.New(a)).
type Module struct {
	{{.Title}} *domain.{{.Title}}
	h *handlers.Handlers
}

// New makes the module.
func New(a *app.App) *Module {
	m := &Module{ {{- .Title}}: domain.New{{.Title}}(a)}
	m.h = &handlers.Handlers{ {{- .Title}}: m.{{.Title}}}
	return m
}

func (m *Module) Name() string      { return "{{.Name}}" }
func (m *Module) Migrations() fs.FS { return migrations }
`

const tmplRoutes = `package {{.Name}}

import (
	"github.com/cslugdev/cslug/app"
	"github.com/cslugdev/cslug/web"
)

// Routes are every route of the module: path, handler, middleware.
func (m *Module) Routes(a *app.App) {
	h := m.h
	a.Router.Group("/{{.Name}}", func(g *web.Group) {
		g.Get("", h.Index)
	})
}
`

const tmplDomain = `// Package domain is what the {{.Name}} module does, without HTTP: handlers, commands, jobs and tests all call it.
package domain

import (
	"context"

	"github.com/cslugdev/cslug/app"
)

// {{.Title}} is the module's service: give it the methods the handlers need.
type {{.Title}} struct{ a *app.App }

func New{{.Title}}(a *app.App) *{{.Title}} { return &{{.Title}}{a: a} }

// Count is how many items there are.
func (s *{{.Title}}) Count(ctx context.Context) (int, error) {
	var n int
	err := s.a.DB.QueryRow(ctx, "select count(*) from {{.Name}}_items").Scan(&n)
	return n, err
}
`

const tmplInputsDoc = `// Package inputs are the {{.Name}} module's forms: the fields a request may send and the rules they follow. c.Bind
// fills one and runs its Validate; an invalid form goes back with its errors and input. Add one with
// make:input {{.Name}} <Name>.
package inputs
`

const tmplHandlers = `// Package handlers answers the {{.Name}} module's requests: bind the input, call the domain, render a view or
// redirect. Add one with make:handler {{.Name}} <Name>.
package handlers

import "{{.App}}/modules/{{.Name}}/domain"

// Handlers holds what the handlers need.
type Handlers struct {
	{{.Title}} *domain.{{.Title}}
}
`

const tmplIndex = `package handlers

import (
	"github.com/cslugdev/cslug/web"

	"{{.App}}/modules/{{.Name}}/views"
)

// Index is the module's first page.
func (h *Handlers) Index(c *web.Ctx) error {
	count, err := h.{{.Title}}.Count(c.Context())
	if err != nil {
		return err
	}
	return c.Render(views.Index(count))
}
`

const tmplIndexView = `package views
{{if .Layout}}
import "{{.App}}/ui"

templ Index(count int) {
	@ui.Layout("{{.Title}}") {
		<h1>{{.Title}}</h1>
		<p>{ count } items</p>
	}
}
{{- else}}
templ Index(count int) {
	<h1>{{.Title}}</h1>
	<p>{ count } items</p>
}
{{- end}}
`

const tmplModuleTest = `package tests

import (
	"testing"

	"github.com/cslugdev/cslug/testkit"

	"{{.App}}/tests/support"
)

func TestIndex(t *testing.T) {
	a := testkit.Start(t, support.Boot)
	a.Client().Get(support.Main + "/{{.Name}}").AssertOK().AssertSee("0 items")
}
`

const tmplHandler = `package handlers

import "github.com/cslugdev/cslug/web"

// {{.Type}} …
func (h *Handlers) {{.Type}}(c *web.Ctx) error {
	return c.Redirect("/{{.Name}}")
}
`

const tmplInput = `package inputs

import "github.com/cslugdev/cslug/validate"

// {{.Type}} is …
type {{.Type}} struct {
	Name string ` + "`" + `form:"name"` + "`" + `
}

func (in *{{.Type}}) Validate(v *validate.V) {
	validate.String(v, "name", in.Name).Required().MaxLen(200)
}
`

const tmplView = `package views
{{if .Layout}}
import "{{.App}}/ui"

templ {{.Type}}() {
	@ui.Layout("{{.Type}}") {
		<h1>{{.Type}}</h1>
	}
}
{{- else}}
templ {{.Type}}() {
	<h1>{{.Type}}</h1>
}
{{- end}}
`

const tmplTest = `package tests

import (
	"testing"

	"github.com/cslugdev/cslug/testkit"

	"{{.App}}/tests/support"
)

func Test{{.Type}}(t *testing.T) {
	a := testkit.Start(t, support.Boot)
	a.Client().Get(support.Main + "/{{.Name}}").AssertOK()
}
`
