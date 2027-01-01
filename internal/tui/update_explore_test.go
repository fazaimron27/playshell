package tui

import (
	"errors"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/fazaimron27/playshell/internal/source"
	"github.com/fazaimron27/playshell/internal/store"
)

// --- explore overlay tests -------------------------------------------------------

func TestExploreOpensOverVideosAndEscRestores(t *testing.T) {
	videos := []source.Video{
		{ID: "e1", Title: "Rec One", URL: "https://youtu.be/1"},
		{ID: "e2", Title: "Rec Two", URL: "https://youtu.be/2"},
	}
	m := browseModel(t, smokeDeps())
	m.Deps.Explore = fakeExploreSource{videos: videos}
	// Open over a videos listing.
	m.Mode = ModeVideos

	m, cmd := m.Update(key("E"))
	if m.Mode != ModeExploreLoading {
		t.Fatalf("mode after E = %q, want %q", m.Mode, ModeExploreLoading)
	}
	if m.ExploreReturn != ModeVideos {
		t.Errorf("ExploreReturn = %q, want %q", m.ExploreReturn, ModeVideos)
	}
	if cmd == nil {
		t.Fatal("E should spawn the explore fetch")
	}
	msg := runCmd(t, cmd)
	m, _ = m.Update(msg)
	if m.Mode != ModeExplore {
		t.Fatalf("mode after commit = %q, want %q", m.Mode, ModeExplore)
	}
	if len(m.ExploreVideos) != 2 {
		t.Errorf("ExploreVideos = %d rows, want 2", len(m.ExploreVideos))
	}

	// Esc restores the underlying page.
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if m.Mode != ModeVideos {
		t.Errorf("mode after Esc = %q, want %q", m.Mode, ModeVideos)
	}
}

func TestExploreCommitFailureReturnsToReturnMode(t *testing.T) {
	m := browseModel(t, smokeDeps())
	m.Deps.Explore = fakeExploreSource{err: errors.New("network down")}

	m, cmd := m.Update(key("E"))
	msg := runCmd(t, cmd)
	m, _ = m.Update(msg)
	// A failure returns to ExploreReturn — there is nothing to correct.
	if m.Mode != ModeList {
		t.Errorf("mode after failure = %q, want %q (ExploreReturn)", m.Mode, ModeList)
	}
	if m.Status == nil {
		t.Error("failure should report a status")
	}
}

func TestExploreCancelDropsRef(t *testing.T) {
	videos := []source.Video{{Title: "Late", URL: "https://youtu.be/l"}}
	m := browseModel(t, smokeDeps())
	m.Deps.Explore = fakeExploreSource{videos: videos}

	m, _ = m.Update(key("E"))
	if m.ExploreRequestRef == "" {
		t.Fatal("ref never stamped during loading")
	}
	ref := m.ExploreRequestRef

	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if m.ExploreRequestRef != "" {
		t.Errorf("ref still set after Esc: %q", m.ExploreRequestRef)
	}
	if m.Mode != ModeList {
		t.Errorf("mode after cancel = %q, want %q", m.Mode, ModeList)
	}

	// The abandoned task's late result fails the stale-ref guard.
	m, _ = m.Update(exploreResult{Ref: ref, Videos: videos})
	if len(m.ExploreVideos) != 0 {
		t.Errorf("late explore result committed: %+v", m.ExploreVideos)
	}
}

func TestExploreStaleResultDropped(t *testing.T) {
	m := browseModel(t, smokeDeps())
	m.Deps.Explore = fakeExploreSource{videos: []source.Video{{Title: "Only", URL: "https://youtu.be/o"}}}

	m, cmd := m.Update(key("E"))
	first := runCmd(t, cmd).(exploreResult)
	m, _ = m.Update(first)

	// Reopen from the browse mode: a fresh E starts a new fetch (a fresh ref).
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	m, cmd2 := m.Update(key("E"))
	if cmd2 == nil {
		t.Fatal("E should re-fetch")
	}
	second := runCmd(t, cmd2).(exploreResult)
	if first.Ref == second.Ref {
		t.Fatal("both fetches stamped the same ref")
	}
	m, _ = m.Update(second)
	before := m
	m, _ = m.Update(first) // stale: ref no longer matches
	if len(m.ExploreVideos) != len(before.ExploreVideos) || m.Mode != before.Mode {
		t.Error("stale exploreResult committed over the current page")
	}
}

func TestExploreRowActions(t *testing.T) {
	videos := []source.Video{
		{ID: "e1", Title: "Rec One", URL: "https://youtu.be/1"},
		{ID: "e2", Title: "Rec Two", URL: "https://youtu.be/2"},
	}
	m := browseModel(t, smokeDeps())
	m.Deps.Explore = fakeExploreSource{videos: videos}

	m, cmd := m.Update(key("E"))
	m, _ = m.Update(runCmd(t, cmd))

	// j moves the cursor; Enter plays.
	m, _ = m.Update(key("j"))
	if m.ExploreSelected != 1 {
		t.Errorf("ExploreSelected after j = %d, want 1", m.ExploreSelected)
	}
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.Mode != ModePlaying {
		t.Fatalf("Enter in explore = mode %q, want %q", m.Mode, ModePlaying)
	}
	if m.Playing == nil || m.Playing.Title != "Rec Two" {
		t.Errorf("Playing = %+v, want the selected row", m.Playing)
	}
	if m.Playing.ReturnMode != ModeExplore {
		t.Errorf("Playing.ReturnMode = %q, want %q", m.Playing.ReturnMode, ModeExplore)
	}
}

