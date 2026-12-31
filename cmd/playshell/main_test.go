package main

import (
	"strings"
	"testing"
)

// debug with no arguments reaches debug.Run and returns its usage error,
// proving the subcommand is wired rather than stubbed.
func TestRunDebugDispatchesToDebugPackage(t *testing.T) {
	var out strings.Builder
	err := run([]string{"debug"}, &out)
	if err == nil {
		t.Fatal("run([debug]) error = nil, want the debug package's usage error")
	}
	if !strings.Contains(err.Error(), "Usage: playshell debug") {
		t.Errorf("run([debug]) error = %q, want a usage line from internal/debug", err.Error())
	}
	if strings.Contains(out.String(), "stub") {
		t.Errorf("debug printed the old stub line: %q", out.String())
	}
}

func TestRunUnknownSubcommandIsAnError(t *testing.T) {
	err := run([]string{"bogus"}, &strings.Builder{})
	if err == nil {
		t.Fatal("run([bogus]) error = nil, want unknown-subcommand error")
	}
	if !strings.Contains(err.Error(), `unknown subcommand "bogus"`) {
		t.Errorf("error = %q, want unknown subcommand message", err.Error())
	}
}
