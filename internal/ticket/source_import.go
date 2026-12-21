package ticket

import (
	"context"
	"database/sql"
	"errors"
	"net/url"
	"strings"
)

type SourceImport struct {
	URL, Type, Project, Key                          string
	CloudEmail, CloudToken, GitHubToken, GitLabToken string
}

func ImportSource(ctx context.Context, db *sql.DB, input SourceImport, preview bool) (ImportReport, error) {
	source, provider, project, err := identifyImportSource(input)
	if err != nil {
		return ImportReport{}, err
	}
	switch provider {
	case "jira":
		if input.Key != "" {
			return ImportReport{}, errors.New("--key is supported for GitHub and GitLab imports")
		}
		return ImportCloud(ctx, db, CloudSource{Site: source.String(), Project: project, Email: input.CloudEmail, Token: input.CloudToken}, preview)
	case "github":
		return importIssueProject(ctx, db, source, provider, project, input.Key, input.GitHubToken, preview)
	default:
		return importIssueProject(ctx, db, source, provider, project, input.Key, input.GitLabToken, preview)
	}
}

func identifyImportSource(input SourceImport) (source *url.URL, provider, project string, err error) {
	source, err = url.Parse(strings.TrimSpace(input.URL))
	if err != nil || source.Scheme != "https" || source.Hostname() == "" || source.User != nil ||
		source.RawQuery != "" || source.ForceQuery || source.Fragment != "" || source.Opaque != "" {
		return nil, "", "", errors.New("provide an HTTPS project URL without credentials, query parameters or fragments")
	}
	source.Host = strings.ToLower(source.Host)
	if source.Port() == "443" {
		source.Host = strings.TrimSuffix(source.Host, ":443")
	}
	path := strings.Trim(source.Path, "/")
	host := source.Hostname()
	detected := ""
	switch {
	case host == "github.com":
		detected = "github"
	case strings.HasPrefix(host, "gitlab."):
		detected = "gitlab"
	case strings.HasSuffix(host, ".atlassian.net"):
		detected = "jira"
	case strings.Contains(path, "/-/"):
		detected = "gitlab"
	}
	provider = strings.ToLower(strings.TrimSpace(input.Type))
	if provider == "" {
		provider = detected
	}
	if detected != "" && provider != detected {
		return nil, "", "", errors.New("--type conflicts with the source URL")
	}
	source.Path, source.RawPath = "", ""
	project = strings.ToUpper(strings.TrimSpace(input.Project))
	if provider == "jira" {
		parts := strings.Split(path, "/")
		found := ""
		for n, part := range parts[:len(parts)-1] {
			if part == "projects" || part == "browse" {
				found = strings.ToUpper(strings.SplitN(parts[n+1], "-", 2)[0])
				break
			}
		}
		if path != "" && found == "" {
			return nil, "", "", errors.New("provide a Jira Cloud site or project URL")
		}
		if found != "" && project != "" && found != project {
			return nil, "", "", errors.New("--project conflicts with the source URL")
		}
		if project == "" {
			project = found
		}
		if !projectKey.MatchString(project) {
			return nil, "", "", errors.New("provide a Jira project key in the URL or with --project")
		}
		return source, provider, project, nil
	}
	if provider != "github" && provider != "gitlab" {
		return nil, "", "", errors.New("cannot detect the source type; use --type github or --type gitlab for a self-managed host")
	}
	if project != "" {
		return nil, "", "", errors.New("use a repository or project URL for GitHub and GitLab")
	}
	if provider == "gitlab" {
		path, _, _ = strings.Cut(path, "/-/")
	} else {
		path = strings.ToLower(path)
	}
	parts := strings.Split(path, "/")
	if len(parts) < 2 || (provider == "github" && len(parts) > 2 && parts[2] != "issues") {
		return nil, "", "", errors.New("provide a repository or project URL")
	}
	if provider == "github" {
		parts = parts[:2]
	}
	for _, part := range parts {
		if !sourcePathPart.MatchString(part) || part == "." || part == ".." {
			return nil, "", "", errors.New("invalid repository or project path")
		}
	}
	return source, provider, strings.Join(parts, "/"), nil
}
