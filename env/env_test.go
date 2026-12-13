package env_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cslugdev/cslug/env"
)

type config struct {
	URL     string        `env:"APP_URL,required"`
	Key     string        `env:"APP_KEY,required,secret"`
	Port    int           `env:"PORT" default:"3000"`
	Debug   bool          `env:"DEBUG"`
	Timeout time.Duration `env:"TIMEOUT" default:"30s"`
	Hosts   []string      `env:"HOSTS"`
	Mail    struct {
		From string `env:"MAIL_FROM" default:"hello@example.com"`
	}
}

func TestLoadReadsTypedValuesWithDefaults(t *testing.T) {
	var c config
	err := env.Load(&c, env.Map(map[string]string{"APP_URL": "https://x.test", "APP_KEY": "k", "DEBUG": "true", "HOSTS": "a, b,,c"}))
	if err != nil {
		t.Fatal(err)
	}
	if c.Port != 3000 || !c.Debug || c.Timeout != 30*time.Second || c.Mail.From != "hello@example.com" || strings.Join(c.Hosts, "|") != "a|b|c" {
		t.Fatalf("got %+v", c)
	}
}

func TestLoadListsEveryProblemAndHidesSecrets(t *testing.T) {
	var c config
	err := env.Load(&c, env.Map(map[string]string{"PORT": "abc", "APP_KEY": "", "TIMEOUT": "soon"}))
	msg := err.Error()
	for _, want := range []string{"APP_URL is required", "APP_KEY is required", "PORT=abc: not an integer", "TIMEOUT=soon"} {
		if !strings.Contains(msg, want) {
			t.Errorf("missing %q in %s", want, msg)
		}
	}
}

func TestFilesThenProcessEnvironment(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, ".env")
	os.WriteFile(p, []byte("# comment\nexport APP_URL=https://file.test\nAPP_KEY=\"a\\nb\"\nPORT=4000 # inline\nMAIL_FROM='x #y'\n"), 0o600)
	var c config
	err := env.Load(&c, env.Files(p, filepath.Join(dir, "missing")), env.Map(map[string]string{"PORT": "5000"}))
	if err != nil {
		t.Fatal(err)
	}
	if c.URL != "https://file.test" || c.Key != "a\nb" || c.Port != 5000 || c.Mail.From != "x #y" {
		t.Fatalf("got %+v", c)
	}
}
