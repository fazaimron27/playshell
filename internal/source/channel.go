package source

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os/exec"
	"strconv"
	"strings"

	"github.com/fazaimron27/playshell/internal/config"
	"github.com/fazaimron27/playshell/internal/youtube"
)

// fieldSep separates the fields of a yt-dlp --print template: the ASCII Unit
// Separator (0x1F), a control character that never appears in a video title, so
// a title containing pipes or tabs cannot be mistaken for a field boundary.
const fieldSep = "\x1f"

// videoPrintTemplate is the --print template for a flat-playlist video listing.
// Tasks 3.3/3.4 (search, explore) reuse it through parseVideoLines.
const videoPrintTemplate = "%(id)s" + fieldSep + "%(title)s" + fieldSep + "%(live_status)s" +
	fieldSep + "%(duration)s" + fieldSep + "%(view_count)s"

// playlistPrintTemplate is the --print template for a channel's Playlists tab.
const playlistPrintTemplate = "%(extractor_key)s" + fieldSep + "%(id)s" + fieldSep +
	"%(title)s" + fieldSep + "%(url)s"

// LiveStatus tags a video by its broadcast state, mirroring playmark's :live tag.
type LiveStatus int

const (
	// None is a regular upload with no badge, and the zero value so an absent
	// field parses to it.
	None LiveStatus = iota
	Live
	Ended
	Upcoming
)

// String names the tag for footer/badge rendering.
func (l LiveStatus) String() string {
	switch l {
	case Live:
		return "live"
	case Ended:
		return "ended"
	case Upcoming:
		return "upcoming"
	default:
		return "none"
	}
}

// Video is one row of a channel listing. Author, Duration, and Views are
// pointers because a source may legitimately omit them: Author is nil until
// enrichment (or when an oEmbed lookup failed), and Duration/Views are nil when
// yt-dlp reported "NA" or the field was absent from the line.
type Video struct {
	ID       string
	Title    string
	URL      string
	Author   *string
	Duration *int
	Views    *int
	Live     LiveStatus
}

// PlaylistContainer is a non-playable playlist published on a channel's
// Playlists tab. Callers open one through the YouTubePlaylist source (task 3.5).
type PlaylistContainer struct {
	ID    string
	Title string
	URL   string
}

// Tab selects which channel page a listing reads.
type Tab int

const (
	TabVideos Tab = iota
	TabStreams
)

// Segment returns the channel-page path segment for the tab.
func (t Tab) Segment() string {
	if t == TabStreams {
		return "streams"
	}
	return "videos"
}

// ChannelStore reads a YouTube channel's listings with yt-dlp, without
// downloading anything and without an API key. It mirrors playmark's
// Playmark.Source.Channel.
type ChannelStore interface {
	// ListVideos returns the channel's playable rows, newest first, enriched
	// with oEmbed titles and authors.
	ListVideos(ctx context.Context, url string, tab Tab) ([]Video, error)
	// ListPlaylists returns the channel's non-playable playlist containers.
	ListPlaylists(ctx context.Context, url string) ([]PlaylistContainer, error)
}

// Runner executes yt-dlp and returns its combined output, so the external
// command is injectable in tests.
type Runner interface {
	Run(ctx context.Context, args []string) (string, error)
}

// ExecRunner runs yt-dlp through os/exec, merging stderr into stdout the way
// playmark's System.cmd call does (stderr_to_stdout: true).
type ExecRunner struct{}

var _ Runner = ExecRunner{}

// Run executes `yt-dlp args...`. A non-zero exit is returned as an error naming
// the exit code and the trimmed output; a failure to start the binary is
// returned as-is.
func (ExecRunner) Run(ctx context.Context, args []string) (string, error) {
	out, err := exec.CommandContext(ctx, "yt-dlp", args...).CombinedOutput()
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return string(out), fmt.Errorf("yt-dlp failed (exit %d): %s", exitErr.ExitCode(), strings.TrimSpace(string(out)))
		}
		return string(out), err
	}
	return string(out), nil
}

