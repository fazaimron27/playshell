package player

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"sync"

	"github.com/fazaimron27/playshell/internal/config"
)

// Ffplay is the ffplay playback backend — the minimal, no-extra-install tier.
// ffplay ships with FFmpeg, which yt-dlp already depends on, so it is almost
// always present with no separate install.
//
// Like VLC, ffplay can't fetch YouTube pages, so this backend pre-resolves the
// stream with `yt-dlp -g` (forcing the web_safari client, whose URLs a plain
// HTTP client can actually fetch). Two things it deliberately does *not* do,
// because ffplay's CLI can't:
//
//   - Split video+audio: ffplay has no --input-slave equivalent, so the format
//     is forced to a single muxed rendition (best[height<=N]) and only the
//     first resolved URL is played.
//   - Captions: ffplay has no clean --sub-file sidecar, so Opts.Subtitles and
//     the subtitle_* fields are accepted but ignored — a video just plays
//     without them. No caption chain runs, so StageCaptions is never reported.
//
// Metadata: ffplay has no title/artist flags like mpv's --force-media-title or
// VLC's --meta-*. It accepts -window_title, so the OS window title is set to
// the display title; there is no artist concept, so Opts.Author is ignored (as
// with mpv).
//
// Local files need no yt-dlp; PlayLocal hands the path directly to ffplay.
type Ffplay struct {
	// resolve runs `yt-dlp -g` and returns the stream URLs. A seam so tests
	// assert the resolved args without spawning yt-dlp.
	resolve func(ctx context.Context, url string, opts Opts) ([]string, error)
	// launcher runs the player with the built args, blocking until exit.
	launcher func(ctx context.Context, args []string) error
	// output captures ffplay's combined stdout/stderr for exit error messages.
	output ffplayOutput
}

// ffplayOutput is a mutex-guarded buffer for the player's combined output.
type ffplayOutput struct {
	mu  sync.Mutex
	buf []byte
}

func (b *ffplayOutput) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.buf = append(b.buf, p...)
	return len(p), nil
}

func (b *ffplayOutput) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return string(b.buf)
}

func (b *ffplayOutput) Reset() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.buf = nil
}

var _ Player = (*Ffplay)(nil)

// NewFfplay builds the ffplay backend for settings s. A zero SocketTimeout
// falls back to the built-in default of 30 seconds, mirroring NewVlc.
func NewFfplay(s config.Settings) *Ffplay {
	timeout := s.SocketTimeout
	if timeout <= 0 {
		timeout = 30
	}
	f := &Ffplay{
		resolve: func(ctx context.Context, url string, opts Opts) ([]string, error) {
			return resolveFfplayStream(ctx, url, opts, timeout)
		},
	}
	f.launcher = func(ctx context.Context, args []string) error {
		cmd := exec.CommandContext(ctx, "ffplay", args...)
		cmd.Stdout = &f.output
		cmd.Stderr = &f.output
		return cmd.Run()
	}
	return f
}

// exitError words an ffplay launch/exit failure like playmark's Playback.run/2:
// "<executable> exited with <code>: <output>", or "ffplay executable not found"
// when the binary is missing from PATH.
func (f *Ffplay) exitError(err error) error {
	if errors.Is(err, exec.ErrNotFound) {
		return fmt.Errorf("ffplay executable not found")
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return fmt.Errorf("ffplay exited with %d: %s", exitErr.ExitCode(), strings.TrimSpace(f.output.String()))
	}
	return err
}

// Executable names the external executable: "ffplay".
func (f *Ffplay) Executable() string { return "ffplay" }

// Play plays a YouTube url: resolve the stream(s) with yt-dlp, then launch
// ffplay with the first URL. A resolution failure is an error. Captions are
// skipped entirely (see the type doc), so there is no caption stage.
func (f *Ffplay) Play(ctx context.Context, url string, opts Opts) (Result, error) {
	opts.Progress(Event{Kind: EventStage, Stage: StageResolving})
	urls, err := f.resolve(ctx, url, opts)
	if err != nil {
		return Result{Reason: ReasonUnknown}, err
	}
	if len(urls) == 0 {
		return Result{Reason: ReasonUnknown}, fmt.Errorf("stream resolution failed: yt-dlp returned no stream URL")
	}
	opts.Progress(Event{Kind: EventStream, Shape: "muxed"})

	if ctx.Err() != nil {
		// The play was cancelled before the player launched: return without
		// flashing a window open and shut, mirroring Control.Run's pre-launch
		// check.
		return Result{Reason: ReasonStopped}, nil
	}
	opts.Progress(Event{Kind: EventStage, Stage: StagePlaying})
	// ffplay takes a single input: the muxed format yields one URL, and any
	// extras are ignored (no --input-slave equivalent to recombine them).
	// Like Control.Run, the process is launched on a context that is NOT the
	// play's ctx: ffplay has no control socket, so cancelling the play cannot
	// ask it to quit, and letting exec.CommandContext SIGKILL it would surface
	// a cancelled play as "signal: killed" instead of stopping cleanly.
	f.output.Reset()
	if err := f.launcher(context.WithoutCancel(ctx), ffplayPlayArgs(urls[0], opts)); err != nil {
		return Result{Reason: ReasonUnknown}, f.exitError(err)
	}
	// End-reason classification (completed vs stopped) belongs to the control
	// socket task; a bare exit carries no reason yet.
	return Result{Reason: ReasonUnknown}, nil
}

