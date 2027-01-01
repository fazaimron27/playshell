package source

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/fazaimron27/playshell/internal/config"
)

func TestYouTubePlaylistListVideosBoundedAndOrdered(t *testing.T) {
	runner := &fakeRunner{
		output: strings.Join([]string{
			"Youtube" + fieldSep + "aaaaaaaaaaa" + fieldSep + "First entry" + fieldSep + "not_live" + fieldSep + "120" + fieldSep + "99" + fieldSep + "Channel One",
			"Youtube" + fieldSep + "bbbbbbbbbbb" + fieldSep + "Second entry" + fieldSep + "is_live" + fieldSep + "NA" + fieldSep + "NA" + fieldSep + "Channel Two",
			"Youtube" + fieldSep + "ccccccccccc" + fieldSep + "Third entry" + fieldSep + "not_live" + fieldSep + "60" + fieldSep + "7" + fieldSep + "NA",
		}, "\n"),
	}

	settings := config.DefaultSettings()
	settings.PlaylistLimit = 3
	settings.SocketTimeout = 11
	store := NewYouTubePlaylistStore(runner, settings)

	videos, err := store.ListVideos(context.Background(), "https://www.youtube.com/playlist?list=PLabc")
	if err != nil {
		t.Fatalf("ListVideos: %v", err)
	}

	args := runner.recordedArgs()
	// Flag/value pairing, not just presence: a mixed-up flag and its value would
	// still contain both strings.
	if got := argValue(args, "--playlist-end"); got != "3" {
		t.Errorf("--playlist-end value = %q, want %q", got, "3")
	}
	if got := argValue(args, "--socket-timeout"); got != "11" {
		t.Errorf("--socket-timeout value = %q, want %q", got, "11")
	}
	for _, want := range []string{"--flat-playlist", "--print", playlistVideoPrintTemplate} {
		if !containsArg(args, want) {
			t.Errorf("args %v missing %q", args, want)
		}
	}
	if want := "https://www.youtube.com/playlist?list=PLabc"; latestArg(args) != want {
		t.Errorf("target URL = %q, want %q", latestArg(args), want)
	}

	if len(videos) != 3 {
		t.Fatalf("ListVideos returned %d videos, want 3", len(videos))
	}
	// Source order preserved.
	if videos[0].Title != "First entry" || videos[1].Title != "Second entry" || videos[2].Title != "Third entry" {
		t.Errorf("titles out of order: %q, %q, %q", videos[0].Title, videos[1].Title, videos[2].Title)
	}
	if videos[0].ID != "aaaaaaaaaaa" || videos[0].URL != "https://www.youtube.com/watch?v=aaaaaaaaaaa" {
		t.Errorf("first video = %+v, want id aaaaaaaaaaa with derived watch URL", videos[0])
	}
	if videos[0].Duration == nil || *videos[0].Duration != 120 || videos[0].Views == nil || *videos[0].Views != 99 {
		t.Errorf("first video lost duration/views: %+v", videos[0])
	}
	if videos[0].Author == nil || *videos[0].Author != "Channel One" {
		t.Errorf("first video Author = %v, want %q", videos[0].Author, "Channel One")
	}
	if videos[1].Live != Live {
		t.Errorf("second video Live = %v, want Live", videos[1].Live)
	}
	if videos[1].Duration != nil || videos[1].Views != nil {
		t.Errorf("second video should keep nil duration/views: %+v", videos[1])
	}
	// "NA" channel means no author, not the literal string.
	if videos[2].Author != nil {
		t.Errorf("third video Author = %q, want nil for NA channel", *videos[2].Author)
	}
}

func TestParsePlaylistVideoLinesDropsUnusableRows(t *testing.T) {
	output := strings.Join([]string{
		// yt-dlp chatter, no field separator: dropped.
		"[info] reading playlist",
		// A playlist container row, not a video: dropped.
		"YoutubeTab" + fieldSep + "PLaaa" + fieldSep + "Mix" + fieldSep + "not_live" + fieldSep + "NA" + fieldSep + "NA" + fieldSep + "NA",
		// A video id that is not the 11-character shape: dropped.
		"Youtube" + fieldSep + "abc" + fieldSep + "Short id" + fieldSep + "not_live" + fieldSep + "NA" + fieldSep + "NA" + fieldSep + "Ch",
		// Unavailable titles: dropped.
		"Youtube" + fieldSep + "ddddddddddd" + fieldSep + "NA" + fieldSep + "not_live" + fieldSep + "NA" + fieldSep + "NA" + fieldSep + "Ch",
		"Youtube" + fieldSep + "eeeeeeeeeee" + fieldSep + "[Private video]" + fieldSep + "not_live" + fieldSep + "NA" + fieldSep + "NA" + fieldSep + "Ch",
		"Youtube" + fieldSep + "ffffffffff" + fieldSep + "[Deleted video]" + fieldSep + "not_live" + fieldSep + "NA" + fieldSep + "NA" + fieldSep + "Ch",
		// The one usable row.
		"Youtube" + fieldSep + "ggggggggggg" + fieldSep + "Kept entry" + fieldSep + "is_upcoming" + fieldSep + "300" + fieldSep + "12" + fieldSep + "Keeper Channel",
	}, "\n")

	videos := parsePlaylistVideoLines(output)
	if len(videos) != 1 {
		t.Fatalf("parsePlaylistVideoLines returned %d videos, want 1", len(videos))
	}
	v := videos[0]
	if v.ID != "ggggggggggg" || v.Title != "Kept entry" {
		t.Errorf("video = %+v, want ggggggggggg/Kept entry", v)
	}
	if v.Live != Upcoming {
		t.Errorf("Live = %v, want Upcoming", v.Live)
	}
	if v.Duration == nil || *v.Duration != 300 || v.Views == nil || *v.Views != 12 {
		t.Errorf("Duration/Views = %v/%v, want 300/12", v.Duration, v.Views)
	}
	if v.Author == nil || *v.Author != "Keeper Channel" {
		t.Errorf("Author = %v, want %q", v.Author, "Keeper Channel")
	}
}

