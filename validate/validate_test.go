package validate_test

import (
	"bytes"
	"mime/multipart"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/cslugdev/cslug/validate"
)

type vehicle struct {
	Model    string                `form:"model"`
	Year     int                   `form:"year"`
	Seats    *int                  `form:"seats"`
	Is4x4    bool                  `form:"is_4x4"`
	Types    []string              `form:"types"`
	Email    string                `form:"email"`
	Document *multipart.FileHeader `form:"document"`
}

func (in *vehicle) Validate(v *validate.V) {
	validate.String(v, "model", in.Model).Required().MaxLen(10)
	validate.Int(v, "year", in.Year).Min(2019).Message("validation.vehicle_too_old", "min", 2019)
	validate.Optional(v, "seats", in.Seats).Between(1, 60)
	validate.List(v, "types", in.Types).Required().Each("tours", "stays")
	validate.String(v, "email", in.Email).Email()
	validate.File(v, "document", in.Document).Required().Types("application/pdf")
}

func TestDecodeAndValidate(t *testing.T) {
	var in vehicle
	errs := validate.Decode(&in, url.Values{"model": {"  Hilux "}, "year": {"2015"}, "seats": {"x"}, "is_4x4": {"1"}, "types[]": {"tours", "boats"}, "email": {"a@b"}}, nil)
	if in.Model != "Hilux" || in.Year != 2015 || !in.Is4x4 || len(in.Types) != 2 {
		t.Fatalf("%+v", in)
	}
	if errs["seats"].Key != "validation.integer" {
		t.Fatal(errs)
	}
	err := validate.Check(&in).(validate.Errors)
	want := map[string]string{"year": "validation.vehicle_too_old", "types": "validation.one_of", "email": "validation.email", "document": "validation.required"}
	for f, k := range want {
		if err[f].Key != k {
			t.Errorf("%s: got %q, want %q", f, err[f].Key, k)
		}
	}
	if err.Has("model") || err.Has("seats") {
		t.Error(err)
	}
}

func TestFileTypeIsSniffed(t *testing.T) {
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	fw, _ := w.CreateFormFile("document", "fake.pdf")
	fw.Write([]byte("<html><script>alert(1)</script></html>"))
	w.WriteField("model", "Hilux")
	w.Close()
	r := httptest.NewRequest("POST", "/", &buf)
	r.Header.Set("Content-Type", w.FormDataContentType())
	if err := r.ParseMultipartForm(1 << 20); err != nil {
		t.Fatal(err)
	}
	var in vehicle
	validate.Decode(&in, r.MultipartForm.Value, r.MultipartForm.File)
	if in.Document == nil {
		t.Fatal("no file")
	}
	if validate.Check(&in).(validate.Errors)["document"].Key != "validation.file_type" {
		t.Fatal("an HTML file passed as a PDF")
	}
}
