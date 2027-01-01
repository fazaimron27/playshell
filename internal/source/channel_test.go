package source

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fazaimron27/playshell/internal/config"
)

// fakeRunner records the arguments it was called with and returns canned yt-dlp
// output, standing in for the real binary.
type fakeRunner struct {
	mu     sync.Mutex
	args   []string
	calls  int
	output string
	err    error
}

func (f *fakeRunner) Run(ctx context.Context, args []string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	f.args = args
	return f.output, f.err
}

func (f *fakeRunner) recordedArgs() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.args...)
}

// stubMetadata is a MetadataStore keyed by video URL, counting the requests it
// served so tests can prove memoization and bounded parallelism.
type stubMetadata struct {
	mu     sync.Mutex
	titles map[string]string
	fail   map[string]error
	calls  map[string]int

	inFlight    atomic.Int32
	maxInFlight atomic.Int32
}

func newStubMetadata() *stubMetadata {
	return &stubMetadata{
		titles: make(map[string]string),
		fail:   make(map[string]error),
		calls:  make(map[string]int),
	}
}

func (s *stubMetadata) Fetch(ctx context.Context, url string) (string, string, error) {
	s.mu.Lock()
	s.calls[url]++
	title, failed := s.titles[url], s.fail[url]
	s.mu.Unlock()

	current := s.inFlight.Add(1)
	for {
		peak := s.maxInFlight.Load()
		if current <= peak || s.maxInFlight.CompareAndSwap(peak, current) {
			break
		}
	}
	defer s.inFlight.Add(-1)

	if failed != nil {
		return "", "", failed
	}
	if title == "" {
		title = "flat title"
	}
	return title, "Some Channel", nil
}

func (s *stubMetadata) callCount(url string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls[url]
}

func TestParseVideoLinesFiveFields(t *testing.T) {
	output := "abc123" + fieldSep + "Live forever" + fieldSep + "is_upcoming" + fieldSep + "245" + fieldSep + "12345\n"

	videos := parseVideoLines(output)
	if len(videos) != 1 {
		t.Fatalf("parseVideoLines returned %d videos, want 1", len(videos))
	}
	v := videos[0]
	if v.ID != "abc123" || v.Title != "Live forever" {
		t.Errorf("video = %+v, want id abc123 and title %q", v, "Live forever")
	}
	if want := "https://www.youtube.com/watch?v=abc123"; v.URL != want {
		t.Errorf("URL = %q, want %q", v.URL, want)
	}
	if v.Live != Upcoming {
		t.Errorf("Live = %v, want Upcoming", v.Live)
	}
	if v.Duration == nil || *v.Duration != 245 {
		t.Errorf("Duration = %v, want 245", v.Duration)
	}
	if v.Views == nil || *v.Views != 12345 {
		t.Errorf("Views = %v, want 12345", v.Views)
	}
	if v.Author != nil {
		t.Errorf("Author = %q before enrichment, want nil", *v.Author)
	}
}

func TestParseVideoLinesLiveStatuses(t *testing.T) {
	cases := []struct {
		status string
		want   LiveStatus
	}{
		{"is_live", Live},
		{"was_live", Ended},
		{"post_live", Ended},
		{"is_upcoming", Upcoming},
		{"not_live", None},
		{"NA", None},
	}
	for _, tc := range cases {
		videos := parseVideoLines("id1" + fieldSep + "Title" + fieldSep + tc.status + fieldSep + "NA" + fieldSep + "NA")
		if len(videos) != 1 {
			t.Fatalf("status %q: got %d videos, want 1", tc.status, len(videos))
		}
		if videos[0].Live != tc.want {
			t.Errorf("status %q: Live = %v, want %v", tc.status, videos[0].Live, tc.want)
		}
		if videos[0].Duration != nil || videos[0].Views != nil {
			t.Errorf("status %q: NA fields should parse as nil, got %+v", tc.status, videos[0])
		}
	}
}

