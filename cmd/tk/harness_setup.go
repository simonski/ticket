package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/simonski/ticket/internal/ticket"
)

func setupHarness(args []string) error {
	flags := flag.NewFlagSet("harness-setup", flag.ContinueOnError)
	database := flags.String("db", defaultServiceDatabase(), "Ticket server database")
	projects := flags.String("projects", "", "comma-separated project keys")
	makeDefault := flags.Bool("default", false, "use this origin when TICKET_URL is unset")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 || strings.TrimSpace(*projects) == "" || os.Getenv("TICKET_URL") == "" {
		return errors.New("set TICKET_URL and use tk harness-setup --db PATH --projects KEY[,KEY]")
	}
	client, err := newServiceClient()
	if err != nil {
		return err
	}
	path, err := client.credentialPath()
	if err != nil {
		return err
	}
	if _, statErr := os.Lstat(path); !errors.Is(statErr, os.ErrNotExist) {
		return errors.New("a Ticket CLI credential already exists for this origin; use it or move it before provisioning")
	}
	if mkdirErr := os.MkdirAll(filepath.Dir(path), 0o700); mkdirErr != nil {
		return mkdirErr
	}
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) // #nosec G304 G703 -- Origin-bound CLI credential path.
	if err != nil {
		return err
	}
	installed := false
	defer func() {
		_ = file.Close()
		if !installed {
			_ = os.Remove(path) // #nosec G703 -- Only the file opened exclusively above.
		}
	}()
	db, err := ticket.Open(*database)
	if err != nil {
		return err
	}
	defer db.Close()
	token, err := ticket.IssueHarnessCredential(context.Background(), db, strings.Split(*projects, ","))
	if err != nil {
		return err
	}
	if _, err := file.WriteString(token + "\n"); err != nil {
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	installed = true
	if *makeDefault {
		path, err := clientOriginPath()
		if err != nil {
			return err
		}
		if err := os.WriteFile(path, []byte(client.base+"\n"), 0o600); err != nil { // #nosec G306 -- Fixed Ticket client configuration path.
			return err
		}
	}
	fmt.Printf("Installed a project-scoped harness credential for %s.\n", client.base)
	return nil
}

func clientOriginPath() (string, error) {
	config, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(config, "ticket", "origin"), nil
}
