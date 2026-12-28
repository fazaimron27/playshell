package tui

import (
	"fmt"
	"sync/atomic"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/fazaimron27/playshell/internal/source"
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

// channelResult reports a channel-tab load: Videos for the Videos/Streams
// tabs, Playlists for the Playlists tab. Exactly one payload is set on
// success; Err carries a failure.
type channelResult struct {
	Ref       string
	Videos    []source.Video
	Playlists []source.PlaylistContainer
	Err       error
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
	Err error
}

func (r addResult) withRef(ref string) tea.Msg {
	r.Ref = ref
	return r
}

// bookmarkResult reports bookmarking a video row.
type bookmarkResult struct {
	Ref string
	Err error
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
	ProgressPosition
	ProgressChapters
	ProgressPaused
)

// playProgress reports one progress stage of a preparing or running play.
// Which fields are meaningful depends on Stage; a stage that never arrives
// simply never folds.
type playProgress struct {
	Ref        string
	Stage      ProgressStage
	Control    ControlState // ProgressControl
	PositionMs int64        // ProgressPosition
	DurationMs int64        // ProgressPosition
	Chapters   int          // ProgressChapters
	Paused     bool         // ProgressPaused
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

// --- update -------------------------------------------------------------------

// Update handles async result messages: it applies the stale-ref guard (a
// result whose ref no longer matches the Model's current ref for that request
// kind is dropped, state unchanged) and commits the minimal rows or state a
// success carries. Key routing, mode transitions, and the reload spawns that
// follow a commit arrive in later tasks; this method deliberately stays small.
func (m Model) Update(msg tea.Msg) (Model, tea.Cmd) {
	switch msg := msg.(type) {
	case channelResult:
		if msg.Ref != m.ChannelRequestRef {
			return m, nil
		}
		if msg.Err != nil {
			return commitError(m, msg.Err), nil
		}
		if msg.Playlists != nil {
			m.ChannelPlaylists = msg.Playlists
		} else {
			m.Videos = msg.Videos
		}
	case playlistResult:
		if msg.Ref != m.PlaylistRequestRef {
			return m, nil
		}
		if msg.Err != nil {
			return commitError(m, msg.Err), nil
		}
		m.Videos = msg.Videos
	case localResult:
		if msg.Ref != m.LocalRequestRef {
			return m, nil
		}
		if msg.Err != nil {
			return commitError(m, msg.Err), nil
		}
		m.LocalRows = msg.Entries
	case searchResult:
		if msg.Ref != m.SearchRequestRef {
			return m, nil
		}
		if msg.Err != nil {
			return commitError(m, msg.Err), nil
		}
		m.SearchVideos = msg.Videos
	case exploreResult:
		if msg.Ref != m.ExploreRequestRef {
			return m, nil
		}
		if msg.Err != nil {
			return commitError(m, msg.Err), nil
		}
		m.ExploreVideos = msg.Videos
	case addResult:
		if msg.Ref != m.AddRequestRef {
			return m, nil
		}
		if msg.Err != nil {
			return commitError(m, msg.Err), nil
		}
	case bookmarkResult:
		if msg.Ref != m.BookmarkRequestRef {
			return m, nil
		}
		if msg.Err != nil {
			return commitError(m, msg.Err), nil
		}
	case playProgress:
		if m.Playing == nil || msg.Ref != m.Playing.Ref {
			return m, nil
		}
		switch msg.Stage {
		case ProgressControl:
			m.Playing.Control = msg.Control
		case ProgressPosition:
			m.Playing.PositionMs = &msg.PositionMs
			m.Playing.DurationMs = &msg.DurationMs
		case ProgressChapters:
			m.Playing.Chapters = &msg.Chapters
		case ProgressPaused:
			m.Playing.Paused = msg.Paused
		}
	case playResult:
		if m.Playing == nil || msg.Ref != m.Playing.Ref {
			return m, nil
		}
		m.Playing = nil
		if msg.Err != nil {
			return commitError(m, msg.Err), nil
		}
	}
	return m, nil
}

// cancelPlay cancels a preparing or running play without killing the work:
// clearing Playing makes every late report from the abandoned task fail the
// ref guard and fall through, exactly as playmark's cancel_play/1 does — a
// spawned task outlives its cancellation, so canceling drops the ref rather
// than trying to stop the work.
func cancelPlay(m Model) Model {
	m.Playing = nil
	return m
}

// commitError surfaces a failed request as the transient footer status.
func commitError(m Model, err error) Model {
	msg := err.Error()
	m.Status = &msg
	return m
}
