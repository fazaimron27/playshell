package debug

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/fazaimron27/playshell/internal/config"
	"github.com/fazaimron27/playshell/internal/player"
	"github.com/fazaimron27/playshell/internal/source"
)

// fakeRunner stands in for the yt-dlp binary: it records every argument list
// and answers through run, so no test ever spawns yt-dlp or hits the network.
type fakeRunner struct {
	mu    sync.Mutex
	calls [][]string
	run   func(args []string) (string, error)
}

func (f *fakeRunner) Run(_ context.Context, args []string) (string, error) {
	f.mu.Lock()
	f.calls = append(f.calls, append([]string(nil), args...))
	f.mu.Unlock()
	if f.run == nil {
		return "", nil
	}
	return f.run(args)
}

func (f *fakeRunner) recorded() [][]string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([][]string, len(f.calls))
	for i, a := range f.calls {
		out[i] = append([]string(nil), a...)
	}
	return out
}

// extractClient reads the player client out of a yt-dlp argument list, or
// "default" when no --extractor-args override is present.
func extractClient(args []string) string {
	for _, a := range args {
		if rest, ok := strings.CutPrefix(a, "youtube:player_client="); ok {
			return rest
		}
	}
	return "default"
}

func argAfter(args []string, flag string) string {
	for i := 0; i+1 < len(args); i++ {
		if args[i] == flag {
			return args[i+1]
		}
	}
	return ""
}

func hasArg(args []string, want string) bool {
	for _, a := range args {
		if a == want {
			return true
		}
	}
	return false
}

func equalStrings(got, want []string) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range want {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}

const testVideoURL = "https://www.youtube.com/watch?v=dQw4w9WgXcQ"

// A trimmed-down shape of what YouTube's HLS playlists actually look like:
// absolute segment URLs, one per #EXTINF, with directives interleaved.
const manifest = `#EXTM3U
#EXT-X-VERSION:3
#EXT-X-PLAYLIST-TYPE:VOD
#EXT-X-TARGETDURATION:6
#EXTINF:5.12,
https://rr6.googlevideo.com/videoplayback/gosq/0/file/seg.ts
#EXTINF:5.12,
https://rr6.googlevideo.com/videoplayback/gosq/1/file/seg.ts
#EXTINF:4.64,
https://rr6.googlevideo.com/videoplayback/gosq/2/file/seg.ts
#EXT-X-ENDLIST
`

// countingMetadata is a source.MetadataStore counting Fetch calls, so the
// warm-reload test can prove the cache served titles instead of oEmbed.
type countingMetadata struct {
	fetches int
	fetch   func(url string) (title, author string, err error)
}

func (m *countingMetadata) Fetch(_ context.Context, url string) (string, string, error) {
	m.fetches++
	if m.fetch == nil {
		return "Title", "Author", nil
	}
	return m.fetch(url)
}

// testDeps builds a debug harness with an injected yt-dlp runner and HTTP
// client, so tests never touch the network or a real binary.
func testDeps(runner Runner, httpClient *http.Client) *Debug {
	settings := config.DefaultSettings()
	cache := source.NewCache(source.DefaultMaxEntries)
	metadata := &countingMetadata{}
	return &Debug{
		Settings: settings,
		Runner:   runner,
		HTTP:     httpClient,
		Captions: player.NewCaptions(runner, settings),
		Channel:  source.NewChannelStore(runner, metadata, cache, settings),
		Cache:    cache,
		Launch: func(_ context.Context, _ string, _ []string, _ func(string)) (int, error) {
			return 0, nil
		},
	}
}

func TestHLSManifest(t *testing.T) {
	if !hlsManifest(manifest) {
		t.Error("hlsManifest(manifest) = false, want true")
	}
	if !hlsManifest("#EXTM3U\n#EXTINF:1,\nhttps://x/seg.ts\n") {
		t.Error("hlsManifest(#EXTM3U...) = false, want true")
	}
	if !hlsManifest("\n\n  #EXTM3U\n#EXTINF:1,\nhttps://x/seg.ts\n") {
		t.Error("hlsManifest should ignore leading whitespace before #EXTM3U")
	}
	for _, body := range []string{"", "\x00\x01\x02\x03", "<html><body>nope</body></html>"} {
		if hlsManifest(body) {
			t.Errorf("hlsManifest(%q) = true, want false", body)
		}
	}
}

func TestParseHlsSegmentsInOrder(t *testing.T) {
	got := parseHlsSegments(manifest)
	want := []string{
		"https://rr6.googlevideo.com/videoplayback/gosq/0/file/seg.ts",
		"https://rr6.googlevideo.com/videoplayback/gosq/1/file/seg.ts",
		"https://rr6.googlevideo.com/videoplayback/gosq/2/file/seg.ts",
	}
	if !equalStrings(got, want) {
		t.Errorf("parseHlsSegments() = %v, want %v", got, want)
	}
}

func TestParseHlsSegmentsIgnoresDirectivesCommentsAndBlanks(t *testing.T) {
	body := "#EXTM3U\n\n# a plain comment\n#EXT-X-TARGETDURATION:6\n#EXTINF:5.0,\nhttps://host/a.ts\n\n#EXTINF:5.0,\nhttps://host/b.ts\n"
	got := parseHlsSegments(body)
	want := []string{"https://host/a.ts", "https://host/b.ts"}
	if !equalStrings(got, want) {
		t.Errorf("parseHlsSegments() = %v, want %v", got, want)
	}
}

func TestParseHlsSegmentsTrimsWhitespace(t *testing.T) {
	got := parseHlsSegments("#EXTM3U\n#EXTINF:1,\n  https://host/a.ts  \n")
	want := []string{"https://host/a.ts"}
	if !equalStrings(got, want) {
		t.Errorf("parseHlsSegments() = %v, want %v", got, want)
	}
}

