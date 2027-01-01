package player

import (
	"context"
	"fmt"
	"os/exec"
	"strconv"
	"strings"

	"github.com/fazaimron27/playshell/internal/config"
)

// Vlc is the VLC playback backend. VLC can't fetch YouTube pages, so unlike
// mpv this backend does the yt-dlp work itself before launching the player:
//
//  1. resolve the raw stream URL(s) with `yt-dlp -g` (a split video+audio
//     rendition comes back as two URLs, recombined via --input-slave);
//  2. when captions are enabled, download the subtitle track (via Captions)
//     and hand it to VLC as --sub-file=;
//  3. play, then delete the temp subtitle file.
//
// Captions are best-effort: a video with no matching subtitle track just
// plays without one — never an error. The stream client forced on the -g call
// is web_safari (see playerClient) because most other clients return signed
// URLs a plain HTTP client like VLC gets HTTP 403 from.
//
// VLC has both --meta-title and --meta-artist, so Opts.Author is consumed
// here (unlike mpv and ffplay).
//
// Playback runs through Control: VLC exposes its RC interface on an ephemeral
// loopback port (--extraintf=rc --rc-host=), which Control polls for the
// position cycle (get_time -> get_length -> status) and asks to `shutdown` —
// VLC's RC `quit` ends only the control session, not the player.
type Vlc struct {
	captions *Captions
	// resolve runs `yt-dlp -g` and returns the stream URLs. A seam so tests
	// assert the resolved args without spawning yt-dlp.
	resolve func(ctx context.Context, url string, opts Opts) ([]string, error)
	// launcher runs the player with the built args, blocking until exit.
	// A seam so tests assert the launched args without spawning VLC; it is
	// installed as Control's launch seam.
	launcher func(ctx context.Context, args []string) error
}

var _ Player = (*Vlc)(nil)

// NewVlc builds the VLC backend for settings s. A zero SocketTimeout falls
// back to the built-in default of 30 seconds, mirroring NewCaptions.
func NewVlc(s config.Settings) *Vlc {
	timeout := s.SocketTimeout
	if timeout <= 0 {
		timeout = 30
	}
	return &Vlc{
		captions: NewCaptions(nil, s),
		resolve: func(ctx context.Context, url string, opts Opts) ([]string, error) {
			return resolveVlcStreams(ctx, url, opts, timeout)
		},
		launcher: func(ctx context.Context, args []string) error {
			return exec.CommandContext(ctx, "vlc", args...).Run()
		},
	}
}

// Executable names the external executable: "vlc".
func (v *Vlc) Executable() string { return "vlc" }

// Play plays a YouTube url: resolve the stream(s) with yt-dlp, download the
// caption sidecar when Subtitles is on, then launch VLC. A resolution
// failure is an error; a caption failure is not (the play continues without
// captions).
func (v *Vlc) Play(ctx context.Context, url string, opts Opts) (Result, error) {
	opts.Progress(Event{Kind: EventStage, Stage: StageResolving})
	urls, err := v.resolve(ctx, url, opts)
	if err != nil {
		return Result{Reason: ReasonUnknown}, err
	}
	opts.Progress(Event{Kind: EventStream, Shape: streamShape(urls)})

	var subFile string
	if opts.Subtitles {
		opts.Progress(Event{Kind: EventStage, Stage: StageCaptions})
		subFile = v.downloadCaptions(ctx, url, opts)
	}
	defer Cleanup(subFile)

	opts.Progress(Event{Kind: EventStage, Stage: StagePlaying})
	control := NewControl(KindVlc)
	control.launch = v.launcher
	return control.Run(ctx, func(endpoint string) []string {
		return append(vlcControlArgs(endpoint), vlcPlayArgs(urls, subFile, opts)...)
	}, opts.Progress)
}

// PlayLocal plays a local media file path. Local files need no yt-dlp flags
// and no demuxer rewrite (VLC's own demuxers handle the common containers);
// VLC auto-loads a sidecar .srt/.vtt sitting next to the file.
func (v *Vlc) PlayLocal(ctx context.Context, path string, opts Opts) (Result, error) {
	opts.Progress(Event{Kind: EventStage, Stage: StagePlaying})
	control := NewControl(KindVlc)
	control.launch = v.launcher
	return control.Run(ctx, func(endpoint string) []string {
		return append(vlcControlArgs(endpoint), vlcLocalArgs(path, opts)...)
	}, opts.Progress)
}

// vlcControlArgs exposes VLC's RC interface on the control endpoint Control
// generated: --no-one-instance keeps an already-running VLC from swallowing
// the session, and --rc-host binds the socket Control connects to. Mirrors
// playmark's control_args for the vlc backend.
func vlcControlArgs(endpoint string) []string {
	return []string{"--no-one-instance", "--extraintf=rc", "--rc-host=" + endpoint}
}

// streamShape names the resolved rendition's shape: two URLs mean a split
// video+audio pair, one a single muxed stream (playmark's stream_shape/1).
func streamShape(urls []string) string {
	if len(urls) > 1 {
		return "split"
	}
	return "muxed"
}

