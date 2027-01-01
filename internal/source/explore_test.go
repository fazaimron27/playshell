package source

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/fazaimron27/playshell/internal/config"
)

func TestExploreReturnsLimitedParsedVideos(t *testing.T) {
	output := strings.Join([]string{
		"Youtube" + fieldSep + "abc123def45" + fieldSep + "Explore one" + fieldSep + "not_live" + fieldSep + "600" + fieldSep + "4200" + fieldSep + "https://www.youtube.com/watch?v=abc123def45",
		"Youtube" + fieldSep + "abc123def46" + fieldSep + "Explore two" + fieldSep + "is_live" + fieldSep + "NA" + fieldSep + "NA" + fieldSep + "https://www.youtube.com/watch?v=abc123def46",
		"Youtube" + fieldSep + "abc123def47" + fieldSep + "Explore three" + fieldSep + "not_live" + fieldSep + "30" + fieldSep + "5" + fieldSep + "https://youtu.be/abc123def47",
		"Youtube" + fieldSep + "abc123def48" + fieldSep + "Explore four" + fieldSep + "was_live" + fieldSep + "180" + fieldSep + "77" + fieldSep + "https://www.youtube.com/watch?v=abc123def48",
		// Non-video homepage cards: playlists, channels, and shelves are dropped.
		"YoutubeTab" + fieldSep + "PLplaylist" + fieldSep + "A playlist" + fieldSep + "NA" + fieldSep + "NA" + fieldSep + "NA" + fieldSep + "https://www.youtube.com/playlist?list=PLplaylist",
		"YoutubeChannel" + fieldSep + "UCabcabc123" + fieldSep + "A channel" + fieldSep + "NA" + fieldSep + "NA" + fieldSep + "NA" + fieldSep + "https://www.youtube.com/channel/UCabcabc123",
	}, "\n")
	runner := &fakeRunner{output: output}
	settings := config.DefaultSettings()
	settings.ExploreLimit = 4
	settings.SocketTimeout = 11
	store := NewExploreStore(runner, failingMetadata{}, nil, settings)

	videos, err := store.Explore(context.Background())
	if err != nil {
		t.Fatalf("Explore: %v", err)
	}
	if len(videos) != settings.ExploreLimit {
		t.Fatalf("Explore returned %d videos, want %d (non-video rows dropped)", len(videos), settings.ExploreLimit)
	}

	if videos[0].ID != "abc123def45" || videos[0].Title != "Explore one" {
		t.Errorf("video 0 = %+v, want abc123def45/Explore one", videos[0])
	}
	if videos[0].Duration == nil || *videos[0].Duration != 600 || videos[0].Views == nil || *videos[0].Views != 4200 {
		t.Errorf("video 0 duration/views = %+v, want 600/4200", videos[0])
	}
	if videos[0].Live != None {
		t.Errorf("video 0 Live = %v, want None", videos[0].Live)
	}
	if videos[1].Live != Live {
		t.Errorf("video 1 Live = %v, want Live", videos[1].Live)
	}
	if videos[1].Duration != nil || videos[1].Views != nil {
		t.Errorf("video 1 should keep nil duration/views for NA fields: %+v", videos[1])
	}
	if videos[2].Live != None || videos[3].Live != Ended {
		t.Errorf("videos 2/3 Live = %v/%v, want None/Ended", videos[2].Live, videos[3].Live)
	}
	// The emitted URL is kept, not re-derived.
	if want := "https://youtu.be/abc123def47"; videos[2].URL != want {
		t.Errorf("video 2 URL = %q, want %q", videos[2].URL, want)
	}

	args := runner.recordedArgs()
	if got := argValue(args, "--socket-timeout"); got != "11" {
		t.Errorf("--socket-timeout value = %q, want %q", got, "11")
	}
	if got := argValue(args, "--playlist-end"); got != "4" {
		t.Errorf("--playlist-end value = %q, want %q", got, "4")
	}
	for _, want := range []string{"--flat-playlist", "--print", explorePrintTemplate} {
		if !containsArg(args, want) {
			t.Errorf("args %v missing %q", args, want)
		}
	}
	if got := latestArg(args); got != exploreHomepageURL {
		t.Errorf("target = %q, want %q", got, exploreHomepageURL)
	}
}