func TestParseHlsSegmentsNonManifestReturnsNothing(t *testing.T) {
	if got := parseHlsSegments("not a manifest"); len(got) != 0 {
		t.Errorf("parseHlsSegments(non-manifest) = %v, want empty", got)
	}
	if got := parseHlsSegments(""); len(got) != 0 {
		t.Errorf("parseHlsSegments(empty) = %v, want empty", got)
	}
}

// YouTube's playlists always carry absolute segment URLs, so resolving
// relative URIs against a base is deliberately not implemented. A playlist
// that used them reports zero segments, which the task surfaces as a count
// rather than silently passing.
func TestParseHlsSegmentsSkipsRelativeURIs(t *testing.T) {
	body := "#EXTM3U\n#EXTINF:1,\nseg-0.ts\n#EXTINF:1,\nhttps://host/seg-1.ts\n"
	got := parseHlsSegments(body)
	want := []string{"https://host/seg-1.ts"}
	if !equalStrings(got, want) {
		t.Errorf("parseHlsSegments() = %v, want %v", got, want)
	}
}

func TestVerdictReachableNonHLS(t *testing.T) {
	got := verdict([]ProbeResult{{Status: 206}})
	if got != "OK (206)" {
		t.Errorf("verdict() = %q, want %q", got, "OK (206)")
	}
}

func TestVerdictSplitRenditionReportsBoth(t *testing.T) {
	got := verdict([]ProbeResult{{Status: 206}, {Status: 206}})
	if got != "OK (206,206)" {
		t.Errorf("verdict() = %q, want %q", got, "OK (206,206)")
	}
}

func TestVerdictUnreachableURLFails(t *testing.T) {
	if got := verdict([]ProbeResult{{Status: 403}}); got != "FAIL (403)" {
		t.Errorf("verdict(403) = %q, want %q", got, "FAIL (403)")
	}
	if got := verdict([]ProbeResult{{Status: ErrStatus}}); got != "FAIL (ERR)" {
		t.Errorf("verdict(ERR) = %q, want %q", got, "FAIL (ERR)")
	}
}

func TestVerdictAllSegmentsOK(t *testing.T) {
	got := verdict([]ProbeResult{{Status: 200, Segments: []int{200, 200, 200}}})
	if got != "OK (200, 3/3 segments)" {
		t.Errorf("verdict() = %q, want %q", got, "OK (200, 3/3 segments)")
	}
}

// The distinction this whole check exists for: a manifest that serves fine
// while some of its segments do not. ffmpeg tolerates this and plays; VLC's
// adaptive demuxer can die on it. Neither OK nor FAIL describes that.
func TestVerdictPartialSegments(t *testing.T) {
	got := verdict([]ProbeResult{{Status: 200, Segments: []int{403, 200, 200}}})
	if got != "PARTIAL (1/3 segments failed)" {
		t.Errorf("verdict() = %q, want %q", got, "PARTIAL (1/3 segments failed)")
	}
	got = verdict([]ProbeResult{{Status: 200, Segments: []int{403, ErrStatus, 200}}})
	if got != "PARTIAL (2/3 segments failed)" {
		t.Errorf("verdict() = %q, want %q", got, "PARTIAL (2/3 segments failed)")
	}
}

func TestVerdictAllSegmentsFail(t *testing.T) {
	got := verdict([]ProbeResult{{Status: 200, Segments: []int{403, 403, 403}}})
	if got != "FAIL (3/3 segments failed)" {
		t.Errorf("verdict() = %q, want %q", got, "FAIL (3/3 segments failed)")
	}
}

func TestVerdictNoSegmentsParsed(t *testing.T) {
	got := verdict([]ProbeResult{{Status: 200, Segments: []int{}}})
	if got != "FAIL (no segments parsed)" {
		t.Errorf("verdict() = %q, want %q", got, "FAIL (no segments parsed)")
	}
}

// An unreachable first URL fails regardless of a second URL's segments, and
// the first HLS probe is the one whose segments are judged.
func TestVerdictMultipleProbes(t *testing.T) {
	got := verdict([]ProbeResult{
		{Status: 206},
		{Status: 200, Segments: []int{200, 200, 403}},
	})
	if got != "PARTIAL (1/3 segments failed)" {
		t.Errorf("verdict() = %q, want %q", got, "PARTIAL (1/3 segments failed)")
	}

	got = verdict([]ProbeResult{
		{Status: ErrStatus},
		{Status: 200, Segments: []int{200, 200, 200}},
	})
	if got != "FAIL (ERR,200)" {
		t.Errorf("verdict() = %q, want %q", got, "FAIL (ERR,200)")
	}
}

