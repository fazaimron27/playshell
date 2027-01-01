package player

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/fazaimron27/playshell/internal/config"
)

// TrackKind classifies a selected caption track: whether it was written by the
// uploader, machine-translated, or auto-generated from speech recognition.
// Mirrors playmark's {:manual, key} / {:translated, key} / {:auto, key} tags.
type TrackKind string

const (
	// TrackManual is an uploader-provided (manual) caption track.
	TrackManual TrackKind = "manual"
	// TrackTranslated is a machine translation — of an uploader track when the
	// key carries a {target}-{source} suffix, otherwise of the ASR transcript.
	TrackTranslated TrackKind = "translated"
	// TrackAuto is the video's own auto-generated (ASR) track in its spoken
	// language.
	TrackAuto TrackKind = "auto"
)

// Track is one selected caption track: its Kind plus the exact yt-dlp track
// key to pass to --sub-langs when downloading. The zero Track (empty Kind)
// means no track matched — a best-effort miss, never an error.
type Track struct {
	Kind TrackKind
	Key  string
}

// TrackFormat is one rendition entry in a track's format list. Selection only
// needs to know a track exists; the fields keep yt-dlp -J JSON decodable.
type TrackFormat struct {
	Ext string `json:"ext"`
}

// Chapter is one entry of the probe's top-level "chapters" array. The count is
// informational (Now Playing panel); playback does no chapter seeking.
type Chapter struct {
	Title     string  `json:"title"`
	StartTime float64 `json:"start_time"`
	EndTime   float64 `json:"end_time"`
}

// Probe is the decoded `yt-dlp -J` metadata probe that carries the caption
// tracks, the spoken language, and the chapters all at once. One probe feeds
// both Select and Chapters.
type Probe struct {
	// Subtitles holds the manual (uploader) tracks, keyed by language.
	Subtitles map[string][]TrackFormat `json:"subtitles"`
	// AutomaticCaptions holds the auto-generated tracks and their machine
	// translations (plain keys and {target}-{source} keys), keyed by language.
	AutomaticCaptions map[string][]TrackFormat `json:"automatic_captions"`
	// Language is the video's spoken language; empty means unknown.
	Language string `json:"language"`
	// Chapters is the video's chapter list, if any.
	Chapters []Chapter `json:"chapters"`
}

// Select picks the best caption track from a probe, given the preference
// chain. It is pure — no IO, no network — and deterministic despite Go's
// randomized map iteration order (candidates are ranked and sorted).
//
// The chain is language-first, quality-second:
//
//  1. a manual track in prefs.SubtitleDefault,
//  2. else a translation into prefs.SubtitleDefault,
//  3. else a manual track in prefs.SubtitleFallback (if set),
//  4. else a translation into prefs.SubtitleFallback,
//  5. else the auto-generated track in the video's spoken language.
//
// Tiers 2 and 4 are skipped when prefs.SubtitleTranslate is false. Language
// matching is by prefix, so "en" accepts "en", "en-US", or "en-orig". When
// several tracks satisfy a requested language, sourceRank prefers an uploader
// source in a language the user reads, then any uploader source, then an
// ASR-derived one; autoKind tags the winner.
//
// A miss returns the zero Track and a nil error: missing captions are
// best-effort, never an error.
func Select(probe Probe, prefs config.Settings) (Track, error) {
	spoken := probe.Language
	fallback := ""
	if prefs.SubtitleFallback != nil {
		fallback = *prefs.SubtitleFallback
	}

	if key := matchLang(probe.Subtitles, prefs.SubtitleDefault); key != "" {
		return Track{Kind: TrackManual, Key: key}, nil
	}
	if track, ok := requestedAuto(probe, prefs.SubtitleDefault, spoken, prefs.SubtitleTranslate); ok {
		return track, nil
	}
	if key := matchLang(probe.Subtitles, fallback); key != "" {
		return Track{Kind: TrackManual, Key: key}, nil
	}
	if track, ok := requestedAuto(probe, fallback, spoken, prefs.SubtitleTranslate); ok {
		return track, nil
	}
	if key := matchLang(probe.AutomaticCaptions, spoken); key != "" {
		return Track{Kind: TrackAuto, Key: key}, nil
	}
	return Track{}, nil
}

// Chapters counts the chapters in a probe result: 0 when the list is absent
// or empty.
func Chapters(probe Probe) int {
	return len(probe.Chapters)
}

// captionDirPrefix names the per-download temp directory Download creates.
const captionDirPrefix = "playshell-sub-"

// Cleanup deletes a downloaded caption file, and the per-download temp
// directory when the file lives in one we created. An empty path is a no-op.
func Cleanup(path string) error {
	if path == "" {
		return nil
	}
	err := os.Remove(path)
	dir := filepath.Dir(path)
	if filepath.Base(dir) != "" && strings.HasPrefix(filepath.Base(dir), captionDirPrefix) {
		// Remove the (now empty) temp dir too; a failure here is not the
		// file's cleanup failing.
		_ = os.Remove(dir)
	}
	return err
}

