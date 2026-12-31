package systemcheck

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fazaimron27/playshell/internal/config"
)

// writeExecutable places an executable stub named name in dir.
func writeExecutable(t *testing.T, dir, name string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
}

func TestCheckFailsWhenYtDlpMissing(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	writeExecutable(t, dir, "mpv")

	err := Check(config.Settings{Player: "mpv"})

	if err == nil {
		t.Fatal("Check() = nil, want missing yt-dlp error")
	}
	for _, want := range []string{"yt-dlp", "https://github.com/yt-dlp/yt-dlp#installation"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("Check() error missing %q:\n%s", want, err.Error())
		}
	}
}

func TestCheckFailsWhenConfiguredPlayerMissing(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	writeExecutable(t, dir, "yt-dlp")

	err := Check(config.Settings{Player: "vlc"})

	if err == nil {
		t.Fatal("Check() = nil, want missing vlc error")
	}
	for _, want := range []string{"vlc", "https://www.videolan.org/vlc/"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("Check() error missing %q:\n%s", want, err.Error())
		}
	}
}

func TestCheckRequiresOnlyConfiguredPlayer(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	// mpv is configured; vlc and ffplay are deliberately absent.
	writeExecutable(t, dir, "yt-dlp")
	writeExecutable(t, dir, "mpv")

	if err := Check(config.Settings{Player: "mpv"}); err != nil {
		t.Errorf("Check(mpv) = %v, want nil when only yt-dlp and mpv are present", err)
	}
}

func TestCheckSucceedsForEachConfiguredPlayer(t *testing.T) {
	for _, player := range []string{"mpv", "vlc", "ffplay"} {
		t.Run(player, func(t *testing.T) {
			dir := t.TempDir()
			t.Setenv("PATH", dir)
			writeExecutable(t, dir, "yt-dlp")
			writeExecutable(t, dir, player)

			if err := Check(config.Settings{Player: player}); err != nil {
				t.Errorf("Check(%s) = %v, want nil", player, err)
			}
		})
	}
}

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
