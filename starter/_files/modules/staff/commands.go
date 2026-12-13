package staff

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"

	"github.com/cslugdev/cslug/app"
)

// Commands: staff:create.
func (m *Module) Commands() []app.Command {
	return []app.Command{{Name: "staff:create", Usage: "staff:create <email> <name>: add a staff member (prints their password)",
		Run: func(ctx context.Context, args []string) error {
			if len(args) != 2 {
				return errors.New("usage: staff:create <email> <name>")
			}
			b := make([]byte, 15)
			_, _ = rand.Read(b)
			password := base64.RawURLEncoding.EncodeToString(b)
			if _, err := m.Create(ctx, args[0], args[1], password); err != nil {
				return err
			}
			fmt.Printf("%s can sign in with the password %s\nand will set up an authenticator app at the first sign-in.\n", args[0], password)
			return nil
		}}}
}
