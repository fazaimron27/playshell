package player

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/fazaimron27/playshell/internal/config"
)

// fakeCaptionRunner captures the yt-dlp args and returns a canned output, so
// the external command is exercised without a real yt-dlp binary.
type fakeCaptionRunner struct {
	output   string
	err      error
	lastArgs []string
	// onCreate, when set, runs after Run sees the args — Download tests use it
	// to simulate yt-dlp writing the .vtt file next to the -o template.
	onCreate func(args []string)
}

var _ captionRunner = (*fakeCaptionRunner)(nil)

func (f *fakeCaptionRunner) Run(_ context.Context, args []string) (string, error) {
	f.lastArgs = args
	if f.onCreate != nil {
		f.onCreate(args)
	}
	return f.output, f.err
}

// strPtr is a small helper for the *string fallback field.
func strPtr(s string) *string { return &s }

func TestSelectManualDefaultBeatsAuto(t *testing.T) {
	probe := Probe{
		Subtitles:         map[string][]TrackFormat{"en": nil},
		AutomaticCaptions: map[string][]TrackFormat{"ko": nil},
		Language:          "ko",
	}
	prefs := config.DefaultSettings() // default "en", no fallback, translate on

	got, err := Select(probe, prefs)
	if err != nil {
		t.Fatalf("Select returned error: %v", err)
	}
	if got.Kind != TrackManual || got.Key != "en" {
		t.Errorf("Select = %+v, want {manual en}", got)
	}
}

func TestSelectTranslationIntoDefaultBeatsManualFallback(t *testing.T) {
	// Only a manual "ko" track and an auto translation into "en": the
	// translation into the first-choice language wins over leaving the user
	// with the manual fallback-language track.
	probe := Probe{
		Subtitles:         map[string][]TrackFormat{"ko": nil},
		AutomaticCaptions: map[string][]TrackFormat{"en": nil},
		Language:          "ko",
	}
	prefs := config.DefaultSettings()

	got, err := Select(probe, prefs)
	if err != nil {
		t.Fatalf("Select returned error: %v", err)
	}
	if got.Kind != TrackTranslated || got.Key != "en" {
		t.Errorf("Select = %+v, want {translated en}", got)
	}
}

func TestSelectManualFallbackBeatsTranslationFallback(t *testing.T) {
	// default "en" matches nothing; fallback "ko" has a manual track, and a
	// translation into "ko" also exists — the manual track (tier 3) outranks
	// the translation (tier 4).
	probe := Probe{
		Subtitles:         map[string][]TrackFormat{"ko": nil},
		AutomaticCaptions: map[string][]TrackFormat{"ko-fr": nil},
		Language:          "fr",
	}
	prefs := config.DefaultSettings()
	prefs.SubtitleFallback = strPtr("ko")

	got, err := Select(probe, prefs)
	if err != nil {
		t.Fatalf("Select returned error: %v", err)
	}
	if got.Kind != TrackManual || got.Key != "ko" {
		t.Errorf("Select = %+v, want {manual ko}", got)
	}
}

func TestSelectTranslateFalseSkipsTranslationTiers(t *testing.T) {
	probe := Probe{
		Subtitles:         map[string][]TrackFormat{},
		AutomaticCaptions: map[string][]TrackFormat{"en": nil, "ko": nil},
		Language:          "ko",
	}
	prefs := config.DefaultSettings()
	prefs.SubtitleTranslate = false

	got, err := Select(probe, prefs)
	if err != nil {
		t.Fatalf("Select returned error: %v", err)
	}
	// Tiers 2 and 4 are skipped, so the spoken-language auto track (tier 5)
	// wins instead of the translation into the default language.
	if got.Kind != TrackAuto || got.Key != "ko" {
		t.Errorf("Select = %+v, want {auto ko}", got)
	}
}

func TestSelectTranslateTrueUsesTranslationTier(t *testing.T) {
	probe := Probe{
		Subtitles:         map[string][]TrackFormat{},
		AutomaticCaptions: map[string][]TrackFormat{"en": nil, "ko": nil},
		Language:          "ko",
	}
	prefs := config.DefaultSettings()

	got, err := Select(probe, prefs)
	if err != nil {
		t.Fatalf("Select returned error: %v", err)
	}
	if got.Kind != TrackTranslated || got.Key != "en" {
		t.Errorf("Select = %+v, want {translated en}", got)
	}
}

