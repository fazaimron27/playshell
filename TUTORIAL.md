# playshell — step-by-step tutorial

A hands-on walkthrough from an empty install to every main feature.
playmark (Elixir) is the original; playshell is the Go port.

If you just want a key reference, see `README.md`. This file walks you through
*using* the app in order.

---

## 1. Check your requirements

playshell shells out to `yt-dlp` and a media player. On your machine now:

```sh
which yt-dlp mpv vlc ffplay
```

Expected: `yt-dlp` and at least one of `mpv`, `vlc`, `ffplay`.

- `yt-dlp` — always required (stream resolution, search, channel/playlist listings).
- Player — only the **configured** one is required. Default is `mpv`.

If `yt-dlp` is missing: `pip install yt-dlp` (or your package manager).
If `mpv` is missing: `sudo dnf install mpv` / `sudo apt install mpv` / etc.

Installed but `yt-dlp` can't extract YouTube? See README "Recommended yt-dlp configuration"
(needs a JavaScript runtime such as Deno; add `--remote-components ejs:github`).

---

## 2. Start playshell

From the repo root:

```sh
./bin/playshell
```

First run creates:

- `~/.config/playshell/playshell.db` — SQLite database (bookmarks, subscriptions,
  playlists, locals, queue, history; migrations run automatically).
- `~/.config/playshell/config.env` is **not** created for you — it is optional and
  only needed if you change defaults (step 3).

You should see:

```
playshell — Bookmarks
No bookmarks yet. Press "a" to add one.
j/k | a: add | d: del | Enter: play | e: queue | n: play next | /: filter
S: search | E: explore | Q: queue | H: history | Tab: Subscriptions | ?: help | q: quit
```

The footer always shows the keys that work right now. Press `?` at any time for
the full keybinding reference (`Esc` or `?` closes it).

---

## 3. (Optional) Configure a player or captions

Create `~/.config/playshell/config.env`:

```ini
# ~/.config/playshell/config.env
player = mpv              # mpv (default), vlc, or ffplay
max_height = 1080
subtitles = true
subtitle_default = en
subtitle_fallback = id
subtitle_translate = true
```

Settings are read **at startup** — restart playshell after editing. Unknown keys and
invalid values are ignored (the default stands).

Quick guide to players:

