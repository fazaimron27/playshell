package player

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/fazaimron27/playshell/internal/config"
)

// writeTestVTT simulates yt-dlp writing "<template>.en.vtt" during Download.
func writeTestVTT(base string) error {
	return os.WriteFile(base+".en.vtt", []byte("WEBVTT\n"), 0o644)
}

// hasPrefixArg reports whether any arg starts with prefix — the "=" style
// flags (--sub-file=…, --force-media-title=…) don't match containsArg's
// exact-equality check.
func hasPrefixArg(args []string, prefix string) bool {
	for _, a := range args {
		if strings.HasPrefix(a, prefix) {
			return true
		}
	}
	return false
}

// countingCaptionRunner wraps fakeCaptionRunner and counts Run calls, so a
// test can prove the caption chain ran (or didn't) without inspecting args.
type countingCaptionRunner struct {
	inner *fakeCaptionRunner
	calls int
}

var _ captionRunner = (*countingCaptionRunner)(nil)

func (c *countingCaptionRunner) Run(ctx context.Context, args []string) (string, error) {
	c.calls++
	return c.inner.Run(ctx, args)
}

func TestMpvExecutable(t *testing.T) {
	m := NewMpv(config.DefaultSettings())
	if got := m.Executable(); got != "mpv" {
		t.Errorf("Mpv.Executable() = %q, want %q", got, "mpv")
	}
}

func TestMpvPlayArgsForcesStreamClient(t *testing.T) {
	opts := Opts{
		Format:       format(1080),
		PlayerClient: playerClient,
	}
	args := playArgs("https://www.youtube.com/watch?v=dQw4w9WgXcQ", "", opts)

	if !hasPrefixArg(args, "--ytdl-raw-options=extractor-args=youtube:player_client=web_safari") {
		t.Errorf("playArgs %v missing --ytdl-raw-options forcing web_safari", args)
	}
	if !hasPrefixArg(args, "--ytdl-format="+format(1080)) {
		t.Errorf("playArgs %v missing --ytdl-format=%s", args, format(1080))
	}
	if !containsArg(args, "--fs") {
		t.Errorf("playArgs %v missing --fs", args)
	}
	if args[len(args)-1] != "https://www.youtube.com/watch?v=dQw4w9WgXcQ" {
		t.Errorf("playArgs %v do not end with the url", args)
	}
}

func TestMpvPlayArgsTitleFlag(t *testing.T) {
	title := "Big Buck Bunny"

	args := playArgs("u", "", Opts{Title: &title})
	if !hasPrefixArg(args, "--force-media-title=Big Buck Bunny") {
		t.Errorf("playArgs %v missing --force-media-title for a set title", args)
	}

	args = playArgs("u", "", Opts{Title: strPtr("   ")})
	if hasPrefixArg(args, "--force-media-title=") {
		t.Errorf("playArgs %v should omit --force-media-title for a blank title", args)
	}

	args = playArgs("u", "", Opts{})
	if hasPrefixArg(args, "--force-media-title=") {
		t.Errorf("playArgs %v should omit --force-media-title when Title is nil", args)
	}
}

func TestMpvPlayArgsCaptionFlags(t *testing.T) {
	args := playArgs("u", "/tmp/playshell-sub-x/sub.en.vtt", Opts{})
	if !hasPrefixArg(args, "--sub-file=/tmp/playshell-sub-x/sub.en.vtt") {
		t.Errorf("playArgs %v missing --sub-file for a downloaded sidecar", args)
	}
	if !containsArg(args, "--sid=1") {
		t.Errorf("playArgs %v missing --sid=1 selecting the external track", args)
	}

	args = playArgs("u", "", Opts{})
	if hasPrefixArg(args, "--sub-file=") || containsArg(args, "--sid=1") {
		t.Errorf("playArgs %v should omit caption flags when no sidecar was downloaded", args)
	}
}

func TestMpvPlayArgsResume(t *testing.T) {
	start := int64(60000)
	args := playArgs("u", "", Opts{StartPositionMs: &start})
	if !hasPrefixArg(args, "--start=60") {
		t.Errorf("playArgs %v missing --start=60 for a 60s resume offset", args)
	}

	args = playArgs("u", "", Opts{})
	if hasPrefixArg(args, "--start=") {
		t.Errorf("playArgs %v should omit --start when no resume offset is set", args)
	}
}

