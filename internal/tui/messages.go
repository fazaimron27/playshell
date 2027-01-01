package tui

import (
	"fmt"
	"sync/atomic"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/fazaimron27/playshell/internal/source"
	"github.com/fazaimron27/playshell/internal/store"
)

// This file is the async plumbing: every operation that shells out, hits the
// network, reads a directory, or runs playback executes in a spawned task and
// reports back as a message through Update, so Update never blocks (mirroring
// playmark's non-blocking task model — a blocked runtime freezes rendering
// and floods queued keystrokes). Each result carries the generation ref of
// the request that produced it; Update drops a result whose ref no longer
// matches, so a canceled or superseded task reporting late can never commit
// over a newer result.

// refMsg is implemented by every async result type. spawn stamps the ref;
// Update reads it for the stale-ref guard.
type refMsg interface {
	tea.Msg
	withRef(ref string) tea.Msg
}

var refSeq atomic.Int64

// newRef allocates a unique generation ref, the mirror of playmark's
// Process.make_ref/1. Uniqueness — not ordering — is all the guard needs.
func newRef() string {
	return fmt.Sprintf("ref-%d", refSeq.Add(1))
}

// spawn turns work into a tea.Cmd: Bubble Tea runs each Cmd in its own
// goroutine and delivers the returned message to Update, mirroring playmark's
// spawned Task + send(parent, ...). The ref is stamped on the result so the
// guard can drop reports from superseded or canceled requests. work must be
// blocking-safe: it runs off the runtime process.
func spawn(ref string, work func() tea.Msg) tea.Cmd {
	return func() tea.Msg {
		msg := work()
		if tagged, ok := msg.(refMsg); ok {
			return tagged.withRef(ref)
		}
		return msg
	}
}

// --- result messages ----------------------------------------------------------

// historyLoadedMsg reports the watch-history list read from the store. The
// read runs off Update because a large history takes tens of ms to scan from
// SQLite (10k rows ~25ms); the modal opens immediately and fills in when this
// lands, and a superseded read is dropped by the ref guard.
type historyLoadedMsg struct {
	Ref   string
	Items []store.HistoryItem
	Err   error
}

func (r historyLoadedMsg) withRef(ref string) tea.Msg {
	r.Ref = ref
	return r
}

// historyRemovedMsg reports a staged history removal: the row is gone and the
// list was re-read. Removing from a large history re-scans the whole table
// (10k rows ~25ms), so both calls run in the spawned task, not in Update.
type historyRemovedMsg struct {
	Ref    string
	Items  []store.HistoryItem
	Err    error
	Reload bool // Err came from the re-read, not the remove
}

func (r historyRemovedMsg) withRef(ref string) tea.Msg {
	r.Ref = ref
	return r
}

// queueOpMsg reports a queue store operation — openQueue's read, a remove,
// a reorder, or an enqueue — that ran off Update. Each mutates and re-reads
// the queue in the spawned task so a large queue never stalls a keystroke.
type queueOpMsg struct {
	Ref    string
	Op     string // "open", "remove", "reorder", "enqueue"
	Items  []store.QueueItem
	Moved  int64  // reorder: the moved item's ID; the cursor follows it
	Status string // enqueue: the success status to show
	Err    error
	Reload bool // Err came from the re-read, not the mutation
}

func (r queueOpMsg) withRef(ref string) tea.Msg {
	r.Ref = ref
	return r
}

// deleteDoneMsg reports a staged base-list delete: the row is gone and the
// view's list was re-read. Both run in the spawned task; the modal closes
// immediately and commitDeleteDone fills the list in.
type deleteDoneMsg struct {
	Ref           string
	View          BaseView
	Status        string
	Bookmarks     []store.Bookmark
	Subscriptions []store.Subscription
	Playlists     []store.Playlist
	Locals        []store.Local
	Err           error
}

func (r deleteDoneMsg) withRef(ref string) tea.Msg {
	r.Ref = ref
	return r
}

// initLoadedMsg reports the lists loaded at startup. All six store reads run
// in one spawned task so startup never blocks on a large table; history is
// still guarded by HistoryRequestRef so an openHistory that raced the boot
// read wins.
type initLoadedMsg struct {
	Ref           string
	Bookmarks     []store.Bookmark
	Subscriptions []store.Subscription
	Playlists     []store.Playlist
	Locals        []store.Local
	Queue         []store.QueueItem
	History       []store.HistoryItem
	HistoryErr    error
	Errors        []string
}

func (r initLoadedMsg) withRef(ref string) tea.Msg {
	r.Ref = ref
	return r
}

// channelResult reports a channel-tab load: Videos for the Videos/Streams
// tabs, Playlists for the Playlists tab. Exactly one payload is set on
// success; Err carries a failure.
type channelResult struct {
	Ref       string
	Videos    []source.Video
	Playlists []source.PlaylistContainer
	// Tab is the tab the videos actually came from: a Videos fetch that fell
	// back to Streams reports TabStreams so the commit sets video_tab to match.
	Tab source.Tab
	Err error
}