func TestParseVideoLinesToleratesShortLines(t *testing.T) {
	// A 3-field line (no duration/views) and a 2-field legacy line both parse,
	// defaulting the absent fields to nil/None.
	output := strings.Join([]string{
		// 3 fields: id, title, live status — no duration/views.
		"a1" + fieldSep + "Status only" + fieldSep + "is_upcoming",
		// 2 fields: id, title — an older template with no live status.
		"b2" + fieldSep + "Legacy two fields",
	}, "\n")

	videos := parseVideoLines(output)
	if len(videos) != 2 {
		t.Fatalf("parseVideoLines returned %d videos, want 2", len(videos))
	}
	if videos[0].ID != "a1" || videos[0].Title != "Status only" || videos[0].Live != Upcoming {
		t.Errorf("3-field video = %+v, want a1/Status only/Upcoming", videos[0])
	}
	if videos[0].Duration != nil || videos[0].Views != nil {
		t.Errorf("3-field video should have nil Duration/Views, got %+v", videos[0])
	}
	if videos[1].ID != "b2" || videos[1].Title != "Legacy two fields" || videos[1].Live != None {
		t.Errorf("2-field video = %+v, want b2/Legacy two fields/None", videos[1])
	}
	if videos[1].URL != "https://www.youtube.com/watch?v=b2" {
		t.Errorf("2-field URL = %q, want the derived watch URL", videos[1].URL)
	}
}

func TestParseVideoLinesDropsLinesWithoutSeparator(t *testing.T) {
	output := "[info] some yt-dlp notice\n" +
		"c3" + fieldSep + "Real row" + fieldSep + "not_live" + fieldSep + "60" + fieldSep + "7\n" +
		"   \n"

	videos := parseVideoLines(output)
	if len(videos) != 1 {
		t.Fatalf("parseVideoLines returned %d videos, want 1 (noise dropped)", len(videos))
	}
	if videos[0].ID != "c3" {
		t.Errorf("video ID = %q, want c3", videos[0].ID)
	}
}

func TestParsePlaylistLinesKeepsOnlyYoutubeTabRows(t *testing.T) {
	output := strings.Join([]string{
		"YoutubeTab" + fieldSep + "PLaaa" + fieldSep + "Tutorials" + fieldSep + "https://www.youtube.com/watch?v=x&list=PLaaa",
		"YoutubeTab" + fieldSep + "PLbbb" + fieldSep + "NA" + fieldSep + "https://www.youtube.com/playlist?list=PLbbb",
		"YoutubeTab" + fieldSep + "PLccc" + fieldSep + "Mixes" + fieldSep + "https://example.com/playlist?list=PLccc",
		"SomethingElse" + fieldSep + "PLddd" + fieldSep + "Ignored" + fieldSep + "https://www.youtube.com/playlist?list=PLddd",
	}, "\n")

	containers := parsePlaylistLines(output)
	if len(containers) != 1 {
		t.Fatalf("parsePlaylistLines returned %d containers, want 1", len(containers))
	}
	c := containers[0]
	if c.ID != "PLaaa" || c.Title != "Tutorials" {
		t.Errorf("container = %+v, want PLaaa/Tutorials", c)
	}
	if want := "https://www.youtube.com/playlist?list=PLaaa"; c.URL != want {
		t.Errorf("URL = %q, want canonical %q", c.URL, want)
	}
}

func TestListVideosBuildsFlatPlaylistArgsAndEnriches(t *testing.T) {
	runner := &fakeRunner{
		output: "v1" + fieldSep + "Flat title one" + fieldSep + "not_live" + fieldSep + "120" + fieldSep + "99\n" +
			"v2" + fieldSep + "Flat title two" + fieldSep + "is_live" + fieldSep + "NA" + fieldSep + "NA\n",
	}
	metadata := newStubMetadata()
	metadata.titles["https://www.youtube.com/watch?v=v1"] = "Original title one"
	metadata.titles["https://www.youtube.com/watch?v=v2"] = "Original title two"

	settings := config.DefaultSettings()
	settings.ChannelLimit = 7
	settings.SocketTimeout = 11
	store := NewChannelStore(runner, metadata, nil, settings)

	videos, err := store.ListVideos(context.Background(), "https://www.youtube.com/channel/UCabc", TabVideos)
	if err != nil {
		t.Fatalf("ListVideos: %v", err)
	}

	args := runner.recordedArgs()
	for _, want := range []string{"--flat-playlist", "--print"} {
		if !containsArg(args, want) {
			t.Errorf("args %v missing %q", args, want)
		}
	}
	// Flag/value pairing, not just presence: a mixed-up flag and its value would
	// still contain both strings.
	if got := argValue(args, "--playlist-end"); got != "7" {
		t.Errorf("--playlist-end value = %q, want %q", got, "7")
	}
	if got := argValue(args, "--socket-timeout"); got != "11" {
		t.Errorf("--socket-timeout value = %q, want %q", got, "11")
	}
	if !containsArg(args, videoPrintTemplate) {
		t.Errorf("args %v missing the print template %q", args, videoPrintTemplate)
	}
	if !strings.HasSuffix(latestArg(args), "/videos") {
		t.Errorf("target URL %q missing the videos tab", latestArg(args))
	}

	if len(videos) != 2 {
		t.Fatalf("ListVideos returned %d videos, want 2", len(videos))
	}
	if videos[0].Title != "Original title one" {
		t.Errorf("title = %q, want the oEmbed title", videos[0].Title)
	}
	if videos[0].Author == nil || *videos[0].Author != "Some Channel" {
		t.Errorf("Author = %v, want %q", videos[0].Author, "Some Channel")
	}
	if videos[0].Duration == nil || *videos[0].Duration != 120 || videos[0].Views == nil || *videos[0].Views != 99 {
		t.Errorf("enrichment lost duration/views: %+v", videos[0])
	}
	if videos[0].Live != None {
		t.Errorf("Live = %v, want None", videos[0].Live)
	}
	if videos[1].Live != Live {
		t.Errorf("second video Live = %v, want Live", videos[1].Live)
	}
	if videos[1].Duration != nil || videos[1].Views != nil {
		t.Errorf("second video should keep nil duration/views: %+v", videos[1])
	}
}

