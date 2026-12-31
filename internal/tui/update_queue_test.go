package tui

import (
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/fazaimron27/playshell/internal/store"
)

// queueModel opens the queue modal through Update (the "Q" key), the way the
// real TUI reaches it, and returns the model inside the modal.
func queueModel(t *testing.T, items []store.QueueItem) Model {
	t.Helper()
	m := browseModel(t, Deps{
		Queue:   &fakeQueueStore{items: items},
		Player:  &recordingPlayer{},
		History: fakeHistoryStore{},
	})
	q, _ := m.Update(key("Q"))
	if q.Mode != ModeQueueManage {
		t.Fatalf("Q did not open the queue modal: Mode = %v", q.Mode)
	}
	return q
}

func TestOpenQueueFromBrowseMode(t *testing.T) {
	m := browseModel(t, Deps{})
	q, _ := openQueue(m)

	if q.Mode != ModeQueueManage {
		t.Errorf("Mode = %v, want ModeQueueManage", q.Mode)
	}
	if q.QueueReturn != ModeList {
		t.Errorf("QueueReturn = %v, want ModeList", q.QueueReturn)
	}
}

func TestEscRestoresQueueReturnMode(t *testing.T) {
	m := browseModel(t, Deps{Queue: &fakeQueueStore{}, Player: &recordingPlayer{}})
	// Open the queue over the videos listing instead of the base list.
	m.Mode = ModeVideos
	q, _ := m.Update(key("Q"))
	if q.Mode != ModeQueueManage {
		t.Fatalf("Q did not open the queue modal: Mode = %v", q.Mode)
	}
	if q.QueueReturn != ModeVideos {
		t.Errorf("QueueReturn = %v, want ModeVideos", q.QueueReturn)
	}

	q2, _ := q.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if q2.Mode != ModeVideos {
		t.Errorf("Mode after Esc = %v, want ModeVideos", q2.Mode)
	}
}

func TestQRestoresQueueReturnMode(t *testing.T) {
	m := browseModel(t, Deps{Queue: &fakeQueueStore{}, Player: &recordingPlayer{}})
	m.Mode = ModeExplore
	q, _ := m.Update(key("Q"))
	if q.Mode != ModeQueueManage {
		t.Fatalf("Q did not open the queue modal: Mode = %v", q.Mode)
	}

	q2, _ := q.Update(key("q"))
	if q2.Mode != ModeExplore {
		t.Errorf("Mode after q = %v, want ModeExplore (modal restores saved mode, not a bare quit)", q2.Mode)
	}
}

func TestQueueEnqueueTailAndNext(t *testing.T) {
	qs := &fakeQueueStore{items: []store.QueueItem{
		{ID: 1, Title: "A", URL: "https://youtu.be/a"},
	}}
	m := browseModel(t, Deps{Queue: qs, Player: &recordingPlayer{}})
	q, _ := m.Update(key("Q"))

	q2, _ := q.Update(key("e"))
	if len(qs.enqueued) != 1 || qs.enqueued[0].Title != "A" {
		t.Errorf("e enqueued %v, want one item titled A", qs.enqueued)
	}

	q3, _ := q2.Update(key("n"))
	if len(qs.enqueued) != 2 {
		t.Fatalf("n enqueued %d items, want 2", len(qs.enqueued))
	}
	if qs.enqueued[1].Title != "A" {
		t.Errorf("n enqueued title %q, want A", qs.enqueued[1].Title)
	}
	// The modal stays open: enqueueing from the modal is an in-place action.
	if q3.Mode != ModeQueueManage {
		t.Errorf("Mode after n = %v, want ModeQueueManage", q3.Mode)
	}
}

func TestQueueEnterReplaysHead(t *testing.T) {
	player := &recordingPlayer{}
	m := queueModel(t, []store.QueueItem{
		{ID: 1, Title: "A", URL: "https://youtu.be/a", Position: 1},
		{ID: 2, Title: "B", URL: "https://youtu.be/b", Position: 2},
	})
	m.Deps.Player = player

	m2, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if cmd != nil {
		runCmd(t, cmd)
	}
	if len(player.plays) != 1 || player.plays[0] != "https://youtu.be/a" {
		t.Errorf("Enter played %v, want [https://youtu.be/a]", player.plays)
	}
	if m2.Mode != ModePlaying {
		t.Errorf("Mode after Enter = %v, want ModePlaying", m2.Mode)
	}
}

