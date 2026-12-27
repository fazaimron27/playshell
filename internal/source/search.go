package source

import (
	"context"
	"errors"
	"strconv"
	"strings"

	"github.com/fazaimron27/playshell/internal/config"
)

// SearchStore searches YouTube for a query without an API key, returning up to
// a bounded number of results by relevance. It mirrors playmark's
// Playmark.Source.Search.
type SearchStore interface {
	// Search returns videos matching query, relevance ordered, with each row's
	// duration, views, and live tag parsed from yt-dlp's flat listing.
	Search(ctx context.Context, query string) ([]Video, error)
}

// YtDlpSearchStore is the SearchStore backed by shelling out to yt-dlp.
type YtDlpSearchStore struct {
	runner        Runner
	limit         int
	socketTimeout int
}

var _ SearchStore = (*YtDlpSearchStore)(nil)

// NewSearchStore builds a search source. runner nil falls back to ExecRunner;
// non-positive SearchLimit/SocketTimeout values in s fall back to the built-in
// defaults (20 results, 30 seconds), mirroring playmark's read-site defaults.
func NewSearchStore(runner Runner, s config.Settings) *YtDlpSearchStore {
	defaults := config.DefaultSettings()
	if runner == nil {
		runner = ExecRunner{}
	}
	if s.SearchLimit <= 0 {
		s.SearchLimit = defaults.SearchLimit
	}
	if s.SocketTimeout <= 0 {
		s.SocketTimeout = defaults.SocketTimeout
	}
	return &YtDlpSearchStore{
		runner:        runner,
		limit:         s.SearchLimit,
		socketTimeout: s.SocketTimeout,
	}
}

// Search runs yt-dlp against the ytsearch pseudo-URL `ytsearchN:query`, which
// returns YouTube's search results as a flat playlist with the same field
// order the channel listing uses. The query is trimmed and passed as a single
// argument — never through a shell — so no quoting or escaping is needed and
// it cannot inject extra arguments. A blank query is an error before any
// process is started.
func (s *YtDlpSearchStore) Search(ctx context.Context, query string) ([]Video, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return nil, errors.New("search query is empty")
	}

	args := []string{
		"--socket-timeout", strconv.Itoa(s.socketTimeout),
		"--flat-playlist",
		"--print", videoPrintTemplate,
		"ytsearch" + strconv.Itoa(s.limit) + ":" + query,
	}

	out, err := s.runner.Run(ctx, args)
	if err != nil {
		return nil, err
	}
	return parseVideoLines(out), nil
}