func TestListVideosStreamsTab(t *testing.T) {
	runner := &fakeRunner{output: "s1" + fieldSep + "Stream" + fieldSep + "is_live" + fieldSep + "NA" + fieldSep + "NA"}
	store := NewChannelStore(runner, newStubMetadata(), nil, config.DefaultSettings())

	if _, err := store.ListVideos(context.Background(), "https://www.youtube.com/channel/UCabc/streams", TabStreams); err != nil {
		t.Fatalf("ListVideos: %v", err)
	}
	target := latestArg(runner.recordedArgs())
	if !strings.HasSuffix(target, "/streams") {
		t.Errorf("target URL %q missing the streams tab", target)
	}
	if strings.Contains(target, "/streams/streams") {
		t.Errorf("target URL %q double-appended the tab", target)
	}
}

func TestListVideosPropagatesRunnerError(t *testing.T) {
	wantErr := errors.New("yt-dlp failed (exit 1): no such channel")
	store := NewChannelStore(&fakeRunner{err: wantErr}, newStubMetadata(), nil, config.DefaultSettings())

	videos, err := store.ListVideos(context.Background(), "https://www.youtube.com/channel/UCabc", TabVideos)
	if !errors.Is(err, wantErr) {
		t.Errorf("ListVideos err = %v, want %v", err, wantErr)
	}
	if videos != nil {
		t.Errorf("videos = %+v, want nil on error", videos)
	}
}

func TestListPlaylistsParsesContainers(t *testing.T) {
	runner := &fakeRunner{
		output: "YoutubeTab" + fieldSep + "PLxyz" + fieldSep + "Guides" + fieldSep + "https://www.youtube.com/playlist?list=PLxyz\n",
	}
	store := NewChannelStore(runner, newStubMetadata(), nil, config.DefaultSettings())

	containers, err := store.ListPlaylists(context.Background(), "https://www.youtube.com/channel/UCabc")
	if err != nil {
		t.Fatalf("ListPlaylists: %v", err)
	}
	if len(containers) != 1 || containers[0].Title != "Guides" {
		t.Fatalf("containers = %+v, want one titled Guides", containers)
	}
	if !strings.HasSuffix(latestArg(runner.recordedArgs()), "/playlists") {
		t.Errorf("target URL %q missing the playlists tab", latestArg(runner.recordedArgs()))
	}
}

func TestEnrichTitlesFallsBackToFlatTitleOnFailure(t *testing.T) {
	metadata := newStubMetadata()
	metadata.titles["https://www.youtube.com/watch?v=ok1"] = "Original ok"
	metadata.fail["https://www.youtube.com/watch?v=fail1"] = errors.New("oEmbed down")

	cache := NewCache(DefaultMaxEntries)
	store := NewChannelStore(&fakeRunner{}, metadata, cache, config.DefaultSettings())
	videos := []Video{
		{ID: "ok1", Title: "Flat ok", URL: "https://www.youtube.com/watch?v=ok1", Live: Ended, Duration: intPtr(300), Views: intPtr(3)},
		{ID: "fail1", Title: "Flat fail", URL: "https://www.youtube.com/watch?v=fail1", Live: None},
	}

	enriched := store.enrichTitles(context.Background(), videos)
	if len(enriched) != 2 {
		t.Fatalf("enrichTitles returned %d videos, want 2", len(enriched))
	}
	if enriched[0].Title != "Original ok" {
		t.Errorf("title = %q, want the stub's oEmbed title %q", enriched[0].Title, "Original ok")
	}
	if enriched[0].Author == nil || *enriched[0].Author != "Some Channel" {
		t.Errorf("Author = %v, want %q", enriched[0].Author, "Some Channel")
	}
	if enriched[0].Live != Ended || enriched[0].Duration == nil || *enriched[0].Duration != 300 {
		t.Errorf("enrichment lost live/duration: %+v", enriched[0])
	}
	if enriched[1].Title != "Flat fail" {
		t.Errorf("failed lookup title = %q, want the flat title kept", enriched[1].Title)
	}
	if enriched[1].Author != nil {
		t.Errorf("failed lookup Author = %q, want nil", *enriched[1].Author)
	}
	// A failed lookup is not memoized: a later pass must retry it.
	if _, ok := cache.Get("title:fail1"); ok {
		t.Error("failed lookup was cached under title:fail1")
	}
	if _, ok := cache.Get("author:fail1"); ok {
		t.Error("failed lookup was cached under author:fail1")
	}
	if _, ok := cache.Get("title:ok1"); !ok {
		t.Error("successful lookup was not cached under title:ok1")
	}
}

