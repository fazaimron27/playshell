// Command playshell is a terminal-UI app for bookmarking YouTube videos,
// subscribing to channels, saving playlists, and playing any of it in an
// external player. It is a Go port of playmark.
//
// Usage:
//
//	playshell          launch the TUI (the default)
//	playshell debug    run playback diagnostics outside the TUI
package main

import (
	"fmt"
	"io"
	"os"

	"github.com/fazaimron27/playshell/internal/tui"
)

func main() {
	if err := run(os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintf(os.Stderr, "playshell: %v\n", err)
		os.Exit(1)
	}
}

// run parses args and dispatches to a subcommand. It is separate from main so
// the dispatch logic is testable without starting the real TUI.
func run(args []string, stdout io.Writer) error {
	if len(args) == 0 {
		return tui.Run(stdout)
	}

	switch args[0] {
	case "debug":
		fmt.Fprintln(stdout, "playshell debug: playback diagnostics stub (implemented in a later phase)")
		return nil
	default:
		return fmt.Errorf("unknown subcommand %q (usage: playshell [debug])", args[0])
	}
}
