package tui

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/fazaimron27/playshell/internal/player"
	"github.com/fazaimron27/playshell/internal/source"
	"github.com/fazaimron27/playshell/internal/store"
)

// --- fakes for the widened seams ---------------------------------------------

type recordingBookmarkStore struct {
	bookmark    store.Bookmark
	addErr      error
	deleteErr   error
	deleteCalls []int64
	// added accumulates every Add; List serves listed (which a test can
	// mutate to model the post-add state).
	added   []store.Bookmark
	listed  []store.Bookmark
	listErr error
}

func (f *recordingBookmarkStore) List() ([]store.Bookmark, error) { return f.listed, f.listErr }
func (f *recordingBookmarkStore) Add(url, title, channel string) (store.Bookmark, error) {
	if f.addErr != nil {
		return store.Bookmark{}, f.addErr
	}
	f.bookmark = store.Bookmark{ID: 7, URL: url, Title: title, Channel: channel}
	f.added = append(f.added, f.bookmark)
	// The reload after a successful add serves the stored list.
	f.listed = append(f.listed, f.bookmark)
	return f.bookmark, nil
}
func (f *recordingBookmarkStore) Delete(id int64) error {
	f.deleteCalls = append(f.deleteCalls, id)
	return f.deleteErr
}

type recordingSubscriptionStore struct {
	addErr    error
	deleteErr error
	deleted   []int64
	lastURL   string
	lastName  string
}

func (f *recordingSubscriptionStore) List() ([]store.Subscription, error) {
	return []store.Subscription{{ID: 1, URL: "https://youtube.com/c/x", Name: "X"}}, nil
}
func (f *recordingSubscriptionStore) Add(url, name string) (store.Subscription, error) {
	if f.addErr != nil {
		return store.Subscription{}, f.addErr
	}
	f.lastURL = url
	f.lastName = name
	return store.Subscription{ID: 2, URL: url, Name: name}, nil
}
func (f *recordingSubscriptionStore) Delete(id int64) error {
	f.deleted = append(f.deleted, id)
	return f.deleteErr
}

type recordingPlaylistStore struct {
	addErr      error
	deleteErr   error
	deleted     []int64
	lastURL     string
	lastTitle   string
	lastChannel string
}

func (f *recordingPlaylistStore) List() ([]store.Playlist, error) {
	return []store.Playlist{{ID: 1, URL: "https://youtube.com/playlist?list=P", Title: "P", Channel: "Ch"}}, nil
}
func (f *recordingPlaylistStore) Add(url, title, channel string) (store.Playlist, error) {
	if f.addErr != nil {
		return store.Playlist{}, f.addErr
	}
	f.lastURL = url
	f.lastTitle = title
	f.lastChannel = channel
	return store.Playlist{ID: 2, URL: url, Title: title, Channel: channel}, nil
}
func (f *recordingPlaylistStore) Delete(id int64) error {
	f.deleted = append(f.deleted, id)
	return f.deleteErr
}

type recordingLocalStore struct {
	addErr    error
	deleteErr error
	deleted   []int64
	lastPath  string
	lastName  string
}

func (f *recordingLocalStore) List() ([]store.Local, error) {
	return []store.Local{{ID: 1, Path: "/media", Name: "media"}}, nil
}
func (f *recordingLocalStore) Add(path, name string) (store.Local, error) {
	if f.addErr != nil {
		return store.Local{}, f.addErr
	}
	f.lastPath = path
	f.lastName = name
	return store.Local{ID: 2, Path: path, Name: name}, nil
}
func (f *recordingLocalStore) Delete(id int64) error {
	f.deleted = append(f.deleted, id)
	return f.deleteErr
}

type recordingLocalFiles struct {
	entries []source.LocalEntry
	listErr error
	deletes []string
	deleteE error
}

func (f *recordingLocalFiles) ListEntries(ctx context.Context, dir string) ([]source.LocalEntry, error) {
	return f.entries, f.listErr
}
func (f *recordingLocalFiles) Delete(ctx context.Context, dir, name string) error {
	f.deletes = append(f.deletes, dir+"/"+name)
	return f.deleteE
}

type recordingChannel struct {
	videos       []source.Video
	playlists    []source.PlaylistContainer
	listErr      error
	playlistsErr error
	name         string
	nameErr      error
	lastTab      source.Tab
}

func (f *recordingChannel) ListVideos(ctx context.Context, channelURL string, tab source.Tab) ([]source.Video, error) {
	f.lastTab = tab
	return f.videos, f.listErr
}
func (f *recordingChannel) ListPlaylists(ctx context.Context, channelURL string) ([]source.PlaylistContainer, error) {
	return f.playlists, f.playlistsErr
}
func (f *recordingChannel) Name(ctx context.Context, channelURL string) (string, error) {
	if f.nameErr != nil {
		return "", f.nameErr
	}
	if f.name == "" {
		return "Resolved Channel", nil
	}
	return f.name, nil
}

type recordingYouTubePlaylist struct {
	videos   []source.Video
	listErr  error
	metadata source.PlaylistMetadata
	metaErr  error
}

func (f *recordingYouTubePlaylist) ListVideos(ctx context.Context, playlistURL string) ([]source.Video, error) {
	return f.videos, f.listErr
}
func (f *recordingYouTubePlaylist) Metadata(ctx context.Context, playlistURL string) (source.PlaylistMetadata, error) {
	if f.metaErr != nil {
		return source.PlaylistMetadata{}, f.metaErr
	}
	if f.metadata == (source.PlaylistMetadata{}) {
		return source.PlaylistMetadata{Title: "Resolved Playlist", Channel: "Resolved Channel"}, nil
	}
	return f.metadata, nil
}

type fakeMetadata struct {
	title  string
	author string
	err    error
}

func (f fakeMetadata) Fetch(ctx context.Context, rawURL string) (string, string, error) {
	if f.err != nil {
		return "", "", f.err
	}
	title := f.title
	if title == "" {
		title = "Fetched Title"
	}
	return title, f.author, nil
}

type recordingPlayer struct {
	plays   []string
	lastOpt player.Opts
}

func (f *recordingPlayer) Play(ctx context.Context, url string, opts player.Opts) (player.Result, error) {
	f.plays = append(f.plays, url)
	f.lastOpt = opts
	return player.Result{Reason: player.ReasonCompleted}, nil
}
func (f *recordingPlayer) PlayLocal(ctx context.Context, path string, opts player.Opts) (player.Result, error) {
	f.plays = append(f.plays, path)
	f.lastOpt = opts
	return player.Result{Reason: player.ReasonCompleted}, nil
}
func (f *recordingPlayer) Executable() string { return "recplayer" }

