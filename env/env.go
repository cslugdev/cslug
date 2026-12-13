// Package env reads an app's configuration from the environment into a typed struct, checked at start-up: every
// missing or invalid value is reported at once.
//
//	type Config struct {
//	    AppURL      string        `env:"APP_URL,required"`
//	    AppKey      string        `env:"APP_KEY,required,secret"`
//	    Port        int           `env:"PORT" default:"3000"`
//	    Debug       bool          `env:"DEBUG"`
//	    IdleTimeout time.Duration `env:"IDLE_TIMEOUT" default:"30s"`
//	    Hosts       []string      `env:"HOSTS"` // comma-separated
//	}
//	var cfg Config
//	err := env.Load(&cfg, env.Files(".env"))
//
// Values come from the files given (a later file overrides an earlier one), then the process environment, which
// overrides them all.
package env

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"reflect"
	"strconv"
	"strings"
	"time"
)

// Option changes how Load reads values.
type Option func(*loader)

type loader struct {
	files  []string
	lookup func(string) (string, bool)
}

// Files reads KEY=value lines from these files (missing files are skipped); later files override earlier ones, and the
// process environment overrides them all.
func Files(paths ...string) Option { return func(l *loader) { l.files = append(l.files, paths...) } }

// Lookup replaces the process environment (tests).
func Lookup(fn func(string) (string, bool)) Option { return func(l *loader) { l.lookup = fn } }

// Map is a Lookup over a map.
func Map(m map[string]string) Option {
	return Lookup(func(k string) (string, bool) { v, ok := m[k]; return v, ok })
}

// Error lists every problem found.
type Error struct{ Problems []string }

func (e *Error) Error() string {
	return "invalid environment:\n  - " + strings.Join(e.Problems, "\n  - ")
}

// Load fills dst (a pointer to a struct) from the environment. Nested structs are read field by field.
func Load(dst any, opts ...Option) error {
	l := &loader{lookup: os.LookupEnv}
	for _, o := range opts {
		o(l)
	}
	fileValues := map[string]string{}
	for _, f := range l.files {
		vals, err := ReadFile(f)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		for k, v := range vals {
			fileValues[k] = v
		}
	}
	get := func(k string) (string, bool) {
		if v, ok := l.lookup(k); ok {
			return v, true
		}
		v, ok := fileValues[k]
		return v, ok
	}
	rv := reflect.ValueOf(dst)
	if rv.Kind() != reflect.Pointer || rv.Elem().Kind() != reflect.Struct {
		return fmt.Errorf("env.Load: want a pointer to a struct, got %T", dst)
	}
	var problems []string
	fill(rv.Elem(), get, &problems)
	if len(problems) > 0 {
		return &Error{Problems: problems}
	}
	return nil
}

func fill(v reflect.Value, get func(string) (string, bool), problems *[]string) {
	t := v.Type()
	for i := range t.NumField() {
		f := t.Field(i)
		if !f.IsExported() {
			continue
		}
		tag, ok := f.Tag.Lookup("env")
		if !ok {
			if f.Type.Kind() == reflect.Struct && f.Type != reflect.TypeFor[time.Time]() {
				fill(v.Field(i), get, problems)
			}
			continue
		}
		parts := strings.Split(tag, ",")
		name, required, secret := parts[0], false, false
		for _, p := range parts[1:] {
			switch p {
			case "required":
				required = true
			case "secret":
				secret = true
			}
		}
		raw, found := get(name)
		if !found || raw == "" {
			def, hasDef := f.Tag.Lookup("default")
			if !hasDef {
				if required {
					*problems = append(*problems, name+" is required")
				}
				continue
			}
			raw = def
		}
		if err := set(v.Field(i), raw); err != nil {
			shown := raw
			if secret {
				shown = "(hidden)"
			}
			*problems = append(*problems, fmt.Sprintf("%s=%s: %v", name, shown, err))
		}
	}
}

func set(f reflect.Value, raw string) error {
	if f.Type() == reflect.TypeFor[time.Duration]() {
		d, err := time.ParseDuration(raw)
		if err != nil {
			return errors.New("not a duration (e.g. 30s, 5m)")
		}
		f.SetInt(int64(d))
		return nil
	}
	switch f.Kind() {
	case reflect.String:
		f.SetString(raw)
	case reflect.Bool:
		b, err := strconv.ParseBool(raw)
		if err != nil {
			return errors.New("not a boolean (true, false, 1, 0)")
		}
		f.SetBool(b)
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		n, err := strconv.ParseInt(raw, 10, 64)
		if err != nil {
			return errors.New("not an integer")
		}
		f.SetInt(n)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		n, err := strconv.ParseUint(raw, 10, 64)
		if err != nil {
			return errors.New("not a positive integer")
		}
		f.SetUint(n)
	case reflect.Float32, reflect.Float64:
		n, err := strconv.ParseFloat(raw, 64)
		if err != nil {
			return errors.New("not a number")
		}
		f.SetFloat(n)
	case reflect.Slice:
		if f.Type().Elem().Kind() != reflect.String {
			return fmt.Errorf("unsupported slice type %s", f.Type())
		}
		var items []string
		for _, s := range strings.Split(raw, ",") {
			if s = strings.TrimSpace(s); s != "" {
				items = append(items, s)
			}
		}
		f.Set(reflect.ValueOf(items))
	default:
		return fmt.Errorf("unsupported type %s", f.Type())
	}
	return nil
}

// ReadFile parses a .env file: KEY=value lines, # comments, optional `export `, values optionally quoted ("…" with
// \n escapes, or '…' taken literally); an unquoted value ends at ` #`.
func ReadFile(path string) (map[string]string, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	out := map[string]string{}
	sc := bufio.NewScanner(file)
	for n := 1; sc.Scan(); n++ {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimPrefix(line, "export ")
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			return nil, fmt.Errorf("%s:%d: expected KEY=value", path, n)
		}
		k, v = strings.TrimSpace(k), strings.TrimSpace(v)
		switch {
		case len(v) >= 2 && v[0] == '"' && v[len(v)-1] == '"':
			v = strings.NewReplacer(`\n`, "\n", `\"`, `"`, `\\`, `\`).Replace(v[1 : len(v)-1])
		case len(v) >= 2 && v[0] == '\'' && v[len(v)-1] == '\'':
			v = v[1 : len(v)-1]
		default:
			if i := strings.Index(v, " #"); i >= 0 {
				v = strings.TrimSpace(v[:i])
			}
		}
		out[k] = v
	}
	return out, sc.Err()
}
