# Ticket product and API plan

Ticket is a self-hosted issue tracker with a versioned REST API, a live project homepage, dashboards, Kanban and Scrum. Ship one Go executable that serves the API and web UI and runs the CLI and TUI as clients. Administrators can sign in with a local password. Regular username and Google sign-in can be enabled separately in Settings. Use SQLite and ship the `tk` executable.

## Compatibility target

Ticket’s versioned REST contract covers projects, issues, users, statuses, transitions, fields, filters, dashboards, boards and sprints. Prefer stable paths, HTTP methods and payloads for existing integrations. Validate a real integration workflow against Ticket and document requirements for authentication, requests and responses. [Ticket OpenAPI contract](../internal/ticket/openapi.json)

## Starting point and architecture

Ticket already has an embedded web UI, CLI/TUI, a Go service, SQLite migrations, project keys, ticket hierarchy, comments, dependencies, time tracking and workflow governance. Its native `/api` uses a stage/role/state lifecycle. Parent status can derive from children, and a Ticket release controls a feature subtree. Workspace issue transitions and fix versions need independent semantics. Reuse the runtime and compatible components, put issue tracking behavior in shared domain services, and have each supported HTTP surface call those services. Plan a one-time data migration. Treat legacy API, CLI, `libticket`, local access and agent compatibility as follow-up scope if a specific dependency requires it.

Separate stable issue IDs from display keys. Store project, issue type, workflow/status/transition, priority, resolution, assignee, parent, typed links, version, component and custom-field data with explicit relationships. Use persisted change history and permission checks at the service layer so fetch, search, boards and exports agree. Coordinate writes to issue sequences, ranks and audit history in transactions.

Deploy one Go server with a server-owned SQLite database on persistent storage. Support both tailnet access and public HTTPS. Document backup and restore and measure search, board and import performance on a representative dataset. User count, issue count and write-load targets are open.

## Sign-in and registration

When Google sign-in is enabled, anyone who can reach the sign-in page may verify their identity with Google, whether the instance is on the public internet or a private tailnet. Bind the verified Google issuer and subject to a local identity record. Registration turns that identity into an active Ticket user represented by `accountId`. A verified identity may see its registration status. Active registration is required for project access, appearance in user directories, and API credential issuance.

| Instance registration setting | Behavior for a verified Google identity without an active Ticket account |
| --- | --- |
| Automatic registration | Activate the account on successful Google sign-in and apply the instance’s default permissions. |
| Manual registration | Keep the identity pending for administrator approval. Repeat sign-ins show the current status and reuse the same pending record. |
| Registration disabled (default) | Keep the identity unregistered and show that registration is closed. |