func TestProbeURLFetchesHLSPlaylistAndSegments(t *testing.T) {
	var rangedHits, playlistHits, segmentHits int
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/playlist.m3u8":
			if r.Header.Get("Range") != "" {
				rangedHits++
				w.WriteHeader(http.StatusPartialContent)
				_, _ = w.Write([]byte("#E"))
				return
			}
			playlistHits++
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(
				"#EXTM3U\n#EXTINF:5.0,\n" + srv.URL + "/seg-0.ts\n#EXTINF:5.0,\n" + srv.URL + "/seg-1.ts\n" +
					"#EXTINF:5.0,\n" + srv.URL + "/seg-2.ts\n#EXTINF:5.0,\n" + srv.URL + "/seg-3.ts\n"))
		case "/seg-0.ts", "/seg-1.ts", "/seg-2.ts", "/seg-3.ts":
			segmentHits++
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("0123456789"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	var out strings.Builder
	d := testDeps(&fakeRunner{}, srv.Client())

	probe := d.probeURL(context.Background(), srv.URL+"/playlist.m3u8", &out)
	if probe.Status == ErrStatus {
		t.Fatalf("probeURL failed:\n%s", out.String())
	}
	if probe.Status != 206 {
		t.Errorf("probe.Status = %d, want 206 (ranged GET)", probe.Status)
	}
	if len(probe.Segments) != segmentSample {
		t.Errorf("sampled %d segments, want %d", len(probe.Segments), segmentSample)
	}
	if rangedHits != 1 {
		t.Errorf("rangedHits = %d, want 1", rangedHits)
	}
	if playlistHits != 1 {
		t.Errorf("playlistHits = %d, want 1", playlistHits)
	}
	if segmentHits != segmentSample {
		t.Errorf("segmentHits = %d, want %d", segmentHits, segmentSample)
	}
	if got := verdict([]ProbeResult{probe}); got != "OK (206, 3/3 segments)" {
		t.Errorf("verdict = %q, want %q", got, "OK (206, 3/3 segments)")
	}
	if !strings.Contains(out.String(), "HLS playlist: 4 segments, fetching 3") {
		t.Errorf("output missing HLS playlist summary:\n%s", out.String())
	}
	if !strings.Contains(out.String(), "seg 0: [200]") {
		t.Errorf("output missing segment line:\n%s", out.String())
	}
}

func TestProbeURLNonHLSReportsNoSegments(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusPartialContent)
		_, _ = w.Write([]byte("ab"))
	}))
	defer srv.Close()

	var out strings.Builder
	d := testDeps(&fakeRunner{}, srv.Client())

	probe := d.probeURL(context.Background(), srv.URL+"/video.mp4", &out)
	if probe.Status == ErrStatus {
		t.Fatalf("probeURL failed:\n%s", out.String())
	}
	if probe.Status != 206 {
		t.Errorf("probe.Status = %d, want 206", probe.Status)
	}
	if probe.Segments != nil {
		t.Errorf("probe.Segments = %v, want nil for a non-HLS URL", probe.Segments)
	}
	if strings.Contains(out.String(), "HLS playlist") {
		t.Errorf("output should not mention an HLS playlist:\n%s", out.String())
	}
}

func TestProbeURLSegmentFailuresDrivePartialVerdict(t *testing.T) {
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/playlist.m3u8":
			if r.Header.Get("Range") != "" {
				w.WriteHeader(http.StatusPartialContent)
				return
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(
				"#EXTM3U\n#EXTINF:1,\n" + srv.URL + "/seg-0.ts\n#EXTINF:1,\n" + srv.URL + "/seg-1.ts\n" +
					"#EXTINF:1,\n" + srv.URL + "/seg-2.ts\n"))
		case "/seg-0.ts":
			w.WriteHeader(http.StatusForbidden)
		default:
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("data"))
		}
	}))
	defer srv.Close()

	var out strings.Builder
	d := testDeps(&fakeRunner{}, srv.Client())

	probe := d.probeURL(context.Background(), srv.URL+"/playlist.m3u8", &out)
	if probe.Status == ErrStatus {
		t.Fatalf("probeURL failed:\n%s", out.String())
	}
	if got := verdict([]ProbeResult{probe}); got != "PARTIAL (1/3 segments failed)" {
		t.Errorf("verdict = %q, want %q", got, "PARTIAL (1/3 segments failed)")
	}
	if !strings.Contains(out.String(), "seg 0: [403]") {
		t.Errorf("output missing failed segment line:\n%s", out.String())
	}
}

// A server that ignores Range and streams the whole media file must not make
// the probe read the whole body into memory: a ranged probe only needs the
// status, and the playlist sniff reads only its 512-byte prefix. The handler
// may be invoked more than once (ranged probe, then sniff), so the done
// channel is closed safely once.
func TestProbeURLRangedRequestIsBounded(t *testing.T) {
	var written atomic.Int64
	handlerDone := make(chan struct{})
	var doneOnce sync.Once
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer doneOnce.Do(func() { close(handlerDone) })
		w.WriteHeader(http.StatusOK)
		chunk := make([]byte, 4096)
		// 64 MB per request: far more than kernel socket buffers can absorb,
		// so a probe that stopped reading makes the next write fail (or the
		// request context end) well before the whole body is written. The
		// probe issues two requests (ranged probe + playlist sniff), which is
		// why the bound is checked against the total, not 4 MB.
		for i := 0; i < 16384; i++ {
			select {
			case <-r.Context().Done():
				return
			default:
			}
			n, err := w.Write(chunk)
			written.Add(int64(n))
			if err != nil {
				return
			}
		}
	}))
	defer srv.Close()

	var out strings.Builder
	d := testDeps(&fakeRunner{}, srv.Client())

	// probeURL itself reads at most a small prefix of the body (probeReadLimit
	// for the ranged probe, a sniff chunk for the playlist check); the server
	// may push more into the socket before it notices the client closed, so
	// what is asserted is what the probe returned and that it returned at all.
	probe := d.probeURL(context.Background(), srv.URL+"/video.mp4", &out)
	if probe.Status != 200 {
		t.Errorf("probe.Status = %d, want 200", probe.Status)
	}
	if probe.Segments != nil {
		t.Errorf("probe.Segments = %v, want nil", probe.Segments)
	}
	<-handlerDone
	if got := written.Load(); got >= 64<<20 {
		t.Errorf("server wrote %d bytes; the probe should stop reading early", got)
	}
}

