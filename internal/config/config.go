package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Settings holds the typed user settings parsed from config.env, mirroring
// playmark's Playmark.Config. Every field has a built-in default applied by
// Load, so a missing file, a missing key, or an invalid value all resolve to
// the same default rather than a zero value.
type Settings struct {
	Player            string
	MaxHeight         int
	Subtitles         bool
	SubtitleDefault   string
	SubtitleFallback  *string // optional second-choice language; nil means unset
	SubtitleTranslate bool
	SearchLimit       int
	ExploreLimit      int
	PlaylistLimit     int
	ChannelLimit      int
	OembedTimeoutMs   int
	OembedConcurrency int
	SocketTimeout     int
}

// DefaultPath returns ~/.config/playshell/config.env, the user settings file.
// A missing file is fine — Load falls back to defaults.
func DefaultPath() string {
	home, err := os.UserHomeDir()
	if err != nil {
		home = ""
	}
	return filepath.Join(home, ".config", "playshell", "config.env")
}

// DefaultSettings returns the built-in defaults every setting falls back to.
func DefaultSettings() Settings {
	return Settings{
		Player:            "mpv",
		MaxHeight:         1080,
		Subtitles:         true,
		SubtitleDefault:   "en",
		SubtitleFallback:  nil,
		SubtitleTranslate: true,
		SearchLimit:       20,
		ExploreLimit:      20,
		PlaylistLimit:     100,
		ChannelLimit:      30,
		OembedTimeoutMs:   4000,
		OembedConcurrency: 10,
		SocketTimeout:     30,
	}
}

// Load reads the dotenv-style config file at path and returns the resulting
// Settings. A missing file is not an error: all defaults stand. A recognized
// key with an unparseable value is dropped (its default stands) while the rest
// of the file still applies. Only a real read failure other than "not exists"
// is returned as an error.
func Load(path string) (Settings, error) {
	settings := DefaultSettings()

	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return settings, nil
		}
		return settings, fmt.Errorf("could not read %s: %w", path, err)
	}

	for _, raw := range strings.Split(string(data), "\n") {
		line := strings.TrimSpace(stripComment(raw))
		if line == "" {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue // lines without '=' are ignored
		}
		apply(&settings, strings.TrimSpace(key), strings.TrimSpace(value))
	}
	return settings, nil
}

// apply coerces one key/value pair into settings; an invalid value leaves the
// field at its default, mirroring playmark's warn-and-keep behavior.
func apply(s *Settings, key, value string) {
	switch key {
	case "player":
		if value == "mpv" || value == "vlc" || value == "ffplay" {
			s.Player = value
		}
	case "max_height", "search_limit", "explore_limit", "playlist_limit",
		"channel_limit", "oembed_timeout_ms", "oembed_concurrency", "socket_timeout":
		if n, ok := parsePositiveInt(value); ok {
			switch key {
			case "max_height":
				s.MaxHeight = n
			case "search_limit":
				s.SearchLimit = n
			case "explore_limit":
				s.ExploreLimit = n
			case "playlist_limit":
				s.PlaylistLimit = n
			case "channel_limit":
				s.ChannelLimit = n
			case "oembed_timeout_ms":
				s.OembedTimeoutMs = n
			case "oembed_concurrency":
				s.OembedConcurrency = n
			case "socket_timeout":
				s.SocketTimeout = n
			}
		}
	case "subtitles":
		if b, ok := parseBool(value); ok {
			s.Subtitles = b
		}
	case "subtitle_translate":
		if b, ok := parseBool(value); ok {
			s.SubtitleTranslate = b
		}
	case "subtitle_default":
		if value != "" {
			s.SubtitleDefault = value
		}
	case "subtitle_fallback":
		if value != "" {
			fallback := value
			s.SubtitleFallback = &fallback
		}
	}
	// Unknown keys are ignored so a typo can't break config loading.
}

// stripComment drops a trailing inline `# comment`; a leading '#' becomes an
// empty string, which the caller then rejects as a blank line.
func stripComment(line string) string {
	head, _, _ := strings.Cut(line, "#")
	return head
}

func parsePositiveInt(value string) (int, bool) {
	n, err := strconv.Atoi(value)
	if err != nil || n <= 0 {
		return 0, false
	}
	return n, true
}

func parseBool(value string) (bool, bool) {
	switch strings.ToLower(value) {
	case "true", "yes", "on", "1":
		return true, true
	case "false", "no", "off", "0":
		return false, true
	}
	return false, false
}
