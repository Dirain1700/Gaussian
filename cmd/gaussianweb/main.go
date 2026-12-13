package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"

	"gaussian/internal/execution"
	"gaussian/internal/input"
)

func main() {
	if err := run(os.Args[1:], os.Stdin, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(args []string, stdin io.Reader, stdout io.Writer) error {
	if len(args) == 2 && args[0] == "run-stages" {
		return execution.RunStages(args[1])
	}
	if len(args) > 0 && (args[0] == "serve" || args[0] == "migrate" || args[0] == "worker") {
		return webCommand(args[0], args[1:])
	}
	if len(args) != 2 || args[0] != "inspect-gjf" {
		return fmt.Errorf("usage: gaussianweb inspect-gjf FILE|- | migrate | serve [flags] | worker [flags]")
	}
	source := stdin
	if args[1] != "-" {
		file, err := os.Open(args[1])
		if err != nil {
			return err
		}
		// No buffered writes to flush on this read-only descriptor.
		defer func() { _ = file.Close() }()
		source = file
	}
	draft, err := input.DecodeGJF(source)
	if err != nil {
		return err
	}
	out := json.NewEncoder(stdout)
	out.SetIndent("", "  ")
	return out.Encode(draft)
}