// A non-playlist body (a progressive media file) is sniffed rather than read
// whole.
func TestProbeURLNonPlaylistBodyNotReadWhole(t *testing.T) {
	var written atomic.Int64
	handlerDone := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Range") != "" {
			w.WriteHeader(http.StatusPartialContent)
			return
		}
		defer func() {
			select {
			case <-handlerDone:
			default:
				close(handlerDone)
			}
		}()
		w.WriteHeader(http.StatusOK)
		chunk := make([]byte, 4096)
		for i := 0; i < 1024; i++ {
			n, err := w.Write(chunk)
			written.Add(int64(n))
			if err != nil {
				return
			}
		}
	}))
	defer srv.Close()

	var out strings.Builder
	d := testDeps(&fakeRunner{}, srv.Client())

	// The first request is ranged (returns 206); the second (playlist sniff)
	// streams a large non-playlist body. probeURL reads only the sniff prefix.
	probe := d.probeURL(context.Background(), srv.URL+"/video.mp4", &out)
	if probe.Status != 206 || probe.Segments != nil {
		t.Errorf("probe = %+v, want status 206 with no segments", probe)
	}
	<-handlerDone
	if got := written.Load(); got >= 4<<20 {
		t.Errorf("server wrote %d bytes; a non-playlist body should not be read whole", got)
	}
}

func TestProbeURLUnreachableReportsErrorStatus(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	}))
	defer srv.Close()

	var out strings.Builder
	d := testDeps(&fakeRunner{}, srv.Client())

	probe := d.probeURL(context.Background(), srv.URL+"/video.mp4", &out)
	if probe.Status == ErrStatus {
		t.Fatalf("probeURL failed:\n%s", out.String())
	}
	if probe.Status != 403 {
		t.Errorf("probe.Status = %d, want 403", probe.Status)
	}
	if probe.Segments != nil {
		t.Errorf("probe.Segments = %v, want nil", probe.Segments)
	}
}

// Probe mode tries every client strategy and reports a verdict per client.
func TestProbeModeReportsPerClientVerdicts(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Range") != "" {
			w.WriteHeader(http.StatusPartialContent)
			_, _ = w.Write([]byte("xy"))
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	runner := &fakeRunner{run: func(args []string) (string, error) {
		switch extractClient(args) {
		case "default":
			return srv.URL + "/default-stream\n", nil
		case "web":
			return srv.URL + "/web-stream\n", nil
		case "web_safari":
			return srv.URL + "/web_safari-stream\n", nil
		case "mweb":
			return "ERROR: mweb refused\n", errors.New("yt-dlp failed (exit 1): ERROR: mweb refused")
		case "ios":
			return "", nil
		default:
			return srv.URL + "/other-stream\n", nil
		}
	}}

	var out strings.Builder
	d := testDeps(runner, srv.Client())
	if err := d.Run([]string{testVideoURL}, &out); err != nil {
		t.Fatalf("Run(probe) error: %v\n%s", err, out.String())
	}
	text := out.String()

	for _, want := range []string{
		"== Executables ==",
		"== Testing yt-dlp player-client strategies ==",
		"== Summary ==",
		"-- default (no override) --",
		"-- web --",
		"-- web_safari --",
		"-- mweb --",
		"-- ios --",
		"-- android --",
		"-- tv --",
		"OK (206)",
		"yt-dlp failed",
		"no URLs",
		"Working strategy: default (no override)",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("probe output missing %q:\n%s", want, text)
		}
	}

	calls := runner.recorded()
	if len(calls) != len(probeClients) {
		t.Errorf("runner called %d times, want %d (one per client)", len(calls), len(probeClients))
	}
	for i, args := range calls {
		if !hasArg(args, "-g") || !hasArg(args, "-f") {
			t.Errorf("call %d args %v missing -f/-g", i, args)
		}
		if gotClient := extractClient(args); gotClient != probeClients[i] {
			t.Errorf("call %d client = %q, want %q", i, gotClient, probeClients[i])
		}
		if !hasArg(args, testVideoURL) {
			t.Errorf("call %d args %v missing the video URL", i, args)
		}
	}
}

// The default strategy must NOT pass an extractor-args override (playmark's
// client_args("default" <> _) == []).
func TestProbeModeDefaultStrategyHasNoClientOverride(t *testing.T) {
	runner := &fakeRunner{run: func(args []string) (string, error) {
		if extractClient(args) == "default" && hasArg(args, "--extractor-args") {
			t.Errorf("default strategy args %v must not carry --extractor-args", args)
		}
		return "", nil
	}}
	var out strings.Builder
	d := testDeps(runner, http.DefaultClient)
	if err := d.Run([]string{testVideoURL}, &out); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if calls := runner.recorded(); len(calls) != len(probeClients) {
		t.Fatalf("runner called %d times, want %d", len(calls), len(probeClients))
	}
}

// When every strategy yields partial segments, probe mode names the best
// available one and explains the player difference.
func TestProbeModePartialStrategyHint(t *testing.T) {
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/playlist.m3u8":
			if r.Header.Get("Range") != "" {
				w.WriteHeader(http.StatusPartialContent)
				return
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("#EXTM3U\n#EXTINF:1,\n" + srv.URL + "/seg-0.ts\n#EXTINF:1,\n" + srv.URL + "/seg-1.ts\n"))
		case "/seg-0.ts":
			w.WriteHeader(http.StatusForbidden)
		default:
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("data"))
		}
	}))
	defer srv.Close()

	runner := &fakeRunner{run: func(args []string) (string, error) {
		if extractClient(args) == "default" {
			return srv.URL + "/playlist.m3u8\n", nil
		}
		return "ERROR: nope\n", errors.New("yt-dlp failed (exit 1): ERROR: nope")
	}}

	var out strings.Builder
	d := testDeps(runner, srv.Client())
	if err := d.Run([]string{testVideoURL}, &out); err != nil {
		t.Fatalf("Run(probe) error: %v", err)
	}
	text := out.String()
	for _, want := range []string{
		"Best available: default (no override) — PARTIAL (1/2 segments failed)",
		"try `player = mpv` in config.env",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("probe output missing %q:\n%s", want, text)
		}
	}
}

