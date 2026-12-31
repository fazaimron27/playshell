package player

// Exported access to the real playback argument builders and stream-format
// string, for the `playshell debug` diagnostic.
//
// The debug subcommand prints exactly what each backend would launch, so it
// must read the same builders playback uses rather than re-deriving the flags:
// a second copy would silently drift the moment a flag changes. The wrappers
// here are that single access point.

// PlayerClient is the yt-dlp client forced for stream resolution
// (see playerClient).
const PlayerClient = playerClient

// SubtitleClient is the yt-dlp client used for caption downloads
// (see subtitleClient).
const SubtitleClient = subtitleClient

// Format exposes format(maxHeight) for the diagnostic's format line and for
// the `--subs` player-arg dump.
func Format(maxHeight int) string { return format(maxHeight) }

// MpvPlayArgs exposes playArgs for the diagnostic's `--subs` output.
func MpvPlayArgs(url, subFile string, opts Opts) []string {
	return playArgs(url, subFile, opts)
}

// VlcPlayArgs exposes vlcPlayArgs for the diagnostic's `--subs` output.
func VlcPlayArgs(urls []string, subFile string, opts Opts) []string {
	return vlcPlayArgs(urls, subFile, opts)
}

// FfplayPlayArgs exposes ffplayPlayArgs for the diagnostic's `--subs` output.
func FfplayPlayArgs(target string, opts Opts) []string {
	return ffplayPlayArgs(target, opts)
}
