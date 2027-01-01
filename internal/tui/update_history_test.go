package tui

import (
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/fazaimron27/playshell/internal/store"
)

func historyModel(t *testing.T, items []store.HistoryItem) Model {
	t.Helper()
	return browseModel(t, Deps{
		History: fakeHistoryStore{items: items},
		Player:  &recordingPlayer{},
	})
}

func TestOpenHistoryFromBrowseMode(t *testing.T) {
	m := browseModel(t, Deps{})
	h := openHistoryLoaded(t, m)

	if h.Mode != ModeHistory {
		t.Errorf("Mode = %v, want ModeHistory", h.Mode)
	}
	if h.HistoryReturn != ModeList {
		t.Errorf("HistoryReturn = %v, want ModeList", h.HistoryReturn)
	}
}

func TestHistoryEscRestoresSavedMode(t *testing.T) {
	m := historyModel(t, []store.HistoryItem{
		{ID: 1, Title: "A", URL: "https://youtu.be/a", PlayedAt: time.Now()},
	})
	h := openHistoryLoaded(t, m)

	h2, _ := h.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if h2.Mode != ModeList {
		t.Errorf("Mode after Esc = %v, want ModeList", h2.Mode)
	}
}

func TestHistoryQQuits(t *testing.T) {
	m := historyModel(t, []store.HistoryItem{
		{ID: 1, Title: "A", URL: "https://youtu.be/a", PlayedAt: time.Now()},
	})
	m.Mode = ModeExplore
	h := openHistoryLoaded(t, m)

	_, cmd := h.Update(key("q"))
	if cmd == nil {
		t.Fatal("q in history modal returned nil cmd, want tea.Quit")
	}
	if msg := cmd(); msg != tea.Quit() {
		t.Errorf("q in history modal produced %v, want tea.Quit", msg)
	}
}

func TestHistoryEnterReplaysSelected(t *testing.T) {
	player := &recordingPlayer{}
	m := historyModel(t, []store.HistoryItem{
		{ID: 1, Title: "A", URL: "https://youtu.be/a", Author: strPtr("Ch"), PlayedAt: time.Now()},
	})
	m.Deps.Player = player

	h := openHistoryLoaded(t, m)
	h2, cmd := h.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if cmd != nil {
		runCmd(t, cmd)
	}
	if len(player.plays) != 1 || player.plays[0] != "https://youtu.be/a" {
		t.Errorf("Enter replayed %v, want [https://youtu.be/a]", player.plays)
	}
	if h2.Mode != ModePlaying {
		t.Errorf("Mode after Enter = %v, want ModePlaying", h2.Mode)
	}
	if h2.Playing == nil || h2.Playing.Title != "A" {
		t.Errorf("Playing = %+v, want title A", h2.Playing)
	}
}

func TestHistoryReplayLocalItemForksLocalPath(t *testing.T) {
	player := &recordingPlayer{}
	m := historyModel(t, []store.HistoryItem{
		{ID: 1, Title: "F", URL: "/media/f.mp4", Local: true, PlayedAt: time.Now()},
	})
	m.Deps.Player = player

	h := openHistoryLoaded(t, m)
	_, cmd := h.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if cmd != nil {
		runCmd(t, cmd)
	}
	if len(player.plays) != 1 || player.plays[0] != "/media/f.mp4" {
		t.Errorf("local replay played %v, want [/media/f.mp4]", player.plays)
	}
}

func TestHistoryEnqueueTailAndNext(t *testing.T) {
	qs := &fakeQueueStore{}
	m := historyModel(t, []store.HistoryItem{
		{ID: 1, Title: "A", URL: "https://youtu.be/a", PlayedAt: time.Now()},
	})
	m.Deps.Queue = qs

	h := openHistoryLoaded(t, m)
	h2, _ := h.Update(key("e"))
	h3, _ := h2.Update(key("n"))

	if len(qs.enqueued) != 2 {
		t.Fatalf("e+n enqueued %d items, want 2", len(qs.enqueued))
	}
	if qs.enqueued[0].Title != "A" || qs.enqueued[1].Title != "A" {
		t.Errorf("enqueued titles = %v, want [A A]", qs.enqueued)
	}
	if h3.Mode != ModeHistory {
		t.Errorf("Mode after n = %v, want ModeHistory", h3.Mode)
	}
}

