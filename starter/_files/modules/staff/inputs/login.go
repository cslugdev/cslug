// Package inputs are the staff module's forms and their rules (c.Bind fills one and runs its Validate).
package inputs

import "github.com/cslugdev/cslug/validate"

// Login is the password form.
type Login struct {
	Email    string `form:"email"`
	Password string `form:"password"`
}

func (in *Login) Validate(v *validate.V) {
	validate.String(v, "email", in.Email).Required().Email()
	validate.String(v, "password", in.Password).Required()
}

// Code is the form of both code pages: the authenticator's code, or a backup code.
type Code struct {
	Code string `form:"code"`
}

func (in *Code) Validate(v *validate.V) {
	validate.String(v, "code", in.Code).Required().MaxLen(20)
}
