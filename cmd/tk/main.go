package main

import (
	_ "embed"
	"errors"
	"flag"
	"fmt"
	"os"
)

//go:embed VERSION
var embeddedVersion string

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	err := runTicketCLI(args)
	if errors.Is(err, flag.ErrHelp) {
		return nil
	}
	return err
}
