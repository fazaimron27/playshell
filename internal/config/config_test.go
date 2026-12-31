package config

import (
	"os"
	"path/filepath"
	"testing"
)

func writeFile(t *testing.T, contents string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.env")
	if err := os.WriteFile(path, []byte(contents), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestLoadEmptyFileReturnsDefaults(t *testing.T) {
	got, err := Load(writeFile(t, ""))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	want := Settings{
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
	if got != want {
		t.Errorf("Load(empty) = %+v, want %+v", got, want)
	}
}

func TestLoadMissingFileReturnsDefaults(t *testing.T) {
	got, err := Load(filepath.Join(t.TempDir(), "nope", "config.env"))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got.Player != "mpv" || got.MaxHeight != 1080 || got.SearchLimit != 20 {
		t.Errorf("Load(missing) = %+v, want all defaults", got)
	}
}

func TestLoadPlayerVLC(t *testing.T) {
	got, err := Load(writeFile(t, "player = vlc\n"))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got.Player != "vlc" {
		t.Errorf("Player = %q, want %q", got.Player, "vlc")
	}
}

func TestLoadInvalidMaxHeightFallsBackToDefault(t *testing.T) {
	got, err := Load(writeFile(t, "max_height = abc\n"))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got.MaxHeight != 1080 {
		t.Errorf("MaxHeight = %d, want default 1080", got.MaxHeight)
	}
}

func TestLoadSubtitleFallbackSetsPointer(t *testing.T) {
	got, err := Load(writeFile(t, "subtitle_fallback = id\n"))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got.SubtitleFallback == nil || *got.SubtitleFallback != "id" {
		t.Errorf("SubtitleFallback = %v, want pointer to \"id\"", got.SubtitleFallback)
	}
}

func TestLoadFullConfig(t *testing.T) {
	contents := `# playshell settings
player = ffplay   # inline comment
max_height = 720
subtitles = false
subtitle_default = id
subtitle_translate = no
search_limit = 5
explore_limit = 7
playlist_limit = 50
channel_limit = 15
oembed_timeout_ms = 2000
oembed_concurrency = 4
socket_timeout = 10
`
	got, err := Load(writeFile(t, contents))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	want := Settings{
		Player:            "ffplay",
		MaxHeight:         720,
		Subtitles:         false,
		SubtitleDefault:   "id",
		SubtitleFallback:  nil,
		SubtitleTranslate: false,
		SearchLimit:       5,
		ExploreLimit:      7,
		PlaylistLimit:     50,
		ChannelLimit:      15,
		OembedTimeoutMs:   2000,
		OembedConcurrency: 4,
		SocketTimeout:     10,
	}
	if got != want {
		t.Errorf("Load(full) = %+v, want %+v", got, want)
	}
}

func TestLoadInvalidValueKeepsDefaultAndParsesOthers(t *testing.T) {
	contents := "player = kplayer\nsearch_limit = 33\nsubtitles = maybe\n"
	got, err := Load(writeFile(t, contents))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got.Player != "mpv" {
		t.Errorf("Player = %q, want default %q after invalid value", got.Player, "mpv")
	}
	if got.SearchLimit != 33 {
		t.Errorf("SearchLimit = %d, want 33", got.SearchLimit)
	}
	if !got.Subtitles {
		t.Errorf("Subtitles = false, want default true after invalid value")
	}
}

func TestDefaultPathPointsAtConfigEnv(t *testing.T) {
	got := DefaultPath()
	if filepath.Base(got) != "config.env" {
		t.Errorf("DefaultPath() base = %q, want config.env", filepath.Base(got))
	}
	if dir := filepath.Base(filepath.Dir(got)); dir != "playshell" {
		t.Errorf("DefaultPath() dir = %q, want playshell", dir)
	}
}
