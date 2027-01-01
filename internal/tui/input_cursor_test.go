package tui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/fazaimron27/playshell/internal/source"
)

// TestInputCursorEditing covers the shared text-field editor: insert at the
// cursor, left/right/home/end movement, delete and backspace at the cursor —
// the key set ExRatatui's TextInput supports in playmark.
func TestInputCursorEditing(t *testing.T) {
	m := browseModel(t, smokeDeps())
	m, _ = m.Update(key("a")) // opens the add field, cursor at 0
	m = pressRunes(t, m, "ac")
	// Move left and insert between a and c.
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyLeft})
	m = pressRunes(t, m, "b")
	if m.Input != "abc" {
		t.Fatalf("Input = %q, want abc after insert at cursor", m.Input)
	}
	// Home then delete removes the first rune.
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyHome})
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyDelete})
	if m.Input != "bc" {
		t.Fatalf("Input = %q, want bc after Home+Delete", m.Input)
	}
	// End then backspace removes the last rune.
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnd})
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyBackspace})
	if m.Input != "b" {
		t.Fatalf("Input = %q, want b after End+Backspace", m.Input)
	}
	// Right at the end is a no-op.
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRight})
	if m.InputCursor != 1 {
		t.Errorf("InputCursor = %d, want 1 (clamped at end)", m.InputCursor)
	}
}

// TestInputCursorReachesFilterField: the same editor backs the filter field,
// and the live term follows the edit.
func TestInputCursorReachesFilterField(t *testing.T) {
	m := browseModel(t, smokeDeps())
	m.View = ViewBookmarks
	m, _ = m.Update(key("/"))
	m = pressRunes(t, m, "go")
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyLeft})
	m = pressRunes(t, m, "x")
	if m.Input != "gxo" || m.Filter != "gxo" {
		t.Errorf("Input=%q Filter=%q, want gxo", m.Input, m.Filter)
	}
}

// TestViewResumePromptKeepsPageBehind: the page that staged a resume prompt
// stays in the body and header (playmark re-dispatches on display_mode).
func TestViewResumePromptKeepsPageBehind(t *testing.T) {
	m := Model{
		Mode:   ModeResume,
		View:   ViewBookmarks,
		Width:  80,
		Resume: &source.Video{Title: "Old Watch"},
		PendingResume: &pendingResume{
			Item:        playItem{Title: "Old Watch", URL: "https://youtu.be/x"},
			DisplayMode: ModeSearchResults,
		},
		SearchQuery: "query",
		SearchVideos: []source.Video{
			{ID: "s1", Title: "Visible Result", URL: "https://youtu.be/s1"},
		},
	}
	out := View(m)
	if !strings.Contains(out, "playshell — Search") {
		t.Errorf("header missing Search section behind resume prompt:\n%s", out)
	}
	if !strings.Contains(out, "Visible Result") {
		t.Errorf("body missing the search results behind the resume prompt:\n%s", out)
	}
}

// TestViewPlayingHeaderFromSearch: preparation launched from Search names
// Search in the header (playmark's section/1 :playing clauses).
func TestViewPlayingHeaderFromSearch(t *testing.T) {
	m := Model{
		Mode:    ModePlaying,
		View:    ViewBookmarks,
		Width:   80,
		Playing: &Playing{Title: "A video", ReturnMode: ModeSearchResults},
	}
	out := View(m)
	if !strings.Contains(out, "playshell — Search") {
		t.Errorf("header missing Search during preparation from search:\n%s", out)
	}
}

// TestViewFetchingShowsParagraph: ModeFetching renders the fetching paragraph
// in the input-row slot (playmark's input_widget/1 :fetching clause).
func TestViewFetchingShowsParagraph(t *testing.T) {
	m := Model{Mode: ModeFetching, View: ViewBookmarks, Width: 80}
	out := View(m)
	if !strings.Contains(out, "Fetching metadata… (Esc to cancel)") {
		t.Errorf("fetching paragraph missing:\n%s", out)
	}
}

// TestChannelPlaylistsCancelDropsLateResult: Esc during the playlists load
// clears both refs, so a late playlists result is dropped instead of
// committing after the cancel (playmark guards mode + request ref).
func TestChannelPlaylistsCancelDropsLateResult(t *testing.T) {
	m := videosModel(t)
	m.Deps.Channel = &recordingChannel{playlists: []source.PlaylistContainer{{ID: "PL1", Title: "Mix", URL: "https://youtube.com/playlist?list=PL1"}}}

	m, cmd := m.Update(key("p"))
	if m.Mode != ModeChannelPlaylistsLoading {
		t.Fatalf("mode after p = %q, want %q", m.Mode, ModeChannelPlaylistsLoading)
	}
	msg := runCmd(t, cmd).(channelResult)

	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if m.Mode != ModeVideos {
		t.Fatalf("mode after Esc = %q, want %q", m.Mode, ModeVideos)
	}
	m, _ = m.Update(msg)
	if len(m.ChannelPlaylists) != 0 {
		t.Errorf("late playlists result committed after cancel: %+v", m.ChannelPlaylists)
	}
}