// captionRunner executes yt-dlp and returns its combined output, so the
// external command is injectable in tests.
type captionRunner interface {
	Run(ctx context.Context, args []string) (string, error)
}

// execCaptionRunner runs yt-dlp through os/exec, merging stderr into stdout
// the way playmark's System.cmd call does (stderr_to_stdout: true).
type execCaptionRunner struct{}

var _ captionRunner = execCaptionRunner{}

// Run executes `yt-dlp args...`. A non-zero exit is returned as an error
// naming the exit code and the trimmed output; a failure to start the binary
// is returned as-is.
func (execCaptionRunner) Run(ctx context.Context, args []string) (string, error) {
	out, err := exec.CommandContext(ctx, "yt-dlp", args...).CombinedOutput()
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return string(out), fmt.Errorf("yt-dlp failed (exit %d): %s", exitErr.ExitCode(), strings.TrimSpace(string(out)))
		}
		return string(out), err
	}
	return string(out), nil
}

// Captions owns the caption subsystem's IO side: the yt-dlp client, the
// socket timeout, and the runner. Selection (Select) and chapter counting
// (Chapters) are pure package-level functions.
type Captions struct {
	runner        captionRunner
	socketTimeout int
}

// NewCaptions builds the caption subsystem. runner nil falls back to
// execCaptionRunner; a zero SocketTimeout falls back to the built-in default
// of 30 seconds, mirroring the read-site-defaults convention.
func NewCaptions(runner captionRunner, s config.Settings) *Captions {
	if runner == nil {
		runner = execCaptionRunner{}
	}
	timeout := s.SocketTimeout
	if timeout <= 0 {
		timeout = 30
	}
	return &Captions{runner: runner, socketTimeout: timeout}
}

// Probe runs the metadata probe (`yt-dlp -J` with --write-auto-subs
// --skip-download) and decodes it. --write-auto-subs is load-bearing even on
// a probe that downloads nothing: yt-dlp gates the {target}-{source}
// translation keys behind it, so without the flag a video whose only tracks
// are uploader-provided reports a nearly empty automatic_captions map.
func (c *Captions) Probe(ctx context.Context, url string) (Probe, error) {
	args := []string{
		"--socket-timeout", strconv.Itoa(c.socketTimeout),
		"--extractor-args", "youtube:player_client=" + subtitleClient,
		"--write-auto-subs",
		"--skip-download",
		"-J",
		url,
	}
	out, err := c.runner.Run(ctx, args)
	if err != nil {
		return Probe{}, fmt.Errorf("caption probe failed: %w", err)
	}
	var probe Probe
	if err := json.Unmarshal([]byte(out), &probe); err != nil {
		return Probe{}, fmt.Errorf("caption probe returned invalid JSON: %w", err)
	}
	return probe, nil
}

// Download fetches exactly the given track through yt-dlp (not a plain HTTP
// GET — YouTube fingerprints /api/timedtext and answers 429 to plain clients,
// while yt-dlp succeeds via impersonation) and returns the path to the
// written .vtt sidecar. The caller owns the file and should pass it to
// Cleanup when playback ends.
//
// Manual tracks download with --write-subs; translated and auto tracks with
// --write-auto-subs (YouTube serves translations as ordinary
// automatic_captions entries, so they need no special flag). A failure is
// returned as an error — callers treat captions as best-effort and play on
// without them.
func (c *Captions) Download(ctx context.Context, url string, track Track) (string, error) {
	dir, err := os.MkdirTemp("", captionDirPrefix)
	if err != nil {
		return "", fmt.Errorf("caption download failed: %w", err)
	}
	base := filepath.Join(dir, "sub")

	writeFlag := "--write-auto-subs"
	if track.Kind == TrackManual {
		writeFlag = "--write-subs"
	}
	args := []string{
		"--socket-timeout", strconv.Itoa(c.socketTimeout),
		"--extractor-args", "youtube:player_client=" + subtitleClient,
		writeFlag,
		"--sub-langs", track.Key,
		"--sub-format", "vtt",
		"--skip-download",
		"-o", base,
		url,
	}

	if _, err := c.runner.Run(ctx, args); err != nil {
		return "", fmt.Errorf("caption download failed: %w", err)
	}

	// yt-dlp appends ".<lang>.vtt" to the template; match whatever file it
	// actually produced (the tag can differ from what we asked for, e.g. "en"
	// vs "en-US").
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", fmt.Errorf("caption download failed: %w", err)
	}
	for _, entry := range entries {
		name := entry.Name()
		if strings.HasPrefix(name, filepath.Base(base)) && strings.HasSuffix(name, ".vtt") {
			return filepath.Join(dir, name), nil
		}
	}
	return "", fmt.Errorf("caption download failed: yt-dlp wrote no .vtt file")
}

