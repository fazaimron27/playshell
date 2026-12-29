// Package systemcheck verifies that the external programs playshell depends on
// are installed before the TUI starts. It mirrors playmark's
// Playmark.SystemCheck: always requires yt-dlp plus whichever media player is
// configured — only the configured one is checked, not every player.
package systemcheck

import (
	"fmt"
	"os/exec"
	"strings"
)

// installHints maps each required program to its install-hint URL, mirroring
// playmark's @install_hints.
var installHints = map[string]string{
	"yt-dlp": "https://github.com/yt-dlp/yt-dlp#installation",
	"mpv":    "https://mpv.io/installation/",
	"vlc":    "https://www.videolan.org/vlc/",
	"ffplay": "https://ffmpeg.org/download.html",
}

// Missing returns the required executables that are not on the PATH, in
// required order: yt-dlp plus the configured player. An empty result means
// every requirement is satisfied.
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
// player is configured (mirroring playmark's SystemCheck.log_missing).
func Message(player string, missing []string) string {
	var sb strings.Builder
	sb.WriteString("playshell requires the following programs, but they were not found on your PATH:\n\n")
	for _, name := range missing {
		fmt.Fprintf(&sb, "  - %s: %s\n", name, installHints[name])
	}
	fmt.Fprintf(&sb, "\n(The media player is set in ~/.config/playshell/config.env — %s.)\n", player)
	return sb.String()
}
