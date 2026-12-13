# @cslug/client

The browser side of [cslug](https://github.com/cslugdev/cslug) apps:

- Vue islands mounted over the server-rendered fallbacks that templ pages output (`view.Island` in Go)
- translations with the same ICU subset as the server, and number and date formatting
- the Vite plugin that builds the islands and writes the manifest the Go app reads

Apps made with `cslug new` depend on it already. See cslug's README for the rest.
