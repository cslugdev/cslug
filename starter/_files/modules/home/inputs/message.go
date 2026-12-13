// Package inputs are the home module's forms: the fields a request may send, and the rules they follow. c.Bind
// fills one and runs its Validate; an invalid form goes back with its errors and input.
package inputs

import "github.com/cslugdev/cslug/validate"

// Message is the form on the home page.
type Message struct {
	Body string `form:"body"`
}

func (in *Message) Validate(v *validate.V) {
	validate.String(v, "body", in.Body).Required().MaxLen(500)
}