func TestProbeModeNoStrategyProducesStreams(t *testing.T) {
	runner := &fakeRunner{run: func(args []string) (string, error) {
		return "ERROR: nope\n", errors.New("yt-dlp failed (exit 1): ERROR: nope")
	}}
	var out strings.Builder
	d := testDeps(runner, http.DefaultClient)
	if err := d.Run([]string{testVideoURL}, &out); err != nil {
		t.Fatalf("Run(probe) error: %v", err)
	}
	if !strings.Contains(out.String(), "No strategy produced fetchable streams. Paste this output back.") {
		t.Errorf("output missing the no-strategy line:\n%s", out.String())
	}
}

// A yt-dlp failure surfaces the first ERROR line, mirroring playmark's
// first_error extraction.
func TestProbeModeYtDlpErrorShowsFirstErrorLine(t *testing.T) {
	runner := &fakeRunner{run: func(args []string) (string, error) {
		return "WARNING: something\nERROR: Video unavailable\nERROR: second line\n", errors.New("yt-dlp failed (exit 1): ERROR: Video unavailable")
	}}
	var out strings.Builder
	d := testDeps(runner, http.DefaultClient)
	if err := d.Run([]string{testVideoURL}, &out); err != nil {
		t.Fatalf("Run(probe) error: %v", err)
	}
	text := out.String()
	if !strings.Contains(text, "yt-dlp failed (exit 1): ERROR: Video unavailable") {
		t.Errorf("output missing the first ERROR line:\n%s", text)
	}
	if strings.Contains(text, "ERROR: second line") {
		t.Errorf("output should show only the first ERROR line:\n%s", text)
	}
	// The first ERROR line comes from the raw yt-dlp output, not from the
	// runner's already-formatted error string: the exit prefix appears once.
	if strings.Contains(text, "yt-dlp failed (exit 1): yt-dlp failed (exit 1):") {
		t.Errorf("output duplicated the yt-dlp exit prefix:\n%s", text)
	}
	if strings.Count(text, "yt-dlp failed (exit 1):") != len(probeClients) {
		t.Errorf("each failing client should print the exit prefix once:\n%s", text)
	}
}

// When the raw output carries no ERROR line, the detail falls back to the
// runner's error string's first ERROR line.
func TestProbeModeYtDlpErrorFallsBackToErrorString(t *testing.T) {
	runner := &fakeRunner{run: func(args []string) (string, error) {
		return "", errors.New("yt-dlp failed (exit 1): ERROR: from error string")
	}}
	var out strings.Builder
	d := testDeps(runner, http.DefaultClient)
	if err := d.Run([]string{testVideoURL}, &out); err != nil {
		t.Fatalf("Run(probe) error: %v", err)
	}
	text := out.String()
	if !strings.Contains(text, "yt-dlp failed (exit 1): ERROR: from error string") {
		t.Errorf("output missing the fallback ERROR line:\n%s", text)
	}
	if strings.Contains(text, "yt-dlp failed (exit 1): yt-dlp failed (exit 1):") {
		t.Errorf("output duplicated the yt-dlp exit prefix:\n%s", text)
	}
}

// A transport-level probe failure yields the ERR status, which makes the
// client's verdict a FAIL.
func TestProbeModeTransportErrorFails(t *testing.T) {
	runner := &fakeRunner{run: func(args []string) (string, error) {
		if extractClient(args) == "default" {
			return "http://127.0.0.1:1/unreachable\n", nil
		}
		return "", errors.New("yt-dlp failed (exit 1): ERROR: nope")
	}}
	var out strings.Builder
	d := testDeps(runner, http.DefaultClient)
	if err := d.Run([]string{testVideoURL}, &out); err != nil {
		t.Fatalf("Run(probe) error: %v", err)
	}
	if !strings.Contains(out.String(), "[ERR]") {
		t.Errorf("output missing the ERR probe line:\n%s", out.String())
	}
	if !strings.Contains(out.String(), "FAIL (ERR)") {
		t.Errorf("output missing the FAIL (ERR) verdict:\n%s", out.String())
	}
}

func TestProbeModeWithoutURLIsAUsageError(t *testing.T) {
	var out strings.Builder
	d := testDeps(&fakeRunner{}, http.DefaultClient)
	err := d.Run([]string{}, &out)
	if err == nil {
		t.Fatal("Run([]) error = nil, want usage error")
	}
	if !strings.Contains(err.Error(), "Usage: playshell debug") {
		t.Errorf("error = %q, want a usage line", err.Error())
	}
}

