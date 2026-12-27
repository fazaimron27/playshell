package youtube

import (
	"errors"
	"fmt"
	"net/url"
	"strings"
)

// Hosts YouTube serves watch pages and channels from. `youtu.be` is the
// short-link host; the `m.`/`music.` subdomains appear on shared links.
var hosts = map[string]bool{
	"youtube.com":       true,
	"www.youtube.com":   true,
	"m.youtube.com":     true,
	"music.youtube.com": true,
	"youtu.be":          true,
}

// channelTabs are the channel-page tab segments YouTube appends to a channel
// URL. A trailing one is stripped so a subscription stores the canonical bare
// channel URL and the app decides which tab to fetch.
var channelTabs = map[string]bool{
	"videos":    true,
	"streams":   true,
	"shorts":    true,
	"featured":  true,
	"live":      true,
	"playlists": true,
	"community": true,
}

// Validate confirms url is an http(s) URL on a YouTube host. It is deliberately
// permissive: it checks the shape, not that the URL points at a real video or
// channel — only YouTube can say that.
func Validate(rawURL string) error {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return fmt.Errorf("not a YouTube URL — paste a full https:// link")
	}
	if (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return errors.New("not a YouTube URL — paste a full https:// link")
	}
	if !hosts[strings.ToLower(u.Hostname())] {
		return errors.New("not a YouTube URL")
	}
	return nil
}

// IsYouTubeURL reports whether Validate accepts rawURL.
func IsYouTubeURL(rawURL string) bool {
	return Validate(rawURL) == nil
}

// CanonicalChannelURL strips a trailing channel-tab segment (/videos,
// /streams, /shorts, …) from a channel URL, returning the canonical bare
// channel URL. Watch links and already-bare channel URLs pass through
// unchanged; the host is never rewritten. An invalid URL is an error.
func CanonicalChannelURL(rawURL string) (string, error) {
	if err := Validate(rawURL); err != nil {
		return "", err
	}
	u, _ := url.Parse(strings.TrimSpace(rawURL)) // Validate guarantees this parses
	segments := strings.Split(strings.Trim(u.Path, "/"), "/")
	if len(segments) > 0 && channelTabs[strings.ToLower(segments[len(segments)-1])] {
		segments = segments[:len(segments)-1]
	}
	u.Path = "/" + strings.Join(segments, "/")
	return u.String(), nil
}

// CanonicalPlaylistURL returns the canonical URL for a YouTube playlist
// identified by the `list` query parameter. Direct playlist URLs and
// watch/share URLs carrying `list=` normalize to the same URL, so saving
// equivalent links cannot create duplicate records. A URL without a non-empty
// `list=` is an error.
func CanonicalPlaylistURL(rawURL string) (string, error) {
	if err := Validate(rawURL); err != nil {
		return "", err
	}
	u, _ := url.Parse(strings.TrimSpace(rawURL))
	list := strings.TrimSpace(u.Query().Get("list"))
	if list == "" {
		return "", errors.New("not a YouTube playlist URL")
	}
	params := url.Values{"list": {list}}
	return "https://www.youtube.com/playlist?" + params.Encode(), nil
}