// PlayLocal plays a local media file path. Local files need no yt-dlp flags;
// the same arg builder serves both paths, as ffplay's player args are
// identical for a stream URL and a local file.
func (f *Ffplay) PlayLocal(ctx context.Context, path string, opts Opts) (Result, error) {
	if ctx.Err() != nil {
		return Result{Reason: ReasonStopped}, nil
	}
	opts.Progress(Event{Kind: EventStage, Stage: StagePlaying})
	f.output.Reset()
	if err := f.launcher(context.WithoutCancel(ctx), ffplayPlayArgs(path, opts)); err != nil {
		return Result{Reason: ReasonUnknown}, f.exitError(err)
	}
	return Result{Reason: ReasonUnknown}, nil
}

// resolveFfplayStream runs `yt-dlp -g` for url and returns the stream URLs.
// Unlike the VLC resolver it forces the single muxed format (ffplay can't
// recombine split streams), so yt-dlp returns exactly one URL. The socket
// timeout bounds each yt-dlp socket read/connect so a black-holed network
// can't hang stream resolution forever.
func resolveFfplayStream(ctx context.Context, url string, opts Opts, socketTimeout int) ([]string, error) {
	args := ffplayResolveArgs(opts, socketTimeout)
	args = append(args, url)
	out, err := exec.CommandContext(ctx, "yt-dlp", args...).CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("stream resolution failed (yt-dlp): %w", err)
	}
	urls := parseStreamUrls(string(out))
	if len(urls) == 0 {
		return nil, fmt.Errorf("stream resolution failed: yt-dlp returned no stream URL")
	}
	return urls, nil
}

// ffplayResolveArgs builds the `yt-dlp -g` argument list for ffplay's
// resolution pass. Exposed for testing so the constructed flags can be
// asserted without spawning yt-dlp.
func ffplayResolveArgs(opts Opts, socketTimeout int) []string {
	return []string{
		"--socket-timeout", strconv.Itoa(socketTimeout),
		"--extractor-args", "youtube:player_client=" + opts.PlayerClient,
		"-f", ffplayMuxedFormat(opts),
		"-g",
	}
}

// ffplayMuxedFormat builds the single muxed format string for opts.MaxHeight:
// ffplay can't combine separate video+audio streams, so the split
// bestvideo+bestaudio/best selector would return two URLs it can't recombine.
func ffplayMuxedFormat(opts Opts) string {
	return fmt.Sprintf("best[height<=%d]", opts.MaxHeight)
}

// ffplayPlayArgs builds the ffplay argument list for target (a pre-resolved
// stream URL or a local path) under opts. Exposed for testing so the
// constructed flags can be asserted without launching ffplay.
//
// -fs plays fullscreen; -autoexit quits at end of stream (VLC's
// --play-and-exit analogue). Caption opts are accepted but ignored — ffplay
// skips captions entirely (no clean --sub-file sidecar).
func ffplayPlayArgs(target string, opts Opts) []string {
	args := []string{"-fs", "-autoexit"}
	args = append(args, ffplayTitleArgs(opts)...)
	return append(args, target)
}

// ffplayTitleArgs forces the OS window title. A pre-resolved stream carries no
// title metadata, so ffplay shows its own placeholder unless one is set;
// omitted when nil or blank so ffplay keeps its default. ffplay has no artist
// concept, so Author is ignored (documented on the type).
func ffplayTitleArgs(opts Opts) []string {
	if opts.Title == nil {
		return nil
	}
	trimmed := strings.TrimSpace(*opts.Title)
	if trimmed == "" {
		return nil
	}
	return []string{"-window_title", trimmed}
}