// --subs plumbing: config section, per-client --list-subs comparison, real
// download through yt-dlp, and every player's real arg list.
func TestSubsModePlumbing(t *testing.T) {
	probeJSON := `{
		"language": "ko",
		"subtitles": {"en": [{"ext": "vtt"}]},
		"automatic_captions": {"en": [{"ext": "vtt"}], "ko": [{"ext": "vtt"}]},
		"chapters": [{"title": "Intro", "start_time": 0, "end_time": 10}]
	}`

	runner := &fakeRunner{run: func(args []string) (string, error) {
		switch {
		case hasArg(args, "--list-subs"):
			if extractClient(args) == "web_safari" {
				return "Available automatic captions for " + testVideoURL + ":\n  en\n", nil
			}
			return "Available subtitles for " + testVideoURL + ":\n  en  \nAvailable automatic captions for " + testVideoURL + ":\n  ko\n", nil
		case hasArg(args, "-J"):
			return probeJSON, nil
		case hasArg(args, "--sub-langs"):
			base := argAfter(args, "-o")
			lang := argAfter(args, "--sub-langs")
			if err := os.WriteFile(base+"."+lang+".vtt", []byte("WEBVTT\n"), 0o644); err != nil {
				t.Errorf("write fake vtt: %v", err)
			}
			return "Writing video subtitles", nil
		}
		return "", nil
	}}

	var out strings.Builder
	d := testDeps(runner, http.DefaultClient)

	if err := d.Run([]string{"--subs", testVideoURL}, &out); err != nil {
		t.Fatalf("Run(--subs) error: %v\n%s", err, out.String())
	}
	text := out.String()

	for _, want := range []string{
		"== Caption config ==",
		"subtitles?         true",
		"subtitle_default   \"en\"",
		"subtitle_fallback  nil",
		"subtitle_translate true",
		"stream client      web_safari",
		"caption client     default",
		"== Tracks reported by web_safari (--list-subs) ==",
		"== Tracks reported by default (--list-subs) ==",
		`matching ["en"]: en`,
		"== Track selected by the preference chain ==",
		"spoken language: \"ko\"",
		"manual (uploader) track \"en\"",
		"== Downloading the sidecar (caption client: default) ==",
		"wrote ",
		"(7 bytes)",
		"mpv and VLC get --sub-file=",
		"== Args each player is launched with (sidecar shown as <downloaded-sub>.vtt) ==",
		"mpv:",
		"vlc:",
		"ffplay (no YouTube caption sidecar):",
		"--ytdl-raw-options=extractor-args=youtube:player_client=web_safari",
		"--sub-file=<downloaded-sub>.vtt",
		"--sid=1",
		"--meta-title=<video-title>",
		"--meta-artist=<channel-name>",
		"-window_title",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("subs output missing %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "no track matching") {
		t.Errorf("subs output reported no matching track despite en/ko being listed:\n%s", text)
	}

	// The --list-subs calls go to each of the two clients, in order.
	var listClients []string
	for _, args := range runner.recorded() {
		if hasArg(args, "--list-subs") {
			listClients = append(listClients, extractClient(args))
		}
	}
	if !equalStrings(listClients, []string{"web_safari", "default"}) {
		t.Errorf("--list-subs clients = %v, want [web_safari default]", listClients)
	}

	// The real download ran with the caption client and the selected track.
	var downloadArgs []string
	for _, args := range runner.recorded() {
		if hasArg(args, "--sub-langs") {
			downloadArgs = args
		}
	}
	if downloadArgs == nil {
		t.Fatal("no caption download call was made")
	}
	if extractClient(downloadArgs) != "default" {
		t.Errorf("download client = %q, want default", extractClient(downloadArgs))
	}
	if argAfter(downloadArgs, "--sub-langs") != "en" {
		t.Errorf("download --sub-langs = %q, want en", argAfter(downloadArgs, "--sub-langs"))
	}
	if !hasArg(downloadArgs, "--write-subs") {
		t.Errorf("manual track download args %v missing --write-subs", downloadArgs)
	}
}

func TestSubsModeDisabledConfigSkipsDiagnosis(t *testing.T) {
	runner := &fakeRunner{}
	var out strings.Builder
	d := testDeps(runner, http.DefaultClient)
	d.Settings = config.DefaultSettings()
	d.Settings.Subtitles = false

	if err := d.Run([]string{"--subs", testVideoURL}, &out); err != nil {
		t.Fatalf("Run(--subs) error: %v", err)
	}
	if !strings.Contains(out.String(), "Captions are disabled in config; nothing to diagnose.") {
		t.Errorf("output missing the disabled notice:\n%s", out.String())
	}
	if len(runner.recorded()) != 0 {
		t.Errorf("runner called %d times with captions disabled, want 0", len(runner.recorded()))
	}
}

func TestSubsModeSelectsTranslatedTrack(t *testing.T) {
	probeJSON := `{
		"language": "ko",
		"subtitles": {"ko": [{"ext": "vtt"}]},
		"automatic_captions": {"en": [{"ext": "vtt"}], "en-ko": [{"ext": "vtt"}]}
	}`
	runner := &fakeRunner{run: func(args []string) (string, error) {
		switch {
		case hasArg(args, "--list-subs"):
			return "", nil
		case hasArg(args, "-J"):
			return probeJSON, nil
		case hasArg(args, "--sub-langs"):
			base := argAfter(args, "-o")
			lang := argAfter(args, "--sub-langs")
			if err := os.WriteFile(base+"."+lang+".vtt", []byte("WEBVTT\n"), 0o644); err != nil {
				t.Errorf("write fake vtt: %v", err)
			}
		}
		return "", nil
	}}

	var out strings.Builder
	d := testDeps(runner, http.DefaultClient)

	if err := d.Run([]string{"--subs", testVideoURL}, &out); err != nil {
		t.Fatalf("Run(--subs) error: %v", err)
	}
	text := out.String()
	for _, want := range []string{
		`auto-translated track "en-ko"`,
		"machine-translated from the uploader's ko track",
		"no track matching",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("output missing %q:\n%s", want, text)
		}
	}
	// Translated tracks download with --write-auto-subs.
	var downloadArgs []string
	for _, args := range runner.recorded() {
		if hasArg(args, "--sub-langs") {
			downloadArgs = args
		}
	}
	if downloadArgs == nil || !hasArg(downloadArgs, "--write-auto-subs") {
		t.Errorf("translated track download args = %v, want --write-auto-subs", downloadArgs)
	}
}

