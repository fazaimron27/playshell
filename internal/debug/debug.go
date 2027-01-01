// Package debug implements the `playshell debug` diagnostic subcommand, the
// Go port of playmark's Mix.Tasks.Playmark.Debug. It diagnoses playback for a
// single YouTube URL outside the TUI: probe mode tests each yt-dlp player
// client (checking HLS segments, not just the playlist URL), --subs diagnoses
// captions, --play runs the real VLC command with timestamped logs, and --mem
// reports the Go runtime's memory footprint and the title cache's behaviour.
package debug

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/fazaimron27/playshell/internal/config"
	"github.com/fazaimron27/playshell/internal/player"
	"github.com/fazaimron27/playshell/internal/source"
)

// Runner executes yt-dlp and returns its combined output, so the external
// command is injectable in tests.
type Runner = source.Runner

// ErrStatus stands in for a transport-level failure (no HTTP status).
const ErrStatus = -1

// segmentSample is how many playlist segments to actually fetch. Three is
// enough to show whether failures are isolated or total, without pulling many
// megabytes per client.
const segmentSample = 3

// vlcUserAgent is what VLC sends when it opens an HTTP stream.
const vlcUserAgent = "VLC/3.0.23 LibVLC/3.0.23"

// requestTimeout bounds each diagnostic HTTP request (playmark's
// receive_timeout: 20_000).
const requestTimeout = 20 * time.Second

// probeClients are the yt-dlp YouTube "player client" strategies probe mode
// tries. Each ships differently-signed URLs; some reject non-matching HTTP
// clients like VLC. The first is the default (no override).
var probeClients = []string{"default", "web", "web_safari", "mweb", "ios", "android", "tv"}

// ProbeResult is one URL's probe outcome: the HTTP status (or ErrStatus) and,
// for an HLS playlist, the statuses of the sampled segments (nil for a URL
// that is not a playlist).
type ProbeResult struct {
	Status   int
	Segments []int
}

// LaunchFunc runs an external player with args, streaming each output line to
// onLine, and returns the process exit code. Injected in tests so --play never
// spawns a real player.
type LaunchFunc func(ctx context.Context, name string, args []string, onLine func(line string)) (int, error)

// Debug holds the dependencies one diagnostic run needs. Every external
// boundary is a field so tests can swap it: Runner (yt-dlp), HTTP (stream
// probing), Captions (caption probe/download), Channel (channel listing) and
// Launch (VLC).
type Debug struct {
	Settings config.Settings
	Runner   Runner
	HTTP     *http.Client
	Captions *player.Captions
	Channel  source.ChannelStore
	Cache    *source.Cache
	Launch   LaunchFunc
}

// mode is which diagnostic Run dispatches to.
type mode int

const (
	modeProbe mode = iota
	modeSubs
	modePlay
	modeMem
)

// usage is the error text for a malformed command line, mirroring playmark's
// Mix.shell().error("Usage: mix playmark.debug ...").
const usage = "Usage: playshell debug [--play | --subs | --mem] [<youtube-url>]"

// Run loads the user configuration from config.DefaultPath() and runs the
// debug subcommand with args, writing its report to stdout.
func Run(args []string, stdout io.Writer) error {
	settings, err := config.Load(config.DefaultPath())
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}
	return RunWithSettings(settings, args, stdout)
}

// RunWithSettings runs the debug subcommand with already-loaded settings,
// writing its report to stdout. It lets a caller that loaded config for the
// system check reuse it instead of reading the file twice.
func RunWithSettings(settings config.Settings, args []string, stdout io.Writer) error {
	return New(settings).Run(args, stdout)
}

// New builds a Debug wired to the real yt-dlp runner, HTTP client, caption
// subsystem and channel source for settings.
func New(settings config.Settings) *Debug {
	cache := source.NewCache(source.DefaultMaxEntries)
	return &Debug{
		Settings: settings,
		Runner:   source.ExecRunner{},
		HTTP:     http.DefaultClient,
		Captions: player.NewCaptions(nil, settings),
		Channel:  source.NewChannelStore(nil, nil, cache, settings),
		Cache:    cache,
		Launch:   launchProcess,
	}
}

// Run parses args and dispatches to the requested diagnostic mode, writing
// its report to stdout. A malformed command line returns an error.
func (d *Debug) Run(args []string, stdout io.Writer) error {
	m, url, err := parseArgs(args)
	if err != nil {
		return err
	}
	ctx := context.Background()
	switch m {
	case modePlay:
		return d.playMode(ctx, url, stdout)
	case modeMem:
		return d.memMode(ctx, url, stdout)
	case modeSubs:
		return d.subsMode(ctx, url, stdout)
	default:
		return d.probeMode(ctx, url, stdout)
	}
}

