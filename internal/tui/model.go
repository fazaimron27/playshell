package tui

import (
	"context"
	"fmt"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/fazaimron27/playshell/internal/config"
	"github.com/fazaimron27/playshell/internal/player"
	"github.com/fazaimron27/playshell/internal/source"
	"github.com/fazaimron27/playshell/internal/store"
)

// Mode is the TUI's top-level state-machine state. It mirrors playmark's
// `state.mode` atoms (lib/playmark/tui.ex mount/1); the full set below spans
// the base browse modes, the channel-playlist / search / explore overlays,
// and playback preparation. Later tasks wire behaviour to each.
type Mode string

const (
	ModeList                    Mode = "list"
	ModeVideos                  Mode = "videos"
	ModeFilter                  Mode = "filter"
	ModeInput                   Mode = "input"
	ModeConfirm                 Mode = "confirm"
	ModePlaying                 Mode = "playing"
	ModeFetching                Mode = "fetching"
	ModeLoading                 Mode = "loading"
	ModeChannelPlaylistsLoading Mode = "channel_playlists_loading"
	ModeChannelPlaylists        Mode = "channel_playlists"
	ModeChannelPlaylistsFilter  Mode = "channel_playlists_filter"
	ModeSearchInput             Mode = "search_input"
	ModeSearchLoading           Mode = "search_loading"
	ModeSearchResults           Mode = "search_results"
	ModeSearchFilter            Mode = "search_filter"
	ModeExplore                 Mode = "explore"
	ModeExploreLoading          Mode = "explore_loading"
	ModeHelp                    Mode = "help"
	ModeHistory                 Mode = "history"
	ModeQueueManage             Mode = "queue_manage"
	ModeResume                  Mode = "resume"
)

// BaseView is the base list shown when no overlay owns the screen. playmark
// keeps four base views; the videos listing is a *mode*, not a view. (The type
// is named BaseView, not View: the package's render entry point is the function
// View(m Model) string, and Go shares one namespace between type and function
// names.)
type BaseView string

const (
	ViewBookmarks     BaseView = "bookmarks"
	ViewSubscriptions BaseView = "subscriptions"
	ViewPlaylists     BaseView = "playlists"
	ViewLocals        BaseView = "locals"
)

// ControlState is how controllable the running player is — exactly one of
// pending (not yet reported), none (no control socket), or ready. The TUI
// needs it to decide whether a quit can be delivered.
type ControlState int

const (
	ControlPending ControlState = iota
	ControlNone
	ControlReady
)

// PresenceState is the Discord Rich Presence badge state for the running
// play: off (parked), active (card published), or unavailable (Discord down).
type PresenceState int

const (
	PresenceOff PresenceState = iota
	PresenceActive
	PresenceUnavailable
)

// Playing describes a play that is preparing or running. nil outside
// playback. Mirrors playmark's `state.playing` map: ref guards late reports,
// Control/Presence report controllability and the badge, Chapters/PositionMs
// fold the progress stages. ReturnMode is the mode the browse core was in
// when the play started — where an ended play restores the user to.
type Playing struct {
	Ref    string
	URL    string
	Title  string
	Author *string
	Local  bool
	// Origin names where the play came from; a queue-origin play advances
	// the queue on completion instead of returning to a browse mode.
	Origin PlayOrigin
	// QueueID is the queue item this play represents (nonzero for a
	// queue-origin play). It is what gets removed on advance, rather than the
	// in-memory head, which may have been reordered meanwhile.
	QueueID int64
	// StartPositionMs is the resume offset the play launched with (the
	// checkpoint the resume prompt honoured, or nil from the start).
	StartPositionMs *int64
	ReturnMode      Mode
	Control         ControlState
	// Stage is the last playback stage the backend reported ("starting"
	// before any). StagePlaying is the one that, with a settled control,
	// unlocks the preparation mode.
	Stage    string
	Player   string
	Steps    []string
	Stream   *StreamPlan
	Captions *CaptionsPlan
	Paused   bool
	// Presence is unused (Discord presence is excluded from playshell) and
	// kept only so the Playing shape mirrors playmark's map.
	Presence   PresenceState
	Chapters   *int
	PositionMs *int64
	DurationMs *int64
}