func TestSubsModeASRTranslationWithoutManualSource(t *testing.T) {
	probeJSON := `{
		"language": "ko",
		"subtitles": {},
		"automatic_captions": {"en": [{"ext": "vtt"}], "ko": [{"ext": "vtt"}]}
	}`
	runner := &fakeRunner{run: func(args []string) (string, error) {
		switch {
		case hasArg(args, "-J"):
			return probeJSON, nil
		case hasArg(args, "--sub-langs"):
			base := argAfter(args, "-o")
			lang := argAfter(args, "--sub-langs")
			if err := os.WriteFile(base+"."+lang+".vtt", []byte("WEBVTT\n"), 0o644); err != nil {
				t.Errorf("write fake vtt: %v", err)
			}
		}
		return "", nil
	}}
	var out strings.Builder
	d := testDeps(runner, http.DefaultClient)

	if err := d.Run([]string{"--subs", testVideoURL}, &out); err != nil {
		t.Fatalf("Run(--subs) error: %v", err)
	}
	if !strings.Contains(out.String(), "machine-translated from the auto-generated transcript") {
		t.Errorf("output missing the ASR-translation line:\n%s", out.String())
	}
}

func TestSubsModeNothingMatches(t *testing.T) {
	probeJSON := `{"language": "ko", "subtitles": {}, "automatic_captions": {}}`
	runner := &fakeRunner{run: func(args []string) (string, error) {
		if hasArg(args, "-J") {
			return probeJSON, nil
		}
		return "", nil
	}}
	var out strings.Builder
	d := testDeps(runner, http.DefaultClient)

	if err := d.Run([]string{"--subs", testVideoURL}, &out); err != nil {
		t.Fatalf("Run(--subs) error: %v", err)
	}
	text := out.String()
	if !strings.Contains(text, "nothing matches; plays without captions") {
		t.Errorf("output missing the no-match line:\n%s", text)
	}
	if !strings.Contains(text, "no file produced") {
		t.Errorf("output missing the no-file line:\n%s", text)
	}
}

func TestSubsModeProbeFailureReportsError(t *testing.T) {
	runner := &fakeRunner{run: func(args []string) (string, error) {
		if hasArg(args, "-J") {
			return "", errors.New("probe exploded")
		}
		return "", nil
	}}
	var out strings.Builder
	d := testDeps(runner, http.DefaultClient)

	if err := d.Run([]string{"--subs", testVideoURL}, &out); err != nil {
		t.Fatalf("Run(--subs) error: %v", err)
	}
	text := out.String()
	if !strings.Contains(text, "probe failed") {
		t.Errorf("output missing the probe-failed line:\n%s", text)
	}
	if !strings.Contains(text, "no file produced") {
		t.Errorf("output missing the no-file line after probe failure:\n%s", text)
	}
}

func TestSubsModeDownloadFailure(t *testing.T) {
	probeJSON := `{"language": "ko", "subtitles": {"en": [{"ext": "vtt"}]}}`
	runner := &fakeRunner{run: func(args []string) (string, error) {
		switch {
		case hasArg(args, "-J"):
			return probeJSON, nil
		case hasArg(args, "--sub-langs"):
			return "", errors.New("download exploded")
		}
		return "", nil
	}}
	var out strings.Builder
	d := testDeps(runner, http.DefaultClient)

	if err := d.Run([]string{"--subs", testVideoURL}, &out); err != nil {
		t.Fatalf("Run(--subs) error: %v", err)
	}
	if !strings.Contains(out.String(), "no file produced") {
		t.Errorf("output missing the no-file line:\n%s", out.String())
	}
}

func TestPlayModeResolvesAndLaunchesVlcVerbose(t *testing.T) {
	runner := &fakeRunner{run: func(args []string) (string, error) {
		if !hasArg(args, "-g") {
			t.Errorf("play mode yt-dlp args %v missing -g", args)
		}
		if extractClient(args) != "web_safari" {
			t.Errorf("play mode client = %q, want web_safari", extractClient(args))
		}
		return "https://video.example.com/v.m3u8\nhttps://audio.example.com/a.m4s\n", nil
	}}
	var launchedArgs []string
	var out strings.Builder
	d := testDeps(runner, http.DefaultClient)
	d.Launch = func(_ context.Context, name string, args []string, onLine func(string)) (int, error) {
		if name != "vlc" {
			t.Errorf("play mode launched %q, want vlc", name)
		}
		launchedArgs = append([]string(nil), args...)
		onLine("main stream debug: cannot open input")
		return 1, nil
	}

	if err := d.Run([]string{"--play", testVideoURL}, &out); err != nil {
		t.Fatalf("Run(--play) error: %v\n%s", err, out.String())
	}
	text := out.String()

	for _, want := range []string{
		"== Resolving stream(s) with web_safari (as Playmark.Player.Playback does) ==",
		"HLS playlist: https://video.example.com/v.m3u8...",
		"progressive: https://audio.example.com/a.m4s...",
		"== Launching real VLC command (-vv). Watch the timestamps. ==",
		"$ vlc -vv -f --no-video-title-show --play-and-exit <video-url> --input-slave=<audio-url>",
		"[0.",
		"s] main stream debug: cannot open input",
		"== VLC exited after",
		"status 1 ==",
		"Died early.",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("play output missing %q:\n%s", want, text)
		}
	}
	if !hasArg(launchedArgs, "-vv") {
		t.Errorf("vlc args %v missing -vv", launchedArgs)
	}
	if !hasArg(launchedArgs, "https://video.example.com/v.m3u8") {
		t.Errorf("vlc args %v missing the video URL", launchedArgs)
	}
	if !hasArg(launchedArgs, "--input-slave=https://audio.example.com/a.m4s") {
		t.Errorf("vlc args %v missing --input-slave audio", launchedArgs)
	}
	if !hasArg(launchedArgs, "--play-and-exit") || !hasArg(launchedArgs, "-f") {
		t.Errorf("vlc args %v missing -f/--play-and-exit", launchedArgs)
	}
}

