// Package systemcheck verifies that the external programs playshell depends on
// are installed before the TUI starts. It mirrors playmark's
// Playmark.SystemCheck: always requires yt-dlp plus whichever media player is
// configured — only the configured one is checked, not every player.
package systemcheck

import (
	"fmt"
	"os/exec"
	"strings"

	"github.com/fazaimron27/playshell/internal/config"
)

// installHints maps each required program to its install-hint URL, mirroring
// playmark's @install_hints.
var installHints = map[string]string{
	"yt-dlp": "https://github.com/yt-dlp/yt-dlp#installation",
	"mpv":    "https://mpv.io/installation/",
	"vlc":    "https://www.videolan.org/vlc/",
	"ffplay": "https://ffmpeg.org/download.html",
}

// Check verifies that yt-dlp and the configured media player are on the
// PATH. It returns nil when every requirement is satisfied, otherwise an error
// naming each missing program with its install hint (Message). Discord Rich
// Presence is deliberately not checked: it is excluded from playshell and its
// absence must never block the TUI or the debug subcommand.
func Check(settings config.Settings) error {
	missing := Missing(settings.Player)
	if len(missing) == 0 {
		return nil
	}
	return fmt.Errorf("missing required programs: %s\n\n%s",
		strings.Join(missing, ", "),
		strings.TrimRight(Message(settings.Player, missing), "\n"))
}

// Missing returns the required executables that are not on the PATH, in
// required order: yt-dlp plus the configured player. An empty result means
// every requirement is satisfied. It is the lower-level query Check builds on.
func Missing(player string) []string {
	required := []string{"yt-dlp", player}
	var missing []string
	for _, name := range required {
		if _, err := exec.LookPath(name); err != nil {
			missing = append(missing, name)
		}
	}
	return missing
}

// Message words the missing-executable error playshell prints before exiting:
// the requirement list, each program's install hint, and a note on where the
// player is configured (mirroring playmark's SystemCheck.log_missing). Check
// is the entry point that wraps it in an error.
func Message(player string, missing []string) string {
	var sb strings.Builder
	sb.WriteString("playshell requires the following programs, but they were not found on your PATH:\n\n")
	for _, name := range missing {
		fmt.Fprintf(&sb, "  - %s: %s\n", name, installHints[name])
	}
	fmt.Fprintf(&sb, "\n(The media player is set in ~/.config/playshell/config.env — %s.)\n", player)
	return sb.String()
}
