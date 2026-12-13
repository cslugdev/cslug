// Package inputs are the members module's forms and their rules (c.Bind fills one and runs its Validate).
package inputs

import "github.com/cslugdev/cslug/validate"

// Login is the sign-in form: only an email; the link is sent to it.
type Login struct {
	Email string `form:"email"`
}

func (in *Login) Validate(v *validate.V) {
	validate.String(v, "email", in.Email).Required().Email().MaxLen(254)
}