func TestPlayModeNoURLsResolved(t *testing.T) {
	runner := &fakeRunner{run: func(args []string) (string, error) {
		return "WARNING: nothing\n", nil
	}}
	var out strings.Builder
	d := testDeps(runner, http.DefaultClient)
	if err := d.Run([]string{"--play", testVideoURL}, &out); err != nil {
		t.Fatalf("Run(--play) error: %v", err)
	}
	if !strings.Contains(out.String(), "no URLs resolved") {
		t.Errorf("output missing the no-URLs line:\n%s", out.String())
	}
}

func TestPlayModeYtDlpFailure(t *testing.T) {
	runner := &fakeRunner{run: func(args []string) (string, error) {
		return "ERROR: Video unavailable\n", errors.New("yt-dlp failed (exit 1): ERROR: Video unavailable")
	}}
	var out strings.Builder
	d := testDeps(runner, http.DefaultClient)
	if err := d.Run([]string{"--play", testVideoURL}, &out); err != nil {
		t.Fatalf("Run(--play) error: %v", err)
	}
	if !strings.Contains(out.String(), "yt-dlp failed") {
		t.Errorf("output missing the yt-dlp failure line:\n%s", out.String())
	}
}

func TestMemModeBaselineReportsGoRuntimeMemory(t *testing.T) {
	var out strings.Builder
	d := testDeps(&fakeRunner{}, http.DefaultClient)
	if err := d.Run([]string{"--mem"}, &out); err != nil {
		t.Fatalf("Run(--mem) error: %v", err)
	}
	text := out.String()
	for _, want := range []string{
		"== Go runtime memory: baseline ==",
		"alloc",
		"heap",
		"stack",
		"sys",
		"goroutines",
		"MB",
		"Pass a channel URL to measure the cost of loading its video list:",
		"playshell debug --mem <channel-url>",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("mem output missing %q:\n%s", want, text)
		}
	}
}

func TestMemModeWithChannelURLShowsCacheServingWarmReload(t *testing.T) {
	runner := &fakeRunner{run: func(args []string) (string, error) {
		return "abc12345678\x1fVideo One\x1fnot_live\x1f60\x1f1000\n", nil
	}}
	metadata := &countingMetadata{fetch: func(url string) (string, string, error) {
		return "Enriched Title", "Some Channel", nil
	}}
	cache := source.NewCache(source.DefaultMaxEntries)
	channel := source.NewChannelStore(runner, metadata, cache, config.DefaultSettings())

	var out strings.Builder
	d := testDeps(runner, http.DefaultClient)
	d.Channel = channel
	d.Cache = cache

	channelURL := "https://www.youtube.com/@SomeChannel"
	if err := d.Run([]string{"--mem", channelURL}, &out); err != nil {
		t.Fatalf("Run(--mem url) error: %v\n%s", err, out.String())
	}
	text := out.String()
	for _, want := range []string{
		"== Go runtime memory: baseline ==",
		"== Loading channel (as the TUI does) ==",
		channelURL,
		"loaded 1 video in",
		"(cold)",
		"== Reloading the same channel (warm — titles cached) ==",
		"(warm)",
		"cold ",
		"s saved)",
		"cache entries",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("mem output missing %q:\n%s", want, text)
		}
	}
	if metadata.fetches != 1 {
		t.Errorf("metadata fetched %d times, want 1 (warm reload served from cache)", metadata.fetches)
	}
}

func TestMemModeChannelLoadFailure(t *testing.T) {
	runner := &fakeRunner{run: func(args []string) (string, error) {
		return "ERROR: channel not found\n", errors.New("yt-dlp failed (exit 1): ERROR: channel not found")
	}}
	var out strings.Builder
	d := testDeps(runner, http.DefaultClient)
	d.Channel = source.NewChannelStore(runner, &countingMetadata{}, source.NewCache(10), config.DefaultSettings())

	if err := d.Run([]string{"--mem", "https://www.youtube.com/@Missing"}, &out); err != nil {
		t.Fatalf("Run(--mem url) error: %v", err)
	}
	if !strings.Contains(out.String(), "channel load failed") {
		t.Errorf("output missing the channel-load-failed line:\n%s", out.String())
	}
}

func TestFlagParsing(t *testing.T) {
	cases := []struct {
		args []string
		want mode
		url  string
	}{
		{[]string{testVideoURL}, modeProbe, testVideoURL},
		{[]string{"--subs", testVideoURL}, modeSubs, testVideoURL},
		{[]string{"--play", testVideoURL}, modePlay, testVideoURL},
		{[]string{"--mem"}, modeMem, ""},
		{[]string{"--mem", "https://www.youtube.com/@SomeChannel"}, modeMem, "https://www.youtube.com/@SomeChannel"},
	}
	for _, c := range cases {
		gotMode, gotURL, err := parseArgs(c.args)
		if err != nil {
			t.Errorf("parseArgs(%v) error: %v", c.args, err)
			continue
		}
		if gotMode != c.want || gotURL != c.url {
			t.Errorf("parseArgs(%v) = (%v, %q), want (%v, %q)", c.args, gotMode, gotURL, c.want, c.url)
		}
	}
}

func TestFlagParsingUsageError(t *testing.T) {
	for _, args := range [][]string{{}, {"--subs"}, {"--play"}, {"--bogus"}} {
		if _, _, err := parseArgs(args); err == nil {
			t.Errorf("parseArgs(%v) error = nil, want usage error", args)
		}
	}
}
