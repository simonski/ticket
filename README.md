# ticket (`tk`)

See live activity across projects, capture work quickly, then open Issues, Kanban, Scrum or dashboards when you need to plan it. The web dashboard and iPhone app share the same Ticket server.

One Go binary provides the CLI, terminal UI, HTTP server and REST API. The server stores data in SQLite.

## Install

```shell
brew install simonski/tap/ticket
```

To build the current checkout, run `make build` and use `./bin/tk`. Run `go install ./cmd/tk` from the checkout to install it with Go.

## Run Ticket

Run `tk server` for the web app and REST API. Set `TICKET_URL` to your server address before using the CLI.

```sh
tk login
tk project ls
tk ls
tk new DEMO "Fix the login bug"
tk report DEMO-1 -status doing -progress 25
```

The setup guide covers sign-in, boards, dashboards and imports. [Ticket setup and API guide](./docs/TICKET_SERVER.md)

## Documentation

- [Quickstart](./docs/QUICKSTART.md)
- [Command, server and import guide](./docs/TICKET_SERVER.md)
- [REST API contract](./internal/ticket/openapi.json)
- [Go client](./libticket/README.md)
- [Developer guide](./docs/DEVELOPER_GUIDE.md)
- [iPhone app](./docs/TICKET_SERVER.md#iphone-app)

## Community

[Contributing](./.github/CONTRIBUTING.md) ·
[Code of Conduct](./.github/CODE_OF_CONDUCT.md) ·
[Security](./.github/SECURITY.md) ·
[Support](./.github/SUPPORT.md)