func TestEnrichTitlesCachesAndSkipsSecondLookup(t *testing.T) {
	metadata := newStubMetadata()
	metadata.titles["https://www.youtube.com/watch?v=c1"] = "Cached title"
	cache := NewCache(DefaultMaxEntries)
	store := NewChannelStore(&fakeRunner{}, metadata, cache, config.DefaultSettings())

	video := Video{ID: "c1", Title: "Flat c1", URL: "https://www.youtube.com/watch?v=c1", Duration: intPtr(60), Views: intPtr(1)}
	first := store.enrichTitles(context.Background(), []Video{video})
	if first[0].Title != "Cached title" {
		t.Fatalf("first pass title = %q, want the oEmbed title", first[0].Title)
	}
	if cached, ok := cache.Get("title:c1"); !ok || cached != "Cached title" {
		t.Errorf("cache title:c1 = %v (ok=%v), want the fetched title", cached, ok)
	}
	if cached, ok := cache.Get("author:c1"); !ok || cached != "Some Channel" {
		t.Errorf("cache author:c1 = %v (ok=%v), want the fetched author", cached, ok)
	}

	// A second pass over the same id serves from the cache: the metadata store
	// is not called again, and a failure would now be invisible.
	metadata.fail["https://www.youtube.com/watch?v=c1"] = errors.New("oEmbed down")
	second := store.enrichTitles(context.Background(), []Video{video})
	if second[0].Title != "Cached title" {
		t.Errorf("second pass title = %q, want the cached title", second[0].Title)
	}
	if n := metadata.callCount("https://www.youtube.com/watch?v=c1"); n != 1 {
		t.Errorf("oEmbed calls for c1 = %d, want 1 (second pass served from cache)", n)
	}
}

func TestEnrichTitlesBoundsParallelism(t *testing.T) {
	metadata := newStubMetadata()
	for i := range 6 {
		metadata.titles["https://www.youtube.com/watch?v=p"+string(rune('a'+i))] = "T"
	}
	settings := config.DefaultSettings()
	settings.OembedConcurrency = 2
	store := NewChannelStore(&fakeRunner{}, metadata, NewCache(DefaultMaxEntries), settings)

	videos := make([]Video, 0, 6)
	for i := range 6 {
		id := "p" + string(rune('a'+i))
		videos = append(videos, Video{ID: id, Title: id, URL: "https://www.youtube.com/watch?v=" + id})
	}

	store.enrichTitles(context.Background(), videos)
	if peak := metadata.maxInFlight.Load(); peak > 2 {
		t.Errorf("max concurrent oEmbed fetches = %d, want at most %d", peak, settings.OembedConcurrency)
	}
	if peak := metadata.maxInFlight.Load(); peak < 1 {
		t.Error("no oEmbed fetch ran")
	}
}

func TestNewChannelStoreDefaultsToConfiguredSettings(t *testing.T) {
	store := NewChannelStore(nil, nil, nil, config.Settings{})
	if store.limit != config.DefaultSettings().ChannelLimit {
		t.Errorf("limit = %d, want the configured default %d", store.limit, config.DefaultSettings().ChannelLimit)
	}
	if store.socketTimeout != config.DefaultSettings().SocketTimeout {
		t.Errorf("socketTimeout = %d, want %d", store.socketTimeout, config.DefaultSettings().SocketTimeout)
	}
	if store.concurrency != config.DefaultSettings().OembedConcurrency {
		t.Errorf("concurrency = %d, want %d", store.concurrency, config.DefaultSettings().OembedConcurrency)
	}
	oembed, ok := store.metadata.(*OEmbed)
	if !ok {
		t.Fatalf("metadata = %T, want the default *OEmbed store", store.metadata)
	}
	if want := time.Duration(config.DefaultSettings().OembedTimeoutMs) * time.Millisecond; oembed.timeout != want {
		t.Errorf("oembed timeout = %v, want %v", oembed.timeout, want)
	}
	if store.cache == nil {
		t.Error("cache = nil, want a default cache")
	}
}

