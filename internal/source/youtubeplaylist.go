package source

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"

	"github.com/fazaimron27/playshell/internal/config"
)

// playlistVideoPrintTemplate extends videoPrintTemplate's field order
// (id / title / live_status / duration / view_count) with the extractor key in
// front and the channel at the end: a playlist mixes videos with containers and
// other row kinds, and parsePlaylistVideoLines keeps only the rows from the
// Youtube extractor, using the channel as the author. It mirrors playmark's
// Playmark.Source.YouTubePlaylist.
const playlistVideoPrintTemplate = "%(extractor_key)s" + fieldSep + videoPrintTemplate + fieldSep + "%(channel)s"

// YouTubePlaylistStore reads a YouTube playlist's current entries with yt-dlp,
// without downloading media. It mirrors playmark's Playmark.Source.YouTubePlaylist.
type YouTubePlaylistStore interface {
	// ListVideos returns up to the configured number of currently available
	// playlist videos, in source order, each converted to a canonical
	// single-video watch URL.
	ListVideos(ctx context.Context, url string) ([]Video, error)
	// Metadata resolves the playlist's title and channel from a bounded
	// --dump-single-json listing. Mirrors playmark's
	// Playmark.Source.YouTubePlaylist.metadata/1.
	Metadata(ctx context.Context, url string) (PlaylistMetadata, error)
}

// PlaylistMetadata is a saved playlist's resolved display metadata: its title
// and owner channel (empty when yt-dlp reported none). Mirrors playmark's
// %{title: ..., channel: ...} playlist metadata map.
type PlaylistMetadata struct {
	Title   string
	Channel string
}

// YtDlpYouTubePlaylistStore is the YouTubePlaylistStore backed by shelling out
// to yt-dlp.
type YtDlpYouTubePlaylistStore struct {
	runner        Runner
	limit         int
	socketTimeout int
}

var _ YouTubePlaylistStore = (*YtDlpYouTubePlaylistStore)(nil)

// NewYouTubePlaylistStore builds a playlist source. runner nil falls back to
// ExecRunner; non-positive PlaylistLimit/SocketTimeout values in s fall back to
// the built-in defaults (100 entries, 30 seconds), mirroring playmark's
// read-site defaults.
func NewYouTubePlaylistStore(runner Runner, s config.Settings) *YtDlpYouTubePlaylistStore {
	defaults := config.DefaultSettings()
	if runner == nil {
		runner = ExecRunner{}
	}
	if s.PlaylistLimit <= 0 {
		s.PlaylistLimit = defaults.PlaylistLimit
	}
	if s.SocketTimeout <= 0 {
		s.SocketTimeout = defaults.SocketTimeout
	}
	return &YtDlpYouTubePlaylistStore{
		runner:        runner,
		limit:         s.PlaylistLimit,
		socketTimeout: s.SocketTimeout,
	}
}

// ListVideos runs a bounded flat-playlist listing of the playlist, so listing
// never resolves or downloads the media streams. Entries keep yt-dlp's emitted
// order; the bound is enforced by --playlist-end, exactly as playmark does.
func (p *YtDlpYouTubePlaylistStore) ListVideos(ctx context.Context, playlistURL string) ([]Video, error) {
	args := []string{
		"--socket-timeout", strconv.Itoa(p.socketTimeout),
		"--playlist-end", strconv.Itoa(p.limit),
		"--flat-playlist",
		"--print", playlistVideoPrintTemplate,
		playlistURL,
	}

	out, err := p.runner.Run(ctx, args)
	if err != nil {
		return nil, err
	}
	return parsePlaylistVideoLines(out), nil
}

// Metadata runs a one-item flat JSON listing of the playlist and reads the
// title and owner channel, mirroring playmark's YouTubePlaylist.metadata/1.
// The channel prefers %(channel)s and falls back to %(uploader)s, and a blank
// or "NA" value becomes the empty string.
func (p *YtDlpYouTubePlaylistStore) Metadata(ctx context.Context, playlistURL string) (PlaylistMetadata, error) {
	args := []string{
		"--socket-timeout", strconv.Itoa(p.socketTimeout),
		"--flat-playlist",
		"--playlist-end", "1",
		"--no-warnings",
		"--dump-single-json",
		playlistURL,
	}
	out, err := p.runner.Run(ctx, args)
	if err != nil {
		return PlaylistMetadata{}, err
	}
	return parsePlaylistMetadata(out)
}

// parsePlaylistMetadata parses a --dump-single-json playlist object into its
// title and channel, rejecting a missing/blank/NA title with playmark's
// wording.
func parsePlaylistMetadata(output string) (PlaylistMetadata, error) {
	// Pointer fields so an absent key is distinguishable from an empty value:
	// playmark's `data["channel"] || data["uploader"]` falls back only when
	// the channel key is missing (an empty channel string is truthy there).
	var data struct {
		Title    *string `json:"title"`
		Channel  *string `json:"channel"`
		Uploader *string `json:"uploader"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(output)), &data); err != nil {
		return PlaylistMetadata{}, errors.New("could not read playlist metadata")
	}
	title := ""
	if data.Title != nil {
		title = *data.Title
	}
	if title == "" || title == "NA" {
		return PlaylistMetadata{}, errors.New("could not read playlist metadata")
	}
	var channel string
	if data.Channel != nil {
		channel = *data.Channel
	} else if data.Uploader != nil {
		channel = *data.Uploader
	}
	if channel == "NA" {
		channel = ""
	}
	return PlaylistMetadata{Title: title, Channel: channel}, nil
}

// parsePlaylistVideoLines parses the playlist listing into video rows, keeping
// only rows from the Youtube extractor with a valid 11-character video id and
// an available title. Each accepted row becomes a canonical single-video watch
// URL, with the channel field as author. Duration, views, and the live tag
// reuse the channel parser's helpers.
func parsePlaylistVideoLines(output string) []Video {
	var videos []Video
	for _, raw := range strings.Split(output, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || !strings.Contains(line, fieldSep) {
			continue
		}
		fields := strings.SplitN(line, fieldSep, 7)
		if len(fields) < 7 || fields[0] != "Youtube" {
			continue
		}

		id := fields[1]
		title := strings.TrimSpace(fields[2])
		if !videoIDPattern.MatchString(id) || !availablePlaylistTitle(title) {
			continue
		}

		videos = append(videos, Video{
			ID:       id,
			Title:    title,
			URL:      "https://www.youtube.com/watch?v=" + id,
			Author:   optionalString(fields[6]),
			Live:     parseLiveStatus(fields[3]),
			Duration: parseInt(fields[4]),
			Views:    parseInt(fields[5]),
		})
	}
	return videos
}

// availablePlaylistTitle rejects the placeholder titles yt-dlp emits for
// entries that cannot be played.
func availablePlaylistTitle(title string) bool {
	switch title {
	case "", "NA", "[Private video]", "[Deleted video]":
		return false
	}
	return true
}

// optionalString turns a yt-dlp string field into a pointer, treating blank and
// "NA" as absent — so a missing channel is a nil author, not the literal "NA".
func optionalString(value string) *string {
	if value == "" || value == "NA" {
		return nil
	}
	v := strings.TrimSpace(value)
	return &v
}
