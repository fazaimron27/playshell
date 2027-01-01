package player

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
	"testing"

	"github.com/fazaimron27/playshell/internal/config"
)

func TestFfplayExecutable(t *testing.T) {
	f := NewFfplay(config.DefaultSettings())
	if got := f.Executable(); got != "ffplay" {
		t.Errorf("Ffplay.Executable() = %q, want %q", got, "ffplay")
	}
}

func TestFfplayMuxedFormat(t *testing.T) {
	// ffplay has no --input-slave equivalent, so the format must be a single
	// muxed rendition (best[height<=N]), not the split bestvideo+bestaudio/best
	// string the facade builds for the pre-resolving backends.
	got := ffplayMuxedFormat(Opts{MaxHeight: 720})
	if want := "best[height<=720]"; got != want {
		t.Errorf("ffplayMuxedFormat(720) = %q, want %q", got, want)
	}
	if got == format(720) {
		t.Errorf("ffplayMuxedFormat should not reuse the split-rendition format %q", got)
	}
}

func TestFfplayResolveArgs(t *testing.T) {
	args := ffplayResolveArgs(Opts{
		MaxHeight:    1080,
		PlayerClient: playerClient,
	}, 30)

	if !containsArg(args, "-f") || !containsArg(args, "best[height<=1080]") {
		t.Errorf("ffplayResolveArgs %v missing the muxed -f format", args)
	}
	if !containsArg(args, "-g") {
		t.Errorf("ffplayResolveArgs %v missing -g", args)
	}
	if !containsArg(args, "--socket-timeout") || !containsArg(args, "30") {
		t.Errorf("ffplayResolveArgs %v missing the socket timeout", args)
	}
	if !containsArg(args, "--extractor-args") ||
		!containsArg(args, "youtube:player_client=web_safari") {
		t.Errorf("ffplayResolveArgs %v missing the forced player client", args)
	}
	// The split-rendition format from Opts.Format must not ride along.
	if containsArg(args, "bestvideo[height<=1080]+bestaudio/best") {
		t.Errorf("ffplayResolveArgs %v should force the muxed format, not Opts.Format", args)
	}
}

func TestFfplayPlayArgs(t *testing.T) {
	title := "Some Video Title"
	args := ffplayPlayArgs("https://muxed.example.com/stream.m4v", Opts{Title: &title})

	want := []string{"-fs", "-autoexit", "-window_title", "Some Video Title", "https://muxed.example.com/stream.m4v"}
	if len(args) != len(want) {
		t.Fatalf("ffplayPlayArgs = %v, want %v", args, want)
	}
	for i := range want {
		if args[i] != want[i] {
			t.Errorf("ffplayPlayArgs[%d] = %q, want %q", i, args[i], want[i])
		}
	}
}

func TestFfplayPlayArgsOmitsBlankTitle(t *testing.T) {
	blank := "   "
	for _, title := range []*string{nil, &blank} {
		args := ffplayPlayArgs("https://muxed.example.com/stream.m4v", Opts{Title: title})
		if containsArg(args, "-window_title") {
			t.Errorf("ffplayPlayArgs %v should omit -window_title for title %v", args, title)
		}
	}
}

func TestFfplayIgnoresCaptionAndAuthorOpts(t *testing.T) {
	author := "Some Channel"
	fallback := "es"
	args := ffplayPlayArgs("https://muxed.example.com/stream.m4v", Opts{
		Subtitles:         true,
		SubtitleDefault:   "en",
		SubtitleFallback:  &fallback,
		SubtitleTranslate: true,
		Title:             strPtr("Some Video Title"),
		Author:            &author,
	})

	for _, a := range args {
		if a == "-window_title" {
			continue
		}
		// No caption flags of any shape, and no artist anywhere.
		for _, banned := range []string{"--sub-file", "--sub", "subtitle", "caption", author} {
			if strings.Contains(a, banned) {
				t.Errorf("ffplayPlayArgs %v should ignore caption/author opts, found %q", args, a)
			}
		}
	}
}

func TestFfplayPlayArgsIgnoreResume(t *testing.T) {
	// playmark's ffplay backend wires no resume offset (Playback.play passes
	// nil for ffplay), so no -ss flag is ever added.
	start := int64(60000)
	args := ffplayPlayArgs("https://muxed.example.com/stream.m4v", Opts{StartPositionMs: &start})
	if containsArg(args, "-ss") {
		t.Errorf("ffplayPlayArgs %v should not include -ss (playmark's ffplay has no resume)", args)
	}
}

