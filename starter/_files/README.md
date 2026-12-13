# cslugapp

A [cslug](https://github.com/cslugdev/cslug) app.

    cp .env.example .env      # then set DATABASE_URL
    ./cslugapp migrate        # after `go build`, or: go run . migrate
    cslug dev                 # Go server (rebuilt on change) and Vite

Then open http://cslugapp.localhost:3000, http://pro.cslugapp.localhost:3000 and http://adm.cslugapp.localhost:3000.

Tests: `go test ./...` (the database in `.env.test`).

Each module in `modules/` has `module.go` (wiring), `routes.go` (every route), `handlers/`, `inputs/` (forms and
rules), `domain/` (the logic, without HTTP), `views/` (templ), `migrations/` and `tests/`. Add one with
`cslug make:module <name>`, and to one with `cslug make:handler|make:input|make:view|make:test <module> <Name>`.