// parseArgs turns the debug arguments into a mode and an optional URL,
// mirroring playmark's argv clauses: --play/--subs require a URL, --mem takes
// an optional one, and a bare URL selects probe mode.
func parseArgs(args []string) (mode, string, error) {
	if len(args) == 0 {
		return 0, "", errors.New(usage)
	}
	switch args[0] {
	case "--play":
		if len(args) < 2 || args[1] == "" || strings.HasPrefix(args[1], "--") {
			return 0, "", errors.New(usage)
		}
		return modePlay, args[1], nil
	case "--subs":
		if len(args) < 2 || args[1] == "" || strings.HasPrefix(args[1], "--") {
			return 0, "", errors.New(usage)
		}
		return modeSubs, args[1], nil
	case "--mem":
		if len(args) >= 2 {
			return modeMem, args[1], nil
		}
		return modeMem, "", nil
	default:
		if strings.HasPrefix(args[0], "--") {
			return 0, "", errors.New(usage)
		}
		return modeProbe, args[0], nil
	}
}

func (d *Debug) httpClient() *http.Client {
	if d.HTTP == nil {
		return http.DefaultClient
	}
	return d.HTTP
}

// --- probe mode -----------------------------------------------------------

// clientLabel is the display name for a player client in probe mode output.
func clientLabel(client string) string {
	if client == "default" {
		return "default (no override)"
	}
	return client
}

// clientArgs is the yt-dlp flag pair selecting a player client. The default
// strategy deliberately passes no extractor-args override.
func clientArgs(client string) []string {
	if client == "default" {
		return nil
	}
	return []string{"--extractor-args", "youtube:player_client=" + client}
}

// probeMode tries every player-client strategy and reports a verdict per
// client, then names the working strategy (or the best partial one).
func (d *Debug) probeMode(ctx context.Context, url string, w io.Writer) error {
	fmt.Fprintln(w, "== Executables ==")
	for _, exe := range []string{"yt-dlp", "vlc"} {
		path, err := exec.LookPath(exe)
		if err != nil {
			path = "NOT FOUND"
		}
		fmt.Fprintf(w, "  %s: %s\n", exe, path)
	}

	fmt.Fprintln(w, "\n== Testing yt-dlp player-client strategies ==")
	fmt.Fprintf(w, "  format: %s\n", player.Format(d.Settings.MaxHeight))
	fmt.Fprintln(w, "  probing each URL as VLC would (ranged GET, VLC User-Agent)")
	fmt.Fprintf(w, "  HLS playlists also get their first %d segments fetched,\n", segmentSample)
	fmt.Fprint(w, "  because a playlist can serve fine while its segments 403\n\n")

	results := make([]clientResult, 0, len(probeClients))
	for _, client := range probeClients {
		label := clientLabel(client)
		results = append(results, clientResult{label: label, verdict: d.testClient(ctx, client, url, w)})
	}

	fmt.Fprintln(w, "\n== Summary ==")
	for _, r := range results {
		fmt.Fprintf(w, "  %-24s %s\n", r.label, r.verdict)
	}

	d.reportStrategy(results, w)
	return nil
}

// testClient resolves the streams for one player client and probes each URL,
// returning the one-line verdict for the summary.
func (d *Debug) testClient(ctx context.Context, client, url string, w io.Writer) string {
	label := clientLabel(client)
	fmt.Fprintf(w, "-- %s --\n", label)

	args := append([]string{}, clientArgs(client)...)
	args = append(args, "-f", player.Format(d.Settings.MaxHeight), "-g", url)
	fmt.Fprintf(w, "  $ yt-dlp %s\n", strings.Join(args, " "))

	out, err := d.Runner.Run(ctx, args)
	if err != nil {
		code := exitCode(err)
		if code == "" {
			fmt.Fprintf(w, "  yt-dlp failed: %v\n\n", err)
			return "yt-dlp failed"
		}
		detail := "see output"
		if first := firstErrorLine(out); first != "" {
			detail = first
		} else if first := firstErrorLine(stripRunnerPrefix(err.Error())); first != "" {
			detail = first
		}
		fmt.Fprintf(w, "  yt-dlp failed (exit %s): %s\n\n", code, detail)
		return "yt-dlp exit " + code
	}

	urls := parseStreamLines(out)
	if len(urls) == 0 {
		fmt.Fprint(w, "  no URLs resolved\n\n")
		return "no URLs"
	}

	probes := make([]ProbeResult, 0, len(urls))
	for _, streamURL := range urls {
		probes = append(probes, d.probeURL(ctx, streamURL, w))
	}
	v := verdict(probes)
	fmt.Fprintf(w, "  verdict: %s\n\n", v)
	return v
}

// clientResult is one strategy's outcome in probe mode's summary.
type clientResult struct {
	label   string
	verdict string
}