func TestExploreShortLineDefaultsMissingFields(t *testing.T) {
	// An explore line without duration/views still parses, defaulting them to nil.
	output := "Youtube" + fieldSep + "abc123def49" + fieldSep + "Short explore row" + fieldSep + "is_upcoming" +
		fieldSep + "NA" + fieldSep + "NA" + fieldSep + "https://www.youtube.com/watch?v=abc123def49"
	store := NewExploreStore(&fakeRunner{output: output}, failingMetadata{}, nil, config.DefaultSettings())

	videos, err := store.Explore(context.Background())
	if err != nil {
		t.Fatalf("Explore: %v", err)
	}
	if len(videos) != 1 {
		t.Fatalf("Explore returned %d videos, want 1", len(videos))
	}
	v := videos[0]
	if v.ID != "abc123def49" || v.Title != "Short explore row" || v.Live != Upcoming {
		t.Errorf("video = %+v, want abc123def49/Short explore row/Upcoming", v)
	}
	if v.Duration != nil || v.Views != nil {
		t.Errorf("NA duration/views should default to nil, got %+v", v)
	}
}

func TestExploreDropsInvalidVideoRows(t *testing.T) {
	// Rows whose id is not an 11-character video id, or whose title is blank/NA,
	// are not directly playable videos and are dropped.
	output := strings.Join([]string{
		"Youtube" + fieldSep + "tooshort" + fieldSep + "Bad id" + fieldSep + "not_live" + fieldSep + "NA" + fieldSep + "NA" + fieldSep + "https://www.youtube.com/watch?v=tooshort",
		"Youtube" + fieldSep + "abc123def50" + fieldSep + "NA" + fieldSep + "not_live" + fieldSep + "NA" + fieldSep + "NA" + fieldSep + "https://www.youtube.com/watch?v=abc123def50",
		"Youtube" + fieldSep + "abc123def51" + fieldSep + "Good row" + fieldSep + "not_live" + fieldSep + "60" + fieldSep + "3" + fieldSep + "https://www.youtube.com/watch?v=abc123def51",
	}, "\n")
	store := NewExploreStore(&fakeRunner{output: output}, failingMetadata{}, nil, config.DefaultSettings())

	videos, err := store.Explore(context.Background())
	if err != nil {
		t.Fatalf("Explore: %v", err)
	}
	if len(videos) != 1 || videos[0].ID != "abc123def51" {
		t.Fatalf("Explore videos = %+v, want only abc123def51", videos)
	}
}

func TestExplorePropagatesRunnerError(t *testing.T) {
	wantErr := errors.New("yt-dlp failed (exit 1): network down")
	store := NewExploreStore(&fakeRunner{err: wantErr}, failingMetadata{}, nil, config.DefaultSettings())

	videos, err := store.Explore(context.Background())
	if !errors.Is(err, wantErr) {
		t.Errorf("Explore err = %v, want %v", err, wantErr)
	}
	if videos != nil {
		t.Errorf("videos = %+v, want nil on error", videos)
	}
}

func TestNewExploreStoreAppliesDefaults(t *testing.T) {
	store := NewExploreStore(nil, nil, nil, config.Settings{})
	defaults := config.DefaultSettings()
	if store.limit != defaults.ExploreLimit {
		t.Errorf("limit = %d, want the configured default %d", store.limit, defaults.ExploreLimit)
	}
	if store.socketTimeout != defaults.SocketTimeout {
		t.Errorf("socketTimeout = %d, want %d", store.socketTimeout, defaults.SocketTimeout)
	}
	if _, ok := store.runner.(ExecRunner); !ok {
		t.Errorf("runner = %T, want the default ExecRunner", store.runner)
	}
}

