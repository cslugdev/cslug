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
    cslug make:module blog        # in the app's folder

## Project layout

An app is a few folders around its modules; a module is one feature (members, orders, the team console), laid out
in layers so a page is quick to find and `routes.go` reads like a table of contents:

    bootstrap/          builds the app and mounts the modules, in order (main and the tests start here)
    config/             typed configuration from the environment
    lang/               translations, one JSON file per locale and namespace
    ui/                 the shared layout, components and styles; Vue islands in ui/components (shared parts
                        in a subfolder); ui/styles/app.{css,scss} is linked in every page's <head>, also in
                        development (keep it out of ui/client.ts)
    tests/support/      what every module's tests share: Boot, the config, the sites' URLs
    modules/<name>/
      module.go         the Module: New, Name, Migrations, Seed, Schedule (wiring only)
      routes.go         every route: path, handler, middleware; nothing else
      commands.go       the module's commands (optional)
      domain/           what the module does, without HTTP: handlers, commands, jobs and tests call it
      inputs/           the forms: fields and rules (c.Bind fills one and runs its Validate)
      handlers/         one method per request: bind the input, call the domain, render a view or redirect
      views/            templ pages; views/mails/ holds mail bodies (the domain sends them)
      migrations/       SQL with up and down markers
      tests/            feature tests over HTTP with testkit (unit tests stay beside the code they test)

Go makes each folder its own package, so imports go one way: the module imports `handlers`; `handlers` imports
`inputs`, `domain` and `views`; `views` imports `domain` for its types. Mail bodies sit in `views/mails` because the
domain sends them. What other modules use is exported from the module's root (`type Member = domain.Member`).

A small module may stay flatter (`module.go`, `routes.go` and a few files) until it grows; `cslug make:module`
writes the full layout, and `make:handler`, `make:input`, `make:view`, `make:test` and `make:migration` add to it.

| Laravel | cslug |
|---|---|
| `routes/web.php` | `modules/<name>/routes.go` |
| `app/Http/Controllers` | `handlers/` |
| `app/Http/Requests` | `inputs/` |
| models, services | `domain/` (with sqlc's `store/` if you use it) |
| `resources/views` | `views/` |
| `database/migrations` | `migrations/` |
| `tests/Feature` | `tests/` |
| `php artisan make:…` | `cslug make:…` |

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
