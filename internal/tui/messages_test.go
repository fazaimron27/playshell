package tui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/fazaimron27/playshell/internal/source"
)

// testModel builds a Model with empty store fakes (defined in model_test.go)
// so message tests start from a known state.
func testModel(t *testing.T) Model {
	t.Helper()
	m, _ := Init(Deps{
		Bookmarks:     fakeBookmarkStore{},
		Subscriptions: fakeSubscriptionStore{},
		Playlists:     fakePlaylistStore{},
		Locals:        fakeLocalStore{},
		Queue:         &fakeQueueStore{},
		History:       fakeHistoryStore{},
	})
	return m
}

// --- spawn ------------------------------------------------------------------

func TestSpawnStampsRefAndDeliversResult(t *testing.T) {
	videos := []source.Video{{ID: "v1", Title: "One"}}
	cmd := spawn("r7", func() tea.Msg {
		return searchResult{Videos: videos}
	})

	msg := cmd()
	res, ok := msg.(searchResult)
	if !ok {
		t.Fatalf("spawn delivered %T, want searchResult", msg)
	}
	if res.Ref != "r7" {
		t.Errorf("Ref = %q, want %q", res.Ref, "r7")
	}
	if len(res.Videos) != 1 || res.Videos[0].ID != "v1" {
		t.Errorf("Videos = %+v, want one video v1", res.Videos)
	}
}

func TestSpawnPassesThroughNonTaggedMsg(t *testing.T) {
	cmd := spawn("r1", func() tea.Msg {
		return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("q")}
	})
	msg := cmd()
	if _, ok := msg.(tea.KeyMsg); !ok {
		t.Errorf("spawn delivered %T, want tea.KeyMsg", msg)
	}
}

func TestNewRefUnique(t *testing.T) {
	if newRef() == newRef() {
		t.Error("newRef returned the same value twice")
	}
}

// --- stale-ref guard ---------------------------------------------------------

func TestUpdateDropsStaleRef(t *testing.T) {
	m := testModel(t)
	m.ChannelRequestRef = "current"
	m.Videos = []source.Video{{ID: "old"}}

	m2, cmd := m.Update(channelResult{
		Ref:    "stale",
		Videos: []source.Video{{ID: "new"}},
	})

	if len(m2.Videos) != 1 || m2.Videos[0].ID != "old" {
		t.Errorf("stale result committed: Videos = %+v, want unchanged [old]", m2.Videos)
	}
	if m2.Status != nil {
		t.Errorf("Status = %v, want nil on a dropped stale result", *m2.Status)
	}
	if cmd != nil {
		t.Errorf("Update returned cmd %v, want nil", cmd)
	}
}

func TestUpdateDropsStaleSearchRef(t *testing.T) {
	m := testModel(t)
	m.SearchRequestRef = "s-current"
	m.SearchVideos = []source.Video{{ID: "keep"}}

	m2, _ := m.Update(searchResult{Ref: "s-old", Videos: []source.Video{{ID: "drop"}}})

	if len(m2.SearchVideos) != 1 || m2.SearchVideos[0].ID != "keep" {
		t.Errorf("stale search committed: SearchVideos = %+v", m2.SearchVideos)
	}
}

// --- current-ref commits -----------------------------------------------------

func TestUpdateChannelResultCommits(t *testing.T) {
	m := testModel(t)
	m.ChannelRequestRef = "cur"

	videos := []source.Video{{ID: "v1"}, {ID: "v2"}}
	m2, _ := m.Update(channelResult{Ref: "cur", Videos: videos})
	if len(m2.Videos) != 2 {
		t.Errorf("Videos = %+v, want two committed videos", m2.Videos)
	}

	// A playlists-tab load commits containers instead.
	m3 := testModel(t)
	m3.ChannelRequestRef = "cur"
	containers := []source.PlaylistContainer{{ID: "PL1", Title: "Mix"}}
	m4, _ := m3.Update(channelResult{Ref: "cur", Playlists: containers})
	if len(m4.ChannelPlaylists) != 1 {
		t.Errorf("ChannelPlaylists = %+v, want one committed container", m4.ChannelPlaylists)
	}
}

func TestUpdateListingResultsCommit(t *testing.T) {
	// playlistResult commits the videos listing.
	m := testModel(t)
	m.PlaylistRequestRef = "pl"
	m2, _ := m.Update(playlistResult{Ref: "pl", Videos: []source.Video{{ID: "p1"}}})
	if len(m2.Videos) != 1 || m2.Videos[0].ID != "p1" {
		t.Errorf("playlistResult: Videos = %+v, want [p1]", m2.Videos)
	}

	// localResult commits the local directory rows.
	m3 := testModel(t)
	m3.LocalRequestRef = "lo"
	entries := []source.LocalEntry{{Name: "a.mp4", IsDir: false}}
	m4, _ := m3.Update(localResult{Ref: "lo", Entries: entries})
	if len(m4.LocalRows) != 1 || m4.LocalRows[0].Name != "a.mp4" {
		t.Errorf("localResult: LocalRows = %+v, want [a.mp4]", m4.LocalRows)
	}

	// exploreResult commits ExploreVideos.
	m5 := testModel(t)
	m5.ExploreRequestRef = "ex"
	m6, _ := m5.Update(exploreResult{Ref: "ex", Videos: []source.Video{{ID: "e1"}}})
	if len(m6.ExploreVideos) != 1 || m6.ExploreVideos[0].ID != "e1" {
		t.Errorf("exploreResult: ExploreVideos = %+v, want [e1]", m6.ExploreVideos)
	}
}