// browseModel builds a Model with one row in every list, for key-handler tests.
func browseModel(t *testing.T, deps Deps) Model {
	t.Helper()
	// The status self-clear's 5s window would add real seconds to every test
	// that arms one; tests run on a short window instead.
	oldStatusClearMs := statusClearMs
	statusClearMs = 10 * time.Millisecond
	t.Cleanup(func() { statusClearMs = oldStatusClearMs })
	if deps.Bookmarks == nil {
		deps.Bookmarks = fakeBookmarkStore{bookmarks: []store.Bookmark{{ID: 1, URL: "https://youtu.be/a", Title: "A", Channel: "Ch"}}}
	}
	if deps.Subscriptions == nil {
		deps.Subscriptions = fakeSubscriptionStore{subs: []store.Subscription{{ID: 1, URL: "https://youtube.com/c/x", Name: "X"}}}
	}
	if deps.Playlists == nil {
		deps.Playlists = fakePlaylistStore{playlists: []store.Playlist{{ID: 1, URL: "https://youtube.com/playlist?list=P", Title: "P", Channel: "Ch"}}}
	}
	if deps.Locals == nil {
		deps.Locals = fakeLocalStore{locals: []store.Local{{ID: 1, Path: "/media", Name: "media"}}}
	}
	if deps.Queue == nil {
		deps.Queue = &fakeQueueStore{}
	}
	if deps.History == nil {
		deps.History = fakeHistoryStore{}
	}
	if deps.Channel == nil {
		deps.Channel = &recordingChannel{}
	}
	if deps.YouTubePlaylist == nil {
		deps.YouTubePlaylist = &recordingYouTubePlaylist{}
	}
	if deps.Metadata == nil {
		deps.Metadata = fakeMetadata{}
	}
	m, cmd := Init(deps)
	if cmd != nil {
		m, _ = m.Update(cmd())
	}
	return m
}

func key(code string) tea.KeyMsg {
	return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(code)}
}

func pressRunes(t *testing.T, m Model, s string) Model {
	t.Helper()
	for _, r := range s {
		var cmd tea.Cmd
		m, cmd = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
		if cmd != nil {
			cmd()
		}
	}
	return m
}

// runCmd invokes a returned command and unwraps a tea.Batch to its first
// message: the browse handlers batch the spawned work with the status
// self-clear arm, and the first command is the one carrying the result.
// runCmd invokes a returned command and unwraps a tea.Batch by scanning its
// commands for one that delivers a message — the batch's ordering carries no
// guarantee (Batch runs concurrently), so element 0 is not a safe pick. When
// several commands deliver messages, the first scan hit wins; tests pin one
// expected type, so the scan is deterministic for what they assert.
// drain runs a handler's returned command and feeds its result message back,
// so a test can drive an async handler in one line. A lone status-clear arm
// (setStatus's timer) is ignored: tests assert the status, not its expiry.
func drain(t *testing.T, m Model, cmd tea.Cmd) Model {
	t.Helper()
	if cmd == nil {
		return m
	}
	res := runCmd(t, cmd)
	if _, isClear := res.(statusClearMsg); isClear {
		return m
	}
	m, _ = m.Update(res)
	return m
}

// step runs Update and drains its command's result message.
func step(t *testing.T, m Model, msg tea.Msg) Model {
	t.Helper()
	m, cmd := m.Update(msg)
	return drain(t, m, cmd)
}

// openQueueLoaded runs openQueue and feeds its async read back.
func openQueueLoaded(t *testing.T, m Model) Model {
	t.Helper()
	q, cmd := openQueue(m)
	return drain(t, q, cmd)
}

// openHistoryLoaded runs openHistory and feeds its async load result back, so
// a test sees the modal with its list filled the way the old inline read left
// it. The load itself is spawned; this just drains it synchronously.
func openHistoryLoaded(t *testing.T, m Model) Model {
	t.Helper()
	h, cmd := openHistory(m)
	if cmd != nil {
		h, _ = h.Update(cmd())
	}
	return h
}

func runCmd(t *testing.T, cmd tea.Cmd) tea.Msg {
	t.Helper()
	if cmd == nil {
		t.Fatal("nil cmd")
	}
	msg := cmd()
	if batch, ok := msg.(tea.BatchMsg); ok {
		if len(batch) == 0 {
			t.Fatal("empty batch")
		}
		for _, sub := range batch {
			msg = sub()
			if _, isTick := msg.(statusClearMsg); !isTick {
				return msg
			}
		}
		// Every command was the status self-clear arm; return the last.
		return msg
	}
	return msg
}

// --- navigation ------------------------------------------------------------------

func TestKeyJMovesSelectedDown(t *testing.T) {
	m := browseModel(t, Deps{
		Bookmarks: fakeBookmarkStore{bookmarks: []store.Bookmark{
			{ID: 1, URL: "u1", Title: "A"},
			{ID: 2, URL: "u2", Title: "B"},
			{ID: 3, URL: "u3", Title: "C"},
		}},
	})
	m, _ = m.Update(key("j"))
	if m.Selected != 1 {
		t.Errorf("after j: Selected = %d, want 1", m.Selected)
	}
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyDown})
	if m.Selected != 2 {
		t.Errorf("after down: Selected = %d, want 2", m.Selected)
	}
	m, _ = m.Update(key("j"))
	if m.Selected != 2 {
		t.Errorf("j past end: Selected = %d, want clamped to 2", m.Selected)
	}
}

func TestKeyKMovesSelectedUp(t *testing.T) {
	m := browseModel(t, Deps{
		Bookmarks: fakeBookmarkStore{bookmarks: []store.Bookmark{
			{ID: 1, URL: "u1", Title: "A"},
			{ID: 2, URL: "u2", Title: "B"},
		}},
	})
	m.Selected = 1
	m, _ = m.Update(key("k"))
	if m.Selected != 0 {
		t.Errorf("after k: Selected = %d, want 0", m.Selected)
	}
	m, _ = m.Update(key("k"))
	if m.Selected != 0 {
		t.Errorf("k past start: Selected = %d, want clamped to 0", m.Selected)
	}
}

func TestKeyJumpAndPageMove(t *testing.T) {
	rows := make([]store.Bookmark, 30)
	for i := range rows {
		rows[i] = store.Bookmark{ID: int64(i + 1), Title: "B"}
	}
	m := browseModel(t, Deps{Bookmarks: fakeBookmarkStore{bookmarks: rows}})

	m, _ = m.Update(key("G"))
	if m.Selected != 29 {
		t.Errorf("after G: Selected = %d, want 29", m.Selected)
	}
	m, _ = m.Update(key("g"))
	if m.Selected != 0 {
		t.Errorf("after g: Selected = %d, want 0", m.Selected)
	}
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyHome})
	if m.Selected != 0 {
		t.Errorf("after home: Selected = %d, want 0", m.Selected)
	}
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnd})
	if m.Selected != 29 {
		t.Errorf("after end: Selected = %d, want 29", m.Selected)
	}
	// PgDown at the bottom stays clamped; PgUp from there lands one page up.
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyPgDown})
	if m.Selected != 29 {
		t.Errorf("after pgdown at bottom: Selected = %d, want clamped to 29", m.Selected)
	}
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyPgUp})
	if m.Selected != 19 {
		t.Errorf("after pgup: Selected = %d, want 19", m.Selected)
	}
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyPgDown})
	if m.Selected != 29 {
		t.Errorf("after pgdown from 19: Selected = %d, want 29", m.Selected)
	}
}

