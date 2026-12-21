# Ticket Go client

Import `github.com/simonski/ticket/libticket` from a Ticket version or commit that includes this package. `libticket` uses the standard library and connects to an existing Ticket server over HTTP. It shares the version and Go requirement in the repository's root `go.mod`.

```go
import "github.com/simonski/ticket/libticket"
```

Create the client with a server origin and a bearer token. Pass an optional `*http.Client` to set timeouts, TLS settings, or the transport. When nil, the SDK uses the default transport with a 20-second timeout. It rejects redirects so the token stays on the configured origin. Store tokens outside your source code. The CLI reads its own environment and local credential files. Library callers supply the token explicitly.

```go
client, err := libticket.New(origin, token, nil)
if err != nil {
    return err
}
project, err := client.GetProject(ctx, "DEMO")
if err != nil {
    return err
}
issue, err := client.CreateIssue(ctx, libticket.IssueCreate{
    Project: project.Key,
    Summary: "Check the release",
})
if err != nil {
    return err
}
_, err = client.AddComment(ctx, issue.Key, "Ready for review")
return err
```

Use `SearchProjects` for paginated project discovery, `ProjectsByRepository` for Git remotes, and `SearchIssues` for JQL. For more search results, pass the returned `NextPageToken` with the same JQL. Use `GetIssue` with no field names to get the full issue, or pass specific field names for a projection.

Use `ReportTasks` and `GetTask` for stable task IDs. Retrying a report reuses the same issue in that project. A batch leaves fields and tasks you omit as they were.

```go
title := "Check the release"
progress := 40
receipts, err := client.ReportTasks(ctx, "DEMO", []libticket.TaskReport{
    {
        ID:    "release-check",
        Title: &title,
        WorkReport: libticket.WorkReport{
            Status:   libticket.WorkDoing,
            Progress: &progress,
        },
    },
})
```

Use `errors.As` with `*libticket.APIError` to read the HTTP status and Ticket's error messages. `Request` is available for advanced endpoints and custom issue fields. It accepts an origin-relative path and an optional JSON request body. The server's [OpenAPI contract](../internal/ticket/openapi.json) documents the full HTTP API, including browser-only operations.
