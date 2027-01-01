package tui

import (
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/fazaimron27/playshell/internal/source"
	"github.com/fazaimron27/playshell/internal/store"
)

// --- search overlay tests -------------------------------------------------------

// runSearchFlow drives the full search flow: S, type the query, Enter, run the
// spawn, commit the result. Returns the model in search results and the
// committed message.
func runSearchFlow(t *testing.T, videos []source.Video, query string) (Model, searchResult) {
	t.Helper()
	m := browseModel(t, smokeDeps())
	m.Deps.Search = fakeSearchSource{videos: videos}

	m, _ = m.Update(key("S"))
	for _, r := range query {
		m, _ = m.Update(key(string(r)))
	}
	m, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if cmd == nil {
		t.Fatal("Enter should spawn the search")
	}
	msg := runCmd(t, cmd)
	res, ok := msg.(searchResult)
	if !ok {
		t.Fatalf("committed message = %T, want searchResult", msg)
	}
	m, _ = m.Update(msg)
	return m, res
}

func TestSearchSOpensInput(t *testing.T) {
	m := browseModel(t, smokeDeps())

	m, _ = m.Update(key("S"))
	if m.Mode != ModeSearchInput {
		t.Fatalf("mode after S = %q, want %q", m.Mode, ModeSearchInput)
	}
	if m.SearchReturn != ModeList {
		t.Errorf("SearchReturn = %q, want %q (the mode S was pressed from)", m.SearchReturn, ModeList)
	}
}

func TestSearchOpensOverAnyBrowseMode(t *testing.T) {
	m := browseModel(t, smokeDeps())
	m.Mode = ModeVideos
	m, _ = m.Update(key("S"))
	if m.Mode != ModeSearchInput {
		t.Fatalf("mode = %q, want %q", m.Mode, ModeSearchInput)
	}
	if m.SearchReturn != ModeVideos {
		t.Errorf("SearchReturn = %q, want %q", m.SearchReturn, ModeVideos)
	}
}

func TestSearchTypingAndEnterSpawnsAndCommits(t *testing.T) {
	videos := []source.Video{
		{ID: "v1", Title: "Result One", URL: "https://youtu.be/1"},
		{ID: "v2", Title: "Result Two", URL: "https://youtu.be/2"},
	}
	m, res := runSearchFlow(t, videos, "go")

	if res.Err != nil {
		t.Fatalf("search failed: %v", res.Err)
	}
	if m.Mode != ModeSearchResults {
		t.Fatalf("mode after commit = %q, want %q", m.Mode, ModeSearchResults)
	}
	if len(m.SearchVideos) != 2 {
		t.Errorf("SearchVideos = %d rows, want 2", len(m.SearchVideos))
	}
	if m.SearchSelected != 0 {
		t.Errorf("SearchSelected = %d, want 0", m.SearchSelected)
	}
	if m.SearchFilter != "" {
		t.Errorf("SearchFilter = %q, want cleared", m.SearchFilter)
	}
	if m.SearchRequestRef != "" {
		t.Errorf("SearchRequestRef = %q after commit, want cleared", m.SearchRequestRef)
	}
}

func TestSearchEmptyQueryStaysInInput(t *testing.T) {
	m := browseModel(t, smokeDeps())
	m, _ = m.Update(key("S"))
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.Mode != ModeSearchInput {
		t.Fatalf("empty query = mode %q, want %q", m.Mode, ModeSearchInput)
	}
	if m.Status == nil {
		t.Error("empty query should report a status hint")
	}
}

func TestSearchCancelDropsTask(t *testing.T) {
	videos := []source.Video{{Title: "R", URL: "https://youtu.be/r"}}
	m := browseModel(t, smokeDeps())
	m.Deps.Search = fakeSearchSource{videos: videos}

	m, _ = m.Update(key("S"))
	m, _ = m.Update(key("q"))
	m, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if cmd == nil {
		t.Fatal("non-empty query should spawn a search")
	}
	ref := m.SearchRequestRef

	// Esc during loading cancels: ref invalidated, overlay restored.
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if m.SearchRequestRef != "" {
		t.Errorf("SearchRequestRef = %q after Esc, want cleared", m.SearchRequestRef)
	}
	if m.Mode != ModeList {
		t.Errorf("mode after cancel = %q, want %q", m.Mode, ModeList)
	}

	// The abandoned task's late result fails the stale-ref guard.
	m, _ = m.Update(searchResult{Ref: ref, Videos: videos})
	if len(m.SearchVideos) != 0 {
		t.Errorf("late search result committed: %+v", m.SearchVideos)
	}
	if m.Mode != ModeList {
		t.Errorf("mode after late result = %q, want %q (stale-ref drop)", m.Mode, ModeList)
	}
}

