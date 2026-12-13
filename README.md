# cslug

A Go web framework for server-rendered apps with Vue islands, made to run small: one binary runs the web server,
the queue workers and the scheduler, on PostgreSQL alone.

- `net/http` routing with host groups, sessions in Postgres, CSRF by Fetch metadata (`http.CrossOriginProtection`)
- typed config from the environment, SQL migrations per module, transactions carried in the context (sqlc-friendly)
- templ pages; Vue islands mounted in the browser over server-rendered fallbacks; Vite at build time only
- translations in JSON with ICU plurals, the same formatter on both sides
- form binding and validation that sends the visitor back with errors and input
- several kinds of users, each with its own guard: passwords (argon2id), one-time sign-in links, emailed codes,
  TOTP with backup codes, lockout, a breached-password check, abilities
- jobs in Postgres (`SKIP LOCKED`, woken by `LISTEN/NOTIFY`), a cron-like scheduler with one leader, rate limits
- mail through Mailgun's API or SMTP, with templ bodies; files on disk or S3 (signed by hand: no SDK)
- `testkit`: a transaction per test, a fake clock, a browser with cookies per host, fake mail and disk, `ActingAs`

    go install github.com/cslugdev/cslug/cmd/cslug@latest
    cslug new shop
    cd shop && go run . migrate && cslug dev

## Packages

| Package | |
|---|---|
| `app` | the application: config, modules, commands (`serve`, `migrate`, `rollback`, `fresh`, `seed`, `routes`, `make:migration`, `queue:work`, `queue:failed`, `queue:retry`, `schedule:list`, `schedule:run`, `key:generate`) |
| `web` | router, request context, errors, middleware |
| `view` | Vite assets, islands, page data, template helpers |
| `db` | pool, transactions, migrations, advisory locks |
| `auth` | guards, passwords, sign-in links, codes, TOTP, lockout, breached passwords, Gate |
| `crypt` | encryption and signing with the app's key, key rotation, signed URLs |
| `queue`, `schedule` | background jobs and scheduled tasks, both inside `serve` |
| `mail` | Mailgun, SMTP, log and fake transports; previews at `/_mail` in development |
| `storage` | local, S3 and memory disks, temporary URLs |
| `ratelimit` | hit counters and the `Throttle` middleware |
| `session`, `validate`, `i18n`, `env`, `clock`, `ids` | sessions, input checking, translations, configuration, time, UUIDv7 |
| `testkit` | feature tests |
| `client/` | `@cslug/client`: islands, translations and formatting in the browser, the Vite plugin |
| `starter/` | what `cslug new` copies |

## Developing cslug

    docker compose up -d          # test Postgres on port 5434
    go test ./...
    (cd client && npm test)
