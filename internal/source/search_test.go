package source

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/fazaimron27/playshell/internal/config"
)

func TestSearchReturnsLimitedParsedVideos(t *testing.T) {
	output := strings.Join([]string{
		"s1" + fieldSep + "First result" + fieldSep + "not_live" + fieldSep + "300" + fieldSep + "1000",
		"s2" + fieldSep + "Second result" + fieldSep + "is_live" + fieldSep + "NA" + fieldSep + "NA",
		"s3" + fieldSep + "Third result" + fieldSep + "was_live" + fieldSep + "45" + fieldSep + "7",
		"s4" + fieldSep + "Fourth result" + fieldSep + "is_upcoming" + fieldSep + "120" + fieldSep + "500",
		"s5" + fieldSep + "Fifth result" + fieldSep + "not_live" + fieldSep + "90" + fieldSep + "9",
	}, "\n")
	runner := &fakeRunner{output: output}
	settings := config.DefaultSettings()
	settings.SearchLimit = 5
	settings.SocketTimeout = 11
	store := NewSearchStore(runner, failingMetadata{}, nil, settings)

	videos, err := store.Search(context.Background(), "  elixir tutorial  ")
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(videos) != settings.SearchLimit {
		t.Fatalf("Search returned %d videos, want %d", len(videos), settings.SearchLimit)
	}

	if videos[0].ID != "s1" || videos[0].Title != "First result" {
		t.Errorf("video 0 = %+v, want s1/First result", videos[0])
	}
	if want := "https://www.youtube.com/watch?v=s1"; videos[0].URL != want {
		t.Errorf("video 0 URL = %q, want %q", videos[0].URL, want)
	}
	if videos[0].Live != None {
		t.Errorf("video 0 Live = %v, want None", videos[0].Live)
	}
	if videos[0].Duration == nil || *videos[0].Duration != 300 || videos[0].Views == nil || *videos[0].Views != 1000 {
		t.Errorf("video 0 duration/views = %+v, want 300/1000", videos[0])
	}
	if videos[1].Live != Live {
		t.Errorf("video 1 Live = %v, want Live", videos[1].Live)
	}
	if videos[1].Duration != nil || videos[1].Views != nil {
		t.Errorf("video 1 should keep nil duration/views for NA fields: %+v", videos[1])
	}
	if videos[2].Live != Ended {
		t.Errorf("video 2 Live = %v, want Ended", videos[2].Live)
	}
	if videos[3].Live != Upcoming {
		t.Errorf("video 3 Live = %v, want Upcoming", videos[3].Live)
	}

	args := runner.recordedArgs()
	if got := argValue(args, "--socket-timeout"); got != "11" {
		t.Errorf("--socket-timeout value = %q, want %q", got, "11")
	}
	for _, want := range []string{"--flat-playlist", "--print", videoPrintTemplate} {
		if !containsArg(args, want) {
			t.Errorf("args %v missing %q", args, want)
		}
	}
	// The query bounds the result count through the ytsearch pseudo-URL, and is
	// trimmed and passed as a single argument (no shell expansion).
	if got := latestArg(args); got != "ytsearch5:elixir tutorial" {
		t.Errorf("target = %q, want %q", got, "ytsearch5:elixir tutorial")
	}
}

func TestSearchRejectsEmptyQuery(t *testing.T) {
	runner := &fakeRunner{}
	store := NewSearchStore(runner, failingMetadata{}, nil, config.DefaultSettings())

	videos, err := store.Search(context.Background(), "   ")
	if err == nil {
		t.Error("Search with a blank query returned no error")
	}
	if videos != nil {
		t.Errorf("videos = %+v, want nil on error", videos)
	}
	if len(runner.recordedArgs()) != 0 {
		t.Error("yt-dlp was invoked for an empty query")
	}
}