// reportStrategy names the first OK strategy, or else the first PARTIAL one
// with the player-difference hint, or says no strategy worked.
func (d *Debug) reportStrategy(results []clientResult, w io.Writer) {
	for _, r := range results {
		if strings.HasPrefix(r.verdict, "OK") {
			fmt.Fprintf(w, "\n  -> Working strategy: %s\n", r.label)
			return
		}
	}
	for _, r := range results {
		if strings.HasPrefix(r.verdict, "PARTIAL") {
			fmt.Fprintf(w, "\n  -> Best available: %s — %s\n", r.label, r.verdict)
			fmt.Fprintln(w, "    Some segments failed. ffmpeg retries and skips these, so mpv usually")
			fmt.Fprintln(w, "    plays anyway; VLC's adaptive demuxer can drop the whole input. If")
			fmt.Fprintln(w, "    playback dies immediately, try `player = mpv` in config.env.")
			return
		}
	}
	fmt.Fprintln(w, "\n  -> No strategy produced fetchable streams. Paste this output back.")
}

// parseStreamLines extracts the playable stream URLs from yt-dlp -g output,
// in order, dropping non-URL chatter (warnings, blank lines).
func parseStreamLines(output string) []string {
	var urls []string
	for _, raw := range strings.Split(output, "\n") {
		line := strings.TrimSpace(raw)
		if strings.HasPrefix(line, "http") {
			urls = append(urls, line)
		}
	}
	return urls
}

// probeURL probes a stream URL the way VLC does: a ranged GET with VLC's
// User-Agent, following redirects. When the URL turns out to be an HLS
// playlist (status 2xx and a #EXTM3U body), the playlist is read and its
// first segmentSample segments are fetched whole and in order.
//
// A transport-level failure yields Status: ErrStatus. An HTTP error status is
// still a completed probe and carries that status.
func (d *Debug) probeURL(ctx context.Context, url string, w io.Writer) ProbeResult {
	label := truncate(url, 70)

	status, _, err := d.request(ctx, url, "bytes=0-1")
	if err != nil {
		fmt.Fprintf(w, "    [ERR] %s... (%v)\n", label, err)
		return ProbeResult{Status: ErrStatus}
	}
	fmt.Fprintf(w, "    [%d] %s...\n", status, label)

	result := ProbeResult{Status: status}
	if !okStatus(status) {
		return result
	}

	body, ok := d.fetchBody(ctx, url)
	if !ok || !hlsManifest(body) {
		return result
	}

	segments := parseHlsSegments(body)
	sample := segments
	if len(sample) > segmentSample {
		sample = sample[:segmentSample]
	}
	fmt.Fprintf(w, "    HLS playlist: %d segments, fetching %d (a sample, not a full playback)\n", len(segments), len(sample))

	result.Segments = make([]int, 0, len(sample))
	for i, segment := range sample {
		result.Segments = append(result.Segments, d.probeSegment(ctx, segment, i, w))
	}
	return result
}

// probeSegment fetches one HLS segment whole, the way a player reads it, and
// reports its status.
func (d *Debug) probeSegment(ctx context.Context, url string, index int, w io.Writer) int {
	status, body, err := d.request(ctx, url, "")
	if err != nil {
		fmt.Fprintf(w, "      seg %d: [ERR] (%v)\n", index, err)
		return ErrStatus
	}
	fmt.Fprintf(w, "      seg %d: [%d] %s\n", index, status, kb(len(body)))
	return status
}

// request performs one GET with VLC's User-Agent and an optional Range header.
// It always returns the status/body or an error — one shape, so callers can't
// miss a clause.
//
// A ranged probe only needs the status and never the bytes, so its body is
// capped at probeReadLimit: if a server ignores Range and streams the whole
// media file, the probe still returns promptly instead of pulling it all into
// memory. An unranged request (fetchBody, segment probes) reads the whole body.
func (d *Debug) request(ctx context.Context, rawURL, rangeHeader string) (int, []byte, error) {
	reqCtx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, rawURL, nil)
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("User-Agent", vlcUserAgent)
	if rangeHeader != "" {
		req.Header.Set("Range", rangeHeader)
	}

	resp, err := d.httpClient().Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()

	reader := io.Reader(resp.Body)
	if rangeHeader != "" {
		reader = io.LimitReader(resp.Body, probeReadLimit)
	}
	body, err := io.ReadAll(reader)
	if err != nil {
		return resp.StatusCode, nil, err
	}
	return resp.StatusCode, body, nil
}

// probeReadLimit is how much of a ranged probe's response body is read.
// The status is the only thing a ranged probe reports.
const probeReadLimit = 1024

// fetchBody reads a full response body, returning it only for a 2xx status.
// A body that does not open with #EXTM3U is not a playlist, so reading stops
// after the first sniff chunk rather than pulling a whole progressive media
// file into memory — parseHlsSegments would return nothing for it anyway.
func (d *Debug) fetchBody(ctx context.Context, rawURL string) (string, bool) {
	reqCtx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, rawURL, nil)
	if err != nil {
		return "", false
	}
	req.Header.Set("User-Agent", vlcUserAgent)

	resp, err := d.httpClient().Do(req)
	if err != nil {
		return "", false
	}
	defer resp.Body.Close()
	if !okStatus(resp.StatusCode) {
		return "", false
	}

	head := make([]byte, 512)
	n, err := io.ReadFull(resp.Body, head)
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
		return "", false
	}
	head = head[:n]
	if !strings.HasPrefix(strings.TrimLeft(string(head), " \t\r\n\f\v"), "#EXTM3U") {
		return "", false
	}
	rest, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", false
	}
	return string(head) + string(rest), true
}