func TestExploreEnrichesTitlesAndAuthors(t *testing.T) {
	output := "Youtube" + fieldSep + "abc123def45" + fieldSep + "Flat explore" + fieldSep + "not_live" +
		fieldSep + "600" + fieldSep + "4200" + fieldSep + "https://www.youtube.com/watch?v=abc123def45"
	metadata := newStubMetadata()
	metadata.titles["https://www.youtube.com/watch?v=abc123def45"] = "Original explore"
	cache := NewCache(DefaultMaxEntries)
	store := NewExploreStore(&fakeRunner{output: output}, metadata, cache, config.DefaultSettings())

	videos, err := store.Explore(context.Background())
	if err != nil {
		t.Fatalf("Explore: %v", err)
	}
	if len(videos) != 1 {
		t.Fatalf("Explore returned %d videos, want 1", len(videos))
	}
	v := videos[0]
	if v.Title != "Original explore" || v.Author == nil || *v.Author != "Some Channel" {
		t.Errorf("video = %+v, want oEmbed title and author", v)
	}
	if v.Duration == nil || *v.Duration != 600 || v.Views == nil || *v.Views != 4200 {
		t.Errorf("video lost duration/views: %+v", v)
	}
	if _, err := store.Explore(context.Background()); err != nil {
		t.Fatalf("Explore (second): %v", err)
	}
	if n := metadata.callCount("https://www.youtube.com/watch?v=abc123def45"); n != 1 {
		t.Errorf("oEmbed calls = %d, want 1 (second call cached)", n)
	}
}

func TestExploreKeepsFlatTitleWhenLookupFails(t *testing.T) {
	output := "Youtube" + fieldSep + "abc123def46" + fieldSep + "Flat two" + fieldSep + "not_live" +
		fieldSep + "NA" + fieldSep + "NA" + fieldSep + "https://www.youtube.com/watch?v=abc123def46"
	metadata := newStubMetadata()
	metadata.fail["https://www.youtube.com/watch?v=abc123def46"] = errors.New("oEmbed down")
	store := NewExploreStore(&fakeRunner{output: output}, metadata, NewCache(DefaultMaxEntries), config.DefaultSettings())

	videos, err := store.Explore(context.Background())
	if err != nil {
		t.Fatalf("Explore: %v", err)
	}
	if len(videos) != 1 || videos[0].Title != "Flat two" || videos[0].Author != nil {
		t.Errorf("videos = %+v, want flat title and nil author", videos)
	}
}

func TestExploreDropsNonPlayableURLs(t *testing.T) {
	// A homepage card must point at that video: a channel link, a different
	// video's watch URL, or a blank URL is dropped (playmark's playable_url?).
	output := strings.Join([]string{
		"Youtube" + fieldSep + "abc123def60" + fieldSep + "Channel link" + fieldSep + "not_live" + fieldSep + "NA" + fieldSep + "NA" + fieldSep + "https://www.youtube.com/channel/UCabc",
		"Youtube" + fieldSep + "abc123def61" + fieldSep + "Wrong video" + fieldSep + "not_live" + fieldSep + "NA" + fieldSep + "NA" + fieldSep + "https://www.youtube.com/watch?v=zzz999zzz99",
		"Youtube" + fieldSep + "abc123def62" + fieldSep + "No URL" + fieldSep + "not_live" + fieldSep + "NA" + fieldSep + "NA" + fieldSep + "",
		"Youtube" + fieldSep + "abc123def63" + fieldSep + "Short link" + fieldSep + "not_live" + fieldSep + "NA" + fieldSep + "NA" + fieldSep + "https://youtu.be/abc123def63",
		"Youtube" + fieldSep + "abc123def64" + fieldSep + "Shorts link" + fieldSep + "not_live" + fieldSep + "NA" + fieldSep + "NA" + fieldSep + "https://www.youtube.com/shorts/abc123def64",
	}, "\n")
	store := NewExploreStore(&fakeRunner{output: output}, failingMetadata{}, nil, config.DefaultSettings())

	videos, err := store.Explore(context.Background())
	if err != nil {
		t.Fatalf("Explore: %v", err)
	}
	if len(videos) != 2 || videos[0].ID != "abc123def63" || videos[1].ID != "abc123def64" {
		t.Fatalf("Explore videos = %+v, want only the youtu.be and /shorts/ rows", videos)
	}
}
