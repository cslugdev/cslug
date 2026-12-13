package validate

import (
	"fmt"
	"mime/multipart"
	"net/url"
	"reflect"
	"strconv"
	"strings"
	"time"
)

var fileHeaderType = reflect.TypeFor[*multipart.FileHeader]()

// Decode fills dst (a pointer to a struct) from form values and files, by the `form:"name"` tag (or the lower-cased
// field name). Supported: string (trimmed unless `form:"name,raw"`), bool (checkbox: present and not "0"/"false"/
// "off"), the integer and float types, pointers to them (nil when empty), []string, time.Time (YYYY-MM-DD), and
// *multipart.FileHeader. Values that cannot be read are reported as problems (validation.integer, …).
func Decode(dst any, values url.Values, files map[string][]*multipart.FileHeader) Errors {
	rv := reflect.ValueOf(dst)
	if rv.Kind() != reflect.Pointer || rv.Elem().Kind() != reflect.Struct {
		panic(fmt.Sprintf("validate.Decode: want a pointer to a struct, got %T", dst))
	}
	errs := Errors{}
	decodeStruct(rv.Elem(), values, files, errs)
	return errs
}

func decodeStruct(v reflect.Value, values url.Values, files map[string][]*multipart.FileHeader, errs Errors) {
	t := v.Type()
	for i := range t.NumField() {
		f := t.Field(i)
		if !f.IsExported() {
			continue
		}
		tag := f.Tag.Get("form")
		if tag == "-" {
			continue
		}
		name, opts, _ := strings.Cut(tag, ",")
		if name == "" {
			if f.Anonymous && f.Type.Kind() == reflect.Struct {
				decodeStruct(v.Field(i), values, files, errs)
				continue
			}
			name = strings.ToLower(f.Name)
		}
		field := v.Field(i)
		if f.Type == fileHeaderType {
			if fs := files[name]; len(fs) > 0 && fs[0].Size > 0 {
				field.Set(reflect.ValueOf(fs[0]))
			}
			continue
		}
		raw, present := values[name]
		if !present {
			raw, present = values[name+"[]"]
		}
		if f.Type.Kind() == reflect.Slice && f.Type.Elem().Kind() == reflect.String {
			var items []string
			for _, s := range raw {
				if s = strings.TrimSpace(s); s != "" {
					items = append(items, s)
				}
			}
			field.Set(reflect.ValueOf(items))
			continue
		}
		var s string
		if len(raw) > 0 {
			s = raw[0]
		}
		if !strings.Contains(opts, "raw") {
			s = strings.TrimSpace(s)
		}
		if f.Type.Kind() == reflect.Bool {
			field.SetBool(present && s != "0" && s != "false" && s != "off")
			continue
		}
		if s == "" {
			continue // zero value, or nil pointer
		}
		target := field
		if f.Type.Kind() == reflect.Pointer {
			target = reflect.New(f.Type.Elem()).Elem()
		}
		if key := setScalar(target, s); key != "" {
			errs[name] = Problem{Key: key}
			continue
		}
		if f.Type.Kind() == reflect.Pointer {
			p := reflect.New(f.Type.Elem())
			p.Elem().Set(target)
			field.Set(p)
		}
	}
}

func setScalar(v reflect.Value, s string) (problem string) {
	if v.Type() == reflect.TypeFor[time.Time]() {
		d, err := time.Parse(time.DateOnly, s)
		if err != nil {
			return "validation.date"
		}
		v.Set(reflect.ValueOf(d))
		return ""
	}
	switch v.Kind() {
	case reflect.String:
		v.SetString(s)
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		n, err := strconv.ParseInt(s, 10, v.Type().Bits())
		if err != nil {
			return "validation.integer"
		}
		v.SetInt(n)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		n, err := strconv.ParseUint(s, 10, v.Type().Bits())
		if err != nil {
			return "validation.integer"
		}
		v.SetUint(n)
	case reflect.Float32, reflect.Float64:
		n, err := strconv.ParseFloat(strings.Replace(s, ",", ".", 1), v.Type().Bits())
		if err != nil {
			return "validation.number"
		}
		v.SetFloat(n)
	default:
		panic("validate.Decode: unsupported field type " + v.Type().String())
	}
	return ""
}