// hlsManifest reports whether a response body is an HLS playlist: every
// playlist opens with #EXTM3U (leading whitespace ignored).
func hlsManifest(body string) bool {
	return strings.HasPrefix(strings.TrimLeft(body, " \t\r\n\f\v"), "#EXTM3U")
}

// parseHlsSegments returns the segment URLs in an HLS playlist, in order.
// Only absolute URLs are returned: YouTube's playlists always carry absolute
// segment URLs, so resolving relative URIs against a base is deliberately not
// implemented — a playlist using them reports zero segments, which the caller
// surfaces as a count rather than as a pass.
func parseHlsSegments(body string) []string {
	if !hlsManifest(body) {
		return nil
	}
	var segments []string
	for _, raw := range strings.Split(body, "\n") {
		line := strings.TrimSpace(raw)
		if strings.HasPrefix(line, "http") {
			segments = append(segments, line)
		}
	}
	return segments
}

// verdict turns probe results into a one-line verdict.
//
// PARTIAL exists because a manifest can serve perfectly while some of its
// segments 403. ffmpeg tolerates that — it retries and skips, so mpv plays —
// while VLC's adaptive demuxer can fail the whole input. Reporting that as
// either OK or FAIL would hide the distinction that matters when choosing a
// player.
func verdict(probes []ProbeResult) string {
	statuses := make([]string, len(probes))
	allOK := true
	for i, p := range probes {
		statuses[i] = statusLabel(p.Status)
		if !okStatus(p.Status) {
			allOK = false
		}
	}
	joined := strings.Join(statuses, ",")

	if !allOK {
		return "FAIL (" + joined + ")"
	}

	var segProbe *ProbeResult
	for i := range probes {
		if probes[i].Segments != nil {
			segProbe = &probes[i]
			break
		}
	}
	if segProbe == nil {
		return "OK (" + joined + ")"
	}
	// A playlist we could not read segment URLs out of tells us nothing about
	// playability, so it is not a pass.
	if len(segProbe.Segments) == 0 {
		return "FAIL (no segments parsed)"
	}

	failed, total := 0, len(segProbe.Segments)
	for _, status := range segProbe.Segments {
		if !okStatus(status) {
			failed++
		}
	}
	switch {
	case failed == 0:
		return fmt.Sprintf("OK (%s, %d/%d segments)", joined, total, total)
	case failed == total:
		return fmt.Sprintf("FAIL (%d/%d segments failed)", failed, total)
	default:
		return fmt.Sprintf("PARTIAL (%d/%d segments failed)", failed, total)
	}
}

func okStatus(status int) bool {
	return status >= 200 && status <= 299
}

func statusLabel(status int) string {
	if status == ErrStatus {
		return "ERR"
	}
	return strconv.Itoa(status)
}

var exitCodePattern = regexp.MustCompile(`\(exit (\d+)\)`)

// exitCode extracts the exit code yt-dlp's runner error names ("yt-dlp failed
// (exit 1): ..."), or "" when it cannot be read.
func exitCode(err error) string {
	m := exitCodePattern.FindStringSubmatch(err.Error())
	if len(m) == 2 {
		return m[1]
	}
	return ""
}

// stripRunnerPrefix removes the "yt-dlp failed (exit N): " prefix source.
// ExecRunner puts in front of yt-dlp's output, so a fallback detail taken
// from err.Error() is not printed with the exit prefix twice.
func stripRunnerPrefix(msg string) string {
	if i := strings.Index(msg, "): "); strings.HasPrefix(msg, "yt-dlp failed (exit ") && i > 0 {
		return msg[i+3:]
	}
	return msg
}

// firstErrorLine returns the first line of output containing "ERROR",
// mirroring playmark's `Enum.find(&String.contains?(&1, "ERROR"))` so the
// diagnostic surfaces the decisive yt-dlp line rather than the whole dump.
func firstErrorLine(output string) string {
	for _, raw := range strings.Split(output, "\n") {
		line := strings.TrimSpace(raw)
		if strings.Contains(line, "ERROR") {
			return line
		}
	}
	return ""
}

// kb renders a byte count compactly: MB with one decimal above 1 MiB,
// otherwise whole kilobytes.
func kb(bytes int) string {
	if bytes >= 1<<20 {
		return fmt.Sprintf("%.1f MB", float64(bytes)/float64(1<<20))
	}
	return fmt.Sprintf("%d KB", bytes/1024)
}

// truncate cuts s to at most n runes.
func truncate(s string, n int) string {
	runes := []rune(s)
	if len(runes) <= n {
		return s
	}
	return string(runes[:n])
}

