package source

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"time"

	"github.com/fazaimron27/playshell/internal/config"
	"github.com/fazaimron27/playshell/internal/youtube"
)

// oembedEndpoint is YouTube's public oEmbed endpoint: it returns JSON with
// the video title and author_name for any public video, with no API key.
// It mirrors playmark's Playmark.Source.Metadata.
const oembedEndpoint = "https://www.youtube.com/oembed"

// MetadataStore fetches the title and author (channel name) of a YouTube
// video from an external source.
type MetadataStore interface {
	Fetch(ctx context.Context, url string) (title, author string, err error)
}

// OEmbed is a MetadataStore backed by YouTube's public oEmbed endpoint.
// Each request is a single fast attempt bounded by a context timeout —
// best-effort and fail-quick, mirroring playmark's lookup, which tolerates
// a miss. A failed fetch is returned as an error and must not be memoized.
type OEmbed struct {
	client   *http.Client
	endpoint string
	timeout  time.Duration
}

var _ MetadataStore = (*OEmbed)(nil)

// NewOEmbed returns a MetadataStore that fetches video metadata from
// YouTube's public oEmbed endpoint over client (http.DefaultClient when
// nil), bounding each request by s.OembedTimeoutMs. A non-positive
// oembed_timeout_ms falls back to the built-in default (4000 ms), so callers
// may pass their loaded settings or a bare config.Settings{}.
func NewOEmbed(client *http.Client, s config.Settings) MetadataStore {
	if client == nil {
		client = http.DefaultClient
	}
	if s.OembedTimeoutMs <= 0 {
		s.OembedTimeoutMs = config.DefaultSettings().OembedTimeoutMs
	}
	return &OEmbed{
		client:   client,
		endpoint: oembedEndpoint,
		timeout:  time.Duration(s.OembedTimeoutMs) * time.Millisecond,
	}
}

// Fetch validates rawURL against the YouTube hosts, requests the oEmbed
// JSON, and returns the video title and channel name. A transport or
// timeout failure, a non-200 status, or an unreadable body is returned as
// an error. When the response omits them, the title falls back to rawURL
// and the author to "Unknown", mirroring playmark's Map.get defaults.
func (o *OEmbed) Fetch(ctx context.Context, rawURL string) (title, author string, err error) {
	if err := youtube.Validate(rawURL); err != nil {
		return "", "", err
	}

	ctx, cancel := context.WithTimeout(ctx, o.timeout)
	defer cancel()

	reqURL := o.endpoint + "?format=json&url=" + url.QueryEscape(rawURL)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return "", "", fmt.Errorf("oEmbed request error: %w", err)
	}

	resp, err := o.client.Do(req)
	if err != nil {
		// A bounded context surfaces deadline/cancellation here.
		return "", "", fmt.Errorf("oEmbed request error: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", "", fmt.Errorf("oEmbed request failed with status %d (is the video public?)", resp.StatusCode)
	}

	// Pointer fields so an absent key falls back (playmark's Map.get defaults)
	// while a present-but-empty value is kept as-is.
	var body struct {
		Title      *string `json:"title"`
		AuthorName *string `json:"author_name"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return "", "", fmt.Errorf("oEmbed response decode error: %w", err)
	}

	title = rawURL
	if body.Title != nil {
		title = *body.Title
	}
	author = "Unknown"
	if body.AuthorName != nil {
		author = *body.AuthorName
	}
	return title, author, nil
}