func TestSearchShortLineDefaultsMissingFields(t *testing.T) {
	// A 3-field line (id, title, live status) leaves duration/views nil.
	runner := &fakeRunner{output: "x1" + fieldSep + "Short row" + fieldSep + "is_live"}
	store := NewSearchStore(runner, failingMetadata{}, nil, config.DefaultSettings())

	videos, err := store.Search(context.Background(), "q")
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(videos) != 1 {
		t.Fatalf("Search returned %d videos, want 1", len(videos))
	}
	v := videos[0]
	if v.ID != "x1" || v.Title != "Short row" || v.Live != Live {
		t.Errorf("video = %+v, want x1/Short row/Live", v)
	}
	if v.Duration != nil || v.Views != nil {
		t.Errorf("absent duration/views should default to nil, got %+v", v)
	}
	if want := "https://www.youtube.com/watch?v=x1"; v.URL != want {
		t.Errorf("URL = %q, want %q", v.URL, want)
	}
}

func TestSearchPropagatesRunnerError(t *testing.T) {
	wantErr := errors.New("yt-dlp failed (exit 1): no results")
	store := NewSearchStore(&fakeRunner{err: wantErr}, failingMetadata{}, nil, config.DefaultSettings())

	videos, err := store.Search(context.Background(), "q")
	if !errors.Is(err, wantErr) {
		t.Errorf("Search err = %v, want %v", err, wantErr)
	}
	if videos != nil {
		t.Errorf("videos = %+v, want nil on error", videos)
	}
}

func TestNewSearchStoreAppliesDefaults(t *testing.T) {
	store := NewSearchStore(nil, nil, nil, config.Settings{})
	defaults := config.DefaultSettings()
	if store.limit != defaults.SearchLimit {
		t.Errorf("limit = %d, want the configured default %d", store.limit, defaults.SearchLimit)
	}
	if store.socketTimeout != defaults.SocketTimeout {
		t.Errorf("socketTimeout = %d, want %d", store.socketTimeout, defaults.SocketTimeout)
	}
	if _, ok := store.runner.(ExecRunner); !ok {
		t.Errorf("runner = %T, want the default ExecRunner", store.runner)
	}
}

func TestSearchEnrichesTitlesAndAuthors(t *testing.T) {
	output := strings.Join([]string{
		"aaaaaaaaaaa" + fieldSep + "Flat one" + fieldSep + "not_live" + fieldSep + "300" + fieldSep + "1000",
		"bbbbbbbbbbb" + fieldSep + "Flat two" + fieldSep + "is_live" + fieldSep + "NA" + fieldSep + "NA",
	}, "\n")
	metadata := newStubMetadata()
	metadata.titles["https://www.youtube.com/watch?v=aaaaaaaaaaa"] = "Original one"
	metadata.titles["https://www.youtube.com/watch?v=bbbbbbbbbbb"] = "Original two"
	metadata.fail["https://www.youtube.com/watch?v=bbbbbbbbbbb"] = errors.New("oEmbed down")
	cache := NewCache(DefaultMaxEntries)
	store := NewSearchStore(&fakeRunner{output: output}, metadata, cache, config.DefaultSettings())

	videos, err := store.Search(context.Background(), "q")
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(videos) != 2 {
		t.Fatalf("Search returned %d videos, want 2", len(videos))
	}
	if videos[0].Title != "Original one" || videos[0].Author == nil || *videos[0].Author != "Some Channel" {
		t.Errorf("video 0 = %+v, want oEmbed title and author", videos[0])
	}
	if videos[0].Duration == nil || *videos[0].Duration != 300 || videos[0].Views == nil || *videos[0].Views != 1000 {
		t.Errorf("video 0 lost duration/views: %+v", videos[0])
	}
	if videos[1].Title != "Flat two" || videos[1].Author != nil {
		t.Errorf("video 1 = %+v, want flat title kept and nil author", videos[1])
	}
	if videos[1].Live != Live {
		t.Errorf("video 1 Live = %v, want Live", videos[1].Live)
	}

	// Second call is served from the cache: no new oEmbed call for the success.
	if _, err := store.Search(context.Background(), "q"); err != nil {
		t.Fatalf("Search (second): %v", err)
	}
	if n := metadata.callCount("https://www.youtube.com/watch?v=aaaaaaaaaaa"); n != 1 {
		t.Errorf("oEmbed calls for aaaaaaaaaaa = %d, want 1 (second call cached)", n)
	}
}