// --- subs mode ------------------------------------------------------------

// subsMode diagnoses why captions do or don't appear. The subtle trap it
// exposes: the stream client (web_safari) and caption client (default) differ.
func (d *Debug) subsMode(ctx context.Context, url string, w io.Writer) error {
	fmt.Fprintln(w, "== Caption config ==")
	fmt.Fprintf(w, "  subtitles?         %t\n", d.Settings.Subtitles)
	fmt.Fprintf(w, "  subtitle_default   %q (uploader subs, first choice)\n", d.Settings.SubtitleDefault)
	if d.Settings.SubtitleFallback != nil {
		fmt.Fprintf(w, "  subtitle_fallback  %q (uploader subs, second choice)\n", *d.Settings.SubtitleFallback)
	} else {
		fmt.Fprintln(w, "  subtitle_fallback  nil (uploader subs, second choice)")
	}
	fmt.Fprintf(w, "  subtitle_translate %t (accept machine translation)\n", d.Settings.SubtitleTranslate)
	fmt.Fprintln(w, "  auto fallback      spoken language (auto-generated)")
	fmt.Fprintf(w, "  stream client      %s (fetchable URLs; drops captions)\n", player.PlayerClient)
	fmt.Fprintf(w, "  caption client     %s (exposes captions)\n", player.SubtitleClient)

	if !d.Settings.Subtitles {
		fmt.Fprintln(w, "\n  Captions are disabled in config; nothing to diagnose.")
		return nil
	}

	var langs []string
	if d.Settings.SubtitleDefault != "" {
		langs = append(langs, d.Settings.SubtitleDefault)
	}
	if d.Settings.SubtitleFallback != nil && *d.Settings.SubtitleFallback != "" {
		langs = append(langs, *d.Settings.SubtitleFallback)
	}

	d.compareClients(ctx, url, langs, w)
	d.showSelection(ctx, url, w)
	d.probeDownload(ctx, url, w)
	d.showPlayerArgs(url, w)
	return nil
}

// compareClients asks each client what it exposes via --list-subs. web_safari
// commonly reports no subtitles while default lists the track.
func (d *Debug) compareClients(ctx context.Context, url string, langs []string, w io.Writer) {
	for _, client := range []string{player.PlayerClient, player.SubtitleClient} {
		fmt.Fprintf(w, "\n== Tracks reported by %s (--list-subs) ==\n", client)

		args := []string{
			"--extractor-args", "youtube:player_client=" + client,
			"--list-subs",
			"--skip-download",
			url,
		}
		out, err := d.Runner.Run(ctx, args)
		if err != nil {
			fmt.Fprintf(w, "  --list-subs failed: %v\n", err)
			continue
		}
		fmt.Fprintln(w, strings.TrimRight(out, " \t\r\n"))

		var hits []string
		for _, raw := range strings.Split(out, "\n") {
			trimmed := strings.TrimSpace(raw)
			if trimmed == "" {
				continue
			}
			for _, lang := range langs {
				if strings.HasPrefix(trimmed, lang) {
					hits = append(hits, trimmed)
					break
				}
			}
		}
		if len(hits) == 0 {
			fmt.Fprintf(w, "  -> no track matching %s on this client\n", formatLangs(langs))
		} else {
			fmt.Fprintf(w, "  -> matching %s: %s\n", formatLangs(langs), strings.Join(hits, ", "))
		}
	}
}

// formatLangs renders a language list like Elixir's inspect: ["en"] or
// ["en", "id"].
func formatLangs(langs []string) string {
	parts := make([]string, len(langs))
	for i, lang := range langs {
		parts[i] = fmt.Sprintf("%q", lang)
	}
	return "[" + strings.Join(parts, ", ") + "]"
}

// showSelection shows which tier of the preference chain wins.
func (d *Debug) showSelection(ctx context.Context, url string, w io.Writer) {
	fmt.Fprintln(w, "\n== Track selected by the preference chain ==")

	probe, err := d.Captions.Probe(ctx, url)
	if err != nil {
		fmt.Fprintln(w, "  probe failed (see debug log); can't determine selection")
		return
	}
	fmt.Fprintf(w, "  spoken language: %q\n", probe.Language)

	track, err := player.Select(probe, d.Settings)
	if err != nil {
		fmt.Fprintln(w, "  probe failed (see debug log); can't determine selection")
		return
	}

	switch track.Kind {
	case player.TrackManual:
		fmt.Fprintf(w, "  -> manual (uploader) track %q\n", track.Key)
	case player.TrackTranslated:
		target, source, ok := splitSourceKey(track.Key)
		if ok && hasManualSource(probe.Subtitles, source) {
			fmt.Fprintf(w, "  -> auto-translated track %q: %s machine-translated from the uploader's %s track\n", track.Key, target, source)
		} else {
			fmt.Fprintf(w, "  -> auto-translated track %q: machine-translated from the auto-generated transcript\n", track.Key)
		}
	case player.TrackAuto:
		fmt.Fprintf(w, "  -> auto-generated track %q (spoken language)\n", track.Key)
	default:
		fmt.Fprintln(w, "  -> nothing matches; plays without captions")
	}
}

