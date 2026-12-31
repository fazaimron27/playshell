package tui

import (
	"context"
	"errors"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/fazaimron27/playshell/internal/source"
	"github.com/fazaimron27/playshell/internal/store"
)

// This file covers the add overlay — the two ways a row enters the DB. Which
// context an add targets is decided by the view it was opened from; the four
// success clauses are a terminal commit (view, mode, selected:0). Bookmarking
// a video row leaves the list usable and only reports.

// --- add dispatch on the submitting view --------------------------------------------

func TestAddDispatchPerView(t *testing.T) {
	cases := []struct {
		view     BaseView
		input    string
		status   string
		storeOK  func(t *testing.T, d Deps)
		assertOn func(t *testing.T, m Model)
	}{
		{
			view:   ViewBookmarks,
			input:  "https://youtu.be/z",
			status: "Added a bookmark",
			storeOK: func(t *testing.T, d Deps) {
				bm := d.Bookmarks.(*recordingBookmarkStore)
				if len(bm.added) != 1 || bm.added[0].URL != "https://youtu.be/z" {
					t.Errorf("bookmark adds = %+v, want one add at https://youtu.be/z", bm.added)
				}
			},
			assertOn: func(t *testing.T, m Model) {
				if len(m.Bookmarks) != 1 || m.Bookmarks[0].URL != "https://youtu.be/z" {
					t.Errorf("Bookmarks = %+v, want the reloaded row", m.Bookmarks)
				}
			},
		},
		{
			view:   ViewSubscriptions,
			input:  "https://youtube.com/c/z",
			status: "Subscribed",
			storeOK: func(t *testing.T, d Deps) {
				if d.Subscriptions.(*recordingSubscriptionStore) == nil {
					t.Error("subscriptions store missing")
				}
			},
			assertOn: func(t *testing.T, m Model) {
				if len(m.Subscriptions) == 0 || m.Subscriptions[0].Name != "X" {
					t.Errorf("Subscriptions = %+v, want the reloaded list", m.Subscriptions)
				}
			},
		},
		{
			view:   ViewPlaylists,
			input:  "https://youtube.com/playlist?list=ZZ",
			status: "Saved a playlist",
			storeOK: func(t *testing.T, d Deps) {
				if d.Playlists.(*recordingPlaylistStore) == nil {
					t.Error("playlists store missing")
				}
			},
			assertOn: func(t *testing.T, m Model) {
				if len(m.Playlists) == 0 || m.Playlists[0].Title != "P" {
					t.Errorf("Playlists = %+v, want the reloaded list", m.Playlists)
				}
			},
		},
		{
			view:   ViewLocals,
			input:  "/other/media",
			status: "Registered a directory",
			storeOK: func(t *testing.T, d Deps) {
				if d.Locals.(*recordingLocalStore) == nil {
					t.Error("locals store missing")
				}
			},
			assertOn: func(t *testing.T, m Model) {
				if len(m.Locals) == 0 || m.Locals[0].Path != "/media" {
					t.Errorf("Locals = %+v, want the reloaded list", m.Locals)
				}
			},
		},
	}
	for _, tc := range cases {
		t.Run(string(tc.view), func(t *testing.T) {
			deps := smokeDeps()
			deps.Bookmarks = &recordingBookmarkStore{}
			deps.Subscriptions = &recordingSubscriptionStore{}
			deps.Playlists = &recordingPlaylistStore{}
			deps.Locals = &recordingLocalStore{}
			m := browseModel(t, deps)
			m.View = tc.view
			// A non-zero cursor proves the success commit resets it to 0.
			m.Selected = 3

			m, _ = m.Update(key("a"))
			if m.Mode != ModeInput {
				t.Fatalf("Mode after a = %v, want ModeInput", m.Mode)
			}
			m = pressRunes(t, m, tc.input)
			m, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
			if m.Mode != ModeFetching {
				t.Fatalf("Mode = %v, want ModeFetching while the add runs", m.Mode)
			}

			var msg tea.Msg
			for _, sub := range batchCmds(cmd) {
				out := sub()
				if _, isTick := out.(statusClearMsg); isTick {
					continue
				}
				msg = out
			}
			if r, ok := msg.(addResult); !ok || r.Err != nil {
				t.Fatalf("add result = %#v, want a successful addResult", msg)
			}
			m, _ = m.Update(msg)

			tc.storeOK(t, m.Deps)
			if m.View != tc.view || m.Mode != ModeList || m.Selected != 0 {
				t.Errorf("success commit: view=%v mode=%v selected=%d, want %v ModeList 0",
					m.View, m.Mode, m.Selected, tc.view)
			}
			if m.AddRequestRef != "" {
				t.Errorf("AddRequestRef = %q, want cleared after the commit", m.AddRequestRef)
			}
			if m.Status == nil || *m.Status != tc.status {
				t.Errorf("Status = %v, want %q", m.Status, tc.status)
			}
			tc.assertOn(t, m)
		})
	}
}

// batchCmds unwraps a tea.Batch into its commands; a bare command is itself.
func batchCmds(cmd tea.Cmd) []tea.Cmd {
	if cmd == nil {
		return nil
	}
	if batch, ok := cmd().(tea.BatchMsg); ok {
		return batch
	}
	return []tea.Cmd{cmd}
}

// --- failure and stale results -------------------------------------------------------