func (r channelResult) withRef(ref string) tea.Msg {
	r.Ref = ref
	return r
}

// playlistResult reports a playlist's entries (a saved playlist, or a
// channel-playlist container resolved through the YouTubePlaylist source).
type playlistResult struct {
	Ref    string
	Videos []source.Video
	Err    error
}

func (r playlistResult) withRef(ref string) tea.Msg {
	r.Ref = ref
	return r
}

// localResult reports one frame of a local-directory read: the child
// directories and media files of the folder opened (or re-read) by `r`.
type localResult struct {
	Ref     string
	Entries []source.LocalEntry
	Err     error
}

func (r localResult) withRef(ref string) tea.Msg {
	r.Ref = ref
	return r
}

// searchResult reports a YouTube search overlay's page.
type searchResult struct {
	Ref    string
	Videos []source.Video
	Err    error
}

func (r searchResult) withRef(ref string) tea.Msg {
	r.Ref = ref
	return r
}

// exploreResult reports the Explore overlay's page.
type exploreResult struct {
	Ref    string
	Videos []source.Video
	Err    error
}

func (r exploreResult) withRef(ref string) tea.Msg {
	r.Ref = ref
	return r
}

// addResult reports an add from the input field (a bookmark, subscription,
// or playlist). On success the list refresh is a separate spawn; the payload
// here only carries the failure, if any.
type addResult struct {
	Ref string
	// Label names what was added (bookmark title, subscription name, playlist
	// title, local name) so the success status reads "Added: <label>".
	Label string
	Err   error
	// The list re-read after the add runs in the same spawned task, so a big
	// list is never re-scanned on the UI goroutine. Reloaded reports that
	// these fields are authoritative; a zero result (tests) falls back to the
	// synchronous reload.
	Reloaded      bool
	ReloadErr     error
	Bookmarks     []store.Bookmark
	Subscriptions []store.Subscription
	Playlists     []store.Playlist
	Locals        []store.Local
}

func (r addResult) withRef(ref string) tea.Msg {
	r.Ref = ref
	return r
}

// bookmarkResult reports bookmarking a video row.
type bookmarkResult struct {
	Ref   string
	Title string
	Err   error
	// Bookmarks is the list re-read in the same spawned task (Reloaded marks
	// it authoritative; a zero result falls back to the synchronous reload).
	Reloaded  bool
	ReloadErr error
	Bookmarks []store.Bookmark
}

func (r bookmarkResult) withRef(ref string) tea.Msg {
	r.Ref = ref
	return r
}

// ProgressStage names a play-progress report, mirroring the stages
// playmark's handle_progress/2 folds: control reports whether the player can
// be controlled at all, position/chapters/paused carry the playback state.
type ProgressStage int

const (
	ProgressControl ProgressStage = iota
	// ProgressPlaybackStage carries a backend playback stage name in
	// StageName (player.StageResolving / StageCaptions / StagePlaying).
	ProgressPlaybackStage
	ProgressPosition
	ProgressChapters
	ProgressPaused
	ProgressStream
	ProgressCaption
)

// playProgress reports one progress stage of a preparing or running play.
// Which fields are meaningful depends on Stage; a stage that never arrives
// simply never folds.
type playProgress struct {
	Ref        string
	Stage      ProgressStage
	Control    ControlState // ProgressControl
	StageName  string       // ProgressStage (player.StageResolving / StageCaptions / StagePlaying)
	PositionMs int64        // ProgressPosition
	DurationMs int64        // ProgressPosition
	Chapters   int          // ProgressChapters
	Paused     bool         // ProgressPaused
	Shape      string       // ProgressStream: "split" or "muxed"
	Caption    string       // ProgressCaption: "manual:<key>" etc, or "none"
}

func (r playProgress) withRef(ref string) tea.Msg {
	r.Ref = ref
	return r
}

// PlayStatus is how a play ended, mirroring playmark's Control classifications.
type PlayStatus int

const (
	PlayCompleted PlayStatus = iota
	PlayStopped
	PlayUnknown
)

// playResult reports that a play has ended. Err carries a launch failure;
// Status carries the ordinary completion classification.
type playResult struct {
	Ref    string
	Status PlayStatus
	Err    error
}

func (r playResult) withRef(ref string) tea.Msg {
	r.Ref = ref
	return r
}

// --- shared result helpers -------------------------------------------------------

// cancelPlay cancels a preparing or running play without killing the work:
// clearing Playing makes every late report from the abandoned task fail the
// ref guard and fall through, exactly as playmark's cancel_play/1 does — a
// spawned task outlives its cancellation, so canceling drops the ref rather
// than trying to stop the work.
func cancelPlay(m Model) Model {
	m.Playing = nil
	return m
}
