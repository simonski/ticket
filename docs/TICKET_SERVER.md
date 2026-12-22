# Run Ticket

Ticket runs from the same `tk` binary and uses its own SQLite database. It provides a versioned REST API, an embedded web interface, an HTTP CLI and a terminal UI. The [reviewed product plan](./TICKET_SERVER_PLAN.md) explains the release scope.

## Start the server

Install `tk` using the [installation instructions](../README.md#install). Run the server with a dedicated SQLite database.

```sh
tk server --db ./ticket-server.db --addr 127.0.0.1:8080 --url http://127.0.0.1:8080
```

For a new loopback installation, sign in as `admin` with `password`. Ticket opens a restricted setup session and prompts for a new password before granting access. On a tailnet using Tailscale Serve, you can allow a specific Tailscale user to complete setup with the default credentials. For any HTTPS deployment, you can also set the administrator password from an interactive terminal on the server.

```sh
tk admin-password --db ./ticket-server.db
```

Use a password of at least 15 characters. The command also resets a forgotten administrator password and revokes previous administrator browser sessions. The default password is available from a loopback browser or from the Tailscale user authorized for setup. [OWASP authentication guidance](https://cheatsheetseries.owasp.org/cheatsheets/Authentication_Cheat_Sheet.html)

Terminate HTTPS with a reverse proxy or your tailnet’s HTTPS service. Point `--url` at the exact HTTPS origin. The default database is `ticket-server.db`. When upgrading an existing Ticket server, pass its current database path with `--db`, including if you used the previous default. Set `--db` to a separate destination file when migrating a database from the previous schema.

## Manage sign-in and registration

New installations allow administrator sign-in only. To allow regular accounts, open **Settings**. Enable username sign-in, Google sign-in, or both. The administrator can always sign in with a password.

Registration is a separate setting. **Disabled**, the default, closes new registration. **Manual** sends new accounts for administrator approval. **Automatic** grants access after sign-up. People can create a username account when username sign-in is enabled and registration is open. Google can verify a new identity while registration is disabled, with the account remaining unregistered. Existing deployments retain explicitly saved registration settings.

## Configure optional Google sign-in

Sign in as the administrator and open **Settings → Google sign-in**. Create a Google Web application OAuth client and register the exact redirect URI shown in Ticket. Enter the client ID and secret, enable Google sign-in, and save. Use an external audience if users from outside your Google Workspace should be able to verify their identities. Ticket stores the settings in its SQLite database and displays the Google button only while Google sign-in is enabled. [Google OpenID Connect configuration](https://developers.google.com/identity/openid-connect/openid-connect)

Private projects require membership. Viewers can read, members can update issues, and project administrators can manage membership. Instance administrators can create projects and manage registration.

## Project homepage

**Home** shows the latest activity across the projects you can access. Use **Quick add** to create a task with a summary and a project. Select a project name to open its issue list, or select its latest issue to view the details and report progress. The **Issues** workspace contains search, Kanban, Scrum, dashboards and account tools.

The activity grid counts issues that were created, changed or commented on during each period. Select a cell for counts by current status. **Burndown** shows a project's historical status counts from its retained issue history. Both views offer ranges from three hours to one month. You can hide the chart when you only need the list. The visible homepage refreshes every five seconds.

Untouched issues imported from Backlog contribute to the counts. The original activity timestamps are absent from the Backlog export, so Ticket records activity for those issues once they are updated in Ticket. Deleted issues are absent from the charts. The same summaries are available from `GET /ticket/projects/overview`.

Use **Report progress** in an issue or report from the CLI.

```sh
tk report DEMO-1 -status blocked -progress 25 -blocker "Waiting for review"
tk report DEMO-1 -status doing
```

Blocked work sits in the In Progress workflow column. Rejected work sits in Done. The activity dashboard shows separate blocked and rejected counts. You can sort by project health to bring projects with more blocked issues or missing documents to the top.

Project cards link to README, Spec, Contributors, SDLC and Security documents. Project members can publish Markdown from the web or CLI. Both `SPEC.md` and `SPECIFICATION.md` publish to the Spec slot.

```sh
tk doc DEMO README.md
```

Open **Activity settings** on a project to set its colour, archive the project from Home, or archive issues by work status. Open **Archived projects** or the project's activity settings to restore archived work. Project and issue archives affect the activity dashboard and its counts. The records remain available in the Issues workspace.

## iPhone app

Open `ios/Ticket.xcodeproj` in Xcode and run the **Ticket** scheme on iOS 17 or later. The app opens the same dashboard and defaults to `ticket.tail8abb8.ts.net`. Set `TICKET_DASHBOARD_HOST` in `ios/Ticket.xcconfig` for another HTTPS server. Connect to the tailnet before opening a private deployment.

Username and password sign-in works inside the app. If you choose Google sign-in, the app opens the complete sign-in flow in your browser and the resulting Ticket session stays there.

## Track and plan work

Create a project from **Home**, **Issues** or **Settings**. A new project has one Kanban board and one Scrum board. Create and assign issues, use **To Do**, **In Progress** and **Done** to track them, and drag issues between board columns or use the status control. Use rank controls to reorder issues. Board columns show 20 cards at a time, with controls for the previous and next page. In Scrum, add issues to a future sprint, start it, and close it when it ends. Closing a sprint returns unfinished issues to the backlog by default. Its issue list retains a record of the issues in the sprint.

Use the search box and status or assignee filters on the Issues page. Switch to **Advanced search** for custom queries.

Build dashboards from saved issue filters. A dashboard shows matching issues and counts by status or assignee. You can share a dashboard backed by a shared filter. The viewer’s project permissions apply to all widgets and counts.

## CLI and API

Set `TICKET_URL` to the same public origin used for the server. Run `tk login`, sign in to Ticket in the browser, generate an API token, and paste it into the hidden terminal prompt. The CLI stores the token in your user configuration directory. Scripts can provide an existing token as `TICKET_TOKEN`. Revoke tokens from **API tokens**. Tokens expire after 90 days. `tk login` also accepts a token supplied through `TICKET_TOKEN`. Use `tk whoami` to verify the authenticated account and `tk status` to check the connection.

```sh
export TICKET_URL=https://tk.example.com
tk login
tk project new DEMO "Demo project"
tk project ls
tk ls -project DEMO
tk new DEMO 'Check the release board'
tk search 'project = DEMO AND status != Done ORDER BY Rank'
tk comment DEMO-1 'Ready for review'
tk transition DEMO-1 2
tk tui
```

Use `tk ls -a` to include Done issues, `-n` to limit the results, and `-json` for structured output. `tk ls` and `tk project ls` follow all server pages by default. `tk search` returns a single query response with a continuation token when more results are available.

The [OpenAPI document](../internal/ticket/openapi.json) is available at `/openapi.json`. Use a Ticket token as a bearer credential or use Basic authentication with the registered email and that token. Issue creation, edits, comments, transitions, filtering and project discovery use the versioned REST API at `/rest/api/3`. Board, backlog, sprint and rank operations use `/rest/agile/1.0`. For board, backlog, and sprint issue lists, pass `includeTotal=false` to skip the total count and use `isLast` to detect the last page. Dashboard data is exposed at `/ticket/dashboard/{dashboardId}/data`. Use `tk request` to call a path outside the CLI shortcuts.

Go projects can import [`github.com/simonski/ticket/libticket`](../libticket/README.md) for project lookup, issue search and updates, comments, and stable task reports. Browser sessions use a matching `Origin` on writes. API clients generally use bearer tokens. Creating new API tokens requires a browser session.

Issue search at `/rest/api/3/search/jql` returns an opaque `nextPageToken` when more results are available. Reuse it with the same JQL. The older `/rest/api/3/search` response also includes offset, limit, and total. Comments return offset, limit, and total. Changelog records also include `isLast`. Issue fields are projected when a request names fields. Clients should allow custom and imported fields alongside the standard fields.

The query language supports comparisons, `IN`, `NOT IN`, `IS EMPTY`, `IS NOT EMPTY`, `AND`, `OR`, `NOT`, parentheses, `ORDER BY` and `currentUser()`. Queryable fields include project, key, ID, summary, description, text, status, issue type, priority, assignee, reporter, parent, sprint, rank, created and updated. Issue descriptions and comments accept Atlassian Document Format or plain text. Ticket’s status and transition IDs are `1`, `2` and `3`. Unsupported syntax returns an error. Send queries in the `jql` parameter or JSON field when using the search API.

## Migrate data

Take a consistent SQLite backup of the earlier SQLite installation. With the old server stopped, copy the database. With it running, use SQLite’s online backup command.

```sh
sqlite3 ticket.db '.backup ticket-backup.db'
tk migrate-ticket --source ticket-backup.db --db ticket-server.db --dry-run
tk migrate-ticket --source ticket-backup.db --db ticket-server.db
```

### Import issues from a hosted project

Run `tk import --source <HTTPS URL>`. Ticket detects Jira Cloud, GitHub and GitLab from the URL.

| Source | Example URL | Credentials |
| --- | --- | --- |
| Jira Cloud | `https://example.atlassian.net/browse/DEMO` | `TICKET_CLOUD_EMAIL` and `TICKET_CLOUD_API_TOKEN` |
| GitHub Issues | `https://github.com/org/repo/issues` | `TICKET_GITHUB_TOKEN` for private repositories or higher rate limits |
| GitLab Issues | `https://gitlab.com/group/subgroup/project/-/issues` | `TICKET_GITLAB_TOKEN` for private projects or higher rate limits |

For a Jira site URL without a project key, pass `--project DEMO`. Ticket recognizes GitLab on hosts starting with `gitlab.` and from URLs containing `/-/issues`. For an ambiguous self-managed URL, pass `--type gitlab` or `--type github`. Set `--key` to choose the destination project key for GitHub and GitLab, for example when the generated key already exists.

```sh
tk import --source https://example.atlassian.net/browse/DEMO --db ticket-server.db --dry-run
tk import --source https://github.com/org/repo/issues --db ticket-server.db --dry-run
tk import --source https://gitlab.com/group/project/-/issues --db ticket-server.db --dry-run
```

Review the report before repeating the command without `--dry-run`. The dry run rolls back imported records. A successful import creates a private project and records a one-time marker. Repeating an import of the same project returns its saved report. Use a token with read access to the source project.

GitHub and GitLab imports preserve issue numbers, descriptions, labels, timestamps, authors, the primary assignee and comments. Open issues map to To Do and closed issues to Done. GitHub pull requests and GitLab confidential issues and internal or system notes are skipped. Repository issue imports cover issue records and comments. Attachments, change history, and issue links are outside that scope. [GitHub Issues API](https://docs.github.com/en/rest/issues/issues), [GitLab Issues API](https://docs.gitlab.com/api/issues/), [GitLab Notes API](https://docs.gitlab.com/api/notes/)

Jira imports also preserve custom-field values, version and component references, and supported links, history and attachments. They skip issues with an issue security level, restricted comments and links outside the imported project. Attachments are staged in a private temporary directory and are limited to 32 MiB per file and 256 MiB per run. The importer removes the staging directory when it exits normally. Source site configuration, releases, agents, documents, time entries and workflow rules require a separate export.

All three providers expose the upstream issue ID as `fields.ticketSource.sourceIssueId`.

Imported identities preserve authorship and assignment. After the corresponding users register and their accounts are active, use **Settings → Link imported identities** to link those accounts. Select **Restore imported project memberships** if you also want to transfer the memberships.

Back up the Ticket database with SQLite’s online backup command. Before restoring, stop Ticket and place the backup at a separate database path. Start Ticket against that path and verify project access, issue counts and boards before routing users to it.

## Compare Backlog on a tailnet

On a connected tailnet host with the Backlog CLI, import into a separate Ticket database. A dry run reports the project and ticket counts and rolls back imported rows. A normal run includes the counts read back from SQLite. Both commands read Backlog through its CLI. Backlog data is copied into private Ticket projects.

```sh
tk import-backlog --url https://backlog.example.ts.net --db ticket-tailnet.db --dry-run
tk import-backlog --url https://backlog.example.ts.net --db ticket-tailnet.db
```

The report shows the original five status counts, their three-status Ticket mapping and the verified destination counts. `blocked` maps to In Progress and `rejected` maps to Done. The issue detail shows the original task ID, status, progress and blocker. The export format covers project metadata and current tickets. Timing history, project documents and other records outside the Backlog CLI listing are outside this import.

To separate the source and destination machines, export on the connected host and import the private file where the Ticket database lives.

```sh
tk export-backlog --url https://backlog.example.ts.net --file backlog-tailnet.json
tk import-backlog --source backlog-tailnet.json --db ticket-tailnet.db
```

Use the serving machine’s MagicDNS name in `--url` and in the Google redirect URI. Start Ticket on a free loopback port. In another terminal, check `tailscale serve status` and use an unused HTTPS port for the preview. [Tailscale Serve](https://tailscale.com/docs/reference/tailscale-cli/serve)

```sh
tk server --db ticket-tailnet.db --addr 127.0.0.1:19080 --url https://YOUR-HOST.YOUR-TAILNET.ts.net:8443
tailscale serve --https=8443 http://127.0.0.1:19080
```

For a stable name such as `ticket.example.ts.net`, define a Tailscale Service named `ticket` for TCP port 443. Start Ticket with `--url https://ticket.example.ts.net`, then advertise its loopback endpoint using `tailscale serve --service=svc:ticket --https=443 http://127.0.0.1:19080`. Approve the host in the Tailscale Services console and register the new origin’s `/auth/google/callback` URI with Google. [Tailscale Services](https://tailscale.com/docs/features/tailscale-services)

To authorize one Tailscale user to complete initial setup, add `--tailscale-bootstrap-user alice@example.com` to the server command, using the user's Tailscale login. Keep Ticket bound to loopback behind Tailscale Serve. Visit the Ticket URL from a Tailscale device signed in as that user, enter `admin` and `password`, then set a new administrator password. Tailscale adds the user's identity header for user-owned devices. [Tailscale Serve identity headers](https://tailscale.com/docs/features/tailscale-serve)

## Verification

`go test ./internal/ticket` covers the REST issue lifecycle, project permissions, activity summaries, ranking, sprints, dashboards, registration, the OpenAPI route inventory, database migration, and import fixtures for Jira Cloud, GitHub, GitLab and Backlog. Exercise deployments with actual Google OAuth credentials and rehearse imports against the intended project before cutover.

## Report from a harness

Link the project's Git origin once with `tk project repo KEY REMOTE`. `tk project resolve` uses `TICKET_PROJECT` when set, then looks for an exact Git-origin match among visible projects. Pass `-project KEY` to override the selection. When multiple projects share a remote, choose the key explicitly.

```sh
tk task -id release-check -title "Check the release" -status doing
tk task -id release-check -status blocked -progress 40 -blocker "Waiting for test access"
tk task get -id release-check
```

Ticket keys remain usable in ordinary issue commands. A stable task ID belongs to one project. Retrying a report for that ID updates the same issue. To report a batch, pass a JSON array to `tk snapshot -file FILE`, or use `-file -` for stdin. Ticket applies the batch in one transaction. Rejection requires an explicit `rejected` status. A snapshot leaves omitted tasks and omitted fields as they were.

The [Ticket skill](../.agents/skills/ticket/SKILL.md) contains the agent workflow. Harnesses can use ordinary Ticket API tokens. On the Ticket server host, the database operator can also run `TICKET_URL=ORIGIN tk harness-setup --db PATH --projects KEY[,KEY] --default` to install a 90-day credential for the non-admin local harness account. It has member access to the selected projects. The optional `--default` saves the origin for the local client. Set `TICKET_URL` explicitly on another host and sign in with an account or token authorized for that host.

For the final Backlog cutover, `tk import-backlog --source FILE --db PATH --reconcile --dry-run` compares a full source snapshot against its prior import. Repeat without `--dry-run` to apply it. Reconciliation reuses the Backlog project and task IDs, preserves Ticket edits and issue keys, and carries archives and project documents when the snapshot includes them. Keep a verified SQLite backup of Backlog for archived records and historical timing detail.

Build the full snapshot with `python3 scripts/backlog-cutover-snapshot.py ACTIVE_EXPORT BACKUP FULL_EXPORT`. Use a `tk export-backlog` JSON export for `ACTIVE_EXPORT` and a verified Backlog SQLite backup for `BACKUP`. The full snapshot includes archived records and published Markdown. Rehearse the import against a copy of the Ticket database before upgrading the live database.
