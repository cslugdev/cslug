package i18n

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"

	"golang.org/x/text/feature/plural"
	"golang.org/x/text/language"
	xmessage "golang.org/x/text/message"
)

// message is a parsed ICU message: a list of parts.
type message struct{ parts []part }

type part interface{}

type text string

type arg struct{ name string }

type choice struct {
	name    string
	kind    string // plural, selectordinal, select
	offset  float64
	options map[string]*message // "=0", "one", "other", "male"…
}

// pound is # inside a plural option.
type pound struct{}

func parse(s string) (*message, error) {
	p := &parser{s: s}
	m, err := p.message(false, false)
	if err != nil {
		return nil, err
	}
	if p.i < len(p.s) {
		return nil, fmt.Errorf("unexpected %q at %d", p.s[p.i], p.i)
	}
	return m, nil
}

type parser struct {
	s string
	i int
}

// message reads until the end, or a closing brace when nested.
func (p *parser) message(nested, inPlural bool) (*message, error) {
	m := &message{}
	var buf strings.Builder
	flush := func() {
		if buf.Len() > 0 {
			m.parts = append(m.parts, text(buf.String()))
			buf.Reset()
		}
	}
	for p.i < len(p.s) {
		c := p.s[p.i]
		switch {
		case c == '\'':
			// ICU quoting: '' is a quote; '{…}' (or '#' in plurals) is literal
			if p.i+1 < len(p.s) && p.s[p.i+1] == '\'' {
				buf.WriteByte('\'')
				p.i += 2
				continue
			}
			if p.i+1 < len(p.s) && (p.s[p.i+1] == '{' || p.s[p.i+1] == '}' || (inPlural && p.s[p.i+1] == '#')) {
				end := strings.IndexByte(p.s[p.i+1:], '\'')
				if end < 0 {
					buf.WriteString(p.s[p.i+1:])
					p.i = len(p.s)
					continue
				}
				buf.WriteString(strings.ReplaceAll(p.s[p.i+1:p.i+1+end], "''", "'"))
				p.i += end + 2
				continue
			}
			buf.WriteByte(c)
			p.i++
		case c == '{':
			flush()
			pt, err := p.placeholder()
			if err != nil {
				return nil, err
			}
			m.parts = append(m.parts, pt)
		case c == '}':
			if !nested {
				return nil, errors.New("unbalanced }")
			}
			flush()
			return m, nil
		case c == '#' && inPlural:
			flush()
			m.parts = append(m.parts, pound{})
			p.i++
		default:
			buf.WriteByte(c)
			p.i++
		}
	}
	if nested {
		return nil, errors.New("missing }")
	}
	flush()
	return m, nil
}

func (p *parser) skipSpace() {
	for p.i < len(p.s) && strings.ContainsRune(" \t\n\r", rune(p.s[p.i])) {
		p.i++
	}
}

func (p *parser) word() string {
	p.skipSpace()
	start := p.i
	for p.i < len(p.s) && !strings.ContainsRune(" \t\n\r,{}", rune(p.s[p.i])) {
		p.i++
	}
	return p.s[start:p.i]
}

func (p *parser) placeholder() (part, error) {
	p.i++ // {
	name := p.word()
	p.skipSpace()
	if p.i >= len(p.s) {
		return nil, errors.New("missing }")
	}
	if p.s[p.i] == '}' {
		p.i++
		return arg{name}, nil
	}
	if p.s[p.i] != ',' {
		return nil, fmt.Errorf("expected , or } after %s", name)
	}
	p.i++
	kind := p.word()
	p.skipSpace()
	switch kind {
	case "plural", "selectordinal", "select":
	default:
		// {n, number} and other formats: shown as the plain argument
		depth := 1
		for p.i < len(p.s) && depth > 0 {
			switch p.s[p.i] {
			case '{':
				depth++
			case '}':
				depth--
			}
			p.i++
		}
		return arg{name}, nil
	}
	if p.i >= len(p.s) || p.s[p.i] != ',' {
		return nil, fmt.Errorf("expected , after %s", kind)
	}
	p.i++
	ch := &choice{name: name, kind: kind, options: map[string]*message{}}
	for {
		p.skipSpace()
		if p.i >= len(p.s) {
			return nil, errors.New("missing }")
		}
		if p.s[p.i] == '}' {
			p.i++
			break
		}
		key := p.word()
		if strings.HasPrefix(key, "offset:") {
			ch.offset, _ = strconv.ParseFloat(strings.TrimPrefix(key, "offset:"), 64)
			continue
		}
		p.skipSpace()
		if key == "" || p.i >= len(p.s) || p.s[p.i] != '{' {
			return nil, fmt.Errorf("expected {…} after %q", key)
		}
		p.i++
		opt, err := p.message(true, kind != "select")
		if err != nil {
			return nil, err
		}
		p.i++ // }
		ch.options[key] = opt
	}
	if ch.options["other"] == nil {
		return nil, fmt.Errorf("%s needs an other option", name)
	}
	return ch, nil
}

