# cslugapp

A [cslug](https://github.com/cslugdev/cslug) app.

    cp .env.example .env      # then set DATABASE_URL
    ./cslugapp migrate        # after `go build`, or: go run . migrate
    cslug dev                 # Go server (rebuilt on change) and Vite

Then open http://cslugapp.localhost:3000, http://pro.cslugapp.localhost:3000 and http://adm.cslugapp.localhost:3000.

Tests: `go test ./...` (the database in `.env.test`).
