package player

import (
	"context"
	"testing"

	"github.com/fazaimron27/playshell/internal/config"
)

// fakePlayer records what the facade dispatched so tests can assert the Opts
// threading without launching a real player.
type fakePlayer struct {
	executable string
	lastTarget string
	lastOpts   Opts
}

func (f *fakePlayer) Play(_ context.Context, url string, opts Opts) (Result, error) {
	f.lastTarget = url
	f.lastOpts = opts
	return Result{Reason: ReasonCompleted}, nil
}

func (f *fakePlayer) PlayLocal(_ context.Context, path string, opts Opts) (Result, error) {
	f.lastTarget = path
	f.lastOpts = opts
	return Result{Reason: ReasonCompleted}, nil
}

func (f *fakePlayer) Executable() string { return f.executable }

// installFake swaps the dispatch entry for name with a fresh fakePlayer and
// restores the original constructor on cleanup.
func installFake(t *testing.T, name string) *fakePlayer {
	t.Helper()
	orig, ok := backendConstructors[name]
	if !ok {
		t.Fatalf("backendConstructors has no %q entry", name)
	}
	fake := &fakePlayer{executable: name}
	backendConstructors[name] = func(config.Settings) Player { return fake }
	t.Cleanup(func() { backendConstructors[name] = orig })
	return fake
}

func TestNewPlaybackDispatchesToNamedBackend(t *testing.T) {
	for _, name := range []string{"mpv", "vlc", "ffplay"} {
		p := NewPlayback(name, config.DefaultSettings())
		if got := p.Executable(); got != name {
			t.Errorf("NewPlayback(%q).Executable() = %q, want %q", name, got, name)
		}
	}
}

func TestNewPlaybackUnknownPlayerFallsBackToDefault(t *testing.T) {
	p := NewPlayback("winamp", config.DefaultSettings())
	if got := p.Executable(); got != "mpv" {
		t.Errorf("NewPlayback(\"winamp\").Executable() = %q, want default %q", got, "mpv")
	}
}

func TestFormat(t *testing.T) {
	cases := []struct {
		height int
		want   string
	}{
		{1080, "bestvideo[height<=1080]+bestaudio/best"},
		{720, "bestvideo[height<=720]+bestaudio/best"},
		{2160, "bestvideo[height<=2160]+bestaudio/best"},
	}
	for _, c := range cases {
		if got := format(c.height); got != c.want {
			t.Errorf("format(%d) = %q, want %q", c.height, got, c.want)
		}
	}
}

func TestPlaybackThreadsMetaIntoOpts(t *testing.T) {
	fake := installFake(t, "vlc")
	title, author, fallback := "Big Buck Bunny", "Blender", "es"
	start := int64(60000)
	p := NewPlayback("vlc", config.Settings{
		Player:            "vlc",
		MaxHeight:         720,
		Subtitles:         true,
		SubtitleDefault:   "en",
		SubtitleFallback:  &fallback,
		SubtitleTranslate: true,
		SocketTimeout:     30,
	})

	got, err := p.Play(context.Background(), "https://www.youtube.com/watch?v=dQw4w9WgXcQ", Opts{
		Title:           &title,
		Author:          &author,
		StartPositionMs: &start,
	})
	if err != nil {
		t.Fatalf("Play: %v", err)
	}
	if got.Reason != ReasonCompleted {
		t.Errorf("Play reason = %q, want %q", got.Reason, ReasonCompleted)
	}
	if fake.lastTarget != "https://www.youtube.com/watch?v=dQw4w9WgXcQ" {
		t.Errorf("backend got url %q", fake.lastTarget)
	}
	if fake.lastOpts.Title == nil || *fake.lastOpts.Title != title {
		t.Errorf("backend Opts.Title = %v, want %q", fake.lastOpts.Title, title)
	}
	if fake.lastOpts.Author == nil || *fake.lastOpts.Author != author {
		t.Errorf("backend Opts.Author = %v, want %q", fake.lastOpts.Author, author)
	}
	if fake.lastOpts.StartPositionMs == nil || *fake.lastOpts.StartPositionMs != start {
		t.Errorf("backend Opts.StartPositionMs = %v, want %d", fake.lastOpts.StartPositionMs, start)
	}
	// Config-derived fields the facade must fill in.
	if want := "bestvideo[height<=720]+bestaudio/best"; fake.lastOpts.Format != want {
		t.Errorf("backend Opts.Format = %q, want %q", fake.lastOpts.Format, want)
	}
	if !fake.lastOpts.Subtitles {
		t.Error("backend Opts.Subtitles = false, want true from settings")
	}
	if fake.lastOpts.SubtitleDefault != "en" {
		t.Errorf("backend Opts.SubtitleDefault = %q, want %q", fake.lastOpts.SubtitleDefault, "en")
	}
	if fake.lastOpts.SubtitleFallback == nil || *fake.lastOpts.SubtitleFallback != fallback {
		t.Errorf("backend Opts.SubtitleFallback = %v, want %q", fake.lastOpts.SubtitleFallback, fallback)
	}
	if !fake.lastOpts.SubtitleTranslate {
		t.Error("backend Opts.SubtitleTranslate = false, want true from settings")
	}
	if fake.lastOpts.PlayerClient != "web_safari" {
		t.Errorf("backend Opts.PlayerClient = %q, want %q", fake.lastOpts.PlayerClient, "web_safari")
	}
	if fake.lastOpts.SubtitleClient != "default" {
		t.Errorf("backend Opts.SubtitleClient = %q, want %q", fake.lastOpts.SubtitleClient, "default")
	}
	// Progress defaults to a no-op so backends may call it unconditionally.
	if fake.lastOpts.Progress == nil {
		t.Error("backend Opts.Progress = nil, want defaulted no-op")
	}
}

func TestPlaybackPlayLocalThreadsMetaIntoOpts(t *testing.T) {
	fake := installFake(t, "mpv")
	title := "Local clip"
	p := NewPlayback("mpv", config.DefaultSettings())

	if _, err := p.PlayLocal(context.Background(), "/media/clip.mp4", Opts{Title: &title}); err != nil {
		t.Fatalf("PlayLocal: %v", err)
	}
	if fake.lastTarget != "/media/clip.mp4" {
		t.Errorf("backend got path %q", fake.lastTarget)
	}
	if fake.lastOpts.Title == nil || *fake.lastOpts.Title != title {
		t.Errorf("backend Opts.Title = %v, want %q", fake.lastOpts.Title, title)
	}
	if fake.lastOpts.Author != nil {
		t.Errorf("backend Opts.Author = %v, want nil when unset", *fake.lastOpts.Author)
	}
}

func TestPlaybackAppliesSettingsDefaults(t *testing.T) {
	fake := installFake(t, "ffplay")
	p := NewPlayback("ffplay", config.Settings{}) // zero-value settings

	if _, err := p.Play(context.Background(), "https://youtu.be/dQw4w9WgXcQ", Opts{}); err != nil {
		t.Fatalf("Play: %v", err)
	}
	if want := "bestvideo[height<=1080]+bestaudio/best"; fake.lastOpts.Format != want {
		t.Errorf("Format = %q, want default-height %q", fake.lastOpts.Format, want)
	}
	if fake.lastOpts.SubtitleDefault != "en" {
		t.Errorf("SubtitleDefault = %q, want default %q", fake.lastOpts.SubtitleDefault, "en")
	}
	if fake.lastOpts.SubtitleFallback != nil {
		t.Errorf("SubtitleFallback = %v, want nil default", *fake.lastOpts.SubtitleFallback)
	}
}
