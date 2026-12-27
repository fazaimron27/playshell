// Package tui holds the Bubble Tea application — model, update loop, and
// view. It mirrors playmark's Playmark.TUI.* module tree.
package tui

import (
	"fmt"
	"io"
)

// Run starts the TUI. It is a placeholder that prints a stub message until
// the Bubble Tea program lands in a later phase.
func Run(out io.Writer) error {
	fmt.Fprintln(out, "playshell: TUI stub — the Bubble Tea interface arrives in a later phase")
	return nil
}