func TestKeyQuit(t *testing.T) {
	m := browseModel(t, Deps{})
	_, cmd := m.Update(key("q"))
	if cmd == nil {
		t.Fatal("q returned nil cmd, want tea.Quit")
	}
	if msg := cmd(); msg != tea.Quit() {
		t.Errorf("q cmd delivered %v, want tea.Quit", msg)
	}
}

// --- Tab cycles the four views --------------------------------------------------

func TestKeyTabCyclesViews(t *testing.T) {
	m := browseModel(t, Deps{})
	want := []BaseView{ViewSubscriptions, ViewPlaylists, ViewLocals, ViewBookmarks}
	for _, w := range want {
		m, _ = m.Update(tea.KeyMsg{Type: tea.KeyTab})
		if m.View != w {
			t.Fatalf("Tab: View = %v, want %v", m.View, w)
		}
	}
}

// A rune "\t" is not how Bubble Tea delivers Tab: it always sets Type to
// tea.KeyTab with no Runes, so the handler must match that type. A test that
// sends the rune form passes even when the real key does nothing.
func TestKeyTabRuneIsNotTab(t *testing.T) {
	m := browseModel(t, Deps{})
	m, _ = m.Update(key("\t"))
	if m.View != ViewBookmarks {
		t.Fatalf("rune tab: View = %v, want ViewBookmarks (unchanged)", m.View)
	}
}

func TestKeyTabClearsListingState(t *testing.T) {
	name := "Ch"
	url := "https://youtube.com/c/x"
	m := browseModel(t, Deps{})
	m.View = ViewSubscriptions
	m.Videos = []source.Video{{ID: "v1"}}
	m.ChannelName = &name
	m.ChannelURL = &url
	m.VideoTab = source.TabStreams
	m.Selected = 3
	m.Filter = "term"
	m.LocalPath = &url
	m.LocalStack = []LocalSnapshot{{Path: "/old"}}

	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyTab})

	if m.View != ViewPlaylists {
		t.Errorf("View = %v, want ViewPlaylists", m.View)
	}
	if len(m.Videos) != 0 {
		t.Errorf("Videos = %+v, want cleared", m.Videos)
	}
	if m.ChannelName != nil || m.ChannelURL != nil {
		t.Errorf("channel context = (%v, %v), want cleared", m.ChannelName, m.ChannelURL)
	}
	if m.VideoTab != source.TabVideos {
		t.Errorf("VideoTab = %v, want videos tab reset", m.VideoTab)
	}
	if m.Selected != 0 || m.Filter != "" {
		t.Errorf("cursor/filter = (%d, %q), want (0, \"\")", m.Selected, m.Filter)
	}
	if m.LocalPath != nil || len(m.LocalStack) != 0 {
		t.Errorf("local browser = (%v, %+v), want cleared", m.LocalPath, m.LocalStack)
	}
}

// --- Enter opens or plays -------------------------------------------------------

func TestEnterOnBookmarkPlays(t *testing.T) {
	plays := &recordingPlayer{}
	m := browseModel(t, Deps{Player: plays})

	m, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.Mode != ModePlaying {
		t.Errorf("Mode = %v, want ModePlaying", m.Mode)
	}
	if m.Playing == nil || m.Playing.Title != "A" || m.Playing.Ref == "" {
		t.Fatalf("Playing = %+v, want a play with title A and a ref", m.Playing)
	}
	if cmd == nil {
		t.Fatal("enter returned nil cmd, want a spawned play")
	}
	msg := cmd()
	res, ok := msg.(playResult)
	if !ok {
		t.Fatalf("cmd delivered %T, want playResult", msg)
	}
	if res.Err != nil {
		t.Errorf("play result err = %v, want nil", res.Err)
	}
	if len(plays.plays) != 1 || plays.plays[0] != "https://youtu.be/a" {
		t.Errorf("player got %v, want [https://youtu.be/a]", plays.plays)
	}
}

func TestEnterOnBookmarkCommitsResultBackToList(t *testing.T) {
	m := browseModel(t, Deps{Player: &recordingPlayer{}})
	m, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	msg := runCmd(t, cmd).(playResult)

	m, _ = m.Update(msg)
	if m.Mode != ModeList {
		t.Errorf("Mode after result = %v, want ModeList", m.Mode)
	}
	if m.Playing != nil {
		t.Errorf("Playing after result = %+v, want nil", m.Playing)
	}
}

func TestEnterOnSubscriptionLoadsChannelVideos(t *testing.T) {
	ch := &recordingChannel{videos: []source.Video{{ID: "v1", Title: "One"}}}
	m := browseModel(t, Deps{Subscriptions: &fakeSubscriptionStore{subs: []store.Subscription{
		{ID: 1, URL: "https://youtube.com/c/x", Name: "X"},
	}}, Channel: ch})
	m.View = ViewSubscriptions

	m, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.Mode != ModeLoading || m.ChannelRequestRef == "" {
		t.Fatalf("after enter: mode=%v ref=%q, want loading with a request ref", m.Mode, m.ChannelRequestRef)
	}
	if ch.lastTab != source.TabVideos {
		t.Errorf("channel asked for tab %v, want videos", ch.lastTab)
	}
	msg := runCmd(t, cmd).(channelResult)
	if msg.Ref != m.ChannelRequestRef {
		t.Errorf("result ref = %q, want %q", msg.Ref, m.ChannelRequestRef)
	}

	m, _ = m.Update(msg)
	if m.Mode != ModeVideos || len(m.Videos) != 1 {
		t.Errorf("after commit: mode=%v videos=%+v, want videos mode with 1 video", m.Mode, m.Videos)
	}
	if m.ChannelName == nil || *m.ChannelName != "X" {
		t.Errorf("ChannelName = %v, want X", m.ChannelName)
	}
	if m.ChannelRequestRef != "" {
		t.Errorf("ChannelRequestRef = %q, want cleared after commit", m.ChannelRequestRef)
	}
}

func TestEnterOnPlaylistLoadsPlaylistVideos(t *testing.T) {
	yt := &recordingYouTubePlaylist{videos: []source.Video{{ID: "pv1"}}}
	m := browseModel(t, Deps{YouTubePlaylist: yt})
	m.View = ViewPlaylists

	m, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.Mode != ModeLoading || m.PlaylistRequestRef == "" {
		t.Fatalf("after enter: mode=%v ref=%q, want loading with a request ref", m.Mode, m.PlaylistRequestRef)
	}
	msg := runCmd(t, cmd).(playlistResult)
	m, _ = m.Update(msg)
	if m.Mode != ModeVideos || len(m.Videos) != 1 || m.Videos[0].ID != "pv1" {
		t.Errorf("after commit: mode=%v videos=%+v, want videos mode with pv1", m.Mode, m.Videos)
	}
	if m.PlaylistRequestRef != "" {
		t.Errorf("PlaylistRequestRef = %q, want cleared after commit", m.PlaylistRequestRef)
	}
}

