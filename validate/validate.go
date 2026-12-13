// Package validate checks input and reports problems per field as message keys with parameters, which the app
// translates ("validation.required", "validation.max_length" with max=80).
//
//	func (in *VehicleInput) Validate(v *validate.V) {
//	    validate.String(v, "model", in.Model).Required().MaxLen(80)
//	    validate.Int(v, "year", in.Year).Required().Min(thisYear - 8).Message("validation.vehicle_too_old")
//	    validate.File(v, "document", in.Document).Types("application/pdf", "image/png").MaxSize(10 << 20)
//	}
package validate

import (
	"fmt"
	"sort"
	"strings"
)

// Problem is one failed rule: a message key and its parameters.
type Problem struct {
	Key    string         `json:"key"`
	Params map[string]any `json:"params,omitempty"`
}

// Errors maps a field to its first problem. It is an error.
type Errors map[string]Problem

func (e Errors) Error() string {
	fields := make([]string, 0, len(e))
	for f, p := range e {
		fields = append(fields, f+": "+p.Key)
	}
	sort.Strings(fields)
	return "invalid input: " + strings.Join(fields, ", ")
}

// Has reports whether field has a problem.
func (e Errors) Has(field string) bool { _, ok := e[field]; return ok }

// Validator is implemented by inputs that check themselves.
type Validator interface{ Validate(v *V) }

// V collects problems.
type V struct{ errs Errors }

// New starts an empty collection.
func New() *V { return &V{errs: Errors{}} }

// Add records a problem on field (only the first one per field is kept).
func (v *V) Add(field, key string, params ...any) {
	if _, ok := v.errs[field]; ok {
		return
	}
	p := Problem{Key: key}
	if len(params) > 0 {
		p.Params = map[string]any{}
		for i := 0; i+1 < len(params); i += 2 {
			p.Params[fmt.Sprint(params[i])] = params[i+1]
		}
	}
	v.errs[field] = p
}

// Failed reports whether field already has a problem.
func (v *V) Failed(field string) bool { return v.errs.Has(field) }

// Err returns the problems, or nil when there are none.
func (v *V) Err() error {
	if len(v.errs) == 0 {
		return nil
	}
	return v.errs
}

// Fail is a single problem as an error, for a handler that finds it after validation (a code that doesn't match,
// an expiry date the document needs): return validate.Fail("code", "auth.code_invalid") and the form shows it like
// any other.
func Fail(field, key string, params ...any) error {
	v := New()
	v.Add(field, key, params...)
	return v.Err()
}

// Check runs in.Validate and returns its problems (nil when valid).
func Check(in Validator) error {
	v := New()
	in.Validate(v)
	return v.Err()
}

// Rule is the part of a chain every type shares.
type rule struct {
	v       *V
	field   string
	present bool // a value was given (later rules are skipped for absent optional values)
	failed  bool
}

func (r *rule) fail(key string, params ...any) {
	if r.failed || r.v.Failed(r.field) {
		r.failed = true
		return
	}
	r.failed = true
	r.v.Add(r.field, key, params...)
}

// skip reports whether the next rule should not run: already failed, or an absent optional value.
func (r *rule) skip() bool { return r.failed || r.v.Failed(r.field) || !r.present }

// setMessage replaces the key of the last failure of this field.
func (r *rule) setMessage(key string, params ...any) {
	if !r.failed {
		return
	}
	p := r.v.errs[r.field]
	p.Key = key
	if len(params) > 0 {
		p.Params = map[string]any{}
		for i := 0; i+1 < len(params); i += 2 {
			p.Params[fmt.Sprint(params[i])] = params[i+1]
		}
	}
	r.v.errs[r.field] = p
}
