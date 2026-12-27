// Package store is the SQLite data layer: connection setup, embedded
// migrations, and the six contexts (bookmarks, subscriptions, playlists,
// locals, queue, history). It mirrors playmark's Playmark.{Bookmarks,
// Subscriptions,Playlists,Locals,Queue,History} Ecto contexts, on a pure-Go
// driver (ncruces/go-sqlite3) with a single connection via sqlx.
package store