func TestEnterOnLocalLoadsLocalEntries(t *testing.T) {
	lf := &recordingLocalFiles{entries: []source.LocalEntry{{Name: "a.mp4", Path: "/media/a.mp4"}}}
	m := browseModel(t, Deps{Locals: fakeLocalStore{locals: []store.Local{{ID: 1, Path: "/media", Name: "media"}}}, LocalFiles: lf})
	m.View = ViewLocals

	m, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.Mode != ModeLoading || m.LocalRequestRef == "" {
		t.Fatalf("after enter: mode=%v ref=%q, want loading with a request ref", m.Mode, m.LocalRequestRef)
	}
	msg := runCmd(t, cmd).(localResult)
	m, _ = m.Update(msg)
	if m.Mode != ModeVideos || len(m.LocalRows) != 1 {
		t.Errorf("after commit: mode=%v rows=%+v, want videos mode with 1 row", m.Mode, m.LocalRows)
	}
	if m.LocalRoot == nil || *m.LocalRoot != "/media" {
		t.Errorf("LocalRoot = %v, want /media", m.LocalRoot)
	}
}

// --- add ---------------------------------------------------------------

func TestKeyAOpensInput(t *testing.T) {
	m := browseModel(t, Deps{})
	m.Input = "leftover"
	m, _ = m.Update(key("a"))
	if m.Mode != ModeInput {
		t.Errorf("Mode = %v, want ModeInput", m.Mode)
	}
	if m.Input != "" {
		t.Errorf("Input = %q, want cleared when the field opens", m.Input)
	}
	if m.Status != nil {
		t.Errorf("Status = %v, want nil when opening the add field", *m.Status)
	}
}

func TestKeyASubmitBookmark(t *testing.T) {
	bm := &recordingBookmarkStore{listed: []store.Bookmark{{ID: 1, URL: "old", Title: "Old"}}}
	m := browseModel(t, Deps{Bookmarks: bm})

	m, _ = m.Update(key("a"))
	m = pressRunes(t, m, "https://youtu.be/z")
	m, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})

	if m.Mode != ModeFetching {
		t.Errorf("Mode = %v, want ModeFetching while the add runs", m.Mode)
	}
	if m.AddRequestRef == "" {
		t.Error("AddRequestRef = empty, want a generation ref")
	}
	msg := runCmd(t, cmd).(addResult)
	m, _ = m.Update(msg)

	if m.View != ViewBookmarks || m.Mode != ModeList {
		t.Errorf("after add: view=%v mode=%v, want bookmarks list", m.View, m.Mode)
	}
	if len(m.Bookmarks) != 2 || m.Bookmarks[1].ID != 7 {
		t.Errorf("Bookmarks = %+v, want the reloaded list with the added row", m.Bookmarks)
	}
	if len(bm.added) != 1 || bm.added[0].URL != "https://youtu.be/z" {
		t.Errorf("store adds = %+v, want one add at https://youtu.be/z", bm.added)
	}
}

func TestKeyASubmitSubscription(t *testing.T) {
	sub := &recordingSubscriptionStore{}
	m := browseModel(t, Deps{Subscriptions: sub})
	m.View = ViewSubscriptions

	m, _ = m.Update(key("a"))
	m = pressRunes(t, m, "https://youtube.com/c/zz")
	m, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})

	msg := runCmd(t, cmd).(addResult)
	m, _ = m.Update(msg)
	if m.View != ViewSubscriptions || m.Mode != ModeList {
		t.Errorf("after add: view=%v mode=%v, want subscriptions list", m.View, m.Mode)
	}
}

func TestKeyASubmitPlaylist(t *testing.T) {
	pl := &recordingPlaylistStore{}
	m := browseModel(t, Deps{Playlists: pl})
	m.View = ViewPlaylists

	m, _ = m.Update(key("a"))
	m = pressRunes(t, m, "https://youtube.com/playlist?list=ZZ")
	m, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})

	msg := runCmd(t, cmd).(addResult)
	m, _ = m.Update(msg)
	if m.View != ViewPlaylists || m.Mode != ModeList {
		t.Errorf("after add: view=%v mode=%v, want playlists list", m.View, m.Mode)
	}
}

func TestKeyASubmitLocal(t *testing.T) {
	lo := &recordingLocalStore{}
	m := browseModel(t, Deps{Locals: lo})
	m.View = ViewLocals

	dir := t.TempDir()
	m, _ = m.Update(key("a"))
	m = pressRunes(t, m, dir)
	m, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})

	if m.Mode != ModeFetching {
		t.Fatalf("Mode = %v, want ModeFetching while the add runs", m.Mode)
	}
	msg := runCmd(t, cmd).(addResult)
	if msg.Err != nil {
		t.Errorf("add result err = %v, want nil", msg.Err)
	}
	m, _ = m.Update(msg)
	if m.View != ViewLocals || m.Mode != ModeList {
		t.Errorf("after add: view=%v mode=%v, want locals list", m.View, m.Mode)
	}
}

func TestKeyASubmitEmptyInput(t *testing.T) {
	m := browseModel(t, Deps{})
	m, _ = m.Update(key("a"))
	m, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})

	if m.Mode != ModeInput {
		t.Errorf("Mode = %v, want ModeInput kept on empty submit", m.Mode)
	}
	if m.Status == nil || !strings.Contains(*m.Status, "URL") {
		t.Errorf("Status = %v, want a message naming a URL", m.Status)
	}
	if cmd == nil {
		t.Error("cmd = nil, want the status self-clear arm")
	}
}

func TestKeyASubmitDuplicateMapsToAlreadySaved(t *testing.T) {
	bm := &recordingBookmarkStore{addErr: errors.Join(errors.New("add bookmark"), store.ErrAlreadySaved)}
	m := browseModel(t, Deps{Bookmarks: bm})

	m, _ = m.Update(key("a"))
	m = pressRunes(t, m, "https://youtu.be/z")
	m, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})

	msg := runCmd(t, cmd).(addResult)
	m, _ = m.Update(msg)
	if m.Status == nil || *m.Status != "Already bookmarked" {
		t.Errorf("Status = %v, want %q", m.Status, "Already bookmarked")
	}
}

func TestEscFromInputReturnsToList(t *testing.T) {
	m := browseModel(t, Deps{})
	m, _ = m.Update(key("a"))
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if m.Mode != ModeList {
		t.Errorf("Mode = %v, want ModeList", m.Mode)
	}
	if m.Input != "" {
		t.Errorf("Input = %q, want cleared", m.Input)
	}
}

