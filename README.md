# cslug

A Go web framework for server-rendered apps with Vue islands, made to run small: one binary runs the web server,
the queue workers and the scheduler, on PostgreSQL alone.

- `net/http` routing with host groups, sessions in Postgres, CSRF by Fetch metadata (`http.CrossOriginProtection`)
- typed config from the environment, SQL migrations per module, transactions carried in the context (sqlc-friendly)
- templ pages; Vue islands mounted in the browser over server-rendered fallbacks; Vite at build time only
- translations in JSON with ICU plurals, the same formatter on both sides
- form binding and validation that sends the visitor back with errors and input
- `testkit`: a transaction per test, a fake clock, a browser with cookies per host

    go install github.com/cslugdev/cslug/cmd/cslug@latest
    cslug new shop
    cd shop && go run . migrate && cslug dev

## Packages

| Package | |
|---|---|
| `app` | the application: config, modules, commands (`serve`, `migrate`, `rollback`, `fresh`, `seed`, `routes`, `make:migration`) |
| `web` | router, request context, errors, middleware |
| `view` | Vite assets, islands, page data, template helpers |
| `db` | pool, transactions, migrations, advisory locks |
| `session`, `validate`, `i18n`, `env`, `clock`, `ids` | sessions, input checking, translations, configuration, time, UUIDv7 |
| `testkit` | feature tests |
| `client/` | `@cslug/client`: islands, translations and formatting in the browser, the Vite plugin |
| `starter/` | what `cslug new` copies |

## Developing cslug

    docker compose up -d          # test Postgres on port 5434
    go test ./...
    (cd client && npm test)