func TestSelectNoTracksIsNoError(t *testing.T) {
	got, err := Select(Probe{}, config.DefaultSettings())
	if err != nil {
		t.Fatalf("Select with no tracks returned error: %v", err)
	}
	if got.Kind != "" || got.Key != "" {
		t.Errorf("Select = %+v, want zero Track (no captions, not an error)", got)
	}
}

func TestSelectIsDeterministicAcrossMapOrder(t *testing.T) {
	// Select is pure: repeated calls over the same input must return the same
	// track despite Go's randomized map iteration order.
	probe := Probe{
		Subtitles: map[string][]TrackFormat{
			"en": nil, "de": nil, "fr": nil,
		},
		AutomaticCaptions: map[string][]TrackFormat{
			"en": nil, "en-de": nil, "en-fr": nil, "de": nil, "fr": nil,
		},
		Language: "de",
	}
	prefs := config.DefaultSettings()
	prefs.SubtitleFallback = strPtr("fr")

	want, err := Select(probe, prefs)
	if err != nil {
		t.Fatalf("Select returned error: %v", err)
	}
	for i := 0; i < 50; i++ {
		got, err := Select(probe, prefs)
		if err != nil {
			t.Fatalf("Select returned error on call %d: %v", i, err)
		}
		if got != want {
			t.Fatalf("call %d: Select = %+v, want %+v (non-deterministic)", i, got, want)
		}
	}
}

func TestSelectSourceRankPrefersManualSource(t *testing.T) {
	// Two ASR-derived and one manual-source translation into "en" are all
	// candidates; the one whose -suffix names a real manual track wins.
	probe := Probe{
		Subtitles:         map[string][]TrackFormat{"ab": nil},
		AutomaticCaptions: map[string][]TrackFormat{"en": nil, "en-ab": nil, "en-zz": nil},
		Language:          "ko",
	}
	prefs := config.DefaultSettings()

	got, err := Select(probe, prefs)
	if err != nil {
		t.Fatalf("Select returned error: %v", err)
	}
	if got.Key != "en-ab" || got.Kind != TrackTranslated {
		t.Errorf("Select = %+v, want {translated en-ab} (manual source outranks ASR)", got)
	}
}

func TestSelectSourceRankPrefersSpokenLanguageSource(t *testing.T) {
	// On a Korean video with Korean uploader subs, the translation sourced
	// from the spoken language beats one sourced from a language with no
	// manual track.
	probe := Probe{
		Subtitles:         map[string][]TrackFormat{"ko": nil},
		AutomaticCaptions: map[string][]TrackFormat{"en-ko": nil, "en-en": nil},
		Language:          "ko",
	}
	prefs := config.DefaultSettings()

	got, err := Select(probe, prefs)
	if err != nil {
		t.Fatalf("Select returned error: %v", err)
	}
	if got.Key != "en-ko" {
		t.Errorf("Select = %+v, want key en-ko (source in the spoken language ranks higher)", got)
	}
}

func TestSelectAutoKind(t *testing.T) {
	tests := []struct {
		name     string
		probe    Probe
		wantKind TrackKind
		wantKey  string
	}{
		{
			name:     "regional variant of spoken language stays auto",
			probe:    Probe{AutomaticCaptions: map[string][]TrackFormat{"en-US": nil}, Language: "en"},
			wantKind: TrackAuto,
			wantKey:  "en-US",
		},
		{
			name: "manual-suffix key is translated even when target is spoken",
			probe: Probe{
				Subtitles:         map[string][]TrackFormat{"ko": nil},
				AutomaticCaptions: map[string][]TrackFormat{"en-ko": nil},
				Language:          "en",
			},
			wantKind: TrackTranslated,
			wantKey:  "en-ko",
		},
		{
			name:     "unknown spoken language reports translated",
			probe:    Probe{AutomaticCaptions: map[string][]TrackFormat{"en": nil}, Language: ""},
			wantKind: TrackTranslated,
			wantKey:  "en",
		},
		{
			name:     "spoken-language auto track is native",
			probe:    Probe{AutomaticCaptions: map[string][]TrackFormat{"ko": nil}, Language: "ko"},
			wantKind: TrackAuto,
			wantKey:  "ko",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Select(tt.probe, config.DefaultSettings())
			if err != nil {
				t.Fatalf("Select returned error: %v", err)
			}
			if got.Kind != tt.wantKind || got.Key != tt.wantKey {
				t.Errorf("Select = %+v, want {%s %s}", got, tt.wantKind, tt.wantKey)
			}
		})
	}
}

