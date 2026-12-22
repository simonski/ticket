# Quickstart

Install `tk` from this checkout and make sure your Go binary directory is on your `PATH`.

```sh
go install ./cmd/tk
tk version
```

Start Ticket on loopback with a local SQLite database.

```sh
tk server --db ./ticket-server.db --url http://127.0.0.1:8080
```

In a second terminal, connect the CLI and start browser sign-in. The initial loopback credentials are `admin` and `password`. Set a new administrator password, sign in again, and create a token under **API tokens**. Paste it into the terminal prompt.

```sh
export TICKET_URL=http://127.0.0.1:8080
tk login
tk whoami
tk project new DEMO "Demo project"
tk project ls
tk new DEMO "Fix the release checklist"
tk ls -project DEMO
tk comment DEMO-1 "Ready for review"
tk transition DEMO-1 2
tk get DEMO-1
```

Use `tk ls -a` to include Done issues. Use `tk tui` for the terminal interface. The setup guide explains tailnet deployment and imports. [Server and CLI guide](./TICKET_SERVER.md)