// StreamPlan is the stream step's detail in the Now Playing panel: the
// configured quality cap, with Result left empty until the backend reports
// the resolved shape ("split" or "muxed").
type StreamPlan struct {
	MaxHeight int
	Result    string
}

// CaptionsPlan is the caption step's detail: the configured preference chain,
// with Result left empty until the caption probe resolves what actually
// matched ("manual:<key>", "translated:<key>", "auto:<key>", or "none").
type CaptionsPlan struct {
	Default  string
	Fallback string
	Result   string
}

// Confirm is a pending destructive action awaiting y/n confirmation.
type Confirm struct {
	Action string
	Prompt string
}

// LocalSnapshot is one frame of the local-browsing stack: the directory, its
// rows, and the cursor/filter to restore when Esc pops it.
type LocalSnapshot struct {
	Path   string
	Rows   []source.LocalEntry
	Cursor int
	Filter string
}

// Deps holds the injected seams — the Go counterpart of playmark's
// Application.get_env test seams. The TUI defines narrow consumer-side
// interfaces rather than importing the concrete packages where a seam is
// needed; the concrete store/source/player types satisfy them.
type Deps struct {
	Bookmarks       BookmarkStore
	Subscriptions   SubscriptionStore
	Playlists       PlaylistStore
	Locals          LocalStore
	Queue           QueueStore
	History         HistoryStore
	Channel         ChannelSource
	Search          SearchSource
	Explore         ExploreSource
	YouTubePlaylist YouTubePlaylistSource
	LocalFiles      LocalFilesSource
	Metadata        MetadataSource
	Player          player.Player
	// Settings is the loaded user configuration, used by the playback
	// funnel to seed the Now Playing panel's step plan (quality cap, caption
	// preferences). The zero value is treated as DefaultSettings.
	Settings config.Settings
}

// The store seams: each context the TUI reads at boot and writes through the
// browse core. The write methods mirror playmark's context modules
// (add/delete per context); signatures follow the concrete stores in
// internal/store, which the real implementations satisfy.
type BookmarkStore interface {
	List() ([]store.Bookmark, error)
	Add(url, title, channel string) (store.Bookmark, error)
	Delete(id int64) error
}

type SubscriptionStore interface {
	List() ([]store.Subscription, error)
	Add(url, name string) (store.Subscription, error)
	Delete(id int64) error
}

type PlaylistStore interface {
	List() ([]store.Playlist, error)
	Add(url, title, channel string) (store.Playlist, error)
	Delete(id int64) error
}

type LocalStore interface {
	List() ([]store.Local, error)
	Add(path, name string) (store.Local, error)
	Delete(id int64) error
}

type QueueStore interface {
	List() ([]store.QueueItem, error)
	// Enqueue tail-appends an item at max(position)+1; EnqueueNext appends
	// then promotes it to just after the head. Signatures mirror the concrete
	// store in internal/store/queue.go.
	Enqueue(item store.QueueItem) (store.QueueItem, error)
	EnqueueNext(item store.QueueItem) (store.QueueItem, error)
	// The queue-manage modal's destructive keys run through these, mirroring
	// the concrete store's reorder/remove/clear methods.
	MoveUp(id int64) error
	MoveDown(id int64) error
	Remove(id int64) error
	Clear() error
}

type HistoryStore interface {
	List() ([]store.HistoryItem, error)
	// Record upserts a play (playmark's History.record/1): a new url inserts,
	// a rewatch bumps the row's played_at and refreshes title/author while
	// any resume checkpoint is preserved. The play funnel writes it before
	// the playback task starts.
	Record(item store.HistoryItem) (store.HistoryItem, error)
	// UpdateCheckpoint sets the nullable resume fields for url independently
	// of played_at — a checkpoint update never moves the item in the history
	// order. The play funnel writes the final checkpoint when a play ends.
	UpdateCheckpoint(url string, resumePositionMs, durationMs *int64) error
	// The history modal's pruning keys run through these, mirroring the
	// concrete store's remove/clear methods.
	Remove(id int64) error
	Clear() error
}

// The source seams: the external-read boundary.
type ChannelSource interface {
	ListVideos(ctx context.Context, channelURL string, tab source.Tab) ([]source.Video, error)
	ListPlaylists(ctx context.Context, channelURL string) ([]source.PlaylistContainer, error)
	// Name resolves a channel's display name (the add-subscription flow stores
	// it alongside the canonical URL).
	Name(ctx context.Context, channelURL string) (string, error)
}

