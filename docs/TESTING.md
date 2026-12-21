# Testing

| Command | Coverage |
| --- | --- |
| `make test` | Server and password tests |
| `make test-api` | Server and CLI contract tests |
| `make test-go-race` | Go tests with the race detector |
| `make test-browser` | Playwright against the built server, with the CLI connected to that same test instance |
| `make test-all` | Go tests and the browser suite |
| `make validate-openapi` | Bidirectional route coverage and executable request and response contract checks, including OAuth redirects against a fixture |

Run `make lint` for Go linting and static security checks. Import tests use controlled provider responses. Use `tk import --dry-run` against the intended project before a migration. [Import guide](./TICKET_SERVER.md#import-issues-from-a-hosted-project)
