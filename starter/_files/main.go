// cslugapp: run `./cslugapp` (serve), `./cslugapp migrate`, `./cslugapp help`.
package main

import (
	"os"

	"github.com/cslugdev/cslug/app"

	"cslugapp/bootstrap"
)

func main() {
	a, _, err := bootstrap.New(app.Options{})
	a = app.Must(a, err)
	os.Exit(a.Run(os.Args[1:]))
}