// splitSourceKey splits a {target}-{source} key, mirroring the player's
// sourceOf: a plain key or yt-dlp's "-orig" marker names no source.
func splitSourceKey(key string) (target, source string, ok bool) {
	i := strings.Index(key, "-")
	if i < 0 {
		return "", "", false
	}
	target, source = key[:i], key[i+1:]
	if target == "" || source == "" || source == "orig" {
		return "", "", false
	}
	return target, source, true
}

// hasManualSource reports whether source is exactly one of the uploader
// tracks' keys (playmark's `s in manual`).
func hasManualSource(manual map[string][]player.TrackFormat, source string) bool {
	_, ok := manual[source]
	return ok
}

// probeDownload runs the real caption download with the caption client and
// reports whether a .vtt actually landed.
func (d *Debug) probeDownload(ctx context.Context, url string, w io.Writer) {
	fmt.Fprintf(w, "\n== Downloading the sidecar (caption client: %s) ==\n", player.SubtitleClient)

	probe, err := d.Captions.Probe(ctx, url)
	if err != nil {
		fmt.Fprintln(w, "  no file produced (see debug log). mpv/VLC play without captions.")
		return
	}
	track, err := player.Select(probe, d.Settings)
	if err != nil || track.Kind == "" {
		fmt.Fprintln(w, "  no file produced (see debug log). mpv/VLC play without captions.")
		return
	}
	path, err := d.Captions.Download(ctx, url, track)
	if err != nil || path == "" {
		fmt.Fprintln(w, "  no file produced (see debug log). mpv/VLC play without captions.")
		return
	}

	size := int64(0)
	if info, err := os.Stat(path); err == nil {
		size = info.Size()
	}
	fmt.Fprintf(w, "  wrote %s (%d bytes)\n", path, size)
	fmt.Fprintf(w, "  -> mpv and VLC get --sub-file=%s\n", path)
	_ = player.Cleanup(path)
}

// showPlayerArgs prints the exact args each backend hands its player. mpv and
// VLC attach the downloaded sidecar; ffplay deliberately omits it.
func (d *Debug) showPlayerArgs(url string, w io.Writer) {
	title, author := "<video-title>", "<channel-name>"
	opts := player.Opts{
		Format:            player.Format(d.Settings.MaxHeight),
		MaxHeight:         d.Settings.MaxHeight,
		Subtitles:         d.Settings.Subtitles,
		SubtitleDefault:   d.Settings.SubtitleDefault,
		SubtitleFallback:  d.Settings.SubtitleFallback,
		SubtitleTranslate: d.Settings.SubtitleTranslate,
		PlayerClient:      player.PlayerClient,
		SubtitleClient:    player.SubtitleClient,
		Title:             &title,
		Author:            &author,
	}

	sub := "<downloaded-sub>.vtt"
	fmt.Fprintf(w, "\n== Args each player is launched with (sidecar shown as %s) ==\n", sub)

	fmt.Fprintln(w, "\n  mpv:")
	fmt.Fprintln(w, indent(strings.Join(player.MpvPlayArgs(url, sub, opts), " \\\n    ")))

	fmt.Fprintln(w, "\n  vlc:")
	fmt.Fprintln(w, indent(strings.Join(player.VlcPlayArgs([]string{"<resolved-stream-url>"}, sub, opts), " \\\n    ")))

	fmt.Fprintln(w, "\n  ffplay (no YouTube caption sidecar):")
	fmt.Fprintln(w, indent(strings.Join(player.FfplayPlayArgs("<resolved-muxed-stream-url>", opts), " \\\n    ")))

	fmt.Fprintln(w, "\n  -> mpv and VLC attach the downloaded track with --sub-file\n"+
		"    (mpv --sid=1; VLC shows it by default). If a track downloads but nothing\n"+
		"    shows, check the .vtt is non-empty and the select flag is present.")
}

// indent prefixes every line of text with four spaces.
func indent(text string) string {
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		lines[i] = "    " + line
	}
	return strings.Join(lines, "\n")
}

// --- play mode ------------------------------------------------------------

// classify names a resolved URL's stream shape: an HLS playlist is
// re-fetched over time (a segment that later 403s looks like end-of-stream),
// while a progressive file is one long-lived connection.
func classify(url string) string {
	if strings.Contains(url, "hls_playlist") || strings.Contains(url, ".m3u8") {
		return "HLS playlist"
	}
	return "progressive"
}