func TestQueueMoveUpMovesItem(t *testing.T) {
	qs := &fakeQueueStore{items: []store.QueueItem{
		{ID: 1, Title: "A", URL: "https://youtu.be/a", Position: 1},
		{ID: 2, Title: "B", URL: "https://youtu.be/b", Position: 2},
	}}
	m := browseModel(t, Deps{Queue: qs, Player: &recordingPlayer{}})
	q, _ := openQueue(m)
	q.QueueSelected = 1 // on B

	q2, _ := q.Update(key("["))
	if qs.items[0].ID != 2 || qs.items[1].ID != 1 {
		t.Errorf("after [ order = %d,%d, want 2,1", qs.items[0].ID, qs.items[1].ID)
	}
	// The cursor follows the moved item to its new position.
	if q2.QueueSelected != 0 {
		t.Errorf("QueueSelected after [ = %d, want 0 (B moved up)", q2.QueueSelected)
	}

	q3, _ := q2.Update(key("]"))
	if qs.items[0].ID != 1 || qs.items[1].ID != 2 {
		t.Errorf("after ] order = %d,%d, want 1,2", qs.items[0].ID, qs.items[1].ID)
	}
	if q3.QueueSelected != 1 {
		t.Errorf("QueueSelected after ] = %d, want 1 (B moved back down)", q3.QueueSelected)
	}
}

func TestQueueRemoveStagedBehindConfirm(t *testing.T) {
	qs := &fakeQueueStore{items: []store.QueueItem{
		{ID: 1, Title: "A", URL: "https://youtu.be/a"},
		{ID: 2, Title: "B", URL: "https://youtu.be/b"},
	}}
	m := browseModel(t, Deps{Queue: qs, Player: &recordingPlayer{}})
	q, _ := openQueue(m)
	q.QueueSelected = 1 // on B

	q2, _ := q.Update(key("d"))
	if q2.Mode != ModeConfirm {
		t.Fatalf("Mode after d = %v, want ModeConfirm", q2.Mode)
	}
	if q2.Confirm == nil || q2.Confirm.Action != "remove_queued" {
		t.Fatalf("Confirm = %+v, want remove_queued", q2.Confirm)
	}
	if q2.ConfirmReturn != ModeQueueManage {
		t.Errorf("ConfirmReturn = %v, want ModeQueueManage", q2.ConfirmReturn)
	}

	q3, _ := q2.Update(key("y"))
	if len(qs.items) != 1 || qs.items[0].ID != 1 {
		t.Errorf("after confirm remove queue = %v, want only item 1", qs.items)
	}
	if q3.Mode != ModeQueueManage {
		t.Errorf("Mode after y = %v, want ModeQueueManage", q3.Mode)
	}
}

func TestQueueClearStagedBehindConfirm(t *testing.T) {
	qs := &fakeQueueStore{items: []store.QueueItem{
		{ID: 1, Title: "A", URL: "https://youtu.be/a"},
		{ID: 2, Title: "B", URL: "https://youtu.be/b"},
	}}
	m := browseModel(t, Deps{Queue: qs, Player: &recordingPlayer{}})
	q, _ := openQueue(m)

	q2, _ := q.Update(key("c"))
	if q2.Mode != ModeConfirm {
		t.Fatalf("Mode after c = %v, want ModeConfirm", q2.Mode)
	}
	if q2.Confirm == nil || q2.Confirm.Action != "clear_queue" {
		t.Fatalf("Confirm = %+v, want clear_queue", q2.Confirm)
	}

	q3, _ := q2.Update(key("y"))
	if len(qs.items) != 0 {
		t.Errorf("after confirm clear queue = %v, want empty", qs.items)
	}
	if q3.QueueSelected != 0 || len(q3.Queue) != 0 {
		t.Errorf("queue state after clear = %+v, want empty list and cursor 0", q3.Queue)
	}
}

func TestQueueClearEmptyHints(t *testing.T) {
	m := queueModel(t, nil)

	m2, _ := m.Update(key("c"))
	if m2.Mode != ModeQueueManage {
		t.Errorf("Mode after c on empty queue = %v, want ModeQueueManage (no prompt for nothing)", m2.Mode)
	}
	if m2.Status == nil || *m2.Status != "Queue is already empty" {
		t.Errorf("Status = %v, want 'Queue is already empty'", m2.Status)
	}
}

func TestQueueStoppedPlayReturnsToBrowseWithReason(t *testing.T) {
	m := queueModel(t, []store.QueueItem{
		{ID: 1, Title: "A", URL: "https://youtu.be/a", Position: 1},
	})

	m2, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	ref := m2.Playing.Ref
	msg := runCmd(t, cmd)
	if _, ok := msg.(playResult); !ok {
		t.Fatalf("play cmd returned %T, want playResult", msg)
	}
	// A stopped queued item reports its reason in the footer and returns to
	// the browse mode the queue was opened from (QueueReturn) — it does not
	// force the queue modal open, and it does not advance the queue. The
	// queue auto-advance lives in the 6.4 playback funnel's commitPlayResult.
	// A position was folded first, so the stop can honestly say it was saved.
	m2, _ = m2.Update(playProgress{Ref: ref, Stage: ProgressPosition, PositionMs: 30000, DurationMs: 300000})
	m3, _ := m2.Update(playResult{Ref: ref, Status: PlayStopped})
	if m3.Mode != ModeList {
		t.Errorf("Mode after stopped play = %v, want ModeList (the mode the queue was opened from)", m3.Mode)
	}
	if m3.Status == nil || *m3.Status != "Playback stopped; progress saved" {
		t.Errorf("Status = %v, want 'Playback stopped; progress saved'", m3.Status)
	}
}
