package source

import (
	"context"
	"strings"
	"sync"

	"github.com/fazaimron27/playshell/internal/config"
)

// enricher replaces each flat-playlist video's title with its oEmbed title
// (the original-language one, matching what bookmarking stores) and attaches
// the channel name as Author. Both come from the same lookup and are memoized
// under "title:<id>" / "author:<id>", so only videos missing from the cache
// trigger a request. Requests run in parallel bounded by the configured
// concurrency; a video whose lookup fails keeps its flat title and a nil
// author, so a flaky request never drops a row. A failed lookup is not cached.
// Order is preserved, and Live/Duration/Views pass through untouched.
//
// Shared by ChannelStore, SearchStore and ExploreStore, mirroring playmark's
// Playmark.Source.Channel.enrich_titles/1 called from all three.
type enricher struct {
	metadata    MetadataStore
	cache       *Cache
	concurrency int
}

// titleAuthor is one resolved (title, author) pair from an oEmbed lookup, with
// a nil author meaning the lookup failed or the value was never cached.
type titleAuthor struct {
	title  string
	author *string
}

// newEnricher builds an enricher. metadata nil falls back to an OEmbed store
// built from s (so the configured oembed_timeout_ms is honored), cache nil to
// a fresh default-sized Cache, and a non-positive OembedConcurrency in s to
// the built-in default.
func newEnricher(metadata MetadataStore, cache *Cache, s config.Settings) *enricher {
	defaults := config.DefaultSettings()
	if metadata == nil {
		metadata = NewOEmbed(nil, s)
	}
	if cache == nil {
		cache = NewCache(DefaultMaxEntries)
	}
	if s.OembedConcurrency <= 0 {
		s.OembedConcurrency = defaults.OembedConcurrency
	}
	return &enricher{
		metadata:    metadata,
		cache:       cache,
		concurrency: s.OembedConcurrency,
	}
}

// enrichTitles enriches videos in place-order, returning a new slice.
func (e *enricher) enrichTitles(ctx context.Context, videos []Video) []Video {
	out := make([]Video, len(videos))
	var misses []int
	for i, v := range videos {
		out[i] = v
		if title, ok := e.cachedTitle(v.ID); ok {
			out[i].Title = title
			out[i].Author = e.cachedAuthor(v.ID)
			continue
		}
		misses = append(misses, i)
	}

	missVideos := make([]Video, len(misses))
	for j, i := range misses {
		missVideos[j] = videos[i]
	}
	fetched := e.fetchTitles(ctx, missVideos)
	for j, i := range misses {
		out[i].Title = fetched[j].title
		out[i].Author = fetched[j].author
	}
	return out
}

// fetchTitles looks each video up through the metadata store, at most
// concurrency at a time, caching each success. The result is aligned with the
// input: index j holds the resolution for videos[j].
func (e *enricher) fetchTitles(ctx context.Context, videos []Video) []titleAuthor {
	results := make([]titleAuthor, len(videos))
	if len(videos) == 0 {
		return results
	}

	sem := make(chan struct{}, e.concurrency)
	var wg sync.WaitGroup
	for i, v := range videos {
		sem <- struct{}{}
		wg.Add(1)
		go func(i int, v Video) {
			defer wg.Done()
			defer func() { <-sem }()

			title, author, err := e.metadata.Fetch(ctx, v.URL)
			if err != nil {
				results[i] = titleAuthor{title: v.Title} // flat title kept, author nil
				return
			}
			results[i] = titleAuthor{title: title, author: &author}
			e.cache.Put("title:"+v.ID, title)
			e.cache.Put("author:"+v.ID, author)
		}(i, v)
	}
	wg.Wait()
	return results
}

// cachedTitle returns the memoized title for a video id, if present.
func (e *enricher) cachedTitle(id string) (string, bool) {
	value, ok := e.cache.Get("title:" + id)
	if !ok {
		return "", false
	}
	title, ok := value.(string)
	return title, ok
}

// cachedAuthor returns the memoized author for a video id, or nil when it was
// never cached (a title hit does not guarantee an author hit).
func (e *enricher) cachedAuthor(id string) *string {
	value, ok := e.cache.Get("author:" + id)
	if !ok {
		return nil
	}
	author, ok := value.(string)
	if !ok {
		return nil
	}
	return &author
}

// firstNonEmptyLine returns the first non-empty, non-WARNING line of output,
// mirroring playmark's Channel.first_nonempty_line/1.
func firstNonEmptyLine(output string) string {
	for _, raw := range strings.Split(output, "\n") {
		line := strings.TrimSpace(raw)
		if line != "" && !strings.HasPrefix(line, "WARNING") {
			return line
		}
	}
	return ""
}
