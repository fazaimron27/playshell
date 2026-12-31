package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// emptyPathEnv isolates a test from the host's installed programs and config:
// PATH points at an empty directory and HOME at a temp dir, so no required
// executable is found and config falls back to its defaults.
func emptyPathEnv(t *testing.T) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("PATH", t.TempDir())
}

// stubPathEnv isolates a test from the host while providing executable stubs
// for the default system-check requirements (yt-dlp and mpv), so the check
// passes deterministically regardless of what is installed on the host.
func stubPathEnv(t *testing.T) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	dir := t.TempDir()
	for _, name := range []string{"yt-dlp", "mpv"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir)
}

// Both entry points run the system check and surface its install hints:
// debug must fail before debug.Run's own usage/dispatch logic.
func TestRunDebugFailsSystemCheckBeforeDebugging(t *testing.T) {
	emptyPathEnv(t)

	var out strings.Builder
	err := run([]string{"debug"}, &out)

	if err == nil {
		t.Fatal("run([debug]) error = nil, want missing-program error")
	}
	for _, want := range []string{
		"yt-dlp",
		"https://github.com/yt-dlp/yt-dlp#installation",
		"mpv",
		"https://mpv.io/installation/",
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("run([debug]) error missing %q:\n%s", want, err.Error())
		}
	}
	if strings.Contains(err.Error(), "Usage: playshell debug") {
		t.Errorf("debug ran before system check: %q", err.Error())
	}
}

// The TUI path runs the same check before opening the database or booting the
// TUI, and returns install hints in the error.
func TestRunTUIFailsSystemCheckBeforeTUI(t *testing.T) {
	emptyPathEnv(t)

	var out strings.Builder
	err := run(nil, &out)

	if err == nil {
		t.Fatal("run([]) error = nil, want missing-program error")
	}
	for _, want := range []string{
		"yt-dlp",
		"https://github.com/yt-dlp/yt-dlp#installation",
		"mpv",
		"https://mpv.io/installation/",
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("run([]) error missing %q:\n%s", want, err.Error())
		}
	}
}

// debug with no arguments reaches debug.Run and returns its usage error,
// proving the subcommand is wired rather than stubbed. The environment is
// stubbed so the system check passes regardless of what the host has installed.
func TestRunDebugDispatchesToDebugPackage(t *testing.T) {
	stubPathEnv(t)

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