func TestHistoryRemoveStagedBehindConfirm(t *testing.T) {
	hs := &removeTrackingHistory{items: []store.HistoryItem{
		{ID: 1, Title: "A", URL: "https://youtu.be/a"},
		{ID: 2, Title: "B", URL: "https://youtu.be/b"},
	}}
	m := historyModel(t, nil)
	m.Deps.History = hs

	h := openHistoryLoaded(t, m)
	h.QueueSelected = 0
	h.HistorySelected = 1 // on B

	h2, _ := h.Update(key("d"))
	if h2.Mode != ModeConfirm {
		t.Fatalf("Mode after d = %v, want ModeConfirm", h2.Mode)
	}
	if h2.Confirm == nil || h2.Confirm.Action != "remove_history" {
		t.Fatalf("Confirm = %+v, want remove_history", h2.Confirm)
	}
	if h2.ConfirmReturn != ModeHistory {
		t.Errorf("ConfirmReturn = %v, want ModeHistory", h2.ConfirmReturn)
	}

	h3, cmd := h2.Update(key("y"))
	h3, _ = h3.Update(runCmd(t, cmd))
	if len(hs.removed) != 1 || hs.removed[0] != 2 {
		t.Errorf("removed ids = %v, want [2]", hs.removed)
	}
	if h3.Mode != ModeHistory {
		t.Errorf("Mode after y = %v, want ModeHistory", h3.Mode)
	}
}

func TestHistoryClearStagedBehindConfirm(t *testing.T) {
	hs := &removeTrackingHistory{items: []store.HistoryItem{
		{ID: 1, Title: "A", URL: "https://youtu.be/a"},
		{ID: 2, Title: "B", URL: "https://youtu.be/b"},
	}}
	m := historyModel(t, nil)
	m.Deps.History = hs

	h := openHistoryLoaded(t, m)
	h2, _ := h.Update(key("c"))
	if h2.Mode != ModeConfirm {
		t.Fatalf("Mode after c = %v, want ModeConfirm", h2.Mode)
	}
	if h2.Confirm == nil || h2.Confirm.Action != "clear_history" {
		t.Fatalf("Confirm = %+v, want clear_history", h2.Confirm)
	}

	h3, _ := h2.Update(key("y"))
	if hs.cleared != 1 {
		t.Errorf("Clear calls = %d, want 1", hs.cleared)
	}
	if len(h3.History) != 0 || h3.HistorySelected != 0 {
		t.Errorf("history after clear = %v, want empty and cursor 0", h3.History)
	}
}

func TestHistoryClearEmptyHints(t *testing.T) {
	m := historyModel(t, nil)
	h := openHistoryLoaded(t, m)

	h2, _ := h.Update(key("c"))
	if h2.Mode != ModeHistory {
		t.Errorf("Mode after c on empty history = %v, want ModeHistory", h2.Mode)
	}
	if h2.Status == nil || *h2.Status != "History is already empty" {
		t.Errorf("Status = %v, want 'History is already empty'", h2.Status)
	}
}

func TestHistoryHKeyOpensFromBrowseMode(t *testing.T) {
	m := browseModel(t, Deps{})
	m2, _ := m.Update(key("H"))
	if m2.Mode != ModeHistory {
		t.Errorf("Mode after H = %v, want ModeHistory", m2.Mode)
	}
	if m2.HistoryReturn != ModeList {
		t.Errorf("HistoryReturn = %v, want ModeList", m2.HistoryReturn)
	}
}

func TestHistoryQKeyOpensQueueManage(t *testing.T) {
	m := browseModel(t, Deps{})
	m2, _ := m.Update(key("Q"))
	if m2.Mode != ModeQueueManage {
		t.Errorf("Mode after Q = %v, want ModeQueueManage", m2.Mode)
	}
	if m2.QueueReturn != ModeList {
		t.Errorf("QueueReturn = %v, want ModeList", m2.QueueReturn)
	}
}
