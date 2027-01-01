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
// These are the Stage values of EventStage events.
const (
	StageResolving = "resolving"
	StageCaptions  = "captions"
	StagePlaying   = "playing"
)

// EventKind classifies a progress Event. The contract started stage-only;
// richer events join it with the subsystems that produce them (Control reports
// checkpoints, pause transitions, and controllability).
type EventKind int

const (
	// EventStage carries a playback stage name in Stage.
	EventStage EventKind = iota
	// EventPosition carries the current playhead in PositionMs. Reserved:
	// Control currently reports the playhead through EventCheckpoint only, so
	// nothing emits this yet.
	EventPosition
	// EventDuration carries the runtime in DurationMs. Reserved: Control
	// currently reports the runtime through EventCheckpoint only, so nothing
	// emits this yet.
	EventDuration
	// EventCheckpoint carries a resume checkpoint to persist (PositionMs and
	// DurationMs both set).
	EventCheckpoint
	// EventClearCheckpoint drops the stored resume checkpoint; no payload.
	EventClearCheckpoint
	// EventPaused carries a pause/resume transition in Paused. Only reported
	// on actual transitions, never for the state playback is already in.
	EventPaused
	// EventControl carries controllability in Control (ControlReady or
	// ControlNone). At most one Ready arrives per controllable play, and None
	// when the socket never connected or an established one later dropped.
	EventControl
	// EventChapters carries the video's chapter count in Chapters, reported
	// from the same metadata probe that selects a caption track.
	EventChapters
	// EventStream carries the resolved stream's shape in Shape ("split" or
	// "muxed"), reported by the pre-resolving backends (VLC, ffplay).
	EventStream
	// EventCaption carries what the caption preference chain resolved to in
	// Caption (zero Kind means none matched), reported before the fetch so
	// the Now Playing panel can show the concrete result.
	EventCaption
)

// Control values for EventControl events: the player can (ready) or cannot
// (none) be asked to quit over its control socket.
const (
	ControlReady = "ready"
	ControlNone  = "none"
)

// Event is one progress report a backend or Control sends through
// Opts.Progress. Only the fields its Kind names are meaningful.
type Event struct {
	Kind       EventKind
	Stage      string // EventStage
	PositionMs int64  // EventPosition, EventCheckpoint
	DurationMs int64  // EventDuration, EventCheckpoint
	Paused     bool   // EventPaused
	Control    string // EventControl
	Chapters   int    // EventChapters
	Shape      string // EventStream: "split" or "muxed"
	Caption    Track  // EventCaption: selected track; zero Kind means none
}

// ProgressFunc reports a playback Event to the UI. The facade defaults it to a
// no-op when unset, so backends may call it unconditionally.
type ProgressFunc func(Event)

// Opts holds the resolved playback options a backend receives. The Playback
// facade fills the config-derived fields from config.Settings; the caller
// supplies the per-play fields (Title, Author, Progress, StartPositionMs).
// Backends read Opts and never touch config themselves.
type Opts struct {
	// Format is the yt-dlp format string (see format).
	Format string
	// MaxHeight is the configured maximum video height. ffplay forces its own
	// single muxed format from this (best[height<=N]) because it can't
	// recombine split renditions.
	MaxHeight int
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
	// Progress reports playback Events (stages, checkpoints, pause, control
	// state); never nil after facade resolution.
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
// builds its backend.
var backendConstructors = map[string]func(config.Settings) Player{
	"mpv":    func(s config.Settings) Player { return NewMpv(s) },
	"vlc":    func(s config.Settings) Player { return NewVlc(s) },
	"ffplay": func(s config.Settings) Player { return NewFfplay(s) },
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
	resolved.MaxHeight = p.settings.MaxHeight
	resolved.Subtitles = p.settings.Subtitles
	resolved.SubtitleDefault = p.settings.SubtitleDefault
	resolved.SubtitleFallback = p.settings.SubtitleFallback
	resolved.SubtitleTranslate = p.settings.SubtitleTranslate
	resolved.PlayerClient = playerClient
	resolved.SubtitleClient = subtitleClient
	if resolved.Progress == nil {
		resolved.Progress = func(Event) {}
	}
	return resolved
}

// format builds the yt-dlp format string for maxHeight: it prefers video up
// to that height plus best audio, falling back to a single muxed stream. This
// is the split-rendition format the VLC pre-resolve path uses; ffplay forces
// its own single muxed format instead (see ffplayMuxedFormat).
func format(maxHeight int) string {
	return fmt.Sprintf("bestvideo[height<=%d]+bestaudio/best", maxHeight)
}
