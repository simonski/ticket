# Quickstart

Build the CLI in this checkout, then use the resulting `tk` for the commands below. You can install that build on your PATH with `make install`.

```sh
make build
./bin/tk version
```

Start Ticket on loopback with a local SQLite database.

```sh
./bin/tk server --db ./ticket-server.db --url http://127.0.0.1:8080
```

In a second terminal, connect the CLI and start browser sign-in. The initial loopback credentials are `admin` and `password`. Set a new administrator password, sign in again, and create a token under **API tokens**. Paste it into the terminal prompt.

```sh
export TICKET_URL=http://127.0.0.1:8080
./bin/tk login
./bin/tk whoami
./bin/tk project new DEMO "Demo project"
./bin/tk project ls
./bin/tk new DEMO "Fix the release checklist"
./bin/tk ls -project DEMO
./bin/tk comment DEMO-1 "Ready for review"
./bin/tk transition DEMO-1 2
./bin/tk get DEMO-1
```

Use `tk ls -a` to include Done issues. Use `tk tui` for the terminal interface. The setup guide explains tailnet deployment and imports. [Server and CLI guide](./TICKET_SERVER.md)
