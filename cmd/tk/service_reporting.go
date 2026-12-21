package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strings"

	"github.com/simonski/ticket/internal/ticket"
)

func (c serviceClient) reportingProject(ctx context.Context, explicit string) (string, error) {
	for _, candidate := range []string{explicit, os.Getenv("TICKET_PROJECT")} {
		if key := strings.ToUpper(strings.TrimSpace(candidate)); key != "" {
			return key, nil
		}
	}
	command := exec.CommandContext(ctx, "git", "remote", "get-url", "origin") // #nosec G204 -- Fixed Git read operation.
	output, err := command.Output()
	if err != nil {
		return "", errors.New("no Git origin found; pass -project or set TICKET_PROJECT")
	}
	remote, err := ticket.RepositoryIdentity(string(output))
	if err != nil {
		return "", err
	}
	body, err := c.call(ctx, http.MethodGet, "/ticket/projects/by-repository?"+url.Values{"remote": {"ssh://" + remote}}.Encode(), "")
	if err != nil {
		return "", err
	}
	var result struct{ Values []serviceProject }
	if err := json.Unmarshal(body, &result); err != nil {
		return "", err
	}
	var keys []string
	for _, project := range result.Values {
		keys = append(keys, project.Key)
	}
	switch len(keys) {
	case 0:
		return "", errors.New("no visible Ticket project matches this Git origin; pass -project or link the repository")
	case 1:
		return keys[0], nil
	default:
		return "", fmt.Errorf("multiple Ticket projects match (%s); pass -project", strings.Join(keys, ", "))
	}
}

func (c serviceClient) reportingCommand(ctx context.Context, command string, args []string) error {
	fs := flag.NewFlagSet(command, flag.ContinueOnError)
	project := projectFlag(fs)
	var filename, taskID, title, description, status, blocker string
	var progress int
	get := command == "task" && len(args) > 0 && args[0] == "get"
	if get {
		args = args[1:]
	}
	if command == "snapshot" {
		fs.StringVar(&filename, "file", "-", "read a JSON array from a file or standard input")
	} else {
		fs.StringVar(&taskID, "id", "", "stable task ID")
		if !get {
			fs.StringVar(&title, "title", "", "issue summary")
			fs.StringVar(&description, "description", "", "issue description")
			fs.StringVar(&status, "status", "", "todo, doing, blocked, done or rejected")
			fs.StringVar(&blocker, "blocker", "", "reason work is blocked")
			fs.IntVar(&progress, "progress", 0, "progress from 0 to 100")
		}
	}
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("unexpected arguments; use tk help")
	}
	key, err := c.reportingProject(ctx, *project)
	if err != nil {
		return err
	}
	endpoint := "/ticket/project/" + url.PathEscape(key) + "/tasks"
	if command == "snapshot" {
		body, readErr := readTaskSnapshot(filename)
		if readErr != nil {
			return readErr
		}
		return c.printResponse(ctx, http.MethodPut, endpoint, string(body))
	}
	if strings.TrimSpace(taskID) == "" {
		return errors.New("provide a stable -id")
	}
	if get {
		return c.printResponse(ctx, http.MethodGet, endpoint+"?"+url.Values{"id": {taskID}}.Encode(), "")
	}
	report := map[string]any{"id": taskID}
	fields := map[string]any{"title": title, "description": description, "status": status, "blocker": blocker, "progress": progress}
	fs.Visit(func(f *flag.Flag) {
		if value, present := fields[f.Name]; present {
			report[f.Name] = value
		}
	})
	return c.printResponse(ctx, http.MethodPut, endpoint, serviceJSON([]map[string]any{report}))
}

func readTaskSnapshot(path string) ([]byte, error) {
	var reader io.Reader = os.Stdin
	if path != "-" {
		file, err := os.Open(path) // #nosec G304 G703 -- Operator-selected snapshot file.
		if err != nil {
			return nil, err
		}
		defer file.Close()
		reader = file
	}
	const maxSize = 2 << 20
	body, err := io.ReadAll(io.LimitReader(reader, maxSize+1))
	if err != nil {
		return nil, err
	}
	if len(body) > maxSize {
		return nil, errors.New("snapshot must be at most 2 MiB")
	}
	return body, nil
}