func TestAddFailureRestoresInputWithReason(t *testing.T) {
	// Esc was not pressed, so a failure reopens the field with the text kept
	// and addError's wording in the status (playmark's error clause).
	bm := &recordingBookmarkStore{addErr: errors.Join(errors.New("add bookmark"), store.ErrAlreadySaved)}
	m := browseModel(t, Deps{Bookmarks: bm})

	m, _ = m.Update(key("a"))
	m = pressRunes(t, m, "https://youtu.be/z")
	m, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m, _ = m.Update(runCmd(t, cmd))

	if m.Mode != ModeInput {
		t.Errorf("Mode = %v, want ModeInput after a failed add", m.Mode)
	}
	if m.Input != "https://youtu.be/z" {
		t.Errorf("Input = %q, want the submitted text kept", m.Input)
	}
	if m.Status == nil || *m.Status != "Already bookmarked" {
		t.Errorf("Status = %v, want Already bookmarked", m.Status)
	}
}

func TestAddCancelKeepsView(t *testing.T) {
	// Esc out of the field never spawns; the view is untouched.
	m := browseModel(t, smokeDeps())
	m.View = ViewPlaylists
	m, _ = m.Update(key("a"))
	m = pressRunes(t, m, "junk")
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if m.View != ViewPlaylists || m.Mode != ModeList || m.AddRequestRef != "" {
		t.Errorf("after Esc: view=%v mode=%v ref=%q, want playlists list with no ref",
			m.View, m.Mode, m.AddRequestRef)
	}
}

func TestAddCancelThenLateResultDropped(t *testing.T) {
	// Esc during the fetch drops the ref, so a late success commits nothing
	// and leaves the Canceled status standing.
	bm := &recordingBookmarkStore{}
	m := browseModel(t, Deps{Bookmarks: bm})
	m, _ = m.Update(key("a"))
	m = pressRunes(t, m, "https://youtu.be/z")
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	ref := m.AddRequestRef
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyEsc})

	m, _ = m.Update(addResult{Ref: ref})
	if m.Status == nil || *m.Status != "Canceled" {
		t.Errorf("Status = %v, want the Canceled status kept", m.Status)
	}
	if len(bm.added) != 0 {
		t.Errorf("bookmark adds = %+v, want no add committed after cancel", bm.added)
	}
}

// --- bookmarking a video row -----------------------------------------------------------

func TestBookmarkFromVideoRow(t *testing.T) {
	bm := &recordingBookmarkStore{}
	m := videosModel(t)
	m.Deps.Bookmarks = bm
	m.Deps.Metadata = fakeMetadata{author: "Chan"}

	m, cmd := m.Update(key("b"))
	if m.BookmarkRequestRef == "" {
		t.Fatal("BookmarkRequestRef = empty, want a generation ref")
	}
	if m.Status == nil || !strings.Contains(*m.Status, "Bookmarking One...") {
		t.Errorf("Status = %v, want a Bookmarking status", m.Status)
	}
	m, _ = m.Update(runCmd(t, cmd))
	if len(bm.added) != 1 || bm.added[0].URL != "https://youtu.be/v1" || bm.added[0].Channel != "Chan" {
		t.Errorf("adds = %+v, want one bookmark carrying the row url and the oEmbed author", bm.added)
	}
	if m.BookmarkRequestRef != "" {
		t.Errorf("BookmarkRequestRef = %q, want cleared after the commit", m.BookmarkRequestRef)
	}
	if m.Status == nil || !strings.Contains(*m.Status, "Bookmarked") {
		t.Errorf("Status = %v, want Bookmarked", m.Status)
	}
	if m.Mode != ModeVideos {
		t.Errorf("Mode = %v, want ModeVideos (the listing stays usable)", m.Mode)
	}
}

func TestBookmarkFromVideoRowNoRowIsNoop(t *testing.T) {
	m := videosModel(t)
	m.Videos = nil
	msg := "keep me"
	m.Status = &msg
	m, cmd := m.Update(key("b"))
	if cmd != nil {
		t.Error("cmd = nil expected with no selectable row")
	}
	if m.Status == nil || *m.Status != "keep me" {
		t.Errorf("Status = %v, want keep me", m.Status)
	}
}

// forbidMetadata fails the test if the oEmbed seam is reached: a local file
// has no YouTube URL to look up.
type forbidMetadata struct{ t *testing.T }

func (f forbidMetadata) Fetch(ctx context.Context, rawURL string) (string, string, error) {
	f.t.Errorf("Metadata.Fetch(%q) called for a local file", rawURL)
	return "", "", errors.New("unexpected metadata fetch")
}

func TestBookmarkSeenFromLocalListingNothing(t *testing.T) {
	// b on a real local file must not fetch metadata or add a bookmark — only
	// report why, and leave the local listing usable.
	bm := &recordingBookmarkStore{}
	deps := smokeDeps()
	deps.Bookmarks = bm
	deps.Metadata = forbidMetadata{t: t}
	m := browseModel(t, deps)
	m.View = ViewLocals
	m.Mode = ModeVideos
	m.LocalPath = strPtr("/media")
	m.LocalRows = []source.LocalEntry{
		{Name: "clip.mp4", Path: "/media/clip.mp4"},
	}

	m, cmd := m.Update(key("b"))
	if m.BookmarkRequestRef != "" {
		t.Errorf("BookmarkRequestRef = %q, want empty", m.BookmarkRequestRef)
	}
	if cmd != nil {
		if _, isTick := cmd().(statusClearMsg); !isTick {
			t.Errorf("b in a local listing returned %T, want only the status arm", cmd())
		}
	}
	if len(bm.added) != 0 {
		t.Errorf("bookmark adds = %+v, want none", bm.added)
	}
	if m.Status == nil || *m.Status != "Bookmarking is for YouTube videos only" {
		t.Errorf("Status = %v, want %q", m.Status, "Bookmarking is for YouTube videos only")
	}
	if m.Mode != ModeVideos {
		t.Errorf("Mode = %v, want ModeVideos", m.Mode)
	}
}
