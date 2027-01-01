package source

import (
	"context"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/fazaimron27/playshell/internal/config"
)

// exploreHomepageURL is YouTube's homepage, whose recommended feed the Explore
// overlay reads. It mirrors playmark's Playmark.Source.Explore.
const exploreHomepageURL = "https://www.youtube.com"

// explorePrintTemplate extends videoPrintTemplate's field order
// (id / title / live_status / duration / view_count) with the extractor key in
// front and the emitted URL at the end: the homepage mixes videos with
// playlists, channels, and shelves, and parseExploreLines keeps only the rows
// from the Youtube extractor.
const explorePrintTemplate = "%(extractor_key)s" + fieldSep + videoPrintTemplate + fieldSep + "%(url)s"

// videoIDPattern matches the 11-character YouTube video id shape, so a row
// whose id is not a real video id (a playlist, a channel, a shelf) is dropped
// even when its extractor key claims otherwise.
var videoIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{11}$`)

// ExploreStore fetches YouTube's recommended feed without an API key.
type ExploreStore interface {
	// Explore returns up to a bounded number of recommended videos from
	// YouTube's homepage, dropping non-video cards.
	Explore(ctx context.Context) ([]Video, error)
}

// YtDlpExploreStore is the ExploreStore backed by shelling out to yt-dlp.
type YtDlpExploreStore struct {
	runner        Runner
	metadata      MetadataStore
	cache         *Cache
	enricher      *enricher
	limit         int
	socketTimeout int
}

var _ ExploreStore = (*YtDlpExploreStore)(nil)

// NewExploreStore builds an explore source. runner nil falls back to
// ExecRunner, metadata nil to an OEmbed store built from s (so the configured
// oembed_timeout_ms is honored), and cache nil to a fresh default-sized Cache.
// Non-positive ExploreLimit/SocketTimeout/OembedConcurrency values in s fall
// back to the built-in defaults (20 recommendations, 30 seconds, concurrency
// 10), mirroring playmark's read-site defaults.
func NewExploreStore(runner Runner, metadata MetadataStore, cache *Cache, s config.Settings) *YtDlpExploreStore {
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
	if s.ExploreLimit <= 0 {
		s.ExploreLimit = defaults.ExploreLimit
	}
	if s.SocketTimeout <= 0 {
		s.SocketTimeout = defaults.SocketTimeout
	}
	return &YtDlpExploreStore{
		runner:        runner,
		metadata:      metadata,
		cache:         cache,
		enricher:      newEnricher(metadata, cache, s),
		limit:         s.ExploreLimit,
		socketTimeout: s.SocketTimeout,
	}
}

// Explore reads the homepage feed with a bounded flat-playlist listing and
// keeps only the directly playable video rows.
func (e *YtDlpExploreStore) Explore(ctx context.Context) ([]Video, error) {
	args := []string{
		"--socket-timeout", strconv.Itoa(e.socketTimeout),
		"--playlist-end", strconv.Itoa(e.limit),
		"--flat-playlist",
		"--print", explorePrintTemplate,
		exploreHomepageURL,
	}

	out, err := e.runner.Run(ctx, args)
	if err != nil {
		return nil, err
	}
	return e.enricher.enrichTitles(ctx, parseExploreLines(out)), nil
}

// parseExploreLines parses the homepage listing into video rows, dropping
// yt-dlp chatter, non-Youtube entries, rows without a valid 11-character video
// id, and rows whose title is blank or "NA". The emitted URL is kept as-is;
// when it is absent the watch URL is derived from the id, matching
// parseVideoLines. Duration, views, and the live tag reuse the channel
// parser's helpers.
func parseExploreLines(output string) []Video {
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
		if !videoIDPattern.MatchString(id) || title == "" || title == "NA" {
			continue
		}

		videoURL := strings.TrimSpace(fields[6])
		if !playableURL(videoURL, id) {
			continue
		}

		videos = append(videos, Video{
			ID:       id,
			Title:    title,
			URL:      videoURL,
			Live:     parseLiveStatus(fieldAt(fields, 3)),
			Duration: parseInt(fieldAt(fields, 4)),
			Views:    parseInt(fieldAt(fields, 5)),
		})
	}
	return videos
}

// playableURL reports whether raw is a directly playable YouTube video URL for
// id: a youtube.com/watch?v=<id> link, a /shorts/<id> page, or a youtu.be/<id>
// short link (playmark's playable_url?/2). A homepage card pointing anywhere
// else — a channel, a playlist, another video, another host — is dropped.
func playableURL(raw, id string) bool {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return false
	}
	switch strings.ToLower(u.Hostname()) {
	case "youtube.com", "www.youtube.com", "m.youtube.com":
		if u.Path == "/watch" {
			return u.Query().Get("v") == id
		}
		return u.Path == "/shorts/"+id || strings.HasPrefix(u.Path, "/shorts/"+id+"/")
	case "youtu.be":
		return u.Path == "/"+id
	}
	return false
}