Existing active users can sign in under all three registration modes using an enabled sign-in method. A suspended user stays suspended across mode changes. The server applies the same registration checks to web and browser-assisted CLI/TUI sign-in. The built-in administrator sets a password during initial setup. A new instance allows administrator sign-in only. For scripts and selected API clients, propose revocable Ticket-issued API credentials and support for the email/token Basic authentication convention over HTTPS. Apply the same local permissions to API credentials and interactive sessions. [Google OpenID Connect](https://developers.google.com/identity/openid-connect/openid-connect)

## First release and milestones

The first release uses simple project statuses and transitions. Advanced workflow design and automation rules are outside the agreed scope. The following workflows determine release readiness.

| First release workflow | Acceptance |
| --- | --- |
| Run an integration | A representative API client or script creates, fetches and edits an issue, adds a comment, performs a transition and finds the issue with a query. Document the configuration and any client-side adaptations. |
| Track work on a Kanban board | A team ranks issues and moves them across status columns. Issue status, board order and the issue list stay consistent. |
| Run a sprint | A team signs in with Google, prioritizes a backlog, creates and starts a sprint, moves issues across the board, and closes the sprint. Board state and issue state agree. |
| Monitor projects | Home shows accessible projects, current issue counts and their latest activity. Active projects move up the list as issues change. |
| Use a dashboard | A user opens a dashboard with issue lists from saved filters and counts grouped by status or assignee. The same data is available through the API, and results reflect the viewer’s permissions. |
| Import a hosted project | Rehearse importing a representative project. Verify issue keys, hierarchy, links, users, comments, attachments, history and field mappings. Show what the import mapped, skipped or could not represent and verify that the team can continue working on the imported issues. |
| Upgrade a Ticket instance | Rehearse the one-time migration from a backup. Reconcile projects, issue keys, relationships, and comments. Verify that migrated issues can be opened and updated in Ticket. |

| Milestone | Scope and acceptance |
| --- | --- |
| 0. Contract and baseline | Choose a representative API client and project early so their integration and import needs inform the data model. Publish Ticket’s OpenAPI contract and document the operations in scope. Inventory reusable code, decide permission defaults and define the Ticket migration mapping. |
| 1. Issue tracking and integration | Local administrator login, optional username and Google sign-in, all three registration modes, accounts, project membership, basic project roles, issue types, priorities, issue CRUD, comments, assignment, history, statuses and simple transitions. Add project lookup, create/edit metadata, `myself`, and initial advanced issue search. Deliver web and CLI issue workflows and prove the representative integration. |
| 2. Boards, sprints and dashboards | Use a shared board model for Kanban and Scrum. Add status columns, ranked backlog, sprint lifecycle, issue hierarchy and estimates. Add saved filters and dashboards with issue lists and issue counts. Expose the planning and dashboard features in the OpenAPI contract and test permissions across the views. |
| 3. Migration and release verification | Build hosted issue imports for Jira Cloud, GitHub and GitLab alongside the one-time Ticket migration. Support versions, components, links, attachments and custom field mappings needed for the representative source project. Rehearse both data moves, reconcile results, verify backup/restore, and run every first-release workflow. |

## API acceptance

For the first Cloud integration, start with `GET /rest/api/3/myself`, project lookup and project-scoped create metadata, `POST /rest/api/3/issue`, and operations on `/rest/api/3/issue/{issueIdOrKey}` including `/comment` and `/transitions`. Check the actual requests from the chosen client before freezing the operation list.

For each supported operation, test the path and HTTP method, authentication and permissions, request and response shapes, IDs and keys, success and failure codes, error bodies, pagination, expansion, field projection and mutation side effects. Cover Atlassian Document Format (ADF) for rich-text fields and use the enhanced `/rest/api/3/search/jql` contract for search. Establish exactly which query expressions are supported and return actionable errors for unsupported ones. Test numeric-string issue IDs where the upstream operation calls for them, and keep internal and external identifiers distinct where their types differ.

Validate the OpenAPI document and run request/response conformance tests in CI. Add behavioral fixtures for permissions, pagination, transitions, ranking and structured documents. Run the agreed client workflows against Ticket. Where an external test site is available, compare normalized outcomes for the same workflows and record known differences by operation. Publish coverage by tested client workflow and by operation so users can judge compatibility for their own integrations.

## Migration strategy

Migrate existing Ticket data once. Read from a backup, support a dry run, and explicitly map users, project keys, ticket keys, parent relationships, comments, history and workflow stages. Preserve source IDs and report ambiguous states and Ticket-specific data that needs a mapping or export, including native releases and agent metadata. Reconcile the migrated data before cutover. For Atlassian Cloud import, test user and custom-field mapping, attachment counts, issue links and history against a representative export or authorized test site. Rehearse restore before cutover.

## Review decisions

1. API contract. Maintain versioned issue and agile endpoints for existing integrations.
2. First release. Confirmed issue tracking, Kanban, Scrum, dashboards, a working integration, and project imports from Jira Cloud, GitHub and GitLab. Exact wire compatibility is flexible. Select a representative client and project during baseline work.
3. Ticket continuity. Confirmed a one-time data migration. Legacy behavioral compatibility is outside the first-release plan unless a specific dependency is identified.
4. Identity. Confirmed Google identity verification for anyone who can reach the server, with automatic, manual or disabled registration controlled per instance. Fresh installations allow administrator sign-in only, with optional username sign-in, registration and Google sign-in configured separately. The initial administrator is provisioned during setup.
5. Deployment. Confirmed one Go server with SQLite on persistent storage, reachable over a tailnet or public HTTPS. Capacity targets are open.
6. Workflow scope. Confirmed simple statuses and transitions for day-to-day issue tracking. Advanced workflows and automation rules are outside scope.