type SearchSource interface {
	Search(ctx context.Context, query string) ([]source.Video, error)
}

type ExploreSource interface {
	Explore(ctx context.Context) ([]source.Video, error)
}

type YouTubePlaylistSource interface {
	ListVideos(ctx context.Context, playlistURL string) ([]source.Video, error)
	// Metadata resolves a playlist's title and channel (the add-playlist flow
	// stores them alongside the canonical URL).
	Metadata(ctx context.Context, playlistURL string) (source.PlaylistMetadata, error)
}

type LocalFilesSource interface {
	ListEntries(ctx context.Context, dir string) ([]source.LocalEntry, error)
	Delete(ctx context.Context, dir, name string) error
}

type MetadataSource interface {
	Fetch(ctx context.Context, rawURL string) (title, author string, err error)
}

// Model mirrors playmark's mount/1 state map. Every field maps to a key in
// that map; the overlay modules own disjoint subsets (see playmark's
// CLAUDE.md state-ownership invariant).
type Model struct {
	Deps Deps

	// Base browse state.
	View BaseView
	Mode Mode

	// The four context lists, loaded at boot.
	Bookmarks     []store.Bookmark
	Subscriptions []store.Subscription
	Playlists     []store.Playlist
	Locals        []store.Local

	// Queue and history store content outright; the modals keep their own
	// cursor and return mode so opening them doesn't disturb the base cursor.
	Queue             []store.QueueItem
	QueueSelected     int
	QueueReturn       Mode
	QueueRequestRef   string
	DeleteRequestRef  string
	History           []store.HistoryItem
	HistorySelected   int
	HistoryReturn     Mode
	HistoryRequestRef string
	HistoryLoading    bool

	// The videos listing (channel uploads, playlist entries, local folders).
	Videos            []source.Video
	ChannelName       *string
	ChannelURL        *string
	VideoTab          source.Tab
	VideosReturn      Mode
	ChannelRequestRef string

	// Playlist videos opened from a channel-playlist container.
	PlaylistReturn     Mode
	PlaylistRequestRef string

	// Browse cursor and the active incremental filter term.
	Selected     int
	Filter       string
	FilterReturn Mode

	// The local-browsing stack: parent snapshots so Esc restores the exact
	// directory rows, cursor, and filter. LocalRows holds the current
	// folder's entries, committed by localResult.
	LocalRoot       *string
	LocalRootName   *string
	LocalPath       *string
	LocalStack      []LocalSnapshot
	LocalRequestRef string
	LocalRows       []source.LocalEntry

	// PendingRefresh records the cursor/filter/selected entry a local re-read
	// restores after its commit, and the delete marker when the re-read follows
	// a local-file delete (`d` + `y`), mirroring playmark's local_pending. nil
	// for an ordinary open.
	PendingRefresh *localRefresh

	// Channel playlist containers: a nested, non-playable browse level whose
	// cursor/filter survive while one playlist's videos are open.
	ChannelPlaylists           []source.PlaylistContainer
	ChannelPlaylistSelected    int
	ChannelPlaylistFilter      string
	ChannelPlaylistChannelName *string
	ChannelPlaylistChannelURL  *string
	ChannelPlaylistsReturn     Mode
	ChannelPlaylistsRequestRef string
	ChannelPlaylistSaveRef     string

	// Explore: transient YouTube homepage overlay, rows and cursor separate
	// from the list underneath.
	ExploreVideos     []source.Video
	ExploreSelected   int
	ExploreReturn     Mode
	ExploreRequestRef string

	// Search: isolated overlay; its rows, cursor, filter, and request
	// lifecycle never overwrite the list underneath.
	SearchVideos     []source.Video
	SearchSelected   int
	SearchQuery      string
	SearchFilter     string
	SearchReturn     Mode
	SearchRequestRef string

	// A pending destructive action awaiting confirmation, and the mode to
	// restore after.
	Confirm       *Confirm
	ConfirmReturn Mode

	// A playable item waiting for the user to resume, start over, or cancel.
	Resume *source.Video
	// PendingResume carries the staged resume prompt's full context (item,
	// origin, return mode, checkpoint). nil outside ModeResume.
	PendingResume *pendingResume

	// The add-input field's contents, its cursor (a rune index into Input),
	// and the generation refs guarding the add and bookmark requests so a
	// late result cannot commit over a newer one. InputCursor is shared by
	// every text field (add, filter, search query/filter, channel-playlist
	// filter), mirroring playmark's single shared TextInput editor state.
	Input              string
	InputCursor        int
	AddRequestRef      string
	BookmarkRequestRef string

	// The mode to restore when the help overlay closes.
	HelpReturn Mode

	// The mode to restore when a fetch/load state opened over a list closes.
	LoadingReturn Mode

	// Playback and transient footer status.
	Playing *Playing
	Status  *string
	// StatusKind classifies Status for the footer color, the Go mirror of
	// playmark's {:info, msg} / {:error, msg} tuples. Empty means info.
	StatusKind StatusKind

	// Terminal size, from tea.WindowSizeMsg. Zero until the first report;
	// View falls back to a default width when it is zero.
	Width  int
	Height int
}

