# Developer guide

Use Go 1.27.5 or newer and Node.js with npm. Run `make setup` to install the Go dependencies, Playwright and the release tooling. Run `go install ./cmd/tk` to install the current checkout and make sure your Go binary directory is on your `PATH`.

```sh
tk server --db ./ticket-server.db
```

Put server changes in `internal/ticket`, CLI changes in `cmd/tk`, and browser changes in `internal/ticket/web`. When an HTTP contract changes, update the embedded OpenAPI document and its route tests. [OpenAPI contract](../internal/ticket/openapi.json)

Run `make test` during development and `make test-all` before opening a pull request. [Testing guide](./TESTING.md)
