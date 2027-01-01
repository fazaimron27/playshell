package player

import (
	"context"
	"fmt"
	"os/exec"
	"strings"

	"github.com/fazaimron27/playshell/internal/config"
)

// Mpv is the mpv playback backend. mpv drives yt-dlp itself, so the YouTube
// URL is handed to mpv directly and the stream is steered through mpv's own
// --ytdl-* options: the format preference and the forced player client
// (web_safari, for a fetchable stream).
//
// Captions can't come from that same pass: web_safari discards caption
// tracks unless a PO token is supplied, so the track is downloaded
// separately (with the subtitle client — see Captions) into a temp .vtt and
// handed to mpv as a sidecar, force-selected with --sid=1 so it shows
// without the user pressing v. The temp file is deleted when playback ends.
//
// mpv has no artist-override flag, so Opts.Author is ignored here; the title
// goes through --force-media-title.
//
// Playback runs through Control: the player is launched with a unique
// Unix-socket control endpoint (--input-ipc-server), which carries the JSON
// IPC quit, the observed properties (time-pos, duration, seekable, pause),
// and the end-file reason Control classifies the exit from.
type Mpv struct {
	captions *Captions
	// launcher runs the player with the built args, blocking until exit.
	// A seam so tests assert the launched args without spawning mpv; it is
	// installed as Control's launch seam.
	launcher func(ctx context.Context, args []string) error
}

var _ Player = (*Mpv)(nil)

// NewMpv builds the mpv backend for settings s. A nil caption runner (via
// NewCaptions) falls back to the real yt-dlp runner.
func NewMpv(s config.Settings) *Mpv {
	return &Mpv{
		captions: NewCaptions(nil, s),
		launcher: func(ctx context.Context, args []string) error {
			return exec.CommandContext(ctx, "mpv", args...).Run()
		},
	}
}

// Executable names the external executable: "mpv".
func (m *Mpv) Executable() string { return "mpv" }

// Play plays a YouTube url. mpv resolves the stream itself (no separate
// resolving stage); when Subtitles is on the caption chain runs first and its
// sidecar rides along, best-effort — a failed chain plays without captions
// rather than erroring.
func (m *Mpv) Play(ctx context.Context, url string, opts Opts) (Result, error) {
	var subFile string
	if opts.Subtitles {
		opts.Progress(Event{Kind: EventStage, Stage: StageCaptions})
		subFile = m.downloadCaptions(ctx, url, opts)
	}
	defer Cleanup(subFile)

	opts.Progress(Event{Kind: EventStage, Stage: StagePlaying})
	control := NewControl(KindMpv)
	control.launch = m.launcher
	return control.Run(ctx, func(endpoint string) []string {
		return append([]string{"--input-ipc-server=" + endpoint}, playArgs(url, subFile, opts)...)
	}, opts.Progress)
}

// PlayLocal plays a local media file path. Local files need no yt-dlp flags;
// mpv auto-loads a sidecar .srt/.vtt sitting next to the file.
func (m *Mpv) PlayLocal(ctx context.Context, path string, opts Opts) (Result, error) {
	opts.Progress(Event{Kind: EventStage, Stage: StagePlaying})
	control := NewControl(KindMpv)
	control.launch = m.launcher
	return control.Run(ctx, func(endpoint string) []string {
		return append([]string{"--input-ipc-server=" + endpoint}, localArgs(path, opts)...)
	}, opts.Progress)
}

// downloadCaptions runs the best-effort caption chain: probe, select,
// download. Any failure yields "" — the caller plays without captions.
//
// The selection prefs come from Opts rather than a stored Settings: Select
// reads exactly the three caption preference fields Opts already carries
// (SubtitleDefault, SubtitleFallback, SubtitleTranslate), so the backend
// stays a pure function of its inputs and needs no config copy.
func (m *Mpv) downloadCaptions(ctx context.Context, url string, opts Opts) string {
	probe, err := m.captions.Probe(ctx, url)
	if err != nil {
		opts.Progress(Event{Kind: EventCaption})
		return ""
	}
	prefs := config.Settings{
		SubtitleDefault:   opts.SubtitleDefault,
		SubtitleFallback:  opts.SubtitleFallback,
		SubtitleTranslate: opts.SubtitleTranslate,
	}
	track, err := Select(probe, prefs)
	if err != nil || track.Kind == "" {
		opts.Progress(Event{Kind: EventCaption})
		opts.Progress(Event{Kind: EventChapters, Chapters: Chapters(probe)})
		return ""
	}
	opts.Progress(Event{Kind: EventCaption, Caption: track})
	opts.Progress(Event{Kind: EventChapters, Chapters: Chapters(probe)})
	path, err := m.captions.Download(ctx, url, track)
	if err != nil {
		return ""
	}
	return path
}

// playArgs builds the mpv argument list for streaming url, with an optional
// downloaded caption sidecar path ("" means no sidecar). Exposed for testing
// so the constructed flags can be asserted without launching mpv.
//
// Only the stream player client is forced in --ytdl-raw-options; captions
// are fetched out-of-band (web_safari discards them), so no sub options
// belong in that pass.
func playArgs(url, subFile string, opts Opts) []string {
	args := []string{
		"--fs",
		"--ytdl-format=" + opts.Format,
		"--ytdl-raw-options=extractor-args=youtube:player_client=" + opts.PlayerClient,
	}
	args = append(args, resumeArgs(opts)...)
	args = append(args, titleArgs(opts)...)
	if subFile != "" {
		// mpv won't auto-select an external subtitle, so --sid=1 forces it.
		args = append(args, "--sub-file="+subFile, "--sid=1")
	}
	return append(args, url)
}

// localArgs builds the mpv argument list for a local media path: no yt-dlp
// flags, but the same title and resume handling as the streaming path.
func localArgs(path string, opts Opts) []string {
	args := []string{"--fs"}
	args = append(args, resumeArgs(opts)...)
	args = append(args, titleArgs(opts)...)
	return append(args, path)
}

// resumeArgs maps a positive resume offset to mpv's --start in seconds.
func resumeArgs(opts Opts) []string {
	if opts.StartPositionMs == nil || *opts.StartPositionMs <= 0 {
		return nil
	}
	ms := *opts.StartPositionMs
	if ms%1000 == 0 {
		return []string{fmt.Sprintf("--start=%d", ms/1000)}
	}
	return []string{fmt.Sprintf("--start=%.3f", float64(ms)/1000)}
}

// titleArgs forces the display title. A pre-resolved stream carries no title
// metadata, so mpv shows "unknown title" unless one is forced; omitted when
// nil or blank so mpv keeps whatever it can infer. mpv has no artist flag,
// so Author is ignored (documented on the type).
func titleArgs(opts Opts) []string {
	if opts.Title == nil {
		return nil
	}
	trimmed := strings.TrimSpace(*opts.Title)
	if trimmed == "" {
		return nil
	}
	return []string{"--force-media-title=" + trimmed}
}