// --- delete via confirm --------------------------------------------------------

func TestKeyDStagesConfirmAndClearsStatus(t *testing.T) {
	m := browseModel(t, Deps{Bookmarks: fakeBookmarkStore{bookmarks: []store.Bookmark{
		{ID: 1, URL: "u", Title: "A", Channel: "Ch"},
	}}})
	msg := "some old status"
	m.Status = &msg

	m, _ = m.Update(key("d"))
	if m.Mode != ModeConfirm {
		t.Fatalf("Mode = %v, want ModeConfirm", m.Mode)
	}
	if m.Confirm == nil || m.Confirm.Prompt != `Delete bookmark "A"?` {
		t.Errorf("Confirm = %+v, want the bookmark delete prompt", m.Confirm)
	}
	if m.ConfirmReturn != ModeList {
		t.Errorf("ConfirmReturn = %v, want ModeList", m.ConfirmReturn)
	}
	if m.Status != nil {
		t.Errorf("Status = %v, want cleared when staging the confirm", *m.Status)
	}
}

func TestKeyDPromptPerView(t *testing.T) {
	cases := []struct {
		view BaseView
		want string
	}{
		{ViewBookmarks, `Delete bookmark "A"?`},
		{ViewSubscriptions, `Unsubscribe from "X"?`},
		{ViewPlaylists, `Remove playlist "P"?`},
		{ViewLocals, `Remove local directory "media"?`},
	}
	for _, tc := range cases {
		m := browseModel(t, Deps{})
		m.View = tc.view
		m, _ = m.Update(key("d"))
		if m.Confirm == nil || m.Confirm.Prompt != tc.want {
			t.Errorf("view %v: prompt = %v, want %q", tc.view, m.Confirm, tc.want)
		}
	}
}

func TestConfirmYDeletesAndReloads(t *testing.T) {
	bm := &recordingBookmarkStore{listed: []store.Bookmark{
		{ID: 1, URL: "u1", Title: "A"},
		{ID: 2, URL: "u2", Title: "B"},
	}}
	m := browseModel(t, Deps{Bookmarks: bm})
	m.Selected = 1

	m, _ = m.Update(key("d"))
	m = step(t, m, key("y"))

	if m.Mode != ModeList {
		t.Errorf("Mode = %v, want ModeList after delete", m.Mode)
	}
	if m.Confirm != nil {
		t.Errorf("Confirm = %+v, want dropped after the delete", m.Confirm)
	}
	if len(bm.deleteCalls) != 1 || bm.deleteCalls[0] != 2 {
		t.Errorf("delete calls = %v, want [2] (the selected row's id)", bm.deleteCalls)
	}
	if len(m.Bookmarks) != 2 || m.Selected != 1 {
		t.Errorf("Bookmarks = %+v selected = %d, want reloaded list with cursor kept", m.Bookmarks, m.Selected)
	}
	if m.Status == nil || *m.Status != "Deleted" {
		t.Errorf("Status = %v, want Deleted", m.Status)
	}
}

func TestConfirmCancelRestoresMode(t *testing.T) {
	m := browseModel(t, Deps{})
	m.View = ViewSubscriptions
	m, _ = m.Update(key("d"))
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyEsc})

	if m.Mode != ModeList {
		t.Errorf("Mode = %v, want ModeList", m.Mode)
	}
	if m.Confirm != nil {
		t.Errorf("Confirm = %+v, want nil after cancel", m.Confirm)
	}
	if m.Status == nil || *m.Status != "Canceled" {
		t.Errorf("Status = %v, want Canceled", m.Status)
	}
}

// --- filter ----------------------------------------------------------------------

func TestSlashOpensFilter(t *testing.T) {
	m := browseModel(t, Deps{})
	m.Filter = "keep"
	m, _ = m.Update(key("/"))
	if m.Mode != ModeFilter {
		t.Fatalf("Mode = %v, want ModeFilter", m.Mode)
	}
	if m.FilterReturn != ModeList {
		t.Errorf("FilterReturn = %v, want ModeList", m.FilterReturn)
	}
	if m.Input != "keep" {
		t.Errorf("Input = %q, want seeded with the current filter", m.Input)
	}
}

func TestFilterTypingNarrowsAndReclamps(t *testing.T) {
	m := browseModel(t, Deps{Bookmarks: fakeBookmarkStore{bookmarks: []store.Bookmark{
		{ID: 1, Title: "Alpha", Channel: "Ch"},
		{ID: 2, Title: "Beta", Channel: "Ch"},
	}}})
	m.Selected = 1

	m, _ = m.Update(key("/"))
	m = pressRunes(t, m, "bet")
	if m.Filter != "bet" {
		t.Errorf("Filter = %q, want bet", m.Filter)
	}
	// "Alpha" no longer matches "bet", so the cursor must clamp to 0.
	if m.Selected != 0 {
		t.Errorf("Selected = %d, want reclamped to 0", m.Selected)
	}

	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.Mode != ModeList {
		t.Errorf("Mode = %v, want ModeList after Enter", m.Mode)
	}
	if m.Filter != "bet" {
		t.Errorf("Filter = %q, want the term kept on close", m.Filter)
	}
}

func TestFilterBackspaceEdits(t *testing.T) {
	m := browseModel(t, Deps{})
	m, _ = m.Update(key("/"))
	m = pressRunes(t, m, "ab")
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyBackspace})
	if m.Input != "a" || m.Filter != "a" {
		t.Errorf("after backspace: input=%q filter=%q, want both a", m.Input, m.Filter)
	}
}

func TestEscFromListClearsFilter(t *testing.T) {
	m := browseModel(t, Deps{})
	m.Filter = "term"
	m.Selected = 2
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if m.Filter != "" || m.Selected != 0 {
		t.Errorf("after Esc: filter=%q selected=%d, want cleared and reset", m.Filter, m.Selected)
	}
}

// --- videos mode keys --------------------------------------------------------------

func videosModel(t *testing.T) Model {
	t.Helper()
	chURL := "https://youtube.com/c/x"
	name := "X"
	m := browseModel(t, Deps{})
	m.View = ViewSubscriptions
	m.Mode = ModeVideos
	m.Videos = []source.Video{
		{ID: "v1", Title: "One", URL: "https://youtu.be/v1"},
		{ID: "v2", Title: "Two", URL: "https://youtu.be/v2"},
	}
	m.ChannelName = &name
	m.ChannelURL = &chURL
	m.VideosReturn = ModeList
	m.ChannelRequestRef = ""
	m.FilterReturn = ModeVideos
	return m
}

func TestVideosEnterPlaysSelected(t *testing.T) {
	plays := &recordingPlayer{}
	m := videosModel(t)
	m.Deps.Player = plays

	m, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.Mode != ModePlaying || m.Playing == nil || m.Playing.Title != "One" {
		t.Fatalf("after enter: mode=%v playing=%+v", m.Mode, m.Playing)
	}
	msg := runCmd(t, cmd).(playResult)
	m, _ = m.Update(msg)
	if m.Mode != ModeVideos {
		t.Errorf("Mode after result = %v, want ModeVideos (return mode preserved)", m.Mode)
	}
}

