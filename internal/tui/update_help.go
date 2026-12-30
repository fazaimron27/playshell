package tui

import (
	tea "github.com/charmbracelet/bubbletea"
)

// This file is the keybinding help overlay, the Go mirror of playmark's
// Playmark.TUI.HelpActions.
//
// Like the queue and history modals it opens over a browse mode and restores
// it on close, but it is otherwise the simplest overlay in the TUI: it spawns
// no task, reads nothing but the mode it was opened from, and has no list to
// navigate. The content it displays is hand-authored in View's helpBody and
// kept in lockstep with the key handlers by hand — nothing here generates it.

// openHelp opens the help overlay, remembering the mode to restore on close
// (playmark's open_help/1). `?` is bound from every browse mode except help
// itself, so a second `?` closes rather than reopens.
func openHelp(m Model) (Model, tea.Cmd) {
	m.HelpReturn = m.Mode
	m.Mode = ModeHelp
	return m, nil
}

// helpOpenMode reports whether `?` opens the help overlay over this mode:
// the keybinding help opens from any browse mode — the base lists, a videos
// listing, the channel-playlist containers, Search results, and Explore —
// mirroring playmark's allow-list. Text fields, fetch/load states, and the
// resume prompt keep their own keys.
func helpOpenMode(mode Mode) bool {
	switch mode {
	case ModeList, ModeVideos, ModeChannelPlaylists, ModeSearchResults, ModeExplore:
		return true
	}
	return false
}

// handleHelpKey: `q` quits; `?` and Esc close the overlay back to where it was
// opened. Every other key is a no-op — the overlay is purely informational
// (playmark's handle_help_key/2).
func handleHelpKey(m Model, msg tea.KeyMsg) (Model, tea.Cmd) {
	switch msg.Type {
	case tea.KeyEsc:
		return closeHelp(m), nil
	case tea.KeyRunes:
		switch string(msg.Runes) {
		case "q":
			return m, tea.Quit
		case "?":
			return closeHelp(m), nil
		}
	}
	return m, nil
}

// closeHelp restores the mode the overlay was opened from.
func closeHelp(m Model) Model {
	m.Mode = modeOrList(m.HelpReturn)
	m.HelpReturn = ""
	return m
}