func TestNewYouTubePlaylistStoreDefaults(t *testing.T) {
	store := NewYouTubePlaylistStore(nil, config.Settings{})
	if store.limit != config.DefaultSettings().PlaylistLimit {
		t.Errorf("limit = %d, want the configured default %d", store.limit, config.DefaultSettings().PlaylistLimit)
	}
	if store.socketTimeout != config.DefaultSettings().SocketTimeout {
		t.Errorf("socketTimeout = %d, want %d", store.socketTimeout, config.DefaultSettings().SocketTimeout)
	}
	if _, ok := store.runner.(ExecRunner); !ok {
		t.Errorf("runner = %T, want ExecRunner", store.runner)
	}
}

func TestYouTubePlaylistMetadata(t *testing.T) {
	runner := &fakeRunner{
		output: `{"title":"Go Guides","channel":"Go Channel","uploader":"Other"}`,
	}
	settings := config.DefaultSettings()
	settings.SocketTimeout = 11
	store := NewYouTubePlaylistStore(runner, settings)

	meta, err := store.Metadata(context.Background(), "https://www.youtube.com/playlist?list=PLabc")
	if err != nil {
		t.Fatalf("Metadata: %v", err)
	}
	if meta.Title != "Go Guides" || meta.Channel != "Go Channel" {
		t.Errorf("Metadata = %+v, want title Go Guides / channel Go Channel", meta)
	}
	args := runner.recordedArgs()
	for _, want := range []string{"--flat-playlist", "--no-warnings", "--dump-single-json"} {
		if !containsArg(args, want) {
			t.Errorf("args %v missing %q", args, want)
		}
	}
	if got := argValue(args, "--playlist-end"); got != "1" {
		t.Errorf("--playlist-end value = %q, want 1", got)
	}
	if latestArg(args) != "https://www.youtube.com/playlist?list=PLabc" {
		t.Errorf("target = %q, want the playlist URL", latestArg(args))
	}
}

func TestYouTubePlaylistMetadataFallsBackToUploader(t *testing.T) {
	meta, err := parsePlaylistMetadata(`{"title":"Mix","uploader":"Uploader Name"}`)
	if err != nil {
		t.Fatalf("parsePlaylistMetadata: %v", err)
	}
	if meta.Title != "Mix" || meta.Channel != "Uploader Name" {
		t.Errorf("Metadata = %+v, want uploader fallback", meta)
	}
	// "NA" channel becomes empty.
	meta, err = parsePlaylistMetadata(`{"title":"Mix","channel":"NA"}`)
	if err != nil {
		t.Fatalf("parsePlaylistMetadata: %v", err)
	}
	if meta.Channel != "" {
		t.Errorf("Channel = %q, want empty for NA", meta.Channel)
	}
}

func TestYouTubePlaylistMetadataRejectsBadJSONOrTitle(t *testing.T) {
	for _, out := range []string{"not json", `{"title":""}`, `{"title":"NA"}`} {
		if _, err := parsePlaylistMetadata(out); err == nil {
			t.Errorf("parsePlaylistMetadata(%q) = nil error, want error", out)
		}
	}
}

func TestYouTubePlaylistMetadataPropagatesRunnerError(t *testing.T) {
	wantErr := errors.New("yt-dlp failed (exit 1): nope")
	store := NewYouTubePlaylistStore(&fakeRunner{err: wantErr}, config.DefaultSettings())
	if _, err := store.Metadata(context.Background(), "https://www.youtube.com/playlist?list=PLabc"); !errors.Is(err, wantErr) {
		t.Errorf("Metadata err = %v, want %v", err, wantErr)
	}
}

func TestYouTubePlaylistMetadataEmptyChannelDoesNotFallBack(t *testing.T) {
	// playmark's `data["channel"] || data["uploader"]` falls back only when the
	// channel key is absent; an empty channel string stays empty.
	meta, err := parsePlaylistMetadata(`{"title":"Mix","channel":"","uploader":"Uploader Name"}`)
	if err != nil {
		t.Fatalf("parsePlaylistMetadata: %v", err)
	}
	if meta.Channel != "" {
		t.Errorf("Channel = %q, want empty for a present-but-empty channel key", meta.Channel)
	}
}