func TestSelectPrefixLanguageMatching(t *testing.T) {
	// "en" accepts "en", "en-US", and "en-orig" — YouTube's exact key varies.
	for _, key := range []string{"en", "en-US", "en-orig"} {
		probe := Probe{Subtitles: map[string][]TrackFormat{key: nil}}
		got, err := Select(probe, config.DefaultSettings())
		if err != nil {
			t.Fatalf("Select returned error: %v", err)
		}
		if got.Kind != TrackManual || got.Key != key {
			t.Errorf("Select with manual %q = %+v, want {manual %s}", key, got, key)
		}
	}
}

func TestChapters(t *testing.T) {
	probe := Probe{
		Chapters: []Chapter{
			{Title: "Intro", StartTime: 0, EndTime: 30},
			{Title: "Body", StartTime: 30, EndTime: 300},
			{Title: "Outro", StartTime: 300, EndTime: 330},
		},
	}
	if got := Chapters(probe); got != 3 {
		t.Errorf("Chapters = %d, want 3", got)
	}
	if got := Chapters(Probe{}); got != 0 {
		t.Errorf("Chapters(empty) = %d, want 0", got)
	}
}

func TestDownloadArgsAndResult(t *testing.T) {
	for _, track := range []Track{
		{Kind: TrackManual, Key: "en"},
		{Kind: TrackTranslated, Key: "en"},
		{Kind: TrackAuto, Key: "ko"},
	} {
		t.Run(string(track.Kind), func(t *testing.T) {
			runner := &fakeCaptionRunner{
				onCreate: func(args []string) {
					// Simulate yt-dlp appending ".<lang>.vtt" to the -o template.
					base := argValue(args, "-o")
					if base == "" {
						return
					}
					_ = os.WriteFile(base+".en.vtt", []byte("WEBVTT\n"), 0o644)
				},
			}
			c := NewCaptions(runner, config.DefaultSettings())

			path, err := c.Download(context.Background(), "https://youtu.be/x", track)
			if err != nil {
				t.Fatalf("Download returned error: %v", err)
			}
			if filepath.Base(path) != "sub.en.vtt" {
				t.Errorf("Download path = %q, want the written <template>.en.vtt", path)
			}
			if _, err := os.Stat(path); err != nil {
				t.Errorf("Download returned a path that does not exist: %v", err)
			}

			args := runner.lastArgs
			wantFlags := []string{
				"--socket-timeout", "30",
				"--extractor-args", "youtube:player_client=" + subtitleClient,
				"--sub-langs", track.Key,
				"--sub-format", "vtt",
				"--skip-download",
			}
			for i := 0; i+1 < len(wantFlags); i += 2 {
				if argValue(args, wantFlags[i]) != wantFlags[i+1] {
					t.Errorf("Download args %v missing %s %s", args, wantFlags[i], wantFlags[i+1])
				}
			}
			wantWriteFlag := "--write-auto-subs"
			if track.Kind == TrackManual {
				wantWriteFlag = "--write-subs"
			}
			if !containsArg(args, wantWriteFlag) {
				t.Errorf("Download args %v missing %s", args, wantWriteFlag)
			}
			if args[len(args)-1] != "https://youtu.be/x" {
				t.Errorf("Download args %v do not end with the url", args)
			}
		})
	}
}

func TestDownloadRunnerError(t *testing.T) {
	runner := &fakeCaptionRunner{err: fmt.Errorf("yt-dlp failed (exit 1): boom")}
	c := NewCaptions(runner, config.DefaultSettings())

	_, err := c.Download(context.Background(), "https://youtu.be/x", Track{Kind: TrackAuto, Key: "en"})
	if err == nil {
		t.Fatal("Download with a failing runner returned no error")
	}
}

