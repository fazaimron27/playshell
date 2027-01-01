package tui

import (
	"testing"
)

// TestQueueHistoryDoNotStealKeysInTextModes: Q/H in the add field and the
// three filter fields must edit the text, not open the queue/history overlay.
func TestQueueHistoryDoNotStealKeysInTextModes(t *testing.T) {
	textModes := []struct {
		name string
		mode Mode
	}{
		{"input", ModeInput},
		{"filter", ModeFilter},
		{"search filter", ModeSearchFilter},
		{"channel playlists filter", ModeChannelPlaylistsFilter},
	}
	for _, tm := range textModes {
		for _, k := range []string{"Q", "H"} {
			t.Run(tm.name+"/"+k, func(t *testing.T) {
				m := browseModel(t, smokeDeps())
				m.Mode = tm.mode
				m.FilterReturn = ModeList
				m.Input = "ab"
				m.InputCursor = len([]rune(m.Input))
				m2, _ := m.Update(key(k))
				if m2.Mode != tm.mode {
					t.Errorf("mode after %s = %q, want %q", k, m2.Mode, tm.mode)
				}
				if m2.Input != "ab"+k {
					t.Errorf("Input = %q, want %q", m2.Input, "ab"+k)
				}
			})
		}
	}
}

// TestQueueHistoryNoopInLoadingModes: Q/H must not open from any loading or
// fetching state (they are not in playmark's allow-list).
func TestQueueHistoryNoopInLoadingModes(t *testing.T) {
	modes := []Mode{
		ModeLoading,
		ModeFetching,
		ModeChannelPlaylistsLoading,
		ModeExploreLoading,
		ModeSearchLoading,
	}
	for _, mode := range modes {
		for _, k := range []string{"Q", "H"} {
			t.Run(string(mode)+"/"+k, func(t *testing.T) {
				m := browseModel(t, smokeDeps())
				m.Mode = mode
				m2, cmd := m.Update(key(k))
				if m2.Mode != mode {
					t.Errorf("mode after %s = %q, want %q", k, m2.Mode, mode)
				}
				if cmd != nil {
					t.Errorf("cmd after %s = %v, want nil", k, cmd != nil)
				}
			})
		}
	}
}

// TestQueueHistoryOpenFromAllowedModes: Q/H still open from the five browse
// modes playmark allows.
func TestQueueHistoryOpenFromAllowedModes(t *testing.T) {
	modes := []Mode{ModeList, ModeVideos, ModeChannelPlaylists, ModeSearchResults, ModeExplore}
	for _, mode := range modes {
		for _, k := range []string{"Q", "H"} {
			t.Run(string(mode)+"/"+k, func(t *testing.T) {
				m := browseModel(t, smokeDeps())
				m.Mode = mode
				m2, _ := m.Update(key(k))
				want := ModeQueueManage
				if k == "H" {
					want = ModeHistory
				}
				if m2.Mode != want {
					t.Errorf("mode after %s from %q = %q, want %q", k, mode, m2.Mode, want)
				}
			})
		}
	}
}