func TestSearchStaleResultDropped(t *testing.T) {
	// Two searches in sequence: the second's ref supersedes the first's.
	m := browseModel(t, smokeDeps())
	m.Deps.Search = fakeSearchSource{videos: []source.Video{{Title: "Second", URL: "https://youtu.be/s"}}}

	m, _ = m.Update(key("S"))
	m, _ = m.Update(key("a"))
	m, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	first := runCmd(t, cmd).(searchResult)
	m, _ = m.Update(first)

	// S loops back to a fresh input without leaving the overlay.
	m, cmd2 := m.Update(key("S"))
	if cmd2 != nil {
		t.Errorf("S in results spawned a cmd: %v", cmd2)
	}
	if m.Mode != ModeSearchInput {
		t.Fatalf("S in results = %q, want %q", m.Mode, ModeSearchInput)
	}
	m, _ = m.Update(key("b"))
	m, cmd3 := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if cmd3 == nil {
		t.Fatal("second search should spawn")
	}
	second := runCmd(t, cmd3).(searchResult)

	// The first request's late result must not commit over the second's.
	if first.Ref == second.Ref {
		t.Fatal("both searches stamped the same ref")
	}
	m, _ = m.Update(second)
	before := m
	m, _ = m.Update(first) // stale: ref no longer matches
	if len(m.SearchVideos) != len(before.SearchVideos) || m.Mode != before.Mode {
		t.Errorf("stale searchResult committed over the current page")
	}
}

func TestSearchFilterNarrows(t *testing.T) {
	videos := []source.Video{
		{Title: "Alpha One", URL: "https://youtu.be/a"},
		{Title: "Beta Two", URL: "https://youtu.be/b"},
		{Title: "Alpha Three", URL: "https://youtu.be/c"},
	}
	m, _ := runSearchFlow(t, videos, "a")
	if len(visibleSearch(m)) != 3 {
		t.Fatalf("visible before filter = %d, want 3", len(visibleSearch(m)))
	}

	m, _ = m.Update(key("/"))
	if m.Mode != ModeSearchFilter {
		t.Fatalf("mode after / = %q, want %q", m.Mode, ModeSearchFilter)
	}
	m, _ = m.Update(key("b"))
	if len(visibleSearch(m)) != 1 {
		t.Errorf("visible after filter 'b' = %d, want 1", len(visibleSearch(m)))
	}
	if m.SearchSelected != 0 {
		t.Errorf("SearchSelected = %d after narrowing, want 0", m.SearchSelected)
	}
	// Enter closes the filter field, keeping the term.
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.Mode != ModeSearchResults {
		t.Errorf("mode after filter Enter = %q, want %q", m.Mode, ModeSearchResults)
	}
	if m.SearchFilter != "b" {
		t.Errorf("SearchFilter = %q, want kept", m.SearchFilter)
	}
	// Esc from results with a filter clears the filter first (stays in
	// results); a second Esc closes the overlay.
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if m.SearchFilter != "" || m.SearchSelected != 0 {
		t.Errorf("Esc should clear filter: filter=%q selected=%d", m.SearchFilter, m.SearchSelected)
	}
	if m.Mode != ModeSearchResults {
		t.Errorf("mode after first Esc = %q, want %q (filter cleared, still browsing)", m.Mode, ModeSearchResults)
	}
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if m.Mode != ModeList {
		t.Errorf("mode after second Esc = %q, want %q (overlay closed)", m.Mode, ModeList)
	}
}

