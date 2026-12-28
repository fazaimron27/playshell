package player

import (
	"context"
	"fmt"

	"github.com/fazaimron27/playshell/internal/config"
)

// playerClient is the yt-dlp YouTube player client forced for stream
// resolution. web_safari yields HLS URLs a plain HTTP client can fetch
// (most other clients return signed URLs that 403), but YouTube discards
// its caption tracks on that client without a PO token — hence the separate
// subtitleClient below. Mirrors playmark's Playmark.Player.Playback.
const playerClient = "web_safari"

// subtitleClient is the yt-dlp client used to download captions. The
// default client exposes caption tracks token-free (unlike web_safari, which
// drops them), though its stream URLs 403 — so captions download with this
// client while streams resolve with playerClient. The two are mutually
// exclusive; captions can't ride along with stream resolution.
const subtitleClient = "default"

// Playback end reasons carried by Result.Reason. A playback failure is
// returned as an error instead, mirroring playmark's {:error, reason}.
const (
	ReasonCompleted = "completed"
	ReasonStopped   = "stopped"
	ReasonUnknown   = "unknown"
)

// Progress stages backends report through Opts.Progress as playback advances.
// Richer events (positions, chapters, pause, control state) join the contract
// with the backends that produce them.
const (
	StageResolving = "resolving"
	StageCaptions  = "captions"
	StagePlaying   = "playing"
)

// ProgressFunc reports a playback stage to the UI. The facade defaults it to a
// no-op when unset, so backends may call it unconditionally.
type ProgressFunc func(stage string)

// Opts holds the resolved playback options a backend receives. The Playback
// facade fills the config-derived fields from config.Settings; the caller
// supplies the per-play fields (Title, Author, Progress, StartPositionMs).
// Backends read Opts and never touch config themselves.
type Opts struct {
	// Format is the yt-dlp format string (see format).
	Format string
	// Subtitles enables caption downloading at all.
	Subtitles bool
	// SubtitleDefault is the first-choice language code for uploader-provided
	// captions (e.g. "en").
	SubtitleDefault string
	// SubtitleFallback is the second-choice language for uploader captions,
	// tried when no track matches SubtitleDefault. nil means no fallback.
	SubtitleFallback *string
	// SubtitleTranslate allows a machine-translated auto caption track to
	// satisfy either requested language when no uploader track matches.
	SubtitleTranslate bool
	// PlayerClient is the yt-dlp client forced for stream resolution.
	PlayerClient string
	// SubtitleClient is the yt-dlp client used for caption downloads.
	SubtitleClient string
	// Progress reports playback stages; never nil after facade resolution.
	Progress ProgressFunc
	// StartPositionMs is a persisted resume offset; nil starts from the
	// beginning.
	StartPositionMs *int64
	// Title is the display title handed to the player (a pre-resolved stream
	// URL carries no metadata, so the player would otherwise show its own
	// placeholder). nil or blank means no title flag is added.
	Title *string
	// Author is the display artist (the YouTube channel) handed to the
	// player. Only VLC consumes it; mpv and ffplay ignore it. nil or blank
	// means no artist flag is added.
	Author *string
}

// Result is how a playback ended cleanly. See the Reason* constants.
type Result struct {
	// Reason is one of ReasonCompleted, ReasonStopped, or ReasonUnknown.
	Reason string
}

// Player is the contract a media-player backend implements. Playback is the
// public facade the rest of the app talks to; keeping the players behind one
// contract lets them diverge where they must (mpv drives yt-dlp itself, VLC
// and ffplay pre-resolve streams; mpv and VLC download caption sidecars while
// ffplay skips captions). Backend argument construction stays directly
// testable without launching a player.
type Player interface {
	// Play plays a YouTube url, blocking until the player exits.
	Play(ctx context.Context, url string, opts Opts) (Result, error)
	// PlayLocal plays a local media file path, blocking until the player exits.
	PlayLocal(ctx context.Context, path string, opts Opts) (Result, error)
	// Executable names the external executable the backend shells out to
	// (e.g. "mpv").
	Executable() string
}

