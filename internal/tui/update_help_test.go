package tui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

// This file covers the help overlay: a static informational screen opened
// with `?` from any browse mode, spawning no task and reading no list state.
// Esc or `?` restores the mode it was opened from; `q` quits.

func TestHelpOpensAndClosesWithQuestionMark(t *testing.T) {
	m := browseModel(t, smokeDeps())
	m, cmd := m.Update(key("?"))
	if m.Mode != ModeHelp {
		t.Fatalf("Mode after ? = %v, want ModeHelp", m.Mode)
	}
	if m.HelpReturn != ModeList {
		t.Errorf("HelpReturn = %v, want ModeList", m.HelpReturn)
	}
	if cmd != nil {
		t.Error("opening help returned a cmd; the overlay spawns no task")
	}

	m, cmd = m.Update(key("?"))
	if m.Mode != ModeList {
		t.Errorf("Mode after second ? = %v, want restored ModeList", m.Mode)
	}
	if cmd != nil {
		t.Error("closing help returned a cmd")
	}
}

func TestHelpEscRestoresPriorMode(t *testing.T) {
	for _, mode := range []Mode{ModeList, ModeVideos, ModeSearchResults, ModeExplore, ModeChannelPlaylists} {
		t.Run(string(mode), func(t *testing.T) {
			m := browseModel(t, smokeDeps())
			m.Mode = mode
			m, _ = m.Update(key("?"))
			if m.Mode != ModeHelp || m.HelpReturn != mode {
				t.Fatalf("after ?: mode=%v helpReturn=%v, want help over %v", m.Mode, m.HelpReturn, mode)
			}
			m, _ = m.Update(tea.KeyMsg{Type: tea.KeyEsc})
			if m.Mode != mode {
				t.Errorf("Mode after Esc = %v, want %v", m.Mode, mode)
			}
		})
	}
}

func TestHelpQQuits(t *testing.T) {
	m := browseModel(t, smokeDeps())
	m, _ = m.Update(key("?"))
	_, cmd := m.Update(key("q"))
	if cmd == nil {
		t.Fatal("q in help returned nil, want tea.Quit")
	}
	if msg := cmd(); msg != tea.Quit() {
		t.Errorf("q in help produced %v, want tea.Quit", msg)
	}
}

func TestHelpOtherKeysAreNoop(t *testing.T) {
	m := browseModel(t, smokeDeps())
	m, _ = m.Update(key("?"))
	m2, cmd := m.Update(key("x"))
	if m2.Mode != ModeHelp || m2.HelpReturn != ModeList {
		t.Errorf("x in help: mode=%v helpReturn=%v, want unchanged", m2.Mode, m2.HelpReturn)
	}
	if cmd != nil {
		t.Error("x in help returned a cmd")
	}
}

func TestHelpIgnoresOverlayOpeners(t *testing.T) {
	// Help accepts only q, ?, and Esc: S/E/Q/H must not leave help to open
	// another overlay (playmark's HelpActions.handle_help_key/2).
	for _, k := range []string{"S", "E", "Q", "H"} {
		m := browseModel(t, smokeDeps())
		m, _ = m.Update(key("?"))
		m2, cmd := m.Update(key(k))
		if m2.Mode != ModeHelp || m2.HelpReturn != ModeList {
			t.Errorf("%s in help: mode=%v helpReturn=%v, want ModeHelp over ModeList", k, m2.Mode, m2.HelpReturn)
		}
		if cmd != nil {
			t.Errorf("%s in help returned a cmd, want nil", k)
		}
	}
}

func TestQuestionMarkInTextModesEditsTheText(t *testing.T) {
	// ? in the add field must type a question mark, not open help.
	m := browseModel(t, smokeDeps())
	m, _ = m.Update(key("a"))
	m.Input = "what"
	m.InputCursor = len([]rune(m.Input))
	m, _ = m.Update(key("?"))
	if m.Mode != ModeInput {
		t.Errorf("Mode = %v, want ModeInput", m.Mode)
	}
	if m.Input != "what?" {
		t.Errorf("Input = %q, want %q", m.Input, "what?")
	}
}

func TestHelpBodyListsKeybindings(t *testing.T) {
	m := browseModel(t, smokeDeps())
	m, _ = m.Update(key("?"))
	out := View(m)
	for _, want := range []string{"Help", "a: add", "Q: queue", "H: history", "?: this help"} {
		if !strings.Contains(out, want) {
			t.Errorf("help view missing %q:\n%s", want, out)
		}
	}
}

func TestQuestionMarkOpensOnlyFromBrowseModes(t *testing.T) {
	// The allow-list mirrors playmark's: ? opens help from browse lists, not
	// from a text field, a fetch state, or the resume prompt.
	for _, mode := range []Mode{ModeList, ModeVideos, ModeChannelPlaylists, ModeSearchResults, ModeExplore} {
		m := browseModel(t, smokeDeps())
		m.Mode = mode
		m, _ = m.Update(key("?"))
		if m.Mode != ModeHelp {
			t.Errorf("mode %v: after ? mode=%v, want ModeHelp", mode, m.Mode)
		}
	}
	for _, mode := range []Mode{ModeSearchInput, ModeFetching, ModeResume, ModeChannelPlaylistsFilter, ModeHistory, ModeQueueManage} {
		m := browseModel(t, smokeDeps())
		m.Mode = mode
		m, _ = m.Update(key("?"))
		if m.Mode == ModeHelp {
			t.Errorf("mode %v: ? opened help, want it left to the mode's handler", mode)
		}
	}
}