// YtDlpChannelStore is the ChannelStore backed by shelling out to yt-dlp.
type YtDlpChannelStore struct {
	runner        Runner
	metadata      MetadataStore
	cache         *Cache
	enricher      *enricher
	limit         int
	socketTimeout int
	concurrency   int
}

var _ ChannelStore = (*YtDlpChannelStore)(nil)

// NewChannelStore builds a channel source. runner nil falls back to ExecRunner,
// metadata nil to an OEmbed store built from s (so the configured
// oembed_timeout_ms is honored), and cache nil to a fresh default-sized Cache.
// Non-positive limit/timeout/concurrency values in s fall back to the built-in
// defaults, mirroring playmark's read-site defaults.
func NewChannelStore(runner Runner, metadata MetadataStore, cache *Cache, s config.Settings) *YtDlpChannelStore {
	defaults := config.DefaultSettings()
	if runner == nil {
		runner = ExecRunner{}
	}
	if metadata == nil {
		metadata = NewOEmbed(nil, s)
	}
	if cache == nil {
		cache = NewCache(DefaultMaxEntries)
	}
	if s.ChannelLimit <= 0 {
		s.ChannelLimit = defaults.ChannelLimit
	}
	if s.SocketTimeout <= 0 {
		s.SocketTimeout = defaults.SocketTimeout
	}
	if s.OembedConcurrency <= 0 {
		s.OembedConcurrency = defaults.OembedConcurrency
	}
	return &YtDlpChannelStore{
		runner:        runner,
		metadata:      metadata,
		cache:         cache,
		enricher:      newEnricher(metadata, cache, s),
		limit:         s.ChannelLimit,
		socketTimeout: s.SocketTimeout,
		concurrency:   s.OembedConcurrency,
	}
}

// ListVideos fetches a bounded flat-playlist listing of the channel's selected
// tab and enriches each row's title and author through oEmbed.
func (c *YtDlpChannelStore) ListVideos(ctx context.Context, channelURL string, tab Tab) ([]Video, error) {
	target, err := tabURL(channelURL, tab.Segment())
	if err != nil {
		return nil, err
	}
	args := []string{
		"--socket-timeout", strconv.Itoa(c.socketTimeout),
		"--playlist-end", strconv.Itoa(c.limit),
		"--flat-playlist",
		"--print", videoPrintTemplate,
		target,
	}

	out, err := c.runner.Run(ctx, args)
	if err != nil {
		return nil, err
	}
	return c.enrichTitles(ctx, parseVideoLines(out)), nil
}

// Name resolves the channel's display name with a one-item flat listing,
// reading the playlist-level %(playlist_uploader)s field (the video-level
// channel/uploader fields are "NA" under --flat-playlist). Mirrors playmark's
// Playmark.Source.Channel.name/1.
func (c *YtDlpChannelStore) Name(ctx context.Context, channelURL string) (string, error) {
	args := []string{
		"--socket-timeout", strconv.Itoa(c.socketTimeout),
		"--playlist-items", "1",
		"--flat-playlist",
		"--print", "%(playlist_uploader)s",
		channelURL,
	}
	out, err := c.runner.Run(ctx, args)
	if err != nil {
		return "", err
	}
	name := firstNonEmptyLine(out)
	if name == "" || name == "NA" {
		return "", errors.New("could not read channel name")
	}
	return name, nil
}

// ListPlaylists fetches the channel's Playlists tab and parses the playlist
// containers from it. These rows are not playable; a caller opens one through
// the YouTubePlaylist source.
func (c *YtDlpChannelStore) ListPlaylists(ctx context.Context, channelURL string) ([]PlaylistContainer, error) {
	target, err := tabURL(channelURL, "playlists")
	if err != nil {
		return nil, err
	}
	args := []string{
		"--socket-timeout", strconv.Itoa(c.socketTimeout),
		"--playlist-end", strconv.Itoa(c.limit),
		"--flat-playlist",
		"--print", playlistPrintTemplate,
		target,
	}

	out, err := c.runner.Run(ctx, args)
	if err != nil {
		return nil, err
	}
	return parsePlaylistLines(out), nil
}

