package player

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/fazaimron27/playshell/internal/config"
)

func TestVlcExecutable(t *testing.T) {
	v := NewVlc(config.DefaultSettings())
	if got := v.Executable(); got != "vlc" {
		t.Errorf("Vlc.Executable() = %q, want %q", got, "vlc")
	}
}

func TestVlcDemuxMrl(t *testing.T) {
	cases := []struct{ url, want string }{
		{"https://host/path", "https/avformat://host/path"},
		{"http://r5.sn.googlevideo.com/videoplayback?mime=video/mp4", "http/avformat://r5.sn.googlevideo.com/videoplayback?mime=video/mp4"},
		// A URL without "://" has no access to rewrite, so it passes through.
		{"/media/clip.mp4", "/media/clip.mp4"},
	}
	for _, c := range cases {
		if got := demuxMrl(c.url); got != c.want {
			t.Errorf("demuxMrl(%q) = %q, want %q", c.url, got, c.want)
		}
	}
}

func TestVlcParseStreamUrls(t *testing.T) {
	out := "WARNING: yt-dlp version notice\n\nhttps://video.example.com/v.m4s\nhttps://audio.example.com/a.webm\n"
	got := parseStreamUrls(out)
	want := []string{"https://video.example.com/v.m4s", "https://audio.example.com/a.webm"}
	if len(got) != len(want) {
		t.Fatalf("parseStreamUrls() = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("parseStreamUrls()[%d] = %q, want %q", i, got[i], want[i])
		}
	}
}

func TestVlcPlayArgsSplitRendition(t *testing.T) {
	title, author := "Big Buck Bunny", "Blender"
	args := vlcPlayArgs(
		[]string{"https://video.example.com/v.m4s", "https://audio.example.com/a.webm"},
		"/tmp/playshell-sub-x/sub.en.vtt",
		Opts{Title: &title, Author: &author},
	)

	if !containsArg(args, "-f") || !containsArg(args, "--no-video-title-show") || !containsArg(args, "--play-and-exit") {
		t.Errorf("vlcPlayArgs %v missing base flags", args)
	}
	if !containsArg(args, "https/avformat://video.example.com/v.m4s") {
		t.Errorf("vlcPlayArgs %v missing the MRL-rewritten video stream", args)
	}
	if !containsArg(args, "--input-slave=https/avformat://audio.example.com/a.webm") {
		t.Errorf("vlcPlayArgs %v missing the MRL-rewritten --input-slave audio", args)
	}
	if !hasPrefixArg(args, "--meta-title=Big Buck Bunny") {
		t.Errorf("vlcPlayArgs %v missing --meta-title", args)
	}
	if !hasPrefixArg(args, "--meta-artist=Blender") {
		t.Errorf("vlcPlayArgs %v missing --meta-artist", args)
	}
	if !hasPrefixArg(args, "--sub-file=/tmp/playshell-sub-x/sub.en.vtt") {
		t.Errorf("vlcPlayArgs %v missing --sub-file for the downloaded sidecar", args)
	}
	// The demuxer rides on the MRL, never as a global --demux flag (which
	// would also capture the caption sidecar).
	if containsArg(args, "--demux=avformat") {
		t.Errorf("vlcPlayArgs %v should not use the global --demux flag", args)
	}
}

func TestVlcPlayArgsMuxedRendition(t *testing.T) {
	args := vlcPlayArgs([]string{"https://muxed.example.com/stream.m4v"}, "", Opts{})
	if !containsArg(args, "https/avformat://muxed.example.com/stream.m4v") {
		t.Errorf("vlcPlayArgs %v missing the MRL-rewritten muxed stream", args)
	}
	for _, a := range args {
		if strings.HasPrefix(a, "--input-slave=") {
			t.Errorf("vlcPlayArgs %v should carry no --input-slave for a muxed stream", args)
		}
	}
	if hasPrefixArg(args, "--sub-file=") {
		t.Errorf("vlcPlayArgs %v should omit --sub-file when no sidecar was downloaded", args)
	}
}

func TestVlcPlayArgsOmitsBlankMeta(t *testing.T) {
	args := vlcPlayArgs([]string{"https://v.example.com/x.m4v"}, "", Opts{Title: strPtr("   ")})
	if hasPrefixArg(args, "--meta-title=") {
		t.Errorf("vlcPlayArgs %v should omit --meta-title for a blank title", args)
	}
	if hasPrefixArg(args, "--meta-artist=") {
		t.Errorf("vlcPlayArgs %v should omit --meta-artist when Author is nil", args)
	}
}

func TestVlcPlayArgsResume(t *testing.T) {
	start := int64(60000)
	args := vlcPlayArgs([]string{"https://v.example.com/x.m4v"}, "", Opts{StartPositionMs: &start})
	if !hasPrefixArg(args, "--start-time=60") {
		t.Errorf("vlcPlayArgs %v missing --start-time=60 for a 60s resume offset", args)
	}

	args = vlcPlayArgs([]string{"https://v.example.com/x.m4v"}, "", Opts{})
	if hasPrefixArg(args, "--start-time=") {
		t.Errorf("vlcPlayArgs %v should omit --start-time when no resume offset is set", args)
	}
}

