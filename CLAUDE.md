# Working rules

- Create a feature branch before editing. Main changes through merged pull requests.
- Run `make test` and `make lint` during development and `make test-all` before opening a pull request.
- Use the CLI and browser tests to verify commands against the same embedded server.
- Keep `internal/ticket/openapi.json` aligned with server routes and update the server guide when public commands change.

## Repository layout

- `cmd/tk` provides the command line and terminal UI.
- `internal/ticket` provides the server, embedded browser UI, storage, and imports.
- `tests/playwright` exercises the built binary end to end.
- `homebrew` contains the release formula template.

[Developer guide](./docs/DEVELOPER_GUIDE.md) · [Testing](./docs/TESTING.md) · [Release guide](./docs/HOMEBREW_TAP_SETUP.md)