// tabURL appends a channel-page segment to the canonical bare channel URL, so a
// stored URL that already carries a tab does not become /videos/streams.
func tabURL(channelURL, segment string) (string, error) {
	canonical, err := youtube.CanonicalChannelURL(channelURL)
	if err != nil {
		return "", err
	}
	u, err := url.Parse(canonical)
	if err != nil {
		return "", err
	}
	u.Path = strings.TrimRight(u.Path, "/") + "/" + segment
	u.RawQuery = ""
	u.Fragment = ""
	return u.String(), nil
}

// enrichTitles replaces each flat-playlist title with its oEmbed title and
// attaches the channel name as Author through the shared enricher (see
// enrich.go).
func (c *YtDlpChannelStore) enrichTitles(ctx context.Context, videos []Video) []Video {
	return c.enricher.enrichTitles(ctx, videos)
}

// parseVideoLines parses yt-dlp flat-playlist output (the videoPrintTemplate
// fields, one row per line) into Video values. Lines without the field separator
// are yt-dlp chatter (warnings, version notices) and are dropped.
//
// Shorter lines still parse: a 3-field line (no duration/views) leaves both nil,
// and a 2-field legacy line also defaults Live to None, so a source with an
// older template keeps working.
func parseVideoLines(output string) []Video {
	var videos []Video
	for _, raw := range strings.Split(output, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || !strings.Contains(line, fieldSep) {
			continue
		}
		fields := strings.SplitN(line, fieldSep, 5)

		id := fields[0]
		videos = append(videos, Video{
			ID:       id,
			Title:    fields[1],
			URL:      "https://www.youtube.com/watch?v=" + id,
			Live:     parseLiveStatus(fieldAt(fields, 2)),
			Duration: parseInt(fieldAt(fields, 3)),
			Views:    parseInt(fieldAt(fields, 4)),
		})
	}
	return videos
}

// parsePlaylistLines parses channel Playlists-tab output into canonical playlist
// containers, keeping only rows from the YoutubeTab extractor with a real title
// and a URL that canonicalizes to a playlist.
func parsePlaylistLines(output string) []PlaylistContainer {
	var containers []PlaylistContainer
	for _, raw := range strings.Split(output, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || !strings.Contains(line, fieldSep) {
			continue
		}
		fields := strings.SplitN(line, fieldSep, 4)
		if len(fields) < 4 || fields[0] != "YoutubeTab" {
			continue
		}
		title := strings.TrimSpace(fields[2])
		if title == "" || title == "NA" {
			continue
		}
		canonical, err := youtube.CanonicalPlaylistURL(fields[3])
		if err != nil {
			continue
		}
		containers = append(containers, PlaylistContainer{
			ID:    fields[1],
			Title: title, // the trimmed value the check above accepted
			URL:   canonical,
		})
	}
	return containers
}

// fieldAt returns the i-th field, or "" when the line was shorter.
func fieldAt(fields []string, i int) string {
	if i < len(fields) {
		return fields[i]
	}
	return ""
}

// parseLiveStatus normalizes yt-dlp's live_status string to a LiveStatus tag.
// "is_live" is a running broadcast; "was_live" and "post_live" are finished
// ones (the latter is the window just after a stream ends); "is_upcoming" is
// scheduled. Everything else — "not_live", "NA", absent — is an ordinary video.
func parseLiveStatus(status string) LiveStatus {
	switch status {
	case "is_live":
		return Live
	case "was_live", "post_live":
		return Ended
	case "is_upcoming":
		return Upcoming
	default:
		return None
	}
}

// parseInt parses a yt-dlp integer field (duration in seconds, view count) into
// an int pointer, or nil when the field is absent, blank, or "NA" — so a source
// that omits it renders as an empty cell rather than failing the parse.
func parseInt(value string) *int {
	if value == "" || value == "NA" {
		return nil
	}
	n, err := strconv.Atoi(strings.TrimSpace(value))
	if err != nil {
		return nil
	}
	return &n
}
