# playshell

A terminal UI for playing video without leaving your terminal — bookmark
YouTube videos, subscribe to channels, save playlists, search or explore YouTube,
and browse local directories, then play any of it in your media player. Metadata is
fetched without any API key (via the public oEmbed endpoint), streams are
resolved with `yt-dlp`, and playback hands off to `mpv`, `vlc`, or `ffplay`.

playshell is a Go port of [playmark](https://github.com/fazaimron27/playmark).

## Requirements

- Go 1.26+ (to build from source)
- [`yt-dlp`](https://github.com/yt-dlp/yt-dlp) on your `PATH`
- A media player on your `PATH`: [`mpv`](https://mpv.io) (default),
  [`vlc`](https://www.videolan.org/vlc/), or [`ffplay`](https://ffmpeg.org/ffplay.html)

playshell checks for `yt-dlp` and the configured player on startup and exits with
a helpful message if either is missing. Only the configured player is checked,
not all three.

## Setup

```sh
make build          # produces bin/playshell
```

Or install directly:

```sh
go install github.com/fazaimron27/playshell/cmd/playshell@latest
```

The SQLite database lives at `~/.config/playshell/playshell.db`. The directory and
schema are created automatically on first run.

### First run

```sh
./bin/playshell
```

## Configuration

playshell needs no API key and stores no secrets. A few settings can be changed
by creating a file at `~/.config/playshell/config.env` — the same directory as the
database. It's a plain `key = value` file; `#` starts a comment, blank lines are
ignored, and any key you leave out keeps its default. The file is optional: with
no file, every setting uses its default.

```sh
# ~/.config/playshell/config.env
player = mpv              # mpv (default), vlc, or ffplay
max_height = 1080         # cap playback resolution (video height in pixels)
subtitles = true          # show captions (default true)
subtitle_default = en     # first-choice caption language (default en)
subtitle_fallback = id    # second-choice language (optional, no default)
subtitle_translate = true # accept machine-translated captions (default true)
search_limit = 20         # results per YouTube search
explore_limit = 20        # cards fetched from YouTube's homepage
playlist_limit = 100      # videos fetched when opening a playlist
channel_limit = 30        # rows fetched from a channel tab
oembed_timeout_ms = 4000  # per-title metadata lookup timeout
oembed_concurrency = 10   # parallel metadata lookups
socket_timeout = 30       # yt-dlp per-socket timeout, seconds
```

| Key | Default | Description |
| --- | --- | --- |
| `player` | `mpv` | Media player: `mpv`, `vlc`, or `ffplay` |
| `max_height` | `1080` | Cap playback resolution (video height in pixels) |
| `subtitles` | `true` | Show captions |
| `subtitle_default` | `en` | First-choice caption language |
| `subtitle_fallback` | _(unset)_ | Second-choice caption language |
| `subtitle_translate` | `true` | Accept machine-translated captions |
| `search_limit` | `20` | Results per YouTube search |
| `explore_limit` | `20` | Cards fetched from YouTube's homepage |
| `playlist_limit` | `100` | Videos fetched when opening a playlist |
| `channel_limit` | `30` | Rows fetched from a channel tab |
| `oembed_timeout_ms` | `4000` | Per-title metadata lookup timeout (ms) |
| `oembed_concurrency` | `10` | Parallel metadata lookups |
| `socket_timeout` | `30` | yt-dlp per-socket timeout (seconds) |

Settings are read at startup, so restart playshell after editing the file. An
unknown key or an invalid value is ignored and the default stands, so a typo
won't stop the app from starting.

### Choosing a player

Playback defaults to **mpv**, for two reasons.

First, robustness. YouTube intermittently returns `HTTP 403` for individual HLS
segments. mpv hands the stream to ffmpeg, which retries and skips a bad segment
and keeps playing. VLC's own demuxer probes the *first* segment to work out the
container format, so a single failed segment used to abort the whole video — it
would open and immediately close. playshell forces ffmpeg's demuxer on VLC's
streaming path to get the same tolerance, but mpv needs no mitigation.

Second, precision. mpv reports its exact position and end-of-file over JSON IPC,
so resume checkpoints and "did this finish?" are known rather than inferred. VLC
is polled over its RC interface and completion is estimated from how close the
final position was to the duration.

The other two still work:

- **vlc** — cannot fetch YouTube pages, so playshell resolves stream URLs with
  `yt-dlp -g` first. Tracks position for resume, and can be replaced mid-playback.
- **ffplay** — the no-extra-install tier, since it ships with FFmpeg. Uses one
  muxed stream, and has no control interface: no captions, no resume tracking, and
  it can't be replaced by starting another video.

Set `player = vlc` or `player = ffplay` in `config.env` to switch.

## Usage

Launch the TUI:

```sh
playshell
```

The TUI has four views — **Bookmarks**, **Subscriptions**, **Playlists**, and
**Locals** — cycled with `Tab`.

From any view or open video list, press `S` to open **Search**, `E` to open
**Explore**, `Q` to manage the queue, or `H` to view watch history. Press `?`
for a keybinding reference overlay (`Esc` or `?` closes it).

Every list supports the same navigation keys: `j`/`k` (or arrow keys) move one
row, `g`/`Home` jump to the top, `G`/`End` to the bottom, and `PageUp`/`PageDown`
move by a fixed step.

Bookmarks view:

- `j` / `k` (or arrow keys) — move the selection
- `a` — add a bookmark: type/paste a YouTube URL and press `Enter`; the URL is
  validated and its title/channel fetched via oEmbed before it is saved, `Esc`
  cancels
- `d` — delete the selected bookmark (`y` confirms, any other key cancels)
- `Enter` — play the selected video in the configured player
- `/` — filter the list (see [Filtering](#filtering))
- `Tab` — cycle to subscriptions
- `q` — quit

Subscriptions view: subscribe to a channel and browse its Videos, Streams, and
Playlists tabs live. Channel contents are fetched fresh with
`yt-dlp --flat-playlist` and never stored, so they stay current.

- `a` — add a subscription: paste a channel URL (e.g.
  `https://www.youtube.com/@handle`) and press `Enter`; the URL is validated and
  canonicalized (a trailing `/videos` etc. is stripped) and the channel name is
  resolved before it is saved
- `d` — unsubscribe from the selected channel (`y` confirms, any other key cancels)
- `Enter` — open the channel and list its latest videos
- `/` — filter the list (see [Filtering](#filtering))
- `Tab` — cycle to playlists

Inside a channel:

- `v` / `s` — show the channel's Videos or Streams; these rows are directly
  playable. Videos show **Duration** and **Views** columns; Streams instead
  include `LIVE`, `ENDED`, or `SOON` status badges
- `p` — show the channel's playlist containers; these are not directly playable
- `Enter` on a playlist container — fetch and show that playlist's videos
- `p` on a playlist container — save it to playshell's top-level Playlists view
- `Esc` from playlist videos — return to the channel's playlist containers;
  `Esc` again returns to Subscriptions

Search overlay: query YouTube directly without leaving the current page or using
an API key.

- `S` — open Search from a view or open video list; from results, start a new query
- `Enter` — submit the query or play the selected result
- `b` / `e` — bookmark or queue the selected result
- `n` — queue the selected result to play next (right after the current item)
- `/` — filter the current results locally
- `Q` / `H` — open Queue or History, returning to Search when closed
- `Esc` — cancel a running search; in results, clear an active filter first, then
  return to the underlying page

Search keeps its own rows, cursor, and filter, so opening it over Locals still
treats results as YouTube videos and closing it restores the original list and
filter. Search and Explore are sibling overlays: both open only from the base
lists, a videos listing, or the channel-playlist level, so neither opens over
the other. Results follow YouTube's relevance ranking (not strictly date-sorted).

Explore: press `E` from any view or video list to fetch YouTube's recommended
homepage and browse it. Explore is fetched fresh and is not persisted. It honors
your normal `yt-dlp` configuration, including cookies when configured, so the feed
can match your signed-in YouTube homepage.

- `j` / `k` (or arrow keys) — move the selection
- `Enter` — play the selected recommendation
- `b` — bookmark it
- `e` / `n` — append to the queue, or queue it to play next
- `Q` / `H` — open Queue or History, returning to Explore when closed
- `Esc` — return to where Explore opened

The homepage can contain playlist, channel, and navigation cards. Explore skips
those and shows only directly playable videos and Shorts, each with **Duration**
and **Views** columns.

Playlists view: save a YouTube playlist and browse its current videos. Only the
URL, title, and channel are stored; entries are fetched live with
`yt-dlp --flat-playlist` whenever the playlist is opened.

- `a` — add a playlist URL; it is canonicalized (requires a `list=` parameter),
  validated, and its title/channel resolved before it is saved
- `d` — remove the selected saved playlist (`y` confirms)
- `Enter` — fetch and open up to `playlist_limit` current, available videos in
  playlist order
- `/` — filter saved playlists by title or channel
- `Tab` — cycle to locals

Private, deleted, and malformed entries are omitted. Each shown row is a normal
single-video URL, so playback, bookmarking, queueing, and history use the same
controls as other YouTube result lists.

Locals view: register a directory and browse its folders and media files. Each
folder is read fresh when opened and its contents are never stored, mirroring
subscriptions. Folders are shown before files; both are listed in natural order,
so `ep2` sorts before `ep10` (not after, as plain alphabetical sorting would).
Directory symlinks are omitted so browsing stays inside the registered tree.
Registrations remain saved when a directory or removable drive is disconnected;
opening it then reports that it is offline or unavailable, and it can be opened
again after the same path returns.

- `a` — register a directory: type a path (e.g. `/home/you/Videos` or `~/Videos`)
  and press `Enter`; the path is expanded and must be an existing directory, and
  it is stored under its basename
- `d` — remove the selected directory (`y` confirms, any other key cancels)
- `Enter` — open the directory and list its child folders and media files
- `/` — filter the list (see [Filtering](#filtering))
- `Tab` — cycle back to bookmarks

In an opened source list (a channel's videos, playlist entries, or a local
folder):

- `Enter` — play the selected video/file, or open the selected local folder
- `r` — reread the current local folder, preserving its filter and selected item
- `b` — bookmark the selected YouTube video (playing from a subscription or
  playlist does not auto-bookmark; local files cannot be bookmarked)
- `s` / `v` / `p` — from a channel's directly playable Videos or Streams list,
  switch to Streams, Videos, or the channel's playlist-container list. Playing a
  live entry joins at the live edge. Inside a saved playlist's videos or local
  files these keys do not switch tabs. Inside a channel playlist container's
  videos, `s`/`v`/`p` are still wired to the channel tab switch path, but the
  playlist result clears the channel context, so they do nothing there in
  practice.
- `e` / `n` — append the selected video to the queue, or queue it to play next
- `/` — filter the list (see [Filtering](#filtering))
- `Esc` — back to the parent local folder, or to the view the source was opened
  from when already at its root. Returning to a parent restores its cursor and
  filter exactly.

**`d` inside a local folder deletes the highlighted file from disk.** It is
permanent (no trash) and staged behind the same confirm prompt as the list's
delete. On a folder row it is refused outright with a status. The same key from
the *list* still means "unregister this local directory" and never touches the
disk, which is why the two prompts use different verbs.

Network, shell, and playback work runs in background tasks so the UI never
freezes. Fetching and loading can be canceled with `Esc`.

Playback does not take over the app. While the stream is being resolved and
captions fetched, the screen shows a preparation panel naming the video, its
channel, and whether the player is controllable yet — that takes real time
(YouTube metadata is slow: tens of seconds is normal, longer on a cold cache), so
`Esc` cancels and takes you back without ever starting the player. Once the player
is actually up, you get the list back and keep browsing — a one-line strip above
the footer names what is playing (with the player's executable name in brackets).
From there:

- `Enter` on another video **replaces** the running one, saving your position in
  the video you left. This needs a control connection to the player, so it works
  on `mpv` and `vlc`; on `ffplay` a second play is refused with a hint to queue it
  instead.
- `Enter` on the video already playing does nothing but say so.
- `X` stops the player and stays in playshell, saving your position. Like takeover
  this needs a control connection, so `ffplay` reports that it can't be stopped.
- `q` quits as usual, stopping the player on the way out and saving your position
  first. It doesn't ask — `X` is the key for stopping without leaving.

`X` and the stop-before-quit form of `q` are intercepted only in the browse
modes (a list, videos, channel playlists, Search results, Explore, Queue,
History, Help). While a text field (add input, filter, search filter, channel
playlists filter) has focus, `q`/`X` type into the field instead, exactly as
playmark does.

When the video ends on its own it leaves you where you are — playback is a
background activity, so finishing never moves the cursor or closes an overlay you
opened meanwhile. Queued playback advances to the next item in the background.

### Filtering

Any list can get long — a channel's uploads, a local folder, a pile of
bookmarks. Press `/` to filter it as you type:

- `/` — open the filter field over the current list (bookmarks, subscriptions,
  saved playlists, channel playlist containers, locals, a video list, or Search results)
- type to narrow the list live (case-insensitive substring over the visible
  columns — title/channel, name/URL, name/path, or video title); `backspace`
  deletes the last character
- `Enter` or `Esc` — close the field, **keeping** the term (the list stays
  narrowed; the header keeps naming the section e.g. `playshell — Bookmarks`)
- `Esc` again (with the field closed) — clear the filter
- `/` again — reopen the field prefilled with the current term to edit it

`j`/`k`, `Enter`, `d`, `e`, `b`, and contextual `p` all act on the filtered
selection. Ordinary filters clear when switching views, leaving a video list,
or loading a new channel, playlist, or local folder. A local folder remembers
its filter and cursor while a child is open and when refreshed with `r`. Search
and channel playlist containers likewise preserve their parent lists independently.

### Queue

The queue is an ordered, persisted list of things to play back to back. Unlike
subscriptions, playlists, and local directories — which store a handle and fetch their
contents live — the queue stores its items outright, ordering included, so it
survives restarts. A single queue can mix YouTube videos and local files; each
item remembers which it is, so playback takes the right path for each.

From any playable list (bookmarks, a channel's videos, playlist entries, search
results, or a local folder):

- `e` — append the selected bookmark, video, or file to the queue; local folders
  themselves cannot be queued
- `n` — queue the selected item to play next, right after the current head,
  instead of at the tail (same lists as `e`)

Open the queue manager with `Q` from any list, Search or Explore results, or while
a video is playing. In the queue manager:

- `j` / `k` — move the selection
- `[` / `]` — move the selected item up / down in play order
- `d` — remove the selected item (`y` confirms, any other key cancels)
- `c` — clear the whole queue (`y` confirms, any other key cancels)
- `Enter` — start playing from the top. With a player already running this goes
  through the ordinary takeover path, replacing it.
- `Esc` — close the manager, back to where you opened it from
- `q` — close the manager, back to where you opened it from (it does not quit
  the app; with a player running, the global `q` interception stops the player
  and quits instead).

Once playback starts from the queue, it auto-advances: each completed item is
dropped and the next one starts automatically — one player at a time, never two
at once. Closing mpv or VLC before the end saves progress, keeps that item, and
stops the queue with the reason in the footer — it does not pull the queue
manager open over whatever you were browsing. If an item fails to play, the queue
likewise stops and keeps the remaining items intact. ffplay cannot distinguish a
manual close from EOF, so its clean exits retain the older remove-and-advance
behavior.

### History

Every time you play something, it's recorded to a persisted watch history — the
moment playback begins, from anywhere (a bookmark, a channel's video, a search
result, a local file, or the queue). Like the queue, history stores its entries
outright, so it survives restarts. Replaying a video you've already watched just
moves it back to the top rather than adding a duplicate.

For mpv and VLC, playshell also checkpoints the position of finite, seekable media
after the first 10 seconds. Playing the same YouTube video again prompts to
resume, start over, or cancel — except from the queue, which honours a checkpoint
silently rather than interrupting unattended playback with a question. Local
files never prompt. Checkpoints are cleared at EOF or near the final 30 seconds,
and are updated periodically so they survive an application or player
interruption. Replacing a playing video, and quitting with `q`, both checkpoint
the video you left. Live/non-seekable media and ffplay are not checkpointed.

Open history with `H` from any list, including Search and Explore results or while
a video is playing. In the History overlay:

- `j` / `k` — move the selection
- `Enter` — replay the selected entry
- `e` — append the selected entry to the queue
- `n` — queue the selected entry to play next (right after the current item)
- `d` — remove the selected entry (`y` confirms, any other key cancels)
- `c` — clear the whole history (`y` confirms, any other key cancels)
- `Esc` — close, back to where you opened it from
- `q` — close the overlay, back to where you opened it from (it does not quit
  the app; with a player running, the global `q` interception stops the player
  and quits instead)

History is unbounded — it keeps everything until you clear it.

### Playback quality

mpv and VLC request `bestvideo[height<=N]+bestaudio/best` (N = `max_height`,
default 1080). mpv receives the format through `--ytdl-format` and muxes the
streams itself. For VLC, playshell resolves separate video and audio URLs and
attaches audio with `--input-slave`; the `/best` fallback remains a single muxed
stream. ffplay cannot combine split streams, so it requests one `best[height<=N]`
muxed stream.

All players use yt-dlp's `web_safari` player client for YouTube streams, which
returns URLs that play reliably (other clients can return signed URLs that yield
`HTTP 403`). mpv passes the client through to its own yt-dlp integration; VLC and
ffplay resolve it before launching the player.

### Captions

Captions are on by default; set `subtitles = false` to turn them off. playshell
picks a track by **language first, quality second** — listing two languages ranks
them, so a machine translation into your first choice beats a human-made track in
your second:

1. an uploader-provided track in `subtitle_default` (default `en`),
2. else a translation into `subtitle_default`,
3. else an uploader-provided track in `subtitle_fallback` (optional, no default),
4. else a translation into `subtitle_fallback`,
5. else YouTube's auto-generated track in the video's spoken language.

Steps 2 and 4 need `subtitle_translate = true` (the default); set it to `false`
to drop them and get original-language captions instead.

So `subtitle_default = id` with `subtitle_fallback = en` means "Indonesian if it
exists at all, translating something if need be; otherwise English, again
translating if need be; otherwise whatever is spoken." A video with no matching
track simply plays without captions.

Translations come in two shapes, and playshell prefers the better one:

- **an uploader's track** — keyed `id-en` ("Indonesian from English"). A human
  wrote the source text, so the translation has a solid input. This is the same
  thing the web player's "auto-translate" does to a manual track.
- **the auto-generated transcript** — keyed plainly (`id`). Speech recognition
  first, then translation: two lossy passes, so expect rougher results.

Given a choice, playshell translates an uploader track in a language you listed,
then any other uploader track, then the transcript.

Captions can't ride along with the video stream, because YouTube needs a
different yt-dlp "player client" for each. The client that returns a playable
stream URL (`web_safari`) drops caption tracks; the client that exposes captions
(`default`) returns stream URLs that fail with `HTTP 403`. For the caption-capable
mpv and VLC backends, playshell makes a separate `yt-dlp` call to download the
caption track to a temporary `.vtt`, passes it through `--sub-file`, and deletes
it when playback ends. ffplay skips YouTube captions. Toggle captions in mpv with
`v`.

Local files need no download. mpv and VLC can auto-load a matching sidecar
`.srt`/`.vtt`; playshell does not attach local captions for ffplay.

### Chapters

When captions are enabled on mpv or VLC, the same metadata probe that selects a
caption track also reports the video's chapter count, which the preparation
panel shows (e.g. `12 chapters`). This is informational only — playshell does no
chapter seeking. mpv navigates chapters natively (it drives yt-dlp and receives
the YouTube URL directly); VLC and ffplay play a pre-resolved stream that carries
no chapter markers. A video without chapters, or playback without a caption probe
(ffplay, or captions off), shows no chapter line.

### Help overlay

Press `?` from any browse mode for the full keybinding reference:

- **Global:** `S` search, `E` explore, `Q` queue, `H` history, `?` help, `q` quit
- **Lists:** `j/k` or up/down, `g/Home` top, `G/End` bottom, `PageUp/PageDown`,
  `/` filter, `Enter` play/open, `a` add, `d` delete, `Tab` next view,
  `b` bookmark (video lists), `e` queue (tail), `n` play next, `r` refresh
  (local folder), `d` in a local folder deletes that file from disk (permanent)
- **Channel:** `v` videos, `s` streams, `p` playlists; `Enter` on a playlist
  opens it, `p` on a playlist saves it
- **Queue:** `j/k` move, `[`/`]` reorder, `d` remove, `c` clear, `Enter` play
  from top, `e/n` enqueue, `Esc` close
- **History:** `j/k` move, `Enter` replay, `e` queue, `n` play next, `d` remove,
  `c` clear, `Esc` close
- **Search / Explore:** `Enter` play, `b` bookmark, `e` queue, `n` play next,
  `Esc` back
- **While playing:** browsing stays open; `Enter` on another video replaces it
  (mpv/VLC only); `X` stops the player and stays (mpv/VLC only); `q` stops the
  player and quits
- **While preparing:** `Esc` cancels and goes back (the player never starts)

## Debug subcommand

`playshell debug` runs playback diagnostics outside the TUI so its output is
visible. It checks that `yt-dlp` and the configured player are on `PATH` first.

```sh
playshell debug <youtube-url>        # probe mode (default)
playshell debug --subs <url>         # diagnose captions
playshell debug --play <url>         # run the real player with timestamped logs
playshell debug --mem [channel-url]  # memory footprint, optional title-cache check
```

- **Probe mode** (a bare URL) tries each yt-dlp player client and reports which
  yields streams a plain HTTP client (VLC) can fetch. For HLS it fetches the
  first sampled segments whole and in order, because a playlist can return `200`
  while its segments `403`. Verdicts are `OK`, `FAIL`, or `PARTIAL`.
- **`--subs <url>`** diagnoses captions: it compares what each client exposes,
  shows which track the selection chain picks, runs the real caption download,
  and prints the args each player receives.
- **`--play <url>`** runs the real VLC command with verbose, timestamped logging
  to catch a mid-stream death.
- **`--mem`** reports the Go runtime's memory footprint. With a channel URL it
  loads that channel the way the TUI does, reports the delta, and reloads it warm
  to show the title cache serving cached titles instead of oEmbed.

## Development

```sh
make build    # build bin/playshell for the host platform
make test     # run go test ./...
make cross    # build all five targets with CGO_ENABLED=0
make release  # cross-compile, then stage and tar per-platform archives in dist/
```

`make cross` and `make release` build for `linux/amd64`, `linux/arm64`,
`darwin/amd64`, `darwin/arm64`, and `windows/amd64` with `CGO_ENABLED=0`.
`release` names each archive `dist/playshell-<version>-<os>-<arch>.tar.gz`, where
the version comes from `git describe --tags --always --dirty` (falling back to
`dev`).

Tests use throwaway SQLite databases via `t.TempDir()`; `PLAYSHELL_SKIP_MIGRATIONS=1`
lets a test own schema creation itself.

### Recommended yt-dlp configuration

playshell honors the normal `yt-dlp` configuration; it does not pass
`--ignore-config`. Put `yt-dlp` options in its own config file, not in playshell's
`config.env`. On Linux, the user config is normally `~/.config/yt-dlp/config`.

Current YouTube extraction requires an external JavaScript runtime (Deno is
recommended) and EJS challenge-solver scripts. Official `yt-dlp` executables
already bundle the scripts, but other installations can allow `yt-dlp` to fetch
the current EJS release from GitHub when needed:

```text
# ~/.config/yt-dlp/config
--remote-components ejs:github
```

This helps solve YouTube's JavaScript and `n` challenges, which can otherwise
make formats unavailable or throttle streams. It does not install the required
JavaScript runtime. It also permits downloading executable solver code from
GitHub, so enable it only if you trust that source and your installation does
not already include `yt-dlp-ejs`. See yt-dlp's
[EJS setup guide](https://github.com/yt-dlp/yt-dlp/wiki/EJS).

If YouTube requires a signed-in session or presents a bot/CAPTCHA block, you can
also opt in to loading cookies directly from Firefox:

```text
# ~/.config/yt-dlp/config
--cookies-from-browser firefox
```

This can make Explore match the signed-in homepage and allow account-gated
content. It also makes every `yt-dlp` process read the Firefox cookie store and
use that session for its requests, which can add startup latency and exposes the
account to the risks of automated access. yt-dlp's
[YouTube cookie guidance](https://github.com/yt-dlp/yt-dlp/wiki/Extractors#exporting-youtube-cookies)
warns that using an account can lead to temporary or permanent bans, so use
cookies only when needed, preferably with a separate account/profile. If Firefox
has multiple profiles, select one with `--cookies-from-browser firefox:PROFILE`.

These settings apply to channel and playlist loading, Search, Explore, caption
downloads, and online stream resolution (including mpv's `yt-dlp` integration).
They do not affect local playback or bookmark metadata fetched through oEmbed.