func TestSearchEscFromLoadingInvalidatesRef(t *testing.T) {
	m := browseModel(t, smokeDeps())
	m.Deps.Search = fakeSearchSource{videos: []source.Video{{Title: "X", URL: "https://youtu.be/x"}}}

	m, _ = m.Update(key("S"))
	m, _ = m.Update(key("x"))
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.Mode != ModeSearchLoading {
		t.Fatalf("mode = %q, want %q", m.Mode, ModeSearchLoading)
	}
	if m.SearchRequestRef == "" {
		t.Fatal("ref never stamped during loading")
	}

	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if m.SearchRequestRef != "" {
		t.Errorf("ref still set after Esc: %q", m.SearchRequestRef)
	}
	if m.Mode != ModeList {
		t.Errorf("mode after Esc = %q, want %q", m.Mode, ModeList)
	}
}

func TestSearchRowActions(t *testing.T) {
	videos := []source.Video{
		{ID: "s1", Title: "Alpha", URL: "https://youtu.be/a", Author: strPtr("Chan")},
		{ID: "s2", Title: "Beta", URL: "https://youtu.be/b"},
	}
	m, _ := runSearchFlow(t, videos, "a")

	// j moves the cursor.
	m, _ = m.Update(key("j"))
	if m.SearchSelected != 1 {
		t.Errorf("SearchSelected after j = %d, want 1", m.SearchSelected)
	}
	// Enter plays the selected row.
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.Mode != ModePlaying {
		t.Fatalf("Enter in results = mode %q, want %q", m.Mode, ModePlaying)
	}
	if m.Playing == nil || m.Playing.Title != "Beta" {
		t.Errorf("Playing = %+v, want the selected row", m.Playing)
	}
	if m.Playing.ReturnMode != ModeSearchResults {
		t.Errorf("Playing.ReturnMode = %q, want %q", m.Playing.ReturnMode, ModeSearchResults)
	}
}

func TestSearchBookmarkAndEnqueue(t *testing.T) {
	videos := []source.Video{
		{ID: "s1", Title: "Alpha", URL: "https://youtu.be/a"},
	}
	m := browseModel(t, smokeDeps())
	m.Deps.Search = fakeSearchSource{videos: videos}
	bm := &recordingBookmarkStore{listed: []store.Bookmark{}}
	m.Deps.Bookmarks = bm

	m, _ = m.Update(key("S"))
	m, _ = m.Update(key("a"))
	m, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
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
		t.Errorf("adds = %+v, want one add after bookmarking a search result", bm.added)
	}

	m, _ = m.Update(key("e"))
	if len(m.Queue) != 1 {
		t.Errorf("Queue = %d, want 1 after enqueue", len(m.Queue))
	}
	if m.Queue[0].Title != "Alpha" {
		t.Errorf("queued title = %q, want %q", m.Queue[0].Title, "Alpha")
	}
}

func TestSearchSDoesNotStealKeysInTextModes(t *testing.T) {
	// S in the add-input field must edit the text, not open the overlay.
	m := browseModel(t, smokeDeps())
	m.Mode = ModeInput
	m.Input = "AS"
	m.InputCursor = len([]rune(m.Input))
	m, _ = m.Update(key("S"))
	if m.Mode != ModeInput {
		t.Errorf("mode after S in input = %q, want %q", m.Mode, ModeInput)
	}
	if m.Input != "ASS" {
		t.Errorf("Input = %q, want %q", m.Input, "ASS")
	}

	// S in the filter field edits the filter term.
	m = browseModel(t, smokeDeps())
	m.Mode = ModeFilter
	m.FilterReturn = ModeList
	m.Input = "al"
	m.InputCursor = len([]rune(m.Input))
	m, _ = m.Update(key("S"))
	if m.Mode != ModeFilter {
		t.Errorf("mode after S in filter = %q, want %q", m.Mode, ModeFilter)
	}
	if m.Input != "alS" {
		t.Errorf("Input = %q, want %q", m.Input, "alS")
	}

	// S in a confirm prompt cancels the confirm, not the overlay.
	m = browseModel(t, smokeDeps())
	m.Confirm = &Confirm{Action: "delete_selected", Prompt: "Delete?"}
	m.ConfirmReturn = ModeList
	m.Mode = ModeConfirm
	m, _ = m.Update(key("S"))
	if m.Mode != ModeList {
		t.Errorf("mode after S in confirm = %q, want %q (cancel)", m.Mode, ModeList)
	}
}