// --- selection internals --------------------------------------------------

// requestedAuto finds the best auto-track match in a requested language,
// which YouTube may only be able to serve as a machine translation. Gated on
// translate: with it off the tier yields nothing and selection falls through
// to the spoken-language track.
func requestedAuto(probe Probe, lang, spoken string, translate bool) (Track, bool) {
	if !translate {
		return Track{}, false
	}
	key := bestTrack(probe.AutomaticCaptions, probe.Subtitles, lang, spoken)
	if key == "" {
		return Track{}, false
	}
	return Track{Kind: autoKind(key, probe.Subtitles, spoken), Key: key}, true
}

// bestTrack returns the best track key in auto for the requested lang:
// candidates ranked by source rank, ties broken alphabetically (the order
// matchLang would have used), so a single-candidate language behaves exactly
// as before.
func bestTrack(auto, manual map[string][]TrackFormat, lang, spoken string) string {
	var candidates []string
	for key := range auto {
		if langMatches(key, lang) {
			candidates = append(candidates, key)
		}
	}
	sort.Slice(candidates, func(i, j int) bool {
		ri := sourceRank(candidates[i], manual, spoken)
		rj := sourceRank(candidates[j], manual, spoken)
		if ri != rj {
			return ri < rj
		}
		return candidates[i] < candidates[j]
	})
	if len(candidates) == 0 {
		return ""
	}
	return candidates[0]
}

// sourceRank says how much we trust a translation's source, lower being
// better. The source is the -suffix of a {target}-{source} key; a plain key
// has no suffix and is ASR-derived:
//
//  0. an uploader track in a language the user reads — they can sanity-check
//     a line that comes out strange, and a human rendering is a better input
//     to machine translation than a speech-recognition guess.
//  1. any other uploader track (still human-made, just not one they read).
//  2. no identifiable manual source: ASR-derived, two lossy passes.
//
// "-orig" is yt-dlp's own marker for an original-language ASR track, not a
// source language, so it never counts as manual.
func sourceRank(key string, manual map[string][]TrackFormat, spoken string) int {
	source := sourceOf(key)
	if source == "" {
		return 2
	}
	if manualSource(manual, source) {
		// A manual source the user reads outranks one they don't. spoken stands
		// in for "the language they'd have gotten anyway" — preferring a
		// different source is what makes id-en beat id-ko on a Korean video
		// with English subs.
		if langMatches(source, spoken) {
			return 1
		}
		return 0
	}
	return 2
}

// sourceOf extracts the source suffix of a {target}-{source} key, or "" when
// the key is plain (ASR-derived) or carries yt-dlp's "-orig" marker.
func sourceOf(key string) string {
	i := strings.Index(key, "-")
	if i < 0 {
		return ""
	}
	source := key[i+1:]
	if source == "" || source == "orig" {
		return ""
	}
	return source
}

// manualSource reports whether any manual track's key matches source.
func manualSource(manual map[string][]TrackFormat, source string) bool {
	for key := range manual {
		if langMatches(key, source) {
			return true
		}
	}
	return false
}

// autoKind classifies a matched auto track as a translation or the video's
// own ASR transcript.
//
// A {target}-{source} key whose source is a real uploader track is always a
// translation, however its target compares to the spoken language — without
// this clause "en-ko" ("English from Korean") on an English-spoken video
// would match the en- prefix and be mislabelled native. Everything else is
// judged by language: same as spoken means the native ASR track, differing
// (or unknown) means we can't call it native, so it reports as translated.
// Regional variants keep working — "en-US" has no matching source track, so
// it falls through to the language comparison and stays auto.
func autoKind(key string, manual map[string][]TrackFormat, spoken string) TrackKind {
	if source := sourceOf(key); source != "" && manualSource(manual, source) {
		return TrackTranslated
	}
	if langMatches(key, spoken) {
		return TrackAuto
	}
	return TrackTranslated
}

// matchLang returns the first track key in tracks whose language matches lang
// by prefix (keys sorted for determinism), or "" when none does. An empty lang
// (no default, no fallback, or unknown spoken language) matches nothing.
func matchLang(tracks map[string][]TrackFormat, lang string) string {
	if lang == "" {
		return ""
	}
	keys := make([]string, 0, len(tracks))
	for key := range tracks {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		if langMatches(key, lang) {
			return key
		}
	}
	return ""
}

// langMatches is prefix language matching, shared by matchLang and autoKind
// so a track key is compared to a requested language and to the spoken
// language the same way: "en" accepts "en", "en-US", "en-orig".
func langMatches(key, lang string) bool {
	if lang == "" {
		return false
	}
	return key == lang || strings.HasPrefix(key, lang+"-")
}