// Playback is the playback facade: it resolves config into Opts and
// dispatches to the backend for the configured player. Callers (the TUI)
// talk only to this, never to a backend directly.
type Playback struct {
	settings config.Settings
	backend  Player
}

var _ Player = (*Playback)(nil)

// backendConstructors maps a configured player name to the constructor that
// builds its backend. The stub entries stand in until tasks 4.3-4.5 land the
// real mpv, VLC, and ffplay backends; each reports its configured name from
// Executable, so dispatch stays observable. Later tasks replace the entries
// without touching the facade.
var backendConstructors = map[string]func(config.Settings) Player{
	"mpv":    func(config.Settings) Player { return &stubBackend{name: "mpv"} },
	"vlc":    func(config.Settings) Player { return &stubBackend{name: "vlc"} },
	"ffplay": func(config.Settings) Player { return &stubBackend{name: "ffplay"} },
}

// NewPlayback builds the playback facade for playerName ("mpv", "vlc", or
// "ffplay"), resolved against s. An unknown name falls back to the default
// player mpv — config.Load already validates the player key, so this is
// defense in depth rather than a reachable error. A zero MaxHeight or
// SubtitleDefault falls back to the built-in default, mirroring the sources
// package's read-site defaults; the boolean settings (Subtitles,
// SubtitleTranslate) are taken as given, so callers should build Settings
// via config.Load or config.DefaultSettings.
func NewPlayback(playerName string, s config.Settings) Player {
	defaults := config.DefaultSettings()
	if s.MaxHeight <= 0 {
		s.MaxHeight = defaults.MaxHeight
	}
	if s.SubtitleDefault == "" {
		s.SubtitleDefault = defaults.SubtitleDefault
	}
	name := playerName
	if _, ok := backendConstructors[name]; !ok {
		name = defaults.Player
	}
	return &Playback{
		settings: s,
		backend:  backendConstructors[name](s),
	}
}

// Play resolves opts against config and dispatches to the backend.
func (p *Playback) Play(ctx context.Context, url string, opts Opts) (Result, error) {
	return p.backend.Play(ctx, url, p.resolve(opts))
}

// PlayLocal resolves opts against config and dispatches to the backend. Local
// files need no stream resolution or subtitle download, so the path goes
// straight through.
func (p *Playback) PlayLocal(ctx context.Context, path string, opts Opts) (Result, error) {
	return p.backend.PlayLocal(ctx, path, p.resolve(opts))
}

// Executable reports the selected backend's external executable.
func (p *Playback) Executable() string { return p.backend.Executable() }

// resolve fills the config-derived Opts fields, keeping the caller's per-play
// fields (Title, Author, Progress, StartPositionMs). Progress defaults to a
// no-op so backends may report unconditionally.
func (p *Playback) resolve(opts Opts) Opts {
	resolved := opts
	resolved.Format = format(p.settings.MaxHeight)
	resolved.Subtitles = p.settings.Subtitles
	resolved.SubtitleDefault = p.settings.SubtitleDefault
	resolved.SubtitleFallback = p.settings.SubtitleFallback
	resolved.SubtitleTranslate = p.settings.SubtitleTranslate
	resolved.PlayerClient = playerClient
	resolved.SubtitleClient = subtitleClient
	if resolved.Progress == nil {
		resolved.Progress = func(string) {}
	}
	return resolved
}

// format builds the yt-dlp format string for maxHeight: it prefers video up
// to that height plus best audio, falling back to a single muxed stream. This
// is the split-rendition format the VLC and ffplay pre-resolve paths use.
func format(maxHeight int) string {
	return fmt.Sprintf("bestvideo[height<=%d]+bestaudio/best", maxHeight)
}

// stubBackend stands in for the real backends until tasks 4.3-4.5 land them.
// It reports its configured name and returns a clean result without doing IO.
type stubBackend struct {
	name string
}

var _ Player = (*stubBackend)(nil)

func (b *stubBackend) Play(_ context.Context, _ string, _ Opts) (Result, error) {
	return Result{Reason: ReasonUnknown}, nil
}

func (b *stubBackend) PlayLocal(_ context.Context, _ string, _ Opts) (Result, error) {
	return Result{Reason: ReasonUnknown}, nil
}

func (b *stubBackend) Executable() string { return b.name }
