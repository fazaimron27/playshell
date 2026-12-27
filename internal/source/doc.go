// Package source is the external-read boundary: oEmbed metadata, yt-dlp-backed
// listings (channels, search, explore, playlists), local filesystem browsing,
// and the title/author memoization cache. It mirrors playmark's
// Playmark.Source.* modules and Playmark.Cache, returning tagged results
// without blocking the TUI.
package source