func TestFfplayPlayTakesFirstUrl(t *testing.T) {
	var launched []string
	var stages []string
	f := &Ffplay{
		resolve: func(_ context.Context, url string, opts Opts) ([]string, error) {
			if opts.PlayerClient == "" || opts.MaxHeight <= 0 {
				return nil, fmt.Errorf("resolve got unresolved opts %+v", opts)
			}
			return []string{"https://first.example.com/stream.m4v", "https://second.example.com/alt.m4v"}, nil
		},
		launcher: func(_ context.Context, args []string) error {
			launched = args
			return nil
		},
	}

	got, err := f.Play(context.Background(), "https://youtu.be/x", Opts{
		MaxHeight:    1080,
		PlayerClient: playerClient,
		Subtitles:    true, // accepted but ignored: ffplay skips captions
		Progress: func(e Event) {
			if e.Kind == EventStage {
				stages = append(stages, e.Stage)
			}
		},
	})
	if err != nil {
		t.Fatalf("Play: %v", err)
	}
	if got.Reason != ReasonUnknown {
		t.Errorf("Play reason = %q, want %q (end-reason classification lands in Control.finish; a fake launch never reports a position, so unknown is correct)", got.Reason, ReasonUnknown)
	}
	if !containsArg(launched, "https://first.example.com/stream.m4v") {
		t.Errorf("launched args %v missing the first resolved URL", launched)
	}
	if containsArg(launched, "https://second.example.com/alt.m4v") {
		t.Errorf("launched args %v should take only the first URL (no --input-slave)", launched)
	}
	// ffplay skips the caption chain entirely, so no StageCaptions report.
	if len(stages) != 2 || stages[0] != StageResolving || stages[1] != StagePlaying {
		t.Errorf("stages = %v, want resolving then playing (captions skipped)", stages)
	}
}

func TestFfplayPlayErrorsWhenResolutionFails(t *testing.T) {
	f := &Ffplay{
		resolve: func(context.Context, string, Opts) ([]string, error) {
			return nil, fmt.Errorf("yt-dlp returned no stream URL")
		},
		launcher: func(context.Context, []string) error {
			t.Error("launcher should not run when stream resolution fails")
			return nil
		},
	}
	if _, err := f.Play(context.Background(), "https://youtu.be/x", Opts{Progress: func(Event) {}}); err == nil {
		t.Error("Play with a failing resolver should return an error")
	}
}

func TestFfplayPlayLocal(t *testing.T) {
	var launched []string
	var stages []string
	f := &Ffplay{
		launcher: func(_ context.Context, args []string) error {
			launched = args
			return nil
		},
	}
	title := "Local clip"
	if _, err := f.PlayLocal(context.Background(), "/media/clip.mp4",
		Opts{Title: &title, Progress: func(e Event) {
			if e.Kind == EventStage {
				stages = append(stages, e.Stage)
			}
		}}); err != nil {
		t.Fatalf("PlayLocal: %v", err)
	}
	if !containsArg(launched, "/media/clip.mp4") {
		t.Errorf("launched args %v missing the local path", launched)
	}
	if !containsArg(launched, "-fs") || !containsArg(launched, "-autoexit") {
		t.Errorf("launched args %v missing the base flags", launched)
	}
	if !containsArg(launched, "-window_title") || !containsArg(launched, "Local clip") {
		t.Errorf("launched args %v missing the window title", launched)
	}
	if len(stages) != 1 || stages[0] != StagePlaying {
		t.Errorf("stages = %v, want just playing for a local file", stages)
	}
}

func TestFfplayPlayDoesNotKillProcessOnCancel(t *testing.T) {
	var launchedCtx context.Context
	f := &Ffplay{
		resolve: func(_ context.Context, _ string, _ Opts) ([]string, error) {
			return []string{"https://first.example.com/stream.m4v"}, nil
		},
		launcher: func(ctx context.Context, _ []string) error {
			launchedCtx = ctx
			return nil
		},
	}
	playCtx, cancel := context.WithCancel(context.Background())
	if _, err := f.Play(playCtx, "https://youtu.be/x", Opts{Progress: func(Event) {}}); err != nil {
		t.Fatalf("Play: %v", err)
	}
	if launchedCtx == nil {
		t.Fatal("launcher was not called")
	}
	cancel()
	if err := launchedCtx.Err(); err != nil {
		t.Errorf("launcher ctx cancelled with the play ctx (%v); want the process to survive cancellation", err)
	}
}

func TestFfplayPlayAlreadyCancelledDoesNotLaunch(t *testing.T) {
	f := &Ffplay{
		resolve: func(_ context.Context, _ string, _ Opts) ([]string, error) {
			return []string{"https://first.example.com/stream.m4v"}, nil
		},
		launcher: func(context.Context, []string) error {
			t.Error("launcher ran for an already-cancelled play")
			return nil
		},
	}
	playCtx, cancel := context.WithCancel(context.Background())
	cancel()
	res, err := f.Play(playCtx, "https://youtu.be/x", Opts{Progress: func(Event) {}})
	if err != nil {
		t.Fatalf("Play: %v", err)
	}
	if res.Reason != ReasonStopped {
		t.Errorf("Reason = %q, want %q", res.Reason, ReasonStopped)
	}
}

func TestFfplayExitErrorWording(t *testing.T) {
	f := NewFfplay(config.Settings{})
	cmd := exec.Command("sh", "-c", "echo oops >&2; exit 4")
	cmd.Stdout = &f.output
	cmd.Stderr = &f.output
	err := cmd.Run()
	if err == nil {
		t.Fatal("expected a non-zero exit")
	}
	want := "ffplay exited with 4: oops"
	if got := f.exitError(err); got == nil || got.Error() != want {
		t.Errorf("exitError = %v, want %q", got, want)
	}
	missing := exec.Command("playshell-definitely-not-a-real-binary").Run()
	if got := f.exitError(missing); got == nil || got.Error() != "ffplay executable not found" {
		t.Errorf("exitError for missing binary = %v, want %q", got, "ffplay executable not found")
	}
}