// downloadCaptions runs the best-effort caption chain: probe, select,
// download. Any failure yields "" — the caller plays without captions.
// Same shape as Mpv's chain; the selection prefs come from Opts, not a
// stored Settings, keeping the backend a pure function of its inputs.
func (v *Vlc) downloadCaptions(ctx context.Context, url string, opts Opts) string {
	probe, err := v.captions.Probe(ctx, url)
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
	path, err := v.captions.Download(ctx, url, track)
	if err != nil {
		return ""
	}
	return path
}

// resolveVlcStreams runs `yt-dlp -g` for url and returns the stream URLs in
// order (one muxed, or video + audio for a split rendition). yt-dlp writes
// warnings (e.g. version notices) to stderr, which is merged into the output;
// parseStreamUrls keeps only the lines that are actually URLs. The socket
// timeout bounds each yt-dlp socket read/connect so a black-holed network
// can't hang stream resolution forever.
func resolveVlcStreams(ctx context.Context, url string, opts Opts, socketTimeout int) ([]string, error) {
	args := []string{
		"--socket-timeout", strconv.Itoa(socketTimeout),
		"--extractor-args", "youtube:player_client=" + opts.PlayerClient,
		"-f", opts.Format,
		"-g",
		url,
	}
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

// parseStreamUrls extracts the playable stream URLs from yt-dlp -g output,
// in order, dropping any non-URL lines (warnings, blank lines).
func parseStreamUrls(output string) []string {
	var urls []string
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "http") {
			urls = append(urls, line)
		}
	}
	return urls
}

// vlcPlayArgs builds the VLC argument list for the resolved stream urls (one
// muxed, or video + audio for a split rendition) plus an optional downloaded
// caption sidecar path ("" means no sidecar). Exposed for testing so the
// constructed flags can be asserted without launching VLC.
//
// The forced demuxer rides on each stream's MRL, never as a global
// --demux=avformat flag: that flag is global in the literal sense and also
// captured the --sub-file sidecar, opening the .vtt with avformat instead of
// VLC's native webvtt demuxer — "no spu decoder modules matched" /
// "Unidentified codec". Item-scoped --demux= after the input does not work
// either: the --input-slave belongs to the same input item and inherits it.
// So both the video stream and the audio slave carry https/avformat://
// MRLs — the slave is HLS too and needs the same segment tolerance.
func vlcPlayArgs(urls []string, subFile string, opts Opts) []string {
	args := []string{"-f", "--no-video-title-show", "--play-and-exit"}
	args = append(args, vlcResumeArgs(opts)...)
	if len(urls) > 0 {
		args = append(args, demuxMrl(urls[0]))
	}
	if len(urls) > 1 {
		args = append(args, "--input-slave="+demuxMrl(urls[1]))
	}
	if subFile != "" {
		args = append(args, "--sub-file="+subFile)
	}
	return append(args, vlcMetaArgs(opts)...)
}

// vlcLocalArgs builds the VLC argument list for a local media path: no
// demuxer rewrite (VLC's native demuxers handle the common containers), but
// the same resume and metadata handling as the streaming path.
func vlcLocalArgs(path string, opts Opts) []string {
	args := []string{"-f", "--no-video-title-show", "--play-and-exit"}
	args = append(args, vlcResumeArgs(opts)...)
	args = append(args, path)
	return append(args, vlcMetaArgs(opts)...)
}

// demuxMrl rewrites a stream URL so VLC opens it with ffmpeg's demuxer:
// "https://host/path" becomes "https/avformat://host/path". VLC's own
// adaptive demuxer probes the first HLS segment to determine the container
// format, so one failed (403) segment aborts the whole input — the "opens
// then closes" with "Failed to create demuxer (nil) Unknown". ffmpeg's
// demuxer retries and skips instead. A URL without "://" has no access to
// rewrite and passes through unchanged.
func demuxMrl(url string) string {
	i := strings.Index(url, "://")
	if i < 0 {
		return url
	}
	return url[:i] + "/avformat" + url[i:]
}

// vlcResumeArgs maps a positive resume offset to VLC's --start-time in
// seconds. Same rounding rule as mpv's resumeArgs (whole seconds print
// plain, otherwise three decimals).
func vlcResumeArgs(opts Opts) []string {
	if opts.StartPositionMs == nil || *opts.StartPositionMs <= 0 {
		return nil
	}
	ms := *opts.StartPositionMs
	if ms%1000 == 0 {
		return []string{fmt.Sprintf("--start-time=%d", ms/1000)}
	}
	return []string{fmt.Sprintf("--start-time=%.3f", float64(ms)/1000)}
}

// vlcMetaArgs forces the display metadata. A pre-resolved HLS stream carries
// no metadata, so VLC shows "unknown title / unknown artist" unless set; the
// channel becomes the artist. Each flag is omitted when its value is nil or
// blank. This is distinct from --no-video-title-show, which only suppresses
// the transient on-video filename overlay.
func vlcMetaArgs(opts Opts) []string {
	var args []string
	if opts.Title != nil {
		if trimmed := strings.TrimSpace(*opts.Title); trimmed != "" {
			args = append(args, "--meta-title="+trimmed)
		}
	}
	if opts.Author != nil {
		if trimmed := strings.TrimSpace(*opts.Author); trimmed != "" {
			args = append(args, "--meta-artist="+trimmed)
		}
	}
	return args
}