func TestMpvPlayDownloadsCaptionsWhenEnabled(t *testing.T) {
	runner := &countingCaptionRunner{inner: &fakeCaptionRunner{
		output: `{"subtitles":{"en":[{"ext":"vtt"}]},"language":"en","chapters":[{"title":"Intro"},{"title":"Body"},{"title":"Outro"}]}`,
		onCreate: func(args []string) {
			base := argValue(args, "-o")
			if base != "" {
				_ = writeTestVTT(base)
			}
		},
	}}
	var launched []string
	var stages []string
	m := &Mpv{
		captions: NewCaptions(runner, config.DefaultSettings()),
		launcher: func(_ context.Context, args []string) error {
			launched = args
			return nil
		},
	}

	var chapterEvents []int
	// The facade's resolve fills the config-derived fields; the test mimics
	// it so the backend sees the same Opts a real play would.
	got, err := m.Play(context.Background(), "https://youtu.be/x", Opts{
		Format:          format(1080),
		PlayerClient:    playerClient,
		Subtitles:       true,
		SubtitleDefault: "en",
		Progress: func(e Event) {
			if e.Kind == EventStage {
				stages = append(stages, e.Stage)
			}
			if e.Kind == EventChapters {
				chapterEvents = append(chapterEvents, e.Chapters)
			}
		},
	})
	if err != nil {
		t.Fatalf("Play: %v", err)
	}
	if len(chapterEvents) != 1 || chapterEvents[0] != 3 {
		t.Errorf("chapter events = %v, want one report of 3 from the probe", chapterEvents)
	}
	if got.Reason != ReasonUnknown {
		t.Errorf("Play reason = %q, want %q (end-reason classification lands in Control.finish; a fake launch never reports a position, so unknown is correct)", got.Reason, ReasonUnknown)
	}
	if runner.calls < 2 {
		t.Errorf("caption chain ran %d yt-dlp calls, want probe + download", runner.calls)
	}
	if !hasPrefixArg(launched, "--sub-file=") {
		t.Errorf("launched args %v missing --sub-file for the downloaded sidecar", launched)
	}
	if !containsArg(launched, "--sid=1") {
		t.Errorf("launched args %v missing --sid=1", launched)
	}
	if len(stages) < 2 || stages[0] != StageCaptions || stages[1] != StagePlaying {
		t.Errorf("stages = %v, want captions then playing", stages)
	}
}

func TestMpvPlaySkipsCaptionChainWhenDisabled(t *testing.T) {
	runner := &countingCaptionRunner{inner: &fakeCaptionRunner{}}
	var launched []string
	var stages []string
	m := &Mpv{
		captions: NewCaptions(runner, config.DefaultSettings()),
		launcher: func(_ context.Context, args []string) error {
			launched = args
			return nil
		},
	}

	_, err := m.Play(context.Background(), "https://youtu.be/x", Opts{
		Format:          format(1080),
		PlayerClient:    playerClient,
		Subtitles:       false,
		SubtitleDefault: "en",
		Progress: func(e Event) {
			if e.Kind == EventStage {
				stages = append(stages, e.Stage)
			}
		},
	})
	if err != nil {
		t.Fatalf("Play: %v", err)
	}
	if runner.calls != 0 {
		t.Errorf("caption chain ran %d yt-dlp calls with Subtitles=false, want 0", runner.calls)
	}
	if hasPrefixArg(launched, "--sub-file=") || containsArg(launched, "--sid=1") {
		t.Errorf("launched args %v should carry no caption flags with Subtitles=false", launched)
	}
	if len(stages) != 1 || stages[0] != StagePlaying {
		t.Errorf("stages = %v, want only playing", stages)
	}
}

func TestMpvPlayContinuesWhenCaptionsFail(t *testing.T) {
	runner := &countingCaptionRunner{inner: &fakeCaptionRunner{err: fmt.Errorf("yt-dlp failed")}}
	var launched []string
	m := &Mpv{
		captions: NewCaptions(runner, config.DefaultSettings()),
		launcher: func(_ context.Context, args []string) error {
			launched = args
			return nil
		},
	}

	if _, err := m.Play(context.Background(), "https://youtu.be/x", Opts{
		Format:          format(1080),
		PlayerClient:    playerClient,
		Subtitles:       true,
		SubtitleDefault: "en",
		Progress:        func(Event) {},
	}); err != nil {
		t.Fatalf("Play with failing captions: %v", err)
	}
	if hasPrefixArg(launched, "--sub-file=") {
		t.Errorf("launched args %v should drop the sidecar when the caption chain fails", launched)
	}
}

func TestMpvPlayLocalArgs(t *testing.T) {
	title := "Local clip"
	var launched []string
	m := &Mpv{
		captions: NewCaptions(nil, config.DefaultSettings()),
		launcher: func(_ context.Context, args []string) error {
			launched = args
			return nil
		},
	}

	if _, err := m.PlayLocal(context.Background(), "/media/clip.mp4", Opts{
		Title:    &title,
		Progress: func(Event) {},
	}); err != nil {
		t.Fatalf("PlayLocal: %v", err)
	}
	if launched[len(launched)-1] != "/media/clip.mp4" {
		t.Errorf("launched args %v do not end with the local path", launched)
	}
	if !hasPrefixArg(launched, "--force-media-title=Local clip") {
		t.Errorf("launched args %v missing --force-media-title", launched)
	}
	if hasPrefixArg(launched, "--ytdl-") {
		t.Errorf("launched args %v should carry no yt-dlp flags for a local file", launched)
	}
}