| Player | Captions | Resume / takeover |
| --- | --- | --- |
| `mpv` (default) | yes | yes |
| `vlc` | yes | yes |
| `ffplay` | no | no (can't be interrupted) |

---

## 4. Add and play a bookmark

1. In the **Bookmarks** view press `a`.
2. Paste a YouTube URL, e.g. `https://www.youtube.com/watch?v=dQw4w9WgXcQ`, press `Enter`.
   playshell validates the URL and fetches the title + channel via oEmbed, then shows
   `Added a bookmark`. (On a duplicate you'll see `Already bookmarked`.)
3. Move with `j`/`k` (or arrow keys). A few keys that work in every list:
   - `g` / `Home` → top, `G` / `End` → bottom
   - `PageUp` / `PageDown` → jump 10 rows
4. Press `Enter` on the bookmark to play it.

Expected: the screen switches to a **preparation panel** ("Preparing playback…", title,
channel, `control: pending` → `ready`). Resolving the stream and fetching captions takes
several seconds. Pressing `Esc` now cancels before the player ever starts.

Once the player opens, the TUI unlocks: you keep browsing, and a one-line strip above
the footer names the video, e.g. `▶ Rick Astley - Never Gonna Give You Up [mpv]`.

While a video is playing:

- `X` — stop the player, stay in playshell (mpv/VLC only).
- `Enter` on another video — replaces the current one (mpv/VLC only); your position is
  saved. On ffplay it's refused with a hint to queue instead.
- `q` — quit playshell; stops the player and writes your position first.
- Watching the same video again later prompts: `Resume "…"?  (y: resume | n: start over | Esc: cancel)`.

---

## 5. Filter a list

Any list can be filtered. In Bookmarks:

1. Press `/` — the input row shows `Filter:`.
2. Type part of a title or channel, e.g. `rick`.
3. The list narrows live as you type.
4. Press `Enter` or `Esc` to close the field — **the filter stays applied**.
5. Press `Esc` again to clear it, or `/` to reopen and edit it.

Filtering also works on Subscriptions, Playlists, Locals, video lists, channel playlist
containers, and Search results. Cursor movement, `Enter`, `d`, `e` all act on the
filtered rows.

---

## 6. Subscribe to a channel

1. Press `Tab` to move to **Subscriptions**.
2. Press `a`, paste a channel URL like `https://www.youtube.com/@NASA`, press `Enter`.
   The URL is canonicalized (a trailing `/videos` is stripped) and the channel name is
   resolved.
3. Press `Enter` on the subscription. Its latest uploads load with `j/k` navigation and
   **Title / Duration / Views** columns.
4. Inside a channel:
   - `v` — Videos tab
   - `s` — Streams tab (rows show `LIVE` / `ENDED` / `SOON`)
   - `p` — Playlists tab (channel playlist containers — not directly playable)
   - `Enter` on a playlist container — opens its videos
   - `p` on a playlist container — saves it to your top-level Playlists view
   - `Esc` — go back one level (videos → channel playlists → list)

Channel contents are fetched fresh every time via `yt-dlp --flat-playlist`; nothing is
stored except the subscription itself (URL + name).

---

## 7. Save a playlist

1. Press `Tab` to **Playlists**.
2. Press `a`, paste a playlist URL containing `list=` (e.g.
   `https://www.youtube.com/playlist?list=PL...`), press `Enter`.
   The URL is canonicalized, validated, and its title/channel resolved before saving.
3. Press `Enter` on the playlist to load its current videos (up to `playlist_limit`,
   default 100) in playlist order.
4. Press `b` on a video to bookmark it, `e` to queue it, `n` to play it next.

---

## 8. Browse local media

1. Press `Tab` to **Locals**.
2. Press `a`, type a directory path, e.g. `/home/faza/Videos` or `~/Videos`, press
   `Enter`. The path must exist and be a directory; it's stored under its basename.
3. Press `Enter` to open it. Folders appear first, then media files, in natural order
   (`ep2` before `ep10`).
4. `Enter` on a file plays it; `Enter` on a folder opens it. `Esc` goes back up one
   folder (your cursor and filter are restored).
5. `r` re-reads the current folder (e.g. after files changed on disk).
6. **Deleting a file:** highlight a file and press `d` → `Delete file "name.mp4" from
   disk?` → `y` confirms. **This is permanent (no trash).** `d` on a folder row is
   refused. `d` on the Locals list (not inside a folder) only unregisters the directory
   from playshell — it never touches disk.
7. `b` (bookmark) has no effect on local files.

---

## 9. Search YouTube

1. From any browse list press `S` → the search input opens (`Search YouTube:`).
2. Type a query and press `Enter`.
3. Results appear with **Title / Duration / Views**. From results:
   - `Enter` — play
   - `b` — bookmark
   - `e` — queue at the tail; `n` — queue to play next
   - `/` — filter these results locally
   - `S` — start a completely new query
   - `Esc` — clear filter first, then return to the page underneath
   - `Q` / `H` — open Queue / History; closing returns to Search
4. Searching again while a search is loading supersedes it; the old result is dropped.

Search keeps its own rows, cursor, and filter, so opening it over Locals doesn't
disturb the folder underneath.

---

## 10. Explore YouTube's homepage

1. Press `E` from a browse list → Explore loads YouTube's recommended homepage.
2. Navigate with `j`/`k`; `Enter` plays, `b` bookmarks, `e`/`n` queues.
3. `Esc` returns you to the page you came from.

Explore skips non-video cards (channels, playlists) and shows only playable videos and
Shorts. It honours your yt-dlp config (e.g. cookies) if you set it up.

---

## 11. Queue — play several things back to back

From any playable list (bookmarks, channel videos, playlist entries, search results,
local files):

- `e` — append to the end of the queue
- `n` — insert right after the current item ("play next")

Press `Q` to open the queue manager:

- `j`/`k` — move selection
- `[` / `]` — move the selected item up / down in play order
- `d` — remove the selected item (`y` confirms)
- `c` — clear the whole queue (`y` confirms)
- `Enter` — start playing from the top
- `Esc` or `q` — close the manager and go back (when no player is running)

Once started, the queue auto-advances: when one video ends, the next starts
automatically. If a queued item is stopped or fails, the queue stops, keeps the
remaining items, and shows the reason in the footer — it does not force the modal open.

Queue contents are stored in the database, so they survive a restart.

---

## 12. History and resume

Every play is recorded in watch history (one row per URL; replaying moves it to the top).

Press `H` from any browse list to open History:

- `j`/`k` — move
- `Enter` — replay the entry
- `e` / `n` — queue / play next
- `d` — remove this entry (`y` confirms)
- `c` — clear all history (`y` confirms)
- `Esc` or `q` — close

For mpv/VLC, playshell checkpoints your position after the first 10 seconds every 10
seconds, and on stop/replace/quit. If you open the same YouTube video again it asks
whether to resume from that point. Queue-origin plays skip the prompt and resume
silently. Local files never prompt. History is unbounded until you clear it.

---

## 13. Captions and chapters

Captions are on by default. Selection is **language first, quality second**:

1. uploader track in `subtitle_default` (default `en`)
2. else a translation into `subtitle_default`
3. else uploader track in `subtitle_fallback` (none by default)
4. else a translation into `subtitle_fallback`
5. else YouTube's auto-generated track in the video's spoken language

Set `subtitles = false` to disable, or `subtitle_translate = false` to drop tiers 2 and 4.
A video with no matching track just plays without captions.

When captions are enabled on mpv/VLC, the preparation panel also shows the video's
chapter count (e.g. `12 chapters`) — informational only. Toggle captions in mpv with `v`.

---

## 14. Diagnostic subcommand (outside the TUI)

Useful when a video won't play or captions don't appear:

```sh
./bin/playshell debug <youtube-url>         # probe each yt-dlp client; fetches first HLS segments
                                              # verdicts per client: OK / FAIL / PARTIAL
./bin/playshell debug --subs <url>          # diagnose caption selection + download + player args
./bin/playshell debug --play <url>          # run real VLC with verbose timestamped logs
./bin/playshell debug --mem [channel-url]   # Go runtime memory; with a channel URL shows cache warm reload
```

Example probe:

```sh
./bin/playshell debug https://www.youtube.com/watch?v=dQw4w9WgXcQ
```

A `OK` means the client's resolved URL AND its first HLS segments are fetchable.
`PARTIAL` means some segments failed (ffmpeg/mpv can still skip them; VLC's demuxer might
not). `FAIL` means playback won't work with that client.

The debug command also runs the system check first: if `yt-dlp` or your configured
player is missing it prints install hints and exits non-zero.

---

## 15. Quit and what's saved

- `q` in a browse mode quits; if a player is running it is stopped and the final
  position is written first (bounded wait of a few seconds).
- `Esc` during playback preparation cancels without starting the player.
- `Ctrl+C` also exits.

Persisted in `~/.config/playshell/playshell.db`:

| Table | Contents |
| --- | --- |
| `bookmarks` | URL, title, channel |
| `subscriptions` | URL, name |
| `playlists` | URL, title, channel |
| `locals` | path, name |
| `queue_items` | ordered queue with title/url/author/local |
| `history_items` | watch log with resume checkpoints |

The TUI's transient state (search results, explore feed, channel/playlist listings,
local folder listings) is never persisted.

---

## 16. Key reference (from `?` help overlay)

Global (from any browse list)

```
S: search   E: explore   Q: queue   H: history
?: this help   q: quit
```

Lists (bookmarks, subscriptions, playlists, locals, videos)

```
j/k or up/down: move   g/Home: top   G/End: bottom
PageUp/PageDown: page   /: filter   Enter: play/open
a: add   d: delete   Tab: next view
b: bookmark (video lists)
e: queue (tail)   n: play next (after head)
r: refresh (local folder)
d in a local folder: delete that file from disk (permanent)
```

Channel

```
v: videos   s: streams   p: playlists
Enter on a playlist: open   p on a playlist: save
```

Queue (`Q`)

```
j/k: move   [/]: reorder   d: remove   c: clear
Enter: play from top   e/n: enqueue   Esc: close
```

History (`H`)

```
j/k: move   Enter: replay   e: queue   n: play next
d: remove   c: clear   Esc: close
```

Search (`S`) / Explore (`E`)

```
Enter: play   b: bookmark   e: queue   n: play next
Esc: back
```

Filter (`/`)

```
type to narrow   Enter/Esc: keep   Esc again: clear
```

While something is playing

```
browsing stays open; the strip above the footer names the video
Enter on another video: replaces it (mpv/VLC only)
X: stop the player, stay in playshell (mpv/VLC only)
q: stop the player and quit
```

While a play is being prepared

```
Esc: cancel and go back (the player never starts)
```

---

## 17. Build commands

From the repo root:

```sh
make build    # build bin/playshell for this host
make test     # run go test ./...
make cross    # build all five targets with CGO_ENABLED=0
make release  # cross-compile and package dist/playshell-<version>-<os>-<arch>.tar.gz
```

Cross-compile targets: `linux/amd64`, `linux/arm64`, `darwin/amd64`, `darwin/arm64`,
`windows/amd64`. All built cgo-free, no C toolchain needed.

Run the binary from anywhere; the config and DB always live under
`~/.config/playshell/` (respecting `$HOME`).
