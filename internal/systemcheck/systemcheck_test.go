package systemcheck

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMissingFindsMissingExecutables(t *testing.T) {
	dir := t.TempDir()
	// Only yt-dlp is on PATH; the configured player is absent.
	t.Setenv("PATH", dir)
	for _, name := range []string{"yt-dlp", "mpv"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	got := Missing("vlc")

	if len(got) != 1 || got[0] != "vlc" {
		t.Errorf("Missing() = %v, want [vlc]", got)
	}
}

func TestMissingEmptyWhenAllPresent(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	for _, name := range []string{"yt-dlp", "ffplay"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	got := Missing("ffplay")

	if len(got) != 0 {
		t.Errorf("Missing() = %v, want empty", got)
	}
}

func TestMessageNamesMissingAndHints(t *testing.T) {
	msg := Message("mpv", []string{"yt-dlp", "mpv"})

	for _, want := range []string{
		"yt-dlp",
		"https://github.com/yt-dlp/yt-dlp#installation",
		"mpv",
		"https://mpv.io/installation/",
		"config.env",
	} {
		if !strings.Contains(msg, want) {
			t.Errorf("Message() missing %q:\n%s", want, msg)
		}
	}
}

func TestMessageUnknownPlayerStillWorded(t *testing.T) {
	// A player outside the hint table (config.Load validates, but defense in
	// depth) still gets a message, just without a hint line for it.
	msg := Message("custom-player", []string{"custom-player"})

	if !strings.Contains(msg, "custom-player") {
		t.Errorf("Message() missing player name:\n%s", msg)
	}
}
