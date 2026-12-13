package app_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cslugdev/cslug/app"
)

func TestScaffoldWritesAModuleLaidOut(t *testing.T) {
	root := t.TempDir()
	os.WriteFile(filepath.Join(root, "go.mod"), []byte("module shop\n\ngo 1.27\n"), 0o644)
	os.MkdirAll(filepath.Join(root, "ui"), 0o755)
	os.WriteFile(filepath.Join(root, "ui", "layout.templ"), []byte("templ Layout(title string) {}"), 0o644)
	s, err := app.NewScaffold(root, "20270102_030405")
	if err != nil {
		t.Fatal(err)
	}
	paths, err := s.MakeModule("blog")
	if err != nil {
		t.Fatal(err)
	}
	var rel []string
	for _, p := range paths {
		r, _ := filepath.Rel(root, p)
		rel = append(rel, r)
	}
	want := "modules/blog/module.go modules/blog/routes.go modules/blog/domain/blog.go modules/blog/inputs/inputs.go " +
		"modules/blog/handlers/handlers.go modules/blog/handlers/index.go modules/blog/views/index.templ " +
		"modules/blog/tests/blog_test.go modules/blog/migrations/20270102_030405_create_blog_items.sql"
	if strings.Join(rel, " ") != want {
		t.Fatal(rel)
	}
	read := func(p string) string { b, _ := os.ReadFile(filepath.Join(root, p)); return string(b) }
	if m := read("modules/blog/module.go"); !strings.Contains(m, `"shop/modules/blog/handlers"`) || !strings.Contains(m, "Blog *domain.Blog") {
		t.Fatal(m)
	}
	if v := read("modules/blog/views/index.templ"); !strings.Contains(v, `@ui.Layout("Blog")`) {
		t.Fatal(v)
	}
	if _, err := s.MakeModule("blog"); err == nil {
		t.Fatal("made twice")
	}
	if _, err := s.MakeModule("Blog"); err == nil {
		t.Fatal("bad name accepted")
	}

	p, err := s.MakeHandler("blog", "ShowPost")
	if err != nil || !strings.HasSuffix(p, "modules/blog/handlers/show_post.go") || !strings.Contains(read("modules/blog/handlers/show_post.go"), "func (h *Handlers) ShowPost(c *web.Ctx) error") {
		t.Fatal(p, err)
	}
	if _, err := s.MakeInput("blog", "NewPost"); err != nil || !strings.Contains(read("modules/blog/inputs/new_post.go"), "func (in *NewPost) Validate(v *validate.V)") {
		t.Fatal(err)
	}
	if _, err := s.MakeView("blog", "PostPage"); err != nil || !strings.Contains(read("modules/blog/views/post_page.templ"), "templ PostPage()") {
		t.Fatal(err)
	}
	if _, err := s.MakeTest("blog", "Posting"); err != nil || !strings.Contains(read("modules/blog/tests/posting_test.go"), "func TestPosting(t *testing.T)") {
		t.Fatal(err)
	}
	if _, err := s.MakeHandler("blog", "ShowPost"); err == nil {
		t.Fatal("overwrote a handler")
	}
	if _, err := s.MakeHandler("shop", "ShowPost"); err == nil {
		t.Fatal("no such module")
	}
	if _, err := s.MakeHandler("blog", "show_post"); err == nil {
		t.Fatal("bad name accepted")
	}
}