func TestVideosTabSwitchRefetchesChannel(t *testing.T) {
	ch := &recordingChannel{videos: []source.Video{{ID: "s1", Title: "Stream"}}}
	m := videosModel(t)
	m.Deps.Channel = ch

	m, cmd := m.Update(key("s"))
	if m.Mode != ModeLoading {
		t.Fatalf("after s: mode=%v, want ModeLoading", m.Mode)
	}
	msg := runCmd(t, cmd).(channelResult)
	m, _ = m.Update(msg)
	if m.VideoTab != source.TabStreams || len(m.Videos) != 1 {
		t.Errorf("after commit: tab=%v videos=%+v, want streams tab with the stream", m.VideoTab, m.Videos)
	}

	m, cmd = m.Update(key("v"))
	msg = runCmd(t, cmd).(channelResult)
	m, _ = m.Update(msg)
	if m.VideoTab != source.TabVideos || ch.lastTab != source.TabVideos {
		t.Errorf("after v: tab=%v lastTab=%v, want videos", m.VideoTab, ch.lastTab)
	}
}

func TestVideosBookmarkVideo(t *testing.T) {
	bm := &recordingBookmarkStore{listed: []store.Bookmark{}}
	m := videosModel(t)
	m.Deps.Bookmarks = bm
	m.Deps.Metadata = fakeMetadata{title: "Fetched Title", author: "Chan"}

	m, cmd := m.Update(key("b"))
	if m.BookmarkRequestRef == "" {
		t.Error("BookmarkRequestRef = empty, want a generation ref")
	}
	msg := runCmd(t, cmd).(bookmarkResult)
	if msg.Err != nil {
		t.Errorf("bookmark result err = %v, want nil", msg.Err)
	}
	m, _ = m.Update(msg)
	if m.Status == nil || *m.Status != "Bookmarked: Fetched Title" {
		t.Errorf("Status = %v, want Bookmarked: Fetched Title", m.Status)
	}
	if len(bm.added) != 1 || bm.added[0].Channel != "Chan" {
		t.Errorf("adds = %+v, want one add carrying the oEmbed author", bm.added)
	}
}

func TestVideosOpenChannelPlaylists(t *testing.T) {
	ch := &recordingChannel{playlists: []source.PlaylistContainer{
		{ID: "PL1", Title: "Mix", URL: "https://youtube.com/playlist?list=PL1"},
	}}
	m := videosModel(t)
	m.Deps.Channel = ch

	m, cmd := m.Update(key("p"))
	if m.Mode != ModeChannelPlaylistsLoading || m.ChannelPlaylistsRequestRef == "" {
		t.Fatalf("after p: mode=%v ref=%q, want playlists loading with a ref", m.Mode, m.ChannelPlaylistsRequestRef)
	}
	msg := runCmd(t, cmd).(channelResult)
	m, _ = m.Update(msg)
	if m.Mode != ModeChannelPlaylists || len(m.ChannelPlaylists) != 1 {
		t.Fatalf("after commit: mode=%v playlists=%+v", m.Mode, m.ChannelPlaylists)
	}
	if m.ChannelPlaylistsRequestRef != "" {
		t.Errorf("ref = %q, want cleared after commit", m.ChannelPlaylistsRequestRef)
	}
	if m.ChannelPlaylistChannelName == nil || *m.ChannelPlaylistChannelName != "X" {
		t.Errorf("channel name = %v, want X", m.ChannelPlaylistChannelName)
	}
}

func TestChannelPlaylistsEnterLoadsContainerVideos(t *testing.T) {
	yt := &recordingYouTubePlaylist{videos: []source.Video{{ID: "c1"}}}
	name := "X"
	url := "https://youtube.com/c/x"
	m := browseModel(t, Deps{YouTubePlaylist: yt})
	m.Mode = ModeChannelPlaylists
	m.ChannelPlaylists = []source.PlaylistContainer{{ID: "PL1", Title: "Mix", URL: "https://youtube.com/playlist?list=PL1"}}
	m.ChannelPlaylistChannelName = &name
	m.ChannelPlaylistChannelURL = &url
	m.ChannelPlaylistsReturn = ModeVideos

	m, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.Mode != ModeLoading || m.PlaylistRequestRef == "" {
		t.Fatalf("after enter: mode=%v ref=%q", m.Mode, m.PlaylistRequestRef)
	}
	msg := runCmd(t, cmd).(playlistResult)
	m, _ = m.Update(msg)
	if m.Mode != ModeVideos || len(m.Videos) != 1 {
		t.Errorf("after commit: mode=%v videos=%+v", m.Mode, m.Videos)
	}
	if m.VideosReturn != ModeChannelPlaylists {
		t.Errorf("VideosReturn = %v, want the container level preserved for Esc", m.VideosReturn)
	}
}

func TestChannelPlaylistsSavePersistsContainer(t *testing.T) {
	pl := &recordingPlaylistStore{}
	name := "X"
	m := browseModel(t, Deps{Playlists: pl})
	m.Mode = ModeChannelPlaylists
	m.ChannelPlaylists = []source.PlaylistContainer{{ID: "PL1", Title: "Mix", URL: "https://youtube.com/playlist?list=PL1"}}
	m.ChannelPlaylistChannelName = &name

	m, cmd := m.Update(key("p"))
	if m.ChannelPlaylistSaveRef == "" {
		t.Error("save ref = empty, want a generation ref")
	}
	msg := runCmd(t, cmd).(addResult)
	if msg.Err != nil {
		t.Errorf("save result err = %v, want nil", msg.Err)
	}
	m, _ = m.Update(msg)
	if m.Status == nil || !strings.Contains(*m.Status, "Saved") {
		t.Errorf("Status = %v, want a Saved status", m.Status)
	}
}

func TestVideosEscFromChannelPlaylistsRestores(t *testing.T) {
	name := "X"
	url := "https://youtube.com/c/x"
	m := videosModel(t)
	m.VideosReturn = ModeChannelPlaylists
	m.ChannelPlaylistChannelName = &name
	m.ChannelPlaylistChannelURL = &url

	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if m.Mode != ModeChannelPlaylists {
		t.Errorf("Mode = %v, want ModeChannelPlaylists", m.Mode)
	}
	if len(m.Videos) != 0 {
		t.Errorf("Videos = %+v, want cleared on restore", m.Videos)
	}
}

func TestVideosEscFromChannelListingReturnsToList(t *testing.T) {
	m := videosModel(t)
	m.VideosReturn = ModeList

	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if m.Mode != ModeList {
		t.Errorf("Mode = %v, want ModeList", m.Mode)
	}
	if len(m.Videos) != 0 || m.ChannelURL != nil {
		t.Errorf("videos=%+v channelURL=%v, want the listing cleared", m.Videos, m.ChannelURL)
	}
}