func TestNewChannelStoreHonorsUserSettings(t *testing.T) {
	settings := config.DefaultSettings()
	settings.ChannelLimit = 5
	settings.SocketTimeout = 11
	settings.OembedConcurrency = 3
	settings.OembedTimeoutMs = 1500

	store := NewChannelStore(nil, nil, nil, settings)
	if store.limit != 5 || store.socketTimeout != 11 || store.concurrency != 3 {
		t.Errorf("store = %+v, want limit 5, socket timeout 11, concurrency 3", store)
	}
	if oembed := store.metadata.(*OEmbed); oembed.timeout != 1500*time.Millisecond {
		t.Errorf("oembed timeout = %v, want the configured 1500ms", oembed.timeout)
	}
}

func TestTabSegment(t *testing.T) {
	if got := TabVideos.Segment(); got != "videos" {
		t.Errorf("TabVideos.Segment() = %q, want videos", got)
	}
	if got := TabStreams.Segment(); got != "streams" {
		t.Errorf("TabStreams.Segment() = %q, want streams", got)
	}
}

func containsArg(args []string, want string) bool {
	for _, arg := range args {
		if arg == want {
			return true
		}
	}
	return false
}

// argValue returns the argument following flag, or "" when the flag is absent or
// has no value.
func argValue(args []string, flag string) string {
	for i, arg := range args {
		if arg == flag && i+1 < len(args) {
			return args[i+1]
		}
	}
	return ""
}

func latestArg(args []string) string {
	if len(args) == 0 {
		return ""
	}
	return args[len(args)-1]
}

func intPtr(n int) *int { return &n }

// failingMetadata fails every lookup, so enrichment falls back to the flat
// titles.
type failingMetadata struct{}

func (failingMetadata) Fetch(ctx context.Context, url string) (string, string, error) {
	return "", "", errors.New("no metadata")
}

func TestChannelNameReadsPlaylistUploader(t *testing.T) {
	runner := &fakeRunner{
		output: "WARNING: something\n\n  Go Channel  \nsecond line\n",
	}
	settings := config.DefaultSettings()
	settings.SocketTimeout = 11
	store := NewChannelStore(runner, newStubMetadata(), nil, settings)

	name, err := store.Name(context.Background(), "https://www.youtube.com/channel/UCabc")
	if err != nil {
		t.Fatalf("Name: %v", err)
	}
	if name != "Go Channel" {
		t.Errorf("Name = %q, want %q", name, "Go Channel")
	}
	args := runner.recordedArgs()
	if got := argValue(args, "--playlist-items"); got != "1" {
		t.Errorf("--playlist-items value = %q, want 1", got)
	}
	if got := argValue(args, "--socket-timeout"); got != "11" {
		t.Errorf("--socket-timeout value = %q, want 11", got)
	}
	if !containsArg(args, "--flat-playlist") {
		t.Errorf("args %v missing --flat-playlist", args)
	}
	if latestArg(args) != "https://www.youtube.com/channel/UCabc" {
		t.Errorf("target = %q, want the channel URL", latestArg(args))
	}
}

func TestChannelNameErrorsOnNAOrEmpty(t *testing.T) {
	for _, out := range []string{"", "NA\n", "WARNING: only a warning\n"} {
		store := NewChannelStore(&fakeRunner{output: out}, newStubMetadata(), nil, config.DefaultSettings())
		name, err := store.Name(context.Background(), "https://www.youtube.com/channel/UCabc")
		if err == nil {
			t.Errorf("output %q: Name = %q, want error", out, name)
		}
	}
}

func TestChannelNamePropagatesRunnerError(t *testing.T) {
	wantErr := errors.New("yt-dlp failed (exit 1): nope")
	store := NewChannelStore(&fakeRunner{err: wantErr}, newStubMetadata(), nil, config.DefaultSettings())
	if _, err := store.Name(context.Background(), "https://www.youtube.com/channel/UCabc"); !errors.Is(err, wantErr) {
		t.Errorf("Name err = %v, want %v", err, wantErr)
	}
}