func TestDownloadNoFileWritten(t *testing.T) {
	// Runner succeeds but writes nothing — best-effort means an error, not a
	// bogus path.
	runner := &fakeCaptionRunner{}
	c := NewCaptions(runner, config.DefaultSettings())

	_, err := c.Download(context.Background(), "https://youtu.be/x", Track{Kind: TrackAuto, Key: "en"})
	if err == nil {
		t.Fatal("Download with no file written returned no error")
	}
}

func TestProbe(t *testing.T) {
	runner := &fakeCaptionRunner{
		output: `{"language":"ko","subtitles":{"en":[{"ext":"vtt"}]},"automatic_captions":{"en":[{"ext":"vtt"}],"en-ko":[{"ext":"vtt"}]},"chapters":[{"title":"Intro","start_time":0,"end_time":30}]}`,
	}
	c := NewCaptions(runner, config.DefaultSettings())

	probe, err := c.Probe(context.Background(), "https://youtu.be/x")
	if err != nil {
		t.Fatalf("Probe returned error: %v", err)
	}
	if probe.Language != "ko" {
		t.Errorf("Probe.Language = %q, want ko", probe.Language)
	}
	if _, ok := probe.Subtitles["en"]; !ok {
		t.Errorf("Probe.Subtitles missing en: %v", probe.Subtitles)
	}
	if _, ok := probe.AutomaticCaptions["en-ko"]; !ok {
		t.Errorf("Probe.AutomaticCaptions missing en-ko: %v", probe.AutomaticCaptions)
	}
	if got := Chapters(probe); got != 1 {
		t.Errorf("Chapters(probe) = %d, want 1", got)
	}

	args := runner.lastArgs
	for _, want := range []string{"--write-auto-subs", "--skip-download", "-J"} {
		if !containsArg(args, want) {
			t.Errorf("Probe args %v missing %s", args, want)
		}
	}
	if argValue(args, "--extractor-args") != "youtube:player_client="+subtitleClient {
		t.Errorf("Probe args %v missing the subtitle client extractor arg", args)
	}
	if args[len(args)-1] != "https://youtu.be/x" {
		t.Errorf("Probe args %v do not end with the url", args)
	}
}

func TestCleanup(t *testing.T) {
	path := filepath.Join(t.TempDir(), "subs.en.vtt")
	if err := os.WriteFile(path, []byte("WEBVTT\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Cleanup(path); err != nil {
		t.Fatalf("Cleanup returned error: %v", err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("Cleanup left the file: %v", err)
	}
	// Empty path is a no-op, never an error.
	if err := Cleanup(""); err != nil {
		t.Errorf("Cleanup(\"\") = %v, want nil", err)
	}
}

func TestDownloadCleanupRemovesTempDir(t *testing.T) {
	runner := &fakeCaptionRunner{
		onCreate: func(args []string) {
			base := argValue(args, "-o")
			if base == "" {
				return
			}
			_ = os.WriteFile(base+".en.vtt", []byte("WEBVTT\n"), 0o644)
		},
	}
	c := NewCaptions(runner, config.DefaultSettings())

	path, err := c.Download(context.Background(), "https://youtu.be/x", Track{Kind: TrackManual, Key: "en"})
	if err != nil {
		t.Fatalf("Download returned error: %v", err)
	}
	dir := filepath.Dir(path)
	if !filepath.IsAbs(dir) {
		t.Fatalf("Download path %q has no absolute dir", path)
	}
	if err := Cleanup(path); err != nil {
		t.Fatalf("Cleanup returned error: %v", err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("Cleanup left the file: %v", err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Errorf("Cleanup left the temp directory %s: %v", dir, err)
	}
}

// argValue returns the value following flag in args, or "" when absent.
func argValue(args []string, flag string) string {
	for i, a := range args {
		if a == flag && i+1 < len(args) {
			return args[i+1]
		}
	}
	return ""
}

func containsArg(args []string, flag string) bool {
	for _, a := range args {
		if a == flag {
			return true
		}
	}
	return false
}
