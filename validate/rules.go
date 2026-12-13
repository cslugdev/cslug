package validate

import (
	"mime/multipart"
	"net/mail"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// StringRules checks a string. Empty means absent: rules after Required run only on a non-empty value.
type StringRules struct {
	rule
	s string
}

// String starts the rules for a string field.
func String(v *V, field, s string) *StringRules {
	return &StringRules{rule: rule{v: v, field: field, present: strings.TrimSpace(s) != ""}, s: s}
}

func (r *StringRules) Required() *StringRules {
	if !r.present {
		r.fail("validation.required")
	}
	return r
}

func (r *StringRules) MinLen(n int) *StringRules {
	if !r.skip() && utf8.RuneCountInString(r.s) < n {
		r.fail("validation.min_length", "min", n)
	}
	return r
}

func (r *StringRules) MaxLen(n int) *StringRules {
	if !r.skip() && utf8.RuneCountInString(r.s) > n {
		r.fail("validation.max_length", "max", n)
	}
	return r
}

func (r *StringRules) Email() *StringRules {
	if r.skip() {
		return r
	}
	a, err := mail.ParseAddress(r.s)
	if err != nil || a.Address != r.s || !strings.Contains(r.s[strings.LastIndexByte(r.s, '@'):], ".") {
		r.fail("validation.email")
	}
	return r
}

// URL accepts absolute http and https URLs.
func (r *StringRules) URL() *StringRules {
	if r.skip() {
		return r
	}
	u, err := url.Parse(r.s)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		r.fail("validation.url")
	}
	return r
}

func (r *StringRules) Matches(re *regexp.Regexp) *StringRules {
	if !r.skip() && !re.MatchString(r.s) {
		r.fail("validation.format")
	}
	return r
}

func (r *StringRules) OneOf(allowed ...string) *StringRules {
	if !r.skip() && !slices.Contains(allowed, r.s) {
		r.fail("validation.one_of")
	}
	return r
}

// Date checks a YYYY-MM-DD date.
func (r *StringRules) Date() *StringRules {
	if r.skip() {
		return r
	}
	if _, err := time.Parse(time.DateOnly, r.s); err != nil {
		r.fail("validation.date")
	}
	return r
}

// After requires a YYYY-MM-DD date strictly after day (also YYYY-MM-DD).
func (r *StringRules) After(day string) *StringRules {
	if !r.skip() && r.s <= day {
		r.fail("validation.date_after", "date", day)
	}
	return r
}

// Same requires the value to equal another field's (password confirmation).
func (r *StringRules) Same(other string) *StringRules {
	if !r.skip() && r.s != other {
		r.fail("validation.same")
	}
	return r
}

// Refine fails with key when ok is false.
func (r *StringRules) Refine(ok bool, key string, params ...any) *StringRules {
	if !r.skip() && !ok {
		r.fail(key, params...)
	}
	return r
}

// Message replaces the key of this chain's failure.
func (r *StringRules) Message(key string, params ...any) *StringRules {
	r.setMessage(key, params...)
	return r
}

// Number is the numeric types IntRules accepts.
type Number interface {
	~int | ~int8 | ~int16 | ~int32 | ~int64 | ~uint | ~uint8 | ~uint16 | ~uint32 | ~uint64 | ~float32 | ~float64
}

// NumberRules checks a number. A nil pointer means absent.
type NumberRules[T Number] struct {
	rule
	n T
}

// Int starts the rules for a number that is always present (zero is a value).
func Int[T Number](v *V, field string, n T) *NumberRules[T] {
	return &NumberRules[T]{rule: rule{v: v, field: field, present: true}, n: n}
}

// Optional starts the rules for a number that may be absent (nil).
func Optional[T Number](v *V, field string, n *T) *NumberRules[T] {
	r := &NumberRules[T]{rule: rule{v: v, field: field, present: n != nil}}
	if n != nil {
		r.n = *n
	}
	return r
}

func (r *NumberRules[T]) Required() *NumberRules[T] {
	if !r.present {
		r.fail("validation.required")
	}
	return r
}

func (r *NumberRules[T]) Min(min T) *NumberRules[T] {
	if !r.skip() && r.n < min {
		r.fail("validation.min", "min", min)
	}
	return r
}

func (r *NumberRules[T]) Max(max T) *NumberRules[T] {
	if !r.skip() && r.n > max {
		r.fail("validation.max", "max", max)
	}
	return r
}

func (r *NumberRules[T]) Between(min, max T) *NumberRules[T] {
	if !r.skip() && (r.n < min || r.n > max) {
		r.fail("validation.between", "min", min, "max", max)
	}
	return r
}

func (r *NumberRules[T]) Refine(ok bool, key string, params ...any) *NumberRules[T] {
	if !r.skip() && !ok {
		r.fail(key, params...)
	}
	return r
}

func (r *NumberRules[T]) Message(key string, params ...any) *NumberRules[T] {
	r.setMessage(key, params...)
	return r
}

// ListRules checks a list of strings (checkboxes, multi-selects).
type ListRules struct {
	rule
	items []string
}

// List starts the rules for a list.
func List(v *V, field string, items []string) *ListRules {
	return &ListRules{rule: rule{v: v, field: field, present: len(items) > 0}, items: items}
}

func (r *ListRules) Required() *ListRules {
	if !r.present {
		r.fail("validation.required")
	}
	return r
}

func (r *ListRules) Max(n int) *ListRules {
	if !r.skip() && len(r.items) > n {
		r.fail("validation.max_items", "max", n)
	}
	return r
}

// Each requires every item to be one of allowed.
func (r *ListRules) Each(allowed ...string) *ListRules {
	if r.skip() {
		return r
	}
	for _, it := range r.items {
		if !slices.Contains(allowed, it) {
			r.fail("validation.one_of")
			break
		}
	}
	return r
}

func (r *ListRules) Message(key string, params ...any) *ListRules {
	r.setMessage(key, params...)
	return r
}

// BoolRules checks a checkbox.
type BoolRules struct {
	rule
	b bool
}

// Bool starts the rules for a checkbox.
func Bool(v *V, field string, b bool) *BoolRules {
	return &BoolRules{rule: rule{v: v, field: field, present: true}, b: b}
}

// Accepted requires the box ticked (terms).
func (r *BoolRules) Accepted() *BoolRules {
	if !r.failed && !r.b {
		r.fail("validation.accepted")
	}
	return r
}

// FileRules checks an uploaded file. The type is sniffed from its first bytes, not taken from the browser.
type FileRules struct {
	rule
	f *multipart.FileHeader
}

// File starts the rules for an upload.
func File(v *V, field string, f *multipart.FileHeader) *FileRules {
	return &FileRules{rule: rule{v: v, field: field, present: f != nil && f.Size > 0}, f: f}
}

func (r *FileRules) Required() *FileRules {
	if !r.present {
		r.fail("validation.required")
	}
	return r
}

// MaxSize limits the size in bytes.
func (r *FileRules) MaxSize(bytes int64) *FileRules {
	if !r.skip() && r.f.Size > bytes {
		r.fail("validation.file_size", "max", humanSize(bytes))
	}
	return r
}

// Types allows these media types (as sniffed: application/pdf, image/jpeg, image/png…).
func (r *FileRules) Types(types ...string) *FileRules {
	if r.skip() {
		return r
	}
	if !slices.Contains(types, SniffType(r.f)) {
		r.fail("validation.file_type")
	}
	return r
}

func (r *FileRules) Message(key string, params ...any) *FileRules {
	r.setMessage(key, params...)
	return r
}