func TestVlcLocalArgsOmitsDemuxRewrite(t *testing.T) {
	title := "Local clip"
	args := vlcLocalArgs("/media/clip.mp4", Opts{Title: &title})
	if !containsArg(args, "/media/clip.mp4") {
		t.Errorf("vlcLocalArgs %v missing the local path", args)
	}
	for _, a := range args {
		if strings.Contains(a, "/avformat") {
			t.Errorf("vlcLocalArgs %v should leave the demuxer alone for a local file", args)
		}
	}
	if !hasPrefixArg(args, "--meta-title=Local clip") {
		t.Errorf("vlcLocalArgs %v missing --meta-title", args)
	}
	if containsArg(args, "--sub-file=") || hasPrefixArg(args, "--sub-file=") {
		t.Errorf("vlcLocalArgs %v should carry no caption flag", args)
	}
}

func TestVlcPlayResolvesStreamsAndDownloadsCaptions(t *testing.T) {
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
	v := &Vlc{
		captions: NewCaptions(runner, config.DefaultSettings()),
		resolve: func(_ context.Context, url string, opts Opts) ([]string, error) {
			if opts.Format == "" || opts.PlayerClient == "" {
				return nil, fmt.Errorf("resolve got unresolved opts %+v", opts)
			}
			return []string{"https://video.example.com/v.m4s", "https://audio.example.com/a.webm"}, nil
		},
		launcher: func(_ context.Context, args []string) error {
			launched = args
			return nil
		},
	}

	var chapterEvents []int
	got, err := v.Play(context.Background(), "https://youtu.be/x", Opts{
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
	if !containsArg(launched, "https/avformat://video.example.com/v.m4s") ||
		!containsArg(launched, "--input-slave=https/avformat://audio.example.com/a.webm") {
		t.Errorf("launched args %v missing the MRL-rewritten split rendition", launched)
	}
	if !hasPrefixArg(launched, "--sub-file=") {
		t.Errorf("launched args %v missing --sub-file for the downloaded sidecar", launched)
	}
	if len(stages) < 3 || stages[0] != StageResolving || stages[1] != StageCaptions || stages[2] != StagePlaying {
		t.Errorf("stages = %v, want resolving, captions, playing", stages)
	}
}

func TestVlcPlaySkipsCaptionChainWhenDisabled(t *testing.T) {
	runner := &countingCaptionRunner{inner: &fakeCaptionRunner{}}
	var launched []string
	var stages []string
	v := &Vlc{
		captions: NewCaptions(runner, config.DefaultSettings()),
		resolve: func(context.Context, string, Opts) ([]string, error) {
			return []string{"https://muxed.example.com/stream.m4v"}, nil
		},
		launcher: func(_ context.Context, args []string) error {
			launched = args
			return nil
		},
	}

	_, err := v.Play(context.Background(), "https://youtu.be/x", Opts{
		Format:       format(1080),
		PlayerClient: playerClient,
		Subtitles:    false,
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
	if hasPrefixArg(launched, "--sub-file=") {
		t.Errorf("launched args %v should carry no caption flag with Subtitles=false", launched)
	}
	if len(stages) != 2 || stages[0] != StageResolving || stages[1] != StagePlaying {
		t.Errorf("stages = %v, want resolving then playing", stages)
	}
}

func TestVlcPlayErrorsWhenResolutionFails(t *testing.T) {
	v := &Vlc{
		captions: NewCaptions(nil, config.DefaultSettings()),
		resolve: func(context.Context, string, Opts) ([]string, error) {
			return nil, fmt.Errorf("yt-dlp returned no stream URL")
		},
		launcher: func(context.Context, []string) error {
			t.Error("launcher should not run when stream resolution fails")
			return nil
		},
	}
	if _, err := v.Play(context.Background(), "https://youtu.be/x", Opts{Progress: func(Event) {}}); err == nil {
		t.Error("Play with a failing resolver should return an error")
	}
}

func TestVlcPlayLocal(t *testing.T) {
	var launched []string
	v := &Vlc{
		captions: NewCaptions(nil, config.DefaultSettings()),
		launcher: func(_ context.Context, args []string) error {
			launched = args
			return nil
		},
	}
	title := "Local clip"
	if _, err := v.PlayLocal(context.Background(), "/media/clip.mp4", Opts{Title: &title, Progress: func(Event) {}}); err != nil {
		t.Fatalf("PlayLocal: %v", err)
	}
	if !containsArg(launched, "/media/clip.mp4") {
		t.Errorf("launched args %v missing the local path", launched)
	}
}