func (m *message) format(locale string, args map[string]any) string {
	var b strings.Builder
	m.write(&b, locale, args, nil)
	return b.String()
}

func (m *message) write(b *strings.Builder, locale string, args map[string]any, n *float64) {
	for _, pt := range m.parts {
		switch pt := pt.(type) {
		case text:
			b.WriteString(string(pt))
		case arg:
			v, ok := args[pt.name]
			if !ok {
				b.WriteString("{" + pt.name + "}")
				continue
			}
			b.WriteString(display(v, locale))
		case pound:
			if n != nil {
				b.WriteString(FormatNumber(*n, locale))
			}
		case *choice:
			pt.write(b, locale, args)
		}
	}
}

func (c *choice) write(b *strings.Builder, locale string, args map[string]any) {
	v := args[c.name]
	if c.kind == "select" {
		key := fmt.Sprint(v)
		opt := c.options[key]
		if opt == nil {
			opt = c.options["other"]
		}
		opt.write(b, locale, args, nil)
		return
	}
	n, ok := toFloat(v)
	if !ok {
		c.options["other"].write(b, locale, args, nil)
		return
	}
	if opt := c.options["="+strconv.FormatFloat(n, 'f', -1, 64)]; opt != nil {
		shown := n - c.offset
		opt.write(b, locale, args, &shown)
		return
	}
	shown := n - c.offset
	rules := plural.Cardinal
	if c.kind == "selectordinal" {
		rules = plural.Ordinal
	}
	form := pluralForm(rules, locale, shown)
	opt := c.options[form]
	if opt == nil {
		opt = c.options["other"]
	}
	opt.write(b, locale, args, &shown)
}

func pluralForm(rules *plural.Rules, locale string, n float64) string {
	tag := language.Make(locale)
	abs := math.Abs(n)
	s := strconv.FormatFloat(abs, 'f', -1, 64)
	intPart, frac, _ := strings.Cut(s, ".")
	i, _ := strconv.Atoi(intPart)
	v := len(frac)
	f, _ := strconv.Atoi("0" + frac)
	trimmed := strings.TrimRight(frac, "0")
	t, _ := strconv.Atoi("0" + trimmed)
	switch rules.MatchPlural(tag, i, v, len(trimmed), f, t) {
	case plural.Zero:
		return "zero"
	case plural.One:
		return "one"
	case plural.Two:
		return "two"
	case plural.Few:
		return "few"
	case plural.Many:
		return "many"
	default:
		return "other"
	}
}

func toFloat(v any) (float64, bool) {
	switch v := v.(type) {
	case int:
		return float64(v), true
	case int8:
		return float64(v), true
	case int16:
		return float64(v), true
	case int32:
		return float64(v), true
	case int64:
		return float64(v), true
	case uint:
		return float64(v), true
	case uint8:
		return float64(v), true
	case uint16:
		return float64(v), true
	case uint32:
		return float64(v), true
	case uint64:
		return float64(v), true
	case float32:
		return float64(v), true
	case float64:
		return v, true
	case string:
		f, err := strconv.ParseFloat(v, 64)
		return f, err == nil
	}
	return 0, false
}

func display(v any, locale string) string {
	switch v := v.(type) {
	case string:
		return v
	case fmt.Stringer:
		return v.String()
	}
	if f, ok := toFloat(v); ok {
		return FormatNumber(f, locale)
	}
	return fmt.Sprint(v)
}

// FormatNumber writes n with the locale's digit grouping and decimal mark (up to 3 decimals).
func FormatNumber(n float64, locale string) string {
	p := xmessage.NewPrinter(language.Make(locale))
	if n == math.Trunc(n) && math.Abs(n) < 1e15 {
		return p.Sprintf("%d", int64(n))
	}
	s := p.Sprintf("%.3f", n)
	// drop trailing zeros after the decimal mark, whatever it is
	if i := strings.LastIndexAny(s, ".,"); i >= 0 {
		s = strings.TrimRight(s, "0")
		if len(s) == i+1 {
			s = s[:i]
		}
	}
	return s
}