func TestVideosEscClearsFilterFirst(t *testing.T) {
	m := videosModel(t)
	m.Filter = "term"
	m.Selected = 1
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if m.Mode != ModeVideos || m.Filter != "" || m.Selected != 0 {
		t.Errorf("after Esc: mode=%v filter=%q selected=%d, want videos kept with the filter cleared", m.Mode, m.Filter, m.Selected)
	}
}

func TestRefreshLocalReReadsFolder(t *testing.T) {
	lf := &recordingLocalFiles{entries: []source.LocalEntry{
		{Name: "a.mp4", Path: "/media/a.mp4"},
		{Name: "b.mp4", Path: "/media/b.mp4"},
		{Name: "sub", Path: "/media/sub", IsDir: true},
	}}
	m := browseModel(t, Deps{LocalFiles: lf})
	root := "/media"
	rootName := "media"
	m.View = ViewLocals
	m.Mode = ModeVideos
	m.LocalRoot = &root
	m.LocalRootName = &rootName
	m.LocalPath = &root
	// The filter narrows the rows to [a.mp4, b.mp4], so the restored cursor
	// index 1 points at the second visible row.
	m.Filter = "mp4"
	m.Selected = 1
	m.LocalRequestRef = "old"

	m, cmd := m.Update(key("r"))
	if m.Mode != ModeLoading || m.LocalRequestRef == "" || m.LocalRequestRef == "old" {
		t.Fatalf("after r: mode=%v ref=%q, want a fresh loading state", m.Mode, m.LocalRequestRef)
	}
	msg := runCmd(t, cmd).(localResult)
	m, _ = m.Update(msg)
	if m.Mode != ModeVideos || len(m.LocalRows) != 3 {
		t.Errorf("after commit: mode=%v rows=%+v", m.Mode, m.LocalRows)
	}
	if m.Selected != 1 {
		t.Errorf("Selected = %d, want the restored cursor 1", m.Selected)
	}
	if m.Filter != "mp4" {
		t.Errorf("Filter = %q, want mp4", m.Filter)
	}
}

func TestConfirmDeleteLocalFile(t *testing.T) {
	lf := &recordingLocalFiles{entries: []source.LocalEntry{
		{Name: "a.mp4", Path: "/media/a.mp4"},
		{Name: "sub", Path: "/media/sub", IsDir: true},
	}}
	root := "/media"
	rootName := "media"
	m := browseModel(t, Deps{LocalFiles: lf})
	m.View = ViewLocals
	m.Mode = ModeVideos
	m.LocalRows = []source.LocalEntry{
		{Name: "a.mp4", Path: "/media/a.mp4"},
		{Name: "sub", Path: "/media/sub", IsDir: true},
	}
	m.LocalRoot = &root
	m.LocalRootName = &rootName
	m.LocalPath = &root
	m.Selected = 1 // the folder row

	// A folder is refused outright, not staged.
	m, _ = m.Update(key("d"))
	if m.Mode != ModeVideos || m.Confirm != nil {
		t.Errorf("folder d: mode=%v confirm=%+v, want refused without staging", m.Mode, m.Confirm)
	}
	m.Selected = 0 // the file row

	m, _ = m.Update(key("d"))
	if m.Mode != ModeConfirm || m.Confirm == nil || m.Confirm.Prompt != `Delete file "a.mp4" from disk?` {
		t.Fatalf("file d: mode=%v confirm=%+v", m.Mode, m.Confirm)
	}
	m, cmd := m.Update(key("y"))
	if cmd == nil {
		t.Fatal("confirm y on a local file returned nil cmd, want a delete+re-read spawn")
	}
	msg := runCmd(t, cmd).(localResult)
	m, _ = m.Update(msg)
	if len(lf.deletes) != 1 || lf.deletes[0] != "/media/a.mp4" {
		t.Errorf("deletes = %v, want [/media/a.mp4]", lf.deletes)
	}
	if m.Mode != ModeVideos {
		t.Errorf("Mode = %v, want ModeVideos after the re-read commit", m.Mode)
	}
}

// --- cancellation and invalidation ------------------------------------------

func TestEscCancelsLoadingAndInvalidatesRefs(t *testing.T) {
	cases := []struct {
		name   string
		mode   Mode
		refKey func(*Model) *string
	}{
		{"channel loading", ModeLoading, func(m *Model) *string { return &m.ChannelRequestRef }},
		{"playlist loading", ModeLoading, func(m *Model) *string { return &m.PlaylistRequestRef }},
		{"local loading", ModeLoading, func(m *Model) *string { return &m.LocalRequestRef }},
		{"channel playlists loading", ModeChannelPlaylistsLoading, func(m *Model) *string { return &m.ChannelPlaylistsRequestRef }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := browseModel(t, Deps{})
			m.Mode = tc.mode
			m.LoadingReturn = ModeList
			*tc.refKey(&m) = "cur"
			m, _ = m.Update(tea.KeyMsg{Type: tea.KeyEsc})
			if m.Mode != ModeList {
				t.Errorf("Mode = %v, want ModeList", m.Mode)
			}
			if *tc.refKey(&m) != "" {
				t.Errorf("ref = %q, want invalidated so the late result is dropped", *tc.refKey(&m))
			}
			if m.Status == nil || *m.Status != "Canceled" {
				t.Errorf("Status = %v, want Canceled", m.Status)
			}
		})
	}
}

func TestEscPlayingCancelsPlay(t *testing.T) {
	m := browseModel(t, Deps{Player: &recordingPlayer{}})
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.Playing == nil {
		t.Fatal("no playing set up")
	}
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if m.Playing != nil {
		t.Errorf("Playing = %+v, want nil after cancel", m.Playing)
	}
	if m.Mode != ModeList {
		t.Errorf("Mode = %v, want ModeList", m.Mode)
	}
}

func TestEscFromFetchingInvalidatesAddRequest(t *testing.T) {
	bm := &recordingBookmarkStore{}
	m := browseModel(t, Deps{Bookmarks: bm})
	m, _ = m.Update(key("a"))
	m = pressRunes(t, m, "https://youtu.be/z")
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.Mode != ModeFetching {
		t.Fatalf("Mode = %v, want ModeFetching", m.Mode)
	}
	addRef := m.AddRequestRef

	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if m.Mode != ModeList {
		t.Errorf("Mode = %v, want ModeList", m.Mode)
	}
	if m.Status == nil || *m.Status != "Canceled" {
		t.Errorf("Status = %v, want Canceled", m.Status)
	}
	if m.AddRequestRef != "" {
		t.Errorf("AddRequestRef = %q, want invalidated on cancel", m.AddRequestRef)
	}

	// The add task is untracked and keeps running, but its ref was dropped:
	// the late result must fail the stale-ref guard and leave the restored
	// list untouched (Esc means "drop whatever the abandoned task reports").
	msg := addResult{Ref: addRef, Err: nil}
	m, _ = m.Update(msg)
	if m.Status == nil || *m.Status != "Canceled" {
		t.Errorf("late add result committed: status=%v, want the Canceled status kept", m.Status)
	}
}