// playMode resolves streams with the stream client and launches the real VLC
// command with -vv, prefixing each log line with elapsed seconds.
func (d *Debug) playMode(ctx context.Context, url string, w io.Writer) error {
	fmt.Fprintf(w, "== Resolving stream(s) with %s (as Playmark.Player.Playback does) ==\n", player.PlayerClient)

	args := []string{
		"--extractor-args", "youtube:player_client=" + player.PlayerClient,
		"-f", player.Format(d.Settings.MaxHeight),
		"-g",
		url,
	}
	out, err := d.Runner.Run(ctx, args)
	if err != nil {
		fmt.Fprintf(w, "  %s\n", err)
		return nil
	}

	urls := parseStreamLines(out)
	if len(urls) == 0 {
		fmt.Fprintf(w, "  no URLs resolved:\n%s\n", out)
		return nil
	}
	for _, u := range urls {
		fmt.Fprintf(w, "  %s: %s...\n", classify(u), truncate(u, 80))
	}

	d.launchVlcVerbose(ctx, urls, w)
	return nil
}

// launchVlcVerbose runs `vlc -vv` with the same stream URL layout as normal
// playback (one muxed URL, or video plus slave audio), streaming its output
// with elapsed timestamps.
func (d *Debug) launchVlcVerbose(ctx context.Context, urls []string, w io.Writer) {
	vlcArgs := append([]string{"-vv"}, vlcURLArgs(urls)...)

	fmt.Fprintln(w, "\n== Launching real VLC command (-vv). Watch the timestamps. ==")
	redacted := make([]string, len(vlcArgs))
	for i, arg := range vlcArgs {
		redacted[i] = redact(arg)
	}
	fmt.Fprintf(w, "  $ vlc %s\n", strings.Join(redacted, " "))
	fmt.Fprint(w, "  (Close VLC yourself; note the elapsed time if it dies on its own.)\n\n")

	started := time.Now()
	status, err := d.Launch(ctx, "vlc", vlcArgs, func(line string) {
		fmt.Fprintf(w, "[%.1fs] %s\n", time.Since(started).Seconds(), line)
	})
	elapsed := time.Since(started).Seconds()
	if err != nil {
		fmt.Fprintf(w, "\n== VLC failed to run after %.1fs: %v ==\n", elapsed, err)
		return
	}

	fmt.Fprintf(w, "\n== VLC exited after %.1fs with status %d ==\n", elapsed, status)
	if elapsed < 60 {
		fmt.Fprintln(w, "  Died early. Look above for the last HTTP status / 'access stream error' /\n"+
			"  'cannot open' line just before exit — that's the cause.")
	}
}

// vlcURLArgs mirrors VLC's stream URL layout: one muxed URL, or video plus
// slave audio.
func vlcURLArgs(urls []string) []string {
	base := []string{"-f", "--no-video-title-show", "--play-and-exit"}
	switch len(urls) {
	case 0:
		return base
	case 1:
		return append(base, urls[0])
	default:
		return append(base, urls[0], "--input-slave="+urls[1])
	}
}

// redact keeps the long signed URLs out of the echoed command line.
func redact(arg string) string {
	switch {
	case strings.HasPrefix(arg, "http"):
		return "<video-url>"
	case strings.HasPrefix(arg, "--input-slave="):
		return "--input-slave=<audio-url>"
	default:
		return arg
	}
}

// launchProcess runs name with args, streaming stdout/stderr line by line to
// onLine, and returns the process exit code. A failure to start is returned
// as an error.
func launchProcess(ctx context.Context, name string, args []string, onLine func(line string)) (int, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	lw := &lineWriter{onLine: onLine}
	cmd.Stdout = lw
	cmd.Stderr = lw
	err := cmd.Run()
	lw.flush()
	if err == nil {
		return 0, nil
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return exitErr.ExitCode(), nil
	}
	return -1, err
}

// lineWriter buffers writes and calls onLine for every complete line. Output
// from the player's stdout and stderr may arrive concurrently, so it is
// guarded by a mutex.
type lineWriter struct {
	mu     sync.Mutex
	buf    strings.Builder
	onLine func(line string)
}

func (l *lineWriter) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, b := range p {
		if b == '\n' {
			line := strings.TrimRight(l.buf.String(), "\r")
			l.buf.Reset()
			l.onLine(line)
			continue
		}
		l.buf.WriteByte(b)
	}
	return len(p), nil
}

func (l *lineWriter) flush() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.buf.Len() > 0 {
		l.onLine(strings.TrimRight(l.buf.String(), "\r"))
		l.buf.Reset()
	}
}

// --- mem mode -------------------------------------------------------------

// memorySnapshot is one reading of the Go runtime's memory footprint.
type memorySnapshot struct {
	alloc      uint64
	heap       uint64
	stack      uint64
	sys        uint64
	goroutines int
}

// takeMemory forces a GC so the reading is retained working set rather than
// startup churn, then reads the runtime's memory stats.
func takeMemory() memorySnapshot {
	runtime.GC()
	var stats runtime.MemStats
	runtime.ReadMemStats(&stats)
	return memorySnapshot{
		alloc:      stats.Alloc,
		heap:       stats.HeapAlloc,
		stack:      stats.StackInuse,
		sys:        stats.Sys,
		goroutines: runtime.NumGoroutine(),
	}
}