// StatusKind classifies a transient footer status, mirroring playmark's
// status tuple tag: info (green), error (red), loading (cyan).
type StatusKind string

const (
	StatusInfo    StatusKind = "info"
	StatusError   StatusKind = "error"
	StatusLoading StatusKind = "loading"
)

// Init builds the initial Model, loading the context lists from the stores
// synchronously — the Go mirror of playmark's mount/1, which loads them at
// boot. Heavy work (channel listings, search, playback) stays async and is
// spawned by later tasks. A failing store surfaces as a footer Status
// message rather than aborting startup: the remaining lists still load, and
// the user sees why a list is empty. The returned tea.Cmd is nil — nothing
// asynchronous happens at boot.
func Init(deps Deps) (Model, tea.Cmd) {
	m := Model{
		Deps: deps,
		View: ViewBookmarks,
		Mode: ModeList,
	}
	// Every list read runs in the spawned task: a large table (a 10k-row
	// history or bookmark list takes ~25ms to scan from SQLite) must not stall
	// startup on the UI goroutine. commitInitLoaded fills the model in.
	ref := newRef()
	m.HistoryRequestRef = ref
	m.HistoryLoading = true
	return m, spawn(ref, func() tea.Msg {
		msg := initLoadedMsg{}
		var err error
		if msg.Bookmarks, err = deps.Bookmarks.List(); err != nil {
			msg.Errors = append(msg.Errors, fmt.Sprintf("failed to load bookmarks: %v", err))
		}
		if msg.Subscriptions, err = deps.Subscriptions.List(); err != nil {
			msg.Errors = append(msg.Errors, fmt.Sprintf("failed to load subscriptions: %v", err))
		}
		if msg.Playlists, err = deps.Playlists.List(); err != nil {
			msg.Errors = append(msg.Errors, fmt.Sprintf("failed to load playlists: %v", err))
		}
		if msg.Locals, err = deps.Locals.List(); err != nil {
			msg.Errors = append(msg.Errors, fmt.Sprintf("failed to load locals: %v", err))
		}
		if msg.Queue, err = deps.Queue.List(); err != nil {
			msg.Errors = append(msg.Errors, fmt.Sprintf("failed to load queue: %v", err))
		}
		msg.History, msg.HistoryErr = deps.History.List()
		return msg
	})
}

// commitInitLoaded fills the lists the boot read returned. The first store
// error becomes the footer status (the same "failed to load <name>: ..." the
// old synchronous Init produced); a failing store leaves the others loaded.
func commitInitLoaded(m Model, msg initLoadedMsg) (Model, tea.Cmd) {
	m.Bookmarks = msg.Bookmarks
	m.Subscriptions = msg.Subscriptions
	m.Playlists = msg.Playlists
	m.Locals = msg.Locals
	m.Queue = msg.Queue
	if len(msg.Errors) > 0 && m.Status == nil {
		text := msg.Errors[0]
		m.Status = &text
		m.StatusKind = StatusError
	}
	if msg.Ref == m.HistoryRequestRef {
		cmd := tea.Cmd(nil)
		m, cmd = commitHistoryLoaded(m, historyLoadedMsg{Ref: msg.Ref, Items: msg.History, Err: msg.HistoryErr})
		return m, cmd
	}
	return m, nil
}
