# Ticket architecture

The `tk` executable starts the HTTP server with `tk server`. Its CLI and terminal UI use the same HTTP API as the embedded browser interface.

The server owns the SQLite database. Projects have membership and visibility rules, issues have stable numeric IDs and project-qualified keys, and issue mutations and sequence allocation run in transactions. Boards, sprints, saved filters and dashboards read the same issues through the server’s permission checks.

The first administrator sets a password during setup. Optional username registration and Google sign-in use the server’s registration settings. Browser sessions use cookies and API clients use access tokens.

The migration command reads backups of the earlier SQLite schema into a separate database. Other import commands copy data from supported hosted issue trackers and Backlog. [Setup and import guide](./TICKET_SERVER.md) · [OpenAPI contract](../internal/ticket/openapi.json)