// memMode reports the Go runtime's memory footprint. With no URL it prints the
// baseline; with a channel URL it loads that channel the way the TUI does,
// reports the delta, then reloads it warm to show the title cache serving
// titles instead of oEmbed.
func (d *Debug) memMode(ctx context.Context, url string, w io.Writer) error {
	if url == "" {
		fmt.Fprintln(w, "== Go runtime memory: baseline ==")
		fmt.Fprint(w, "  (this is the app booted but idle — no channel loaded)\n\n")
		reportMemory(takeMemory(), w)
		fmt.Fprintln(w, "\n  Pass a channel URL to measure the cost of loading its video list:")
		fmt.Fprintln(w, "    playshell debug --mem <channel-url>")
		return nil
	}

	before := takeMemory()
	fmt.Fprint(w, "== Go runtime memory: baseline ==\n\n")
	reportMemory(before, w)

	fmt.Fprintln(w, "\n== Loading channel (as the TUI does) ==")
	fmt.Fprintf(w, "  %s\n", url)

	started := time.Now()
	videos, err := d.Channel.ListVideos(ctx, url, source.TabVideos)
	if err != nil {
		fmt.Fprintf(w, "  channel load failed: %v\n", err)
		return nil
	}
	cold := time.Since(started).Seconds()
	fmt.Fprintf(w, "  loaded %s in %.1fs (cold)\n\n", videoCount(len(videos)), cold)

	after := takeMemory()
	fmt.Fprintln(w, "== Go runtime memory: after loading the channel ==")
	reportMemory(after, w)

	fmt.Fprintln(w, "\n== Delta (loaded - baseline) ==")
	reportDelta(before, after, w)

	d.warmLoad(ctx, url, cold, w)
	return nil
}

// warmLoad reloads the same channel: yt-dlp still refetches the video set
// (never cached), but the title/author enrichment now serves every title from
// the cache instead of oEmbed.
func (d *Debug) warmLoad(ctx context.Context, url string, cold float64, w io.Writer) {
	fmt.Fprintln(w, "\n== Reloading the same channel (warm — titles cached) ==")

	started := time.Now()
	videos, err := d.Channel.ListVideos(ctx, url, source.TabVideos)
	if err != nil {
		fmt.Fprintf(w, "  warm reload failed: %v\n", err)
		return
	}
	warm := time.Since(started).Seconds()
	saved := cold - warm

	fmt.Fprintf(w, "  loaded %s in %.1fs (warm)\n", videoCount(len(videos)), warm)
	fmt.Fprintf(w, "  cold %.1fs -> warm %.1fs (%.1fs saved)\n\n", cold, warm, saved)

	fmt.Fprintln(w, "== Go runtime memory: cache footprint ==")
	entries := 0
	if d.Cache != nil {
		entries = d.Cache.Len()
	}
	fmt.Fprintf(w, "  cache entries %d (title/author memoization)\n", entries)
}

// reportMemory prints one snapshot's fields in MB (plus the goroutine count).
func reportMemory(m memorySnapshot, w io.Writer) {
	fmt.Fprintf(w, "  alloc      %s\n", mb(m.alloc))
	fmt.Fprintf(w, "  heap       %s\n", mb(m.heap))
	fmt.Fprintf(w, "  stack      %s\n", mb(m.stack))
	fmt.Fprintf(w, "  sys        %s\n", mb(m.sys))
	fmt.Fprintf(w, "  goroutines %d (count)\n", m.goroutines)
}

// reportDelta prints the difference between two snapshots.
func reportDelta(before, after memorySnapshot, w io.Writer) {
	fmt.Fprintf(w, "  alloc      %s\n", mbDelta(int64(after.alloc)-int64(before.alloc)))
	fmt.Fprintf(w, "  heap       %s\n", mbDelta(int64(after.heap)-int64(before.heap)))
	fmt.Fprintf(w, "  stack      %s\n", mbDelta(int64(after.stack)-int64(before.stack)))
	fmt.Fprintf(w, "  sys        %s\n", mbDelta(int64(after.sys)-int64(before.sys)))
	fmt.Fprintf(w, "  goroutines %+d (count)\n", after.goroutines-before.goroutines)
}

func mb(bytes uint64) string {
	return fmt.Sprintf("%.1f MB", float64(bytes)/float64(1<<20))
}

// mbDelta renders a signed byte delta the way playmark's mb_delta does: a
// plus sign for growth and a minus sign for shrinkage.
func mbDelta(bytes int64) string {
	sign := "+"
	if bytes < 0 {
		sign = "-"
		bytes = -bytes
	}
	return fmt.Sprintf("%s%.1f MB", sign, float64(bytes)/float64(1<<20))
}

func videoCount(n int) string {
	if n == 1 {
		return "1 video"
	}
	return fmt.Sprintf("%d videos", n)
}
