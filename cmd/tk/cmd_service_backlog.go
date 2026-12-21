package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"os"
	"os/signal"
	"syscall"

	"github.com/simonski/ticket/internal/ticket"
)

func runServiceBacklog(command string, args []string) error {
	flags := flag.NewFlagSet(command, flag.ContinueOnError)
	origin := flags.String("url", "", "Backlog dashboard origin (defaults to BACKLOG_URL)")
	var output, source, database *string
	var dryRun, reconcile *bool
	if command == "export-backlog" {
		output = flags.String("file", "", "new JSON export file")
	} else {
		source = flags.String("source", "", "read a Backlog export instead of the live server")
		database = flags.String("db", defaultServiceDatabase(), "destination SQLite database")
		dryRun = flags.Bool("dry-run", false, "compare data and roll back imported rows")
		reconcile = flags.Bool("reconcile", false, "match an existing Backlog import by stable source IDs")
	}
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("unexpected Backlog arguments")
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if output != nil {
		if *output == "" {
			return errors.New("--file is required")
		}
		export, err := ticket.ExportBacklog(ctx, backlogURL(*origin))
		if err != nil {
			return err
		}
		return writeBacklogExport(*output, export)
	}
	var export ticket.BacklogExport
	if *source != "" {
		if *origin != "" {
			return errors.New("choose either --source or --url")
		}
		file, err := os.Open(*source) // #nosec G304 G703 -- This is the operator-selected Backlog export.
		if err != nil {
			return err
		}
		defer file.Close()
		if decodeErr := json.NewDecoder(file).Decode(&export); decodeErr != nil {
			return decodeErr
		}
	} else {
		var err error
		export, err = ticket.ExportBacklog(ctx, backlogURL(*origin))
		if err != nil {
			return err
		}
	}
	db, err := ticket.Open(*database)
	if err != nil {
		return err
	}
	defer db.Close()
	if *reconcile {
		if *source == "" {
			return errors.New("--reconcile requires an explicit --source snapshot")
		}
		report, reconcileErr := ticket.ReconcileBacklog(ctx, db, export, *dryRun)
		if reconcileErr != nil {
			return reconcileErr
		}
		return printJSON(report)
	}
	report, err := ticket.ImportBacklog(ctx, db, export, *dryRun)
	if err != nil {
		return err
	}
	encoder := json.NewEncoder(os.Stdout)
	encoder.SetIndent("", "  ")
	return encoder.Encode(report)
}

func backlogURL(flagValue string) string {
	if flagValue != "" {
		return flagValue
	}
	return os.Getenv("BACKLOG_URL")
}

func writeBacklogExport(path string, export ticket.BacklogExport) error {
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) // #nosec G304 G703 -- This path is supplied by the operator and must be new.
	if err != nil {
		return err
	}
	encoder := json.NewEncoder(file)
	encoder.SetIndent("", "  ")
	if err := errors.Join(encoder.Encode(export), file.Close()); err != nil {
		_ = os.Remove(path) // #nosec G703 -- Remove only the new file created above after an incomplete export.
		return err
	}
	return nil
}