func TestExploreBookmarkAndEnqueue(t *testing.T) {
	videos := []source.Video{
		{ID: "e1", Title: "Rec One", URL: "https://youtu.be/1"},
	}
	m := browseModel(t, smokeDeps())
	m.Deps.Explore = fakeExploreSource{videos: videos}
	bm := &recordingBookmarkStore{listed: []store.Bookmark{}}
	m.Deps.Bookmarks = bm

	m, cmd := m.Update(key("E"))
	m, _ = m.Update(runCmd(t, cmd))

	m, cmd = m.Update(key("b"))
	if cmd == nil {
		t.Fatal("b should spawn the bookmark")
	}
	msg := runCmd(t, cmd)
	if _, ok := msg.(bookmarkResult); !ok {
		t.Errorf("bookmark message = %T, want bookmarkResult", msg)
	}
	m, _ = m.Update(msg)
	if len(bm.added) != 1 {
		t.Errorf("adds = %+v, want one add after bookmarking an explore row", bm.added)
	}

	m, _ = m.Update(key("n"))
	if len(m.Queue) != 1 {
		t.Errorf("Queue = %d, want 1 after enqueue-next", len(m.Queue))
	}
}

func TestExploreEmptyPageStatus(t *testing.T) {
	m := browseModel(t, smokeDeps())
	m.Deps.Explore = fakeExploreSource{videos: nil}

	m, cmd := m.Update(key("E"))
	m, _ = m.Update(runCmd(t, cmd))
	if m.Mode != ModeExplore {
		t.Fatalf("mode = %q, want %q", m.Mode, ModeExplore)
	}
	if m.Status == nil || *m.Status != "No recommendations found" {
		t.Errorf("status = %v, want %q", m.Status, "No recommendations found")
	}
}

func TestExploreEDoesNotStealKeysInTextModes(t *testing.T) {
	// E in the add-input field must edit the text, not open the overlay.
	m := browseModel(t, smokeDeps())
	m.Mode = ModeInput
	m.Input = "BE"
	m.InputCursor = len([]rune(m.Input))
	m, _ = m.Update(key("E"))
	if m.Mode != ModeInput {
		t.Errorf("mode after E in input = %q, want %q", m.Mode, ModeInput)
	}
	if m.Input != "BEE" {
		t.Errorf("Input = %q, want %q", m.Input, "BEE")
	}

	// E in the filter field edits the filter term.
	m = browseModel(t, smokeDeps())
	m.Mode = ModeFilter
	m.FilterReturn = ModeList
	m.Input = "ch"
	m.InputCursor = len([]rune(m.Input))
	m, _ = m.Update(key("E"))
	if m.Mode != ModeFilter {
		t.Errorf("mode after E in filter = %q, want %q", m.Mode, ModeFilter)
	}
	if m.Input != "chE" {
		t.Errorf("Input = %q, want %q", m.Input, "chE")
	}
}

func TestExploreEscResetsCursor(t *testing.T) {
	videos := []source.Video{
		{ID: "e1", Title: "One", URL: "https://youtu.be/1"},
		{ID: "e2", Title: "Two", URL: "https://youtu.be/2"},
	}
	m := browseModel(t, smokeDeps())
	m.Deps.Explore = fakeExploreSource{videos: videos}

	m, cmd := m.Update(key("E"))
	m, _ = m.Update(runCmd(t, cmd))
	m, _ = m.Update(key("j")) // scroll down
	if m.ExploreSelected != 1 {
		t.Fatalf("ExploreSelected = %d, want 1 after j", m.ExploreSelected)
	}

	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if m.ExploreSelected != 0 {
		t.Errorf("ExploreSelected after Esc = %d, want 0 (reset for reopen)", m.ExploreSelected)
	}
}

func TestExploreAndSearchDoNotOpenOverEachOther(t *testing.T) {
	// playmark's tui.ex only allows E and S from :list, :videos, and
	// :channel_playlists. Explore over Search results would otherwise stack
	// two transient overlays and lose the search page on the way back.
	m := browseModel(t, smokeDeps())
	m.Deps.Search = fakeSearchSource{}
	m.Deps.Explore = fakeExploreSource{}
	m, _ = m.Update(key("S"))
	m, _ = m.Update(key("x"))
	m, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m, _ = m.Update(runCmd(t, cmd))
	if m.Mode != ModeSearchResults {
		t.Fatalf("setup: mode = %q, want %q", m.Mode, ModeSearchResults)
	}

	m2, cmd2 := m.Update(key("E"))
	if m2.Mode != ModeSearchResults {
		t.Errorf("E in search results: mode = %q, want %q (Explore must not open over Search)", m2.Mode, ModeSearchResults)
	}
	if cmd2 != nil {
		t.Errorf("E in search results returned a cmd; the guard should be a no-op")
	}

	// Explore results likewise refuse S: the search opener is on the same
	// browse-only allow-list.
	e := browseModel(t, smokeDeps())
	e.Deps.Explore = fakeExploreSource{videos: []source.Video{{ID: "e1", Title: "One", URL: "https://youtu.be/1"}}}
	e, cmd = e.Update(key("E"))
	e, _ = e.Update(runCmd(t, cmd))
	if e.Mode != ModeExplore {
		t.Fatalf("setup: mode = %q, want %q", e.Mode, ModeExplore)
	}
	e2, _ := e.Update(key("S"))
	if e2.Mode != ModeExplore {
		t.Errorf("S in explore: mode = %q, want %q (Search must not open over Explore)", e2.Mode, ModeExplore)
	}
}