func TestUpdateErrorsSetStatus(t *testing.T) {
	m := testModel(t)
	m.AddRequestRef = "add"
	m2, _ := m.Update(addResult{Ref: "add", Err: errBoom})
	if m2.Status == nil || !strings.Contains(*m2.Status, "boom") {
		t.Errorf("addResult error: Status = %v, want a status mentioning boom", m2.Status)
	}

	m3 := testModel(t)
	m3.BookmarkRequestRef = "bm"
	m4, _ := m3.Update(bookmarkResult{Ref: "bm", Err: errBoom})
	if m4.Status == nil || !strings.Contains(*m4.Status, "boom") {
		t.Errorf("bookmarkResult error: Status = %v, want a status mentioning boom", m4.Status)
	}
}

// --- playback progress and result ---------------------------------------------

func TestUpdatePlayProgressFoldsStages(t *testing.T) {
	m := testModel(t)
	m.Playing = &Playing{Ref: "play-1"}

	m2, _ := m.Update(playProgress{Ref: "play-1", Stage: ProgressControl, Control: ControlReady})
	if m2.Playing == nil || m2.Playing.Control != ControlReady {
		t.Fatalf("control stage not folded: %+v", m2.Playing)
	}

	m3, _ := m2.Update(playProgress{Ref: "play-1", Stage: ProgressPosition, PositionMs: 5000, DurationMs: 60000})
	if m3.Playing.PositionMs == nil || *m3.Playing.PositionMs != 5000 {
		t.Errorf("PositionMs = %v, want 5000", m3.Playing.PositionMs)
	}
	if m3.Playing.DurationMs == nil || *m3.Playing.DurationMs != 60000 {
		t.Errorf("DurationMs = %v, want 60000", m3.Playing.DurationMs)
	}

	m4, _ := m3.Update(playProgress{Ref: "play-1", Stage: ProgressChapters, Chapters: 7})
	if m4.Playing.Chapters == nil || *m4.Playing.Chapters != 7 {
		t.Errorf("Chapters = %v, want 7", m4.Playing.Chapters)
	}

	m5, _ := m4.Update(playProgress{Ref: "play-1", Stage: ProgressPaused, Paused: true})
	if m5.Playing == nil || !m5.Playing.Paused {
		t.Errorf("Paused = %v, want true", m5.Playing.Paused)
	}
}

func TestUpdatePlayResultClearsPlaying(t *testing.T) {
	m := testModel(t)
	m.Playing = &Playing{Ref: "play-1"}

	m2, _ := m.Update(playResult{Ref: "play-1", Status: PlayCompleted})
	if m2.Playing != nil {
		t.Errorf("Playing = %+v, want nil after playResult", m2.Playing)
	}
}

func TestUpdateDropsStalePlayReports(t *testing.T) {
	m := testModel(t)
	m.Playing = &Playing{Ref: "play-new", Control: ControlPending}

	m2, _ := m.Update(playProgress{Ref: "play-old", Stage: ProgressPosition, PositionMs: 9999})
	if m2.Playing == nil || m2.Playing.PositionMs != nil {
		t.Errorf("stale progress committed: %+v", m2.Playing)
	}

	m3, _ := m2.Update(playResult{Ref: "play-old", Status: PlayStopped})
	if m3.Playing == nil || m3.Playing.Ref != "play-new" {
		t.Errorf("stale result committed: %+v", m3.Playing)
	}
}

func TestCanceledPlayIgnoresLateResult(t *testing.T) {
	// Cancel does not kill the work: it clears Playing so the abandoned
	// task's late reports fail the ref guard and fall through.
	m := testModel(t)
	m.Playing = &Playing{Ref: "play-1", Title: "Cancelled"}
	m = cancelPlay(m)
	if m.Playing != nil {
		t.Fatalf("cancelPlay left Playing = %+v", m.Playing)
	}

	m2, _ := m.Update(playResult{Ref: "play-1", Status: PlayCompleted})
	if m2.Playing != nil {
		t.Errorf("late playResult after cancel: Playing = %+v, want nil", m2.Playing)
	}

	m3, _ := m2.Update(playProgress{Ref: "play-1", Stage: ProgressPaused, Paused: true})
	if m3.Playing != nil {
		t.Errorf("late playProgress after cancel: Playing = %+v, want nil", m3.Playing)
	}
}

var errBoom = boomError("boom")

type boomError string

func (e boomError) Error() string { return string(e) }