// --- addError mapping through Update ---------------------------------------------

func TestAddErrorDuplicateSurfacesAlreadySaved(t *testing.T) {
	bm := &recordingBookmarkStore{addErr: fmtWrap(store.ErrAlreadySaved)}
	m := browseModel(t, Deps{Bookmarks: bm})
	m, _ = m.Update(key("a"))
	m = pressRunes(t, m, "https://youtu.be/z")
	m, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})

	msg := runCmd(t, cmd).(addResult)
	m, _ = m.Update(msg)
	if m.Status == nil || *m.Status != "Already bookmarked" {
		t.Errorf("Status = %v, want Already bookmarked", m.Status)
	}
}

func fmtWrap(err error) error { return errors.Join(errors.New("add bookmark: insert"), err) }

// --- status self-clear --------------------------------------------------------------

func TestStatusSelfClear(t *testing.T) {
	m := browseModel(t, Deps{})
	m.View = ViewBookmarks

	// A status set through the status path arms the one-shot self-clear.
	m, cmd := setStatus(m, "Deleted")
	if cmd == nil {
		t.Fatal("status set returned nil cmd, want a self-clear arm")
	}
	msg := cmd()
	clear, ok := msg.(statusClearMsg)
	if !ok {
		t.Fatalf("tick delivered %T, want statusClearMsg", msg)
	}
	if clear.Status != "Deleted" {
		t.Errorf("statusClearMsg.Status = %q, want Deleted", clear.Status)
	}

	m, _ = m.Update(clear)
	if m.Status != nil {
		t.Errorf("Status = %q, want cleared", *m.Status)
	}
}

func TestStaleStatusClearDoesNotClobber(t *testing.T) {
	newer := "newer status"
	m := browseModel(t, Deps{})
	m.Status = &newer
	// A clear armed for an older status arrives after the newer one was set.
	m, _ = m.Update(statusClearMsg{Status: "older status"})
	if m.Status == nil || *m.Status != newer {
		t.Errorf("Status = %v, want the newer status kept", m.Status)
	}
}

// --- queue enqueue --------------------------------------------------------------

func TestKeyEnqueueTailAndNext(t *testing.T) {
	q := &fakeQueueStore{}
	m := browseModel(t, Deps{
		Bookmarks: fakeBookmarkStore{bookmarks: []store.Bookmark{
			{ID: 1, URL: "u1", Title: "A"},
			{ID: 2, URL: "u2", Title: "B"},
		}},
		Queue: q,
	})

	m = step(t, m, key("e"))
	if len(m.Queue) != 1 || m.Queue[0].Title != "A" || !strings.Contains(statusText(m), "Queued") {
		t.Fatalf("after e: queue=%+v status=%v", m.Queue, m.Status)
	}

	m.Selected = 1
	m = step(t, m, key("n"))
	if len(m.Queue) != 2 {
		t.Fatalf("after n: queue = %+v, want two items", m.Queue)
	}
	if m.Queue[0].Title != "A" || m.Queue[1].Title != "B" {
		t.Errorf("queue = %+v, want A then B (play next promotes the new row)", m.Queue)
	}
	if m.Queue[0].Local {
		t.Error("bookmarks enqueue with local false")
	}
	// The write path fired through the store seam, not just the model.
	if len(q.enqueued) != 2 {
		t.Errorf("store enqueued = %+v, want two writes (tail + next)", q.enqueued)
	}
	if q.enqueued[0].URL != "u1" || q.enqueued[1].URL != "u2" {
		t.Errorf("store enqueued urls = %v, want [u1 u2]", []string{q.enqueued[0].URL, q.enqueued[1].URL})
	}
}

func statusText(m Model) string {
	if m.Status == nil {
		return ""
	}
	return *m.Status
}

// --- overlay pass-through (later tasks own these) --------------------------------

func TestOverlayModesPassThrough(t *testing.T) {
	for _, mode := range []Mode{
		ModeSearchInput, ModeSearchLoading, ModeSearchResults, ModeSearchFilter,
		ModeExplore, ModeExploreLoading, ModeQueueManage, ModeHistory, ModeHelp, ModeResume,
	} {
		m := browseModel(t, Deps{})
		m.Mode = mode
		// An unrecognized key in a pass-through mode leaves state untouched.
		m2, cmd := m.Update(key("x"))
		if m2.Mode != mode {
			t.Errorf("mode %v: mode changed to %v by an unhandled key", mode, m2.Mode)
		}
		if cmd != nil {
			t.Errorf("mode %v: unhandled key returned a cmd", mode)
		}
	}
}

// --- filter over the videos listing ------------------------------------------------

func TestFilterOverVideosNarrowsByTitle(t *testing.T) {
	m := videosModel(t)
	m, _ = m.Update(key("/"))
	if m.Mode != ModeFilter || m.FilterReturn != ModeVideos {
		t.Fatalf("after /: mode=%v return=%v", m.Mode, m.FilterReturn)
	}
	m = pressRunes(t, m, "two")
	if m.Filter != "two" {
		t.Errorf("Filter = %q, want two", m.Filter)
	}
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.Mode != ModeVideos {
		t.Errorf("Mode = %v, want ModeVideos", m.Mode)
	}
	// The narrowed list drives navigation: Enter on the only match plays it.
	m.Selected = 0
	m.Deps.Player = &recordingPlayer{}
	m, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.Playing == nil || m.Playing.Title != "Two" {
		t.Errorf("Playing = %+v, want the filtered row Two", m.Playing)
	}
	_ = cmd
}

// --- channel-playlists filter -----------------------------------------------------

func TestChannelPlaylistsFilter(t *testing.T) {
	m := browseModel(t, Deps{})
	m.Mode = ModeChannelPlaylists
	m.ChannelPlaylists = []source.PlaylistContainer{
		{ID: "PL1", Title: "Mixes"},
		{ID: "PL2", Title: "Uploads"},
	}

	m, _ = m.Update(key("/"))
	if m.Mode != ModeChannelPlaylistsFilter {
		t.Fatalf("after /: mode=%v, want the channel-playlists filter", m.Mode)
	}
	m = pressRunes(t, m, "mix")
	if m.ChannelPlaylistFilter != "mix" {
		t.Errorf("ChannelPlaylistFilter = %q, want mix", m.ChannelPlaylistFilter)
	}
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.Mode != ModeChannelPlaylists {
		t.Errorf("Mode = %v, want ModeChannelPlaylists after Enter", m.Mode)
	}
	if m.ChannelPlaylistSelected != 0 {
		t.Errorf("ChannelPlaylistSelected = %d, want reclamped to 0", m.ChannelPlaylistSelected)
	}
}
