package tui

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/fazaimron27/playshell/internal/player"
	"github.com/fazaimron27/playshell/internal/store"
)

// --- playback fakes -----------------------------------------------------------------

// blockingPlayer blocks in Play/PlayLocal until its ctx is done or release is
// closed, then returns — the shape a real blocking player has. It reports every
// target it was asked to play, so a test can prove what the funnel launched.
type blockingPlayer struct {
	plays     chan string
	release   chan struct{} // closed once to let everything through
	opts      chan player.Opts
	cancelled chan string
}

func newBlockingPlayer() *blockingPlayer {
	return &blockingPlayer{
		plays:     make(chan string, 8),
		release:   make(chan struct{}),
		opts:      make(chan player.Opts, 8),
		cancelled: make(chan string, 8),
	}
}

func (f *blockingPlayer) play(ctx context.Context, target string, opts player.Opts) (player.Result, error) {
	select {
	case f.plays <- target:
		f.opts <- opts
	case <-ctx.Done():
		return player.Result{Reason: player.ReasonStopped}, ctx.Err()
	}
	select {
	case <-f.release:
		return player.Result{Reason: player.ReasonCompleted}, nil
	case <-ctx.Done():
		f.cancelled <- target
		return player.Result{Reason: player.ReasonStopped}, nil
	}
}

func (f *blockingPlayer) Play(ctx context.Context, url string, opts player.Opts) (player.Result, error) {
	return f.play(ctx, url, opts)
}

func (f *blockingPlayer) PlayLocal(ctx context.Context, path string, opts player.Opts) (player.Result, error) {
	return f.play(ctx, path, opts)
}

func (f *blockingPlayer) Executable() string { return "blockplayer" }

// trackingHistory records the Record and UpdateCheckpoint calls the play funnel
// must make, with the payloads they carried. Mutex-guarded because both run on
// the playback goroutine while the test reads the records.
type trackingHistory struct {
	mu            sync.Mutex
	items         []store.HistoryItem
	recorded      []store.HistoryItem
	checkpointURL []string
	checkpointPos []*int64
	checkpointDur []*int64
}

func (f *trackingHistory) List() ([]store.HistoryItem, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]store.HistoryItem(nil), f.items...), nil
}
func (f *trackingHistory) Record(item store.HistoryItem) (store.HistoryItem, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.recorded = append(f.recorded, item)
	item.ID = int64(len(f.recorded))
	f.items = append(f.items, item)
	return item, nil
}
func (f *trackingHistory) UpdateCheckpoint(url string, resumePositionMs, durationMs *int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.checkpointURL = append(f.checkpointURL, url)
	f.checkpointPos = append(f.checkpointPos, resumePositionMs)
	f.checkpointDur = append(f.checkpointDur, durationMs)
	return nil
}
func (f *trackingHistory) recordedCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.recorded)
}
func (f *trackingHistory) checkpointCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.checkpointURL)
}
func (f *trackingHistory) lastCheckpoint() (*int64, *int64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.checkpointPos) == 0 {
		return nil, nil
	}
	return f.checkpointPos[len(f.checkpointPos)-1], f.checkpointDur[len(f.checkpointDur)-1]
}
func (f *trackingHistory) Remove(id int64) error { return nil }
func (f *trackingHistory) Clear() error          { return nil }

func ptrI64(v int64) *int64 { return &v }

// waitFor polls cond until it is true, failing after a bounded wait. Used for
// assertions about writes the playback goroutine performs asynchronously.
func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

// awaitPlay waits for the player to be called and returns the target.
func awaitPlay(t *testing.T, plays *blockingPlayer) string {
	t.Helper()
	select {
	case u := <-plays.plays:
		return u
	case <-time.After(2 * time.Second):
		t.Fatal("player was never called")
		return ""
	}
}

// --- starting a play ------------------------------------------------------------------

func TestStartPlayPreparesAndRecordsHistory(t *testing.T) {
	hist := &trackingHistory{}
	plays := newBlockingPlayer()
	defer close(plays.release)
	m := browseModel(t, Deps{Player: plays, History: hist})

	m, cmd := startPlay(m, playItem{Title: "A", URL: "https://youtu.be/a"})
	if m.Mode != ModePlaying {
		t.Errorf("Mode = %v, want ModePlaying (preparation)", m.Mode)
	}
	if m.Playing == nil || m.Playing.Ref == "" {
		t.Fatalf("Playing = %+v, want a prepared play with a ref", m.Playing)
	}
	if m.Playing.Title != "A" || m.Playing.ReturnMode != ModeList {
		t.Errorf("Playing = %+v, want title A and return mode list", *m.Playing)
	}
	if cmd == nil {
		t.Fatal("startPlay returned nil cmd, want a spawned play")
	}
	go func() { _ = runCmd(t, cmd) }()
	if got := awaitPlay(t, plays); got != "https://youtu.be/a" {
		t.Errorf("player got %q, want the play's URL", got)
	}
	if n := hist.recordedCount(); n != 1 {
		t.Errorf("recorded %d plays, want 1", n)
	}
}

func TestStartPlayRecordsLocalFlag(t *testing.T) {
	hist := &trackingHistory{}
	plays := newBlockingPlayer()
	defer close(plays.release)
	m := browseModel(t, Deps{Player: plays, History: hist})

	m, cmd := startPlay(m, playItem{Title: "Clip", URL: "/media/clip.mp4", Local: true})
	if m.Playing == nil || !m.Playing.Local {
		t.Fatalf("Playing = %+v, want a local play", m.Playing)
	}
	go func() { _ = runCmd(t, cmd) }()
	if got := awaitPlay(t, plays); got != "/media/clip.mp4" {
		t.Errorf("player got %q, want the local path", got)
	}
	hist.mu.Lock()
	recorded := append([]store.HistoryItem(nil), hist.recorded...)
	hist.mu.Unlock()
	if len(recorded) != 1 || !recorded[0].Local {
		t.Errorf("recorded = %+v, want the local flag carried", recorded)
	}
}

// --- takeover ------------------------------------------------------------------------

func TestTakeoverReplacesRunningPlay(t *testing.T) {
	plays := newBlockingPlayer()
	defer close(plays.release)
	hist := &trackingHistory{}
	m := browseModel(t, Deps{Player: plays, History: hist})

	first, cmd1 := startPlay(m, playItem{Title: "A", URL: "https://youtu.be/a"})
	go func() { _ = runCmd(t, cmd1) }()
	awaitPlay(t, plays)
	// The player reports up: control ready, so a quit can be delivered.
	first, _ = first.Update(playProgress{Ref: first.Playing.Ref, Stage: ProgressControl, Control: ControlReady})
	firstRef := first.Playing.Ref

	second, cmd2 := startPlay(first, playItem{Title: "B", URL: "https://youtu.be/b"})
	if second.Playing == nil || second.Playing.Ref == "" {
		t.Fatalf("Playing = %+v after takeover, want the new play", second.Playing)
	}
	if second.Playing.Ref == firstRef {
		t.Errorf("takeover reused ref %q, want a fresh ref", firstRef)
	}
	if second.Playing.Title != "B" {
		t.Errorf("takeover playing title = %q, want B", second.Playing.Title)
	}
	select {
	case got := <-plays.cancelled:
		if got != "https://youtu.be/a" {
			t.Errorf("cancelled play = %q, want the outgoing play", got)
		}
	case <-time.After(2 * time.Second):
		t.Error("takeover did not cancel the outgoing play")
	}
	go func() { _ = runCmd(t, cmd2) }()
	if got := awaitPlay(t, plays); got != "https://youtu.be/b" {
		t.Errorf("player got %q after takeover, want the new play's URL", got)
	}
}

func TestTakeoverRefusesSameURL(t *testing.T) {
	plays := newBlockingPlayer()
	defer close(plays.release)
	hist := &trackingHistory{}
	m := browseModel(t, Deps{Player: plays, History: hist})

	first, cmd1 := startPlay(m, playItem{Title: "A", URL: "https://youtu.be/a"})
	go func() { _ = runCmd(t, cmd1) }()
	awaitPlay(t, plays)
	first, _ = first.Update(playProgress{Ref: first.Playing.Ref, Stage: ProgressControl, Control: ControlReady})

	second, _ := startPlay(first, playItem{Title: "A again", URL: "https://youtu.be/a"})
	if second.Playing != first.Playing {
		t.Error("same-URL takeover replaced the playing map; it should be refused")
	}
	if second.Playing.Ref != first.Playing.Ref {
		t.Errorf("ref changed on same-URL refusal: %q vs %q", second.Playing.Ref, first.Playing.Ref)
	}
	if second.Status == nil || *second.Status != "Already playing" {
		t.Errorf("Status = %v, want \"Already playing\"", second.Status)
	}
	if n := hist.recordedCount(); n != 1 {
		t.Errorf("recorded %d plays, want only the first play recorded", n)
	}
}

func TestTakeoverRefusesWhenPending(t *testing.T) {
	plays := newBlockingPlayer()
	defer close(plays.release)
	m := browseModel(t, Deps{Player: plays, History: &trackingHistory{}})

	first, cmd1 := startPlay(m, playItem{Title: "A", URL: "https://youtu.be/a"})
	go func() { _ = runCmd(t, cmd1) }()
	awaitPlay(t, plays)
	// Control still pending: no socket yet, so a quit can't be delivered yet.
	// playmark's takeover/2 refuses anything not control :ready.

	second, _ := startPlay(first, playItem{Title: "B", URL: "https://youtu.be/b"})
	if second.Playing != first.Playing {
		t.Error("takeover replaced a play whose control is still pending; it should be refused")
	}
	if second.Status == nil || *second.Status != "blockplayer can't be interrupted — press e to queue" {
		t.Errorf("Status = %v, want the refusal status", second.Status)
	}
}

func TestTakeoverRefusesWhenUncontrollable(t *testing.T) {
	plays := newBlockingPlayer()
	defer close(plays.release)
	m := browseModel(t, Deps{Player: plays, History: &trackingHistory{}})

	first, cmd1 := startPlay(m, playItem{Title: "A", URL: "https://youtu.be/a"})
	go func() { _ = runCmd(t, cmd1) }()
	awaitPlay(t, plays)
	// A player that never connected reports control none: ffplay's shape.
	first, _ = first.Update(playProgress{Ref: first.Playing.Ref, Stage: ProgressControl, Control: ControlNone})

	second, _ := startPlay(first, playItem{Title: "B", URL: "https://youtu.be/b"})
	if second.Playing != first.Playing {
		t.Error("takeover replaced an uncontrollable play; it should be refused")
	}
	if second.Playing.Ref != first.Playing.Ref {
		t.Errorf("ref changed on uncontrollable refusal: %q vs %q", second.Playing.Ref, first.Playing.Ref)
	}
	if second.Status == nil || *second.Status != "blockplayer can't be interrupted — press e to queue" {
		t.Errorf("Status = %v, want the refusal status", second.Status)
	}
}

// --- stop playing (X) -------------------------------------------------------------------

func TestStopPlayingRequestsStopAndStays(t *testing.T) {
	plays := newBlockingPlayer()
	defer close(plays.release)
	m := browseModel(t, Deps{Player: plays, History: &trackingHistory{}})

	m, cmd := startPlay(m, playItem{Title: "A", URL: "https://youtu.be/a"})
	go func() { _ = runCmd(t, cmd) }()
	awaitPlay(t, plays)
	m, _ = m.Update(playProgress{Ref: m.Playing.Ref, Stage: ProgressControl, Control: ControlReady})

	stopped, _ := stopPlaying(m)
	if stopped.Playing == nil || stopped.Playing.Ref != m.Playing.Ref {
		t.Fatalf("stopPlaying cleared or replaced the play: %+v", stopped.Playing)
	}
	if stopped.Status == nil || *stopped.Status != "Stopping playback…" {
		t.Errorf("Status = %v, want the stop acknowledgement", stopped.Status)
	}
	// The X key reaches stopPlaying from a browse mode and stays there.
	viaKey, _ := m.Update(key("X"))
	if viaKey.Playing == nil || viaKey.Mode != m.Mode {
		t.Errorf("X: playing=%+v mode=%v, want the play kept and the mode unchanged", viaKey.Playing, viaKey.Mode)
	}
}

func TestStopPlayingRefusesUncontrollable(t *testing.T) {
	plays := newBlockingPlayer()
	defer close(plays.release)
	m := browseModel(t, Deps{Player: plays, History: &trackingHistory{}})

	m, cmd := startPlay(m, playItem{Title: "A", URL: "https://youtu.be/a"})
	go func() { _ = runCmd(t, cmd) }()
	awaitPlay(t, plays)
	m, _ = m.Update(playProgress{Ref: m.Playing.Ref, Stage: ProgressControl, Control: ControlNone})

	stopped, _ := stopPlaying(m)
	if stopped.Status == nil || *stopped.Status != "blockplayer can't be interrupted" {
		t.Errorf("Status = %v, want the refusal", stopped.Status)
	}
	if stopped.Playing == nil {
		t.Error("stopPlaying cleared an uncontrollable play; it should only report")
	}
}

func TestStopPlayerWaitsAndClears(t *testing.T) {
	oldWait := stopPlayerWait
	stopPlayerWait = 10 * time.Millisecond
	defer func() { stopPlayerWait = oldWait }()

	plays := newBlockingPlayer()
	defer close(plays.release)
	m := browseModel(t, Deps{Player: plays, History: &trackingHistory{}})

	m, cmd := startPlay(m, playItem{Title: "A", URL: "https://youtu.be/a"})
	go func() { _ = runCmd(t, cmd) }()
	awaitPlay(t, plays)
	m, _ = m.Update(playProgress{Ref: m.Playing.Ref, Stage: ProgressControl, Control: ControlReady})

	stopped, _ := stopPlayer(m)
	if stopped.Playing != nil {
		t.Errorf("Playing = %+v after stopPlayer, want nil", stopped.Playing)
	}
}

// --- cancel during preparation ----------------------------------------------------------

func TestEscDuringPreparationCancelsAndDropsLateResult(t *testing.T) {
	plays := newBlockingPlayer()
	defer close(plays.release)
	m := browseModel(t, Deps{Player: plays, History: &trackingHistory{}})

	m, cmd := startPlay(m, playItem{Title: "A", URL: "https://youtu.be/a"})
	ref := m.Playing.Ref
	go func() { _ = runCmd(t, cmd) }()
	awaitPlay(t, plays)

	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if m.Playing != nil {
		t.Errorf("Playing after Esc = %+v, want nil (canceled)", m.Playing)
	}
	if m.Mode != ModeList {
		t.Errorf("Mode after Esc = %v, want the return mode", m.Mode)
	}
	// The abandoned task reports late under the old ref: it must be dropped.
	m, _ = m.Update(playResult{Ref: ref, Status: PlayCompleted})
	if m.Playing != nil || m.Mode != ModeList {
		t.Errorf("late result committed: playing=%+v mode=%v", m.Playing, m.Mode)
	}
}

// --- handle_progress ---------------------------------------------------------------------

func TestHandleProgressRestoresBrowseModeWhenPlayerUp(t *testing.T) {
	plays := newBlockingPlayer()
	defer close(plays.release)
	m := browseModel(t, Deps{Player: plays, History: &trackingHistory{}})

	m, cmd := startPlay(m, playItem{Title: "A", URL: "https://youtu.be/a"})
	go func() { _ = runCmd(t, cmd) }()
	awaitPlay(t, plays)

	// Control ready alone does not unlock: the playing stage must arrive too.
	m, _ = m.Update(playProgress{Ref: m.Playing.Ref, Stage: ProgressControl, Control: ControlReady})
	if m.Mode != ModePlaying {
		t.Errorf("Mode after control-only = %v, want ModePlaying still locked", m.Mode)
	}
	m, _ = m.Update(playProgress{Ref: m.Playing.Ref, Stage: ProgressPlaybackStage, StageName: player.StagePlaying})
	if m.Mode != ModeList {
		t.Errorf("Mode after player up = %v, want browse mode restored", m.Mode)
	}
	if m.Playing == nil || m.Playing.Control != ControlReady || m.Playing.Stage != player.StagePlaying {
		t.Fatalf("Playing = %+v, want the play folded with control ready and stage playing", m.Playing)
	}

	// Position folds too, and a stale-ref progress is dropped.
	m, _ = m.Update(playProgress{Ref: m.Playing.Ref, Stage: ProgressPosition, PositionMs: 42000, DurationMs: 300000})
	if m.Playing.PositionMs == nil || *m.Playing.PositionMs != 42000 {
		t.Errorf("PositionMs = %+v, want 42000", m.Playing.PositionMs)
	}
	m, _ = m.Update(playProgress{Ref: "stale", Stage: ProgressChapters, Chapters: 5})
	if m.Playing.Chapters != nil {
		t.Errorf("stale progress committed chapters %+v", *m.Playing.Chapters)
	}
}

func TestHandleProgressPauseFoldsPaused(t *testing.T) {
	plays := newBlockingPlayer()
	defer close(plays.release)
	m := browseModel(t, Deps{Player: plays, History: &trackingHistory{}})

	m, cmd := startPlay(m, playItem{Title: "A", URL: "https://youtu.be/a"})
	go func() { _ = runCmd(t, cmd) }()
	awaitPlay(t, plays)
	m, _ = m.Update(playProgress{Ref: m.Playing.Ref, Stage: ProgressControl, Control: ControlReady})

	m, _ = m.Update(playProgress{Ref: m.Playing.Ref, Stage: ProgressPaused, Paused: true})
	if !m.Playing.Paused {
		t.Error("Paused = false after a pause report")
	}
	m, _ = m.Update(playProgress{Ref: m.Playing.Ref, Stage: ProgressPaused, Paused: false})
	if m.Playing.Paused {
		t.Error("Paused = true after a resume report")
	}
}

func TestHandleProgressControlNoneUnlocksToo(t *testing.T) {
	plays := newBlockingPlayer()
	defer close(plays.release)
	m := browseModel(t, Deps{Player: plays, History: &trackingHistory{}})

	m, cmd := startPlay(m, playItem{Title: "A", URL: "https://youtu.be/a"})
	go func() { _ = runCmd(t, cmd) }()
	awaitPlay(t, plays)
	// Either control report settles controllability and unlocks.
	m, _ = m.Update(playProgress{Ref: m.Playing.Ref, Stage: ProgressPlaybackStage, StageName: player.StagePlaying})
	m, _ = m.Update(playProgress{Ref: m.Playing.Ref, Stage: ProgressControl, Control: ControlNone})
	if m.Mode != ModeList {
		t.Errorf("Mode = %v after control none + playing, want browse mode restored", m.Mode)
	}
}

// --- handle_result -----------------------------------------------------------------------

func TestStoppedPlayWritesCheckpoint(t *testing.T) {
	plays := newBlockingPlayer()
	defer close(plays.release)
	hist := &trackingHistory{}
	m := browseModel(t, Deps{Player: plays, History: hist})

	m, cmd := startPlay(m, playItem{Title: "A", URL: "https://youtu.be/a"})
	go func() { _ = runCmd(t, cmd) }()
	awaitPlay(t, plays)
	m, _ = m.Update(playProgress{Ref: m.Playing.Ref, Stage: ProgressControl, Control: ControlReady})
	m, _ = m.Update(playProgress{Ref: m.Playing.Ref, Stage: ProgressPosition, PositionMs: 61000, DurationMs: 300000})

	m, _ = m.Update(playResult{Ref: m.Playing.Ref, Status: PlayStopped})
	if m.Playing != nil {
		t.Errorf("Playing after result = %+v, want nil", m.Playing)
	}
	pos, dur := hist.lastCheckpoint()
	if pos == nil || *pos != 61000 {
		t.Errorf("checkpoint position = %v, want 61000", pos)
	}
	if dur == nil || *dur != 300000 {
		t.Errorf("checkpoint duration = %v, want 300000", dur)
	}
}

func TestStoppedPlayWithoutPositionKeepsExistingCheckpoint(t *testing.T) {
	plays := newBlockingPlayer()
	defer close(plays.release)
	hist := &trackingHistory{
		items: []store.HistoryItem{{ID: 1, Title: "A", URL: "https://youtu.be/a", ResumePositionMs: ptrI64(90000)}},
	}
	m := browseModel(t, Deps{Player: plays, History: hist})

	m, _ = startPlay(m, playItem{Title: "A", URL: "https://youtu.be/a"})
	// The saved checkpoint stages the prompt; answer "n" (start over),
	// which clears the checkpoint and launches from zero.
	m, _ = m.Update(key("n"))
	before := hist.checkpointCount()
	// No position ever folds; the play then stops. Writing nil here would
	// wipe whatever checkpoint exists; a stop with no position must not call
	// UpdateCheckpoint at all.
	m, _ = m.Update(playResult{Ref: m.Playing.Ref, Status: PlayStopped})
	if got := hist.checkpointCount(); got != before {
		t.Errorf("UpdateCheckpoint called %d times with no position; want no checkpoint write", got-before)
	}
}

func TestCompletedPlayClearsCheckpoint(t *testing.T) {
	plays := newBlockingPlayer()
	defer close(plays.release)
	hist := &trackingHistory{
		items: []store.HistoryItem{{ID: 1, Title: "A", URL: "https://youtu.be/a", ResumePositionMs: ptrI64(90000)}},
	}
	m := browseModel(t, Deps{Player: plays, History: hist})

	m, cmd := startPlay(m, playItem{Title: "A", URL: "https://youtu.be/a"})
	// The saved checkpoint stages the prompt; answer "n" (start over) so the
	// play launches and later completes.
	if m.Mode == ModeResume {
		m, cmd = m.Update(key("n"))
	}
	go func() { _ = runCmd(t, cmd) }()
	awaitPlay(t, plays)
	m, _ = m.Update(playResult{Ref: m.Playing.Ref, Status: PlayCompleted})
	if hist.checkpointCount() == 0 {
		t.Fatal("completion wrote no checkpoint clear")
	}
	if pos, _ := hist.lastCheckpoint(); pos != nil {
		t.Errorf("completion checkpoint = %v, want a cleared position", pos)
	}
}

func TestStoppedPlayKeepsBrowseMode(t *testing.T) {
	plays := newBlockingPlayer()
	defer close(plays.release)
	m := browseModel(t, Deps{Player: plays, History: &trackingHistory{}})

	m, cmd := startPlay(m, playItem{Title: "A", URL: "https://youtu.be/a"})
	go func() { _ = runCmd(t, cmd) }()
	awaitPlay(t, plays)
	// The player reported up, so the user is browsing again.
	m, _ = m.Update(playProgress{Ref: m.Playing.Ref, Stage: ProgressControl, Control: ControlReady})
	m, _ = m.Update(playProgress{Ref: m.Playing.Ref, Stage: ProgressPlaybackStage, StageName: player.StagePlaying})
	m.Mode = ModeVideos
	m.Videos = nil

	m, _ = m.Update(playResult{Ref: m.Playing.Ref, Status: PlayStopped})
	if m.Mode != ModeVideos {
		t.Errorf("Mode after stopped = %v, want the user unmoved (ModeVideos)", m.Mode)
	}
	if m.Status != nil {
		t.Errorf("Status = %v, want nil after a browse-origin play ends (playmark clears it)", *m.Status)
	}
}

func TestFailedPlayReportsThroughStatus(t *testing.T) {
	m := browseModel(t, Deps{Player: &recordingPlayer{}, History: &trackingHistory{}})

	m, cmd := startPlay(m, playItem{Title: "A", URL: "https://youtu.be/a"})
	// recordingPlayer returns synchronously; force the failure path.
	msg := runCmd(t, cmd).(playResult)
	msg.Err = context.DeadlineExceeded
	m, _ = m.Update(msg)
	if m.Status == nil {
		t.Fatal("Status = nil, want a failure report")
	}
	if m.Playing != nil {
		t.Errorf("Playing = %+v, want nil after a failed play", m.Playing)
	}
}

// --- queue origin -------------------------------------------------------------------------

func TestQueueOriginPlaysSilentlyAndAdvances(t *testing.T) {
	plays := newBlockingPlayer()
	defer close(plays.release)
	hist := &trackingHistory{}
	q := &fakeQueueStore{items: []store.QueueItem{
		{ID: 1, Title: "Q1", URL: "https://youtu.be/q1"},
		{ID: 2, Title: "Q2", URL: "https://youtu.be/q2"},
	}}
	m := browseModel(t, Deps{Player: plays, Queue: q, History: hist})
	qm := openQueueLoaded(t, m)

	qm, cmd := startQueue(qm)
	if qm.Mode != ModePlaying {
		t.Fatalf("Mode = %v, want ModePlaying", qm.Mode)
	}
	if qm.Playing == nil || qm.Playing.Origin != OriginQueue {
		t.Errorf("Playing = %+v, want queue origin", qm.Playing)
	}
	go func() { _ = runCmd(t, cmd) }()
	if got := awaitPlay(t, plays); got != "https://youtu.be/q1" {
		t.Errorf("player got %q, want the queue head", got)
	}

	// The queue head completes: the queue advances silently — no resume prompt,
	// and the queue modal stays open while items remain (carry-forward 6.2).
	qm, _ = qm.Update(playResult{Ref: qm.Playing.Ref, Status: PlayCompleted})
	if qm.Resume != nil {
		t.Error("queue origin staged a resume prompt; it must be silent")
	}
	if qm.Mode != ModePlaying {
		t.Errorf("Mode = %v, want ModePlaying for the next queued item", qm.Mode)
	}
	if len(qm.Queue) != 1 || qm.Queue[0].URL != "https://youtu.be/q2" {
		t.Errorf("Queue = %+v, want the head removed and Q2 at the front", qm.Queue)
	}
	if qm.Playing == nil || qm.Playing.Title != "Q2" {
		t.Errorf("Playing = %+v, want the next queued item playing", qm.Playing)
	}
	waitFor(t, "first play recorded", func() bool { return hist.recordedCount() >= 1 })
	if n := hist.recordedCount(); n != 1 {
		t.Errorf("recorded %d plays, want the first play recorded (the next records on launch)", n)
	}
}

func TestQueueOriginDrainedStaysInModal(t *testing.T) {
	plays := newBlockingPlayer()
	defer close(plays.release)
	q := &fakeQueueStore{items: []store.QueueItem{
		{ID: 1, Title: "Q1", URL: "https://youtu.be/q1"},
	}}
	m := browseModel(t, Deps{Player: plays, Queue: q, History: &trackingHistory{}})
	qm := openQueueLoaded(t, m)

	qm, cmd := startQueue(qm)
	go func() { _ = runCmd(t, cmd) }()
	awaitPlay(t, plays)

	qm, _ = qm.Update(playResult{Ref: qm.Playing.Ref, Status: PlayCompleted})
	if len(qm.Queue) != 0 {
		t.Errorf("Queue = %+v, want drained", qm.Queue)
	}
	if qm.Mode == ModePlaying {
		t.Error("Mode = ModePlaying after the queue drained; the TUI would be left locked with no playing map")
	}
	if qm.Mode != ModeList {
		t.Errorf("Mode after drain = %v, want ModeList (the mode the queue modal opened over)", qm.Mode)
	}
	if qm.Status == nil || *qm.Status != "Queue finished" {
		t.Errorf("Status = %v, want Queue finished", qm.Status)
	}
}

func TestQueueOriginStoppedReturnsToBrowseWithReason(t *testing.T) {
	plays := newBlockingPlayer()
	defer close(plays.release)
	q := &fakeQueueStore{items: []store.QueueItem{
		{ID: 1, Title: "Q1", URL: "https://youtu.be/q1"},
		{ID: 2, Title: "Q2", URL: "https://youtu.be/q2"},
	}}
	m := browseModel(t, Deps{Player: plays, Queue: q, History: &trackingHistory{}})
	qm := openQueueLoaded(t, m)

	qm, cmd := startQueue(qm)
	go func() { _ = runCmd(t, cmd) }()
	awaitPlay(t, plays)

	// A stopped queued item keeps its place and does not advance the queue.
	// No position arrived, so the message must not claim progress was saved.
	qm, _ = qm.Update(playResult{Ref: qm.Playing.Ref, Status: PlayStopped})
	if len(qm.Queue) != 2 {
		t.Errorf("Queue = %+v, length %d, want both items kept", qm.Queue, len(qm.Queue))
	}
	if qm.Status == nil || *qm.Status != "Playback stopped; progress saved" {
		t.Errorf("Status = %v, want the progress-saved wording", qm.Status)
	}
}

func TestQueueOriginStoppedWithPositionReportsProgressSaved(t *testing.T) {
	plays := newBlockingPlayer()
	defer close(plays.release)
	q := &fakeQueueStore{items: []store.QueueItem{
		{ID: 1, Title: "Q1", URL: "https://youtu.be/q1"},
	}}
	m := browseModel(t, Deps{Player: plays, Queue: q, History: &trackingHistory{}})
	qm := openQueueLoaded(t, m)

	qm, cmd := startQueue(qm)
	go func() { _ = runCmd(t, cmd) }()
	awaitPlay(t, plays)
	qm, _ = qm.Update(playProgress{Ref: qm.Playing.Ref, Stage: ProgressPosition, PositionMs: 30000, DurationMs: 300000})

	qm, _ = qm.Update(playResult{Ref: qm.Playing.Ref, Status: PlayStopped})
	if qm.Status == nil || *qm.Status != "Playback stopped; progress saved" {
		t.Errorf("Status = %v, want the progress-saved wording when a position was folded", qm.Status)
	}
}

// --- resume prompt ------------------------------------------------------------------------

// resumeModel builds a model whose history carries a checkpoint for the URL the
// test will play, so the prompt has something to offer.
func resumeModel(t *testing.T) (Model, *blockingPlayer) {
	t.Helper()
	plays := newBlockingPlayer()
	hist := &trackingHistory{
		items: []store.HistoryItem{{ID: 1, Title: "A", URL: "https://youtu.be/a", ResumePositionMs: ptrI64(90000)}},
	}
	m := browseModel(t, Deps{Player: plays, History: hist})
	return m, plays
}

func TestResumePromptStagesModeAndYHonoursCheckpoint(t *testing.T) {
	m, plays := resumeModel(t)
	defer close(plays.release)

	m, cmd := startPlay(m, playItem{Title: "A", URL: "https://youtu.be/a"})
	if m.Resume == nil {
		t.Fatal("Resume = nil, want the checkpointed video staged for a prompt")
	}
	if m.Mode != ModeResume {
		t.Errorf("Mode = %v, want ModeResume", m.Mode)
	}
	if cmd != nil {
		t.Error("startPlay spawned a play while staging the resume prompt; nothing should launch until answered")
	}

	var cmd2 tea.Cmd
	m, cmd2 = m.Update(key("y"))
	if m.Resume != nil {
		t.Errorf("Resume = %+v after answering y, want cleared", m.Resume)
	}
	if m.Mode != ModePlaying || m.Playing == nil {
		t.Fatalf("after y: mode=%v playing=%+v, want a resumed play", m.Mode, m.Playing)
	}
	if m.Playing.StartPositionMs == nil || *m.Playing.StartPositionMs != 90000 {
		t.Errorf("StartPositionMs = %+v, want the checkpoint 90000", m.Playing.StartPositionMs)
	}
	go func() { _ = runCmd(t, cmd2) }()
	awaitPlay(t, plays)
	opts := <-plays.opts
	if opts.StartPositionMs == nil || *opts.StartPositionMs != 90000 {
		t.Errorf("player received StartPositionMs = %v, want 90000", opts.StartPositionMs)
	}
}

func TestResumePromptNStartsOver(t *testing.T) {
	m, plays := resumeModel(t)
	defer close(plays.release)

	m, _ = startPlay(m, playItem{Title: "A", URL: "https://youtu.be/a"})
	var cmd tea.Cmd
	m, cmd = m.Update(key("n"))
	if m.Resume != nil {
		t.Errorf("Resume = %+v after n, want cleared", m.Resume)
	}
	if m.Playing == nil {
		t.Fatal("Playing = nil after n, want a play")
	}
	if m.Playing.StartPositionMs != nil {
		t.Errorf("StartPositionMs = %+v after n, want nil (start over)", *m.Playing.StartPositionMs)
	}
	go func() { _ = runCmd(t, cmd) }()
	awaitPlay(t, plays)
}

func TestResumePromptEscCancelsWithoutRecording(t *testing.T) {
	m, plays := resumeModel(t)
	defer close(plays.release)
	hist := m.Deps.History.(*trackingHistory)
	before := hist.recordedCount()

	m, _ = startPlay(m, playItem{Title: "A", URL: "https://youtu.be/a"})
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if m.Resume != nil {
		t.Errorf("Resume = %+v after Esc, want cleared", m.Resume)
	}
	if m.Mode != ModeList {
		t.Errorf("Mode after Esc = %v, want the mode the play was started from", m.Mode)
	}
	waitFor(t, "no record on cancel", func() bool { return hist.recordedCount() == before })
	if got := hist.recordedCount(); got != before {
		t.Errorf("recorded %d plays, want no new history play on cancel", got-before)
	}
}

// TestResumePromptEscKeepsRunningPlayer: a running player behind a resume
// prompt for a *different* video must not be disturbed by cancelling it.
// playmark leaves `playing` untouched for exactly this reason.
func TestResumePromptEscKeepsRunningPlayer(t *testing.T) {
	plays := newBlockingPlayer()
	defer close(plays.release)
	hist := &trackingHistory{
		items: []store.HistoryItem{{ID: 1, Title: "B", URL: "https://youtu.be/b", ResumePositionMs: ptrI64(45000)}},
	}
	m := browseModel(t, Deps{Player: plays, History: hist})

	m, cmd1 := startPlay(m, playItem{Title: "A", URL: "https://youtu.be/a"})
	go func() { _ = runCmd(t, cmd1) }()
	awaitPlay(t, plays)
	m, _ = m.Update(playProgress{Ref: m.Playing.Ref, Stage: ProgressControl, Control: ControlReady})
	m, _ = m.Update(playProgress{Ref: m.Playing.Ref, Stage: ProgressPlaybackStage, StageName: player.StagePlaying})
	// The player is up and the user is browsing; now they play a different
	// video that has a saved checkpoint.
	m.Mode = ModeVideos
	runningRef := m.Playing.Ref

	m, _ = startPlay(m, playItem{Title: "B", URL: "https://youtu.be/b"})
	if m.Mode != ModeResume {
		t.Fatalf("Mode = %v, want ModeResume", m.Mode)
	}
	if m.Playing == nil || m.Playing.Ref != runningRef {
		t.Fatalf("resume prompt replaced the running play: %+v", m.Playing)
	}

	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if m.Playing == nil || m.Playing.Ref != runningRef {
		t.Errorf("Esc at the resume prompt disturbed the running player: %+v", m.Playing)
	}
	if m.Mode != ModeVideos {
		t.Errorf("Mode after Esc = %v, want the mode the prompt opened over", m.Mode)
	}
}

func TestQueueOriginHonoursCheckpointSilently(t *testing.T) {
	plays := newBlockingPlayer()
	defer close(plays.release)
	hist := &trackingHistory{
		items: []store.HistoryItem{
			{ID: 1, Title: "Q1", URL: "https://youtu.be/q1", ResumePositionMs: ptrI64(45000)},
		},
	}
	q := &fakeQueueStore{items: []store.QueueItem{
		{ID: 1, Title: "Q1", URL: "https://youtu.be/q1"},
	}}
	m := browseModel(t, Deps{Player: plays, Queue: q, History: hist})
	qm := openQueueLoaded(t, m)

	qm, cmd := startQueue(qm)
	if qm.Resume != nil {
		t.Errorf("queue origin staged a resume prompt: %+v, want silent checkpointing", qm.Resume)
	}
	if qm.Playing == nil || qm.Playing.StartPositionMs == nil || *qm.Playing.StartPositionMs != 45000 {
		t.Fatalf("Playing = %+v, want the checkpoint honoured silently", qm.Playing)
	}
	go func() { _ = runCmd(t, cmd) }()
	awaitPlay(t, plays)
}

func TestNoCheckpointNoPrompt(t *testing.T) {
	m := browseModel(t, Deps{Player: newBlockingPlayer(), History: &trackingHistory{}})
	defer close(m.Deps.Player.(*blockingPlayer).release)

	m, _ = startPlay(m, playItem{Title: "A", URL: "https://youtu.be/a"})
	if m.Resume != nil {
		t.Errorf("Resume = %+v with no checkpoint, want nil", m.Resume)
	}
	if m.Mode != ModePlaying {
		t.Errorf("Mode = %v, want ModePlaying straight through", m.Mode)
	}
}

// TestProgressEventsMapToTUIStages: the player progress callback converts
// backend Events into the TUI's progress messages.
func TestProgressEventsMapToTUIStages(t *testing.T) {
	raw, ok := progressMsgFor("r1", player.Event{Kind: player.EventStage, Stage: player.StagePlaying})
	msg, _ := raw.(playProgress)
	if !ok || msg.Stage != ProgressPlaybackStage || msg.StageName != player.StagePlaying || msg.Ref != "r1" {
		t.Errorf("stage event → %+v, ok=%v", raw, ok)
	}
	raw, ok = progressMsgFor("r1", player.Event{Kind: player.EventControl, Control: player.ControlReady})
	msg, _ = raw.(playProgress)
	if !ok || msg.Stage != ProgressControl || msg.Control != ControlReady {
		t.Errorf("control event → %+v, ok=%v", raw, ok)
	}
	raw, ok = progressMsgFor("r1", player.Event{Kind: player.EventCheckpoint, PositionMs: 1000, DurationMs: 5000})
	msg, _ = raw.(playProgress)
	if !ok || msg.Stage != ProgressPosition || msg.PositionMs != 1000 || msg.DurationMs != 5000 {
		t.Errorf("checkpoint event → %+v, ok=%v", raw, ok)
	}
	raw, ok = progressMsgFor("r1", player.Event{Kind: player.EventPaused, Paused: true})
	msg, _ = raw.(playProgress)
	if !ok || msg.Stage != ProgressPaused || !msg.Paused {
		t.Errorf("paused event → %+v, ok=%v", raw, ok)
	}
	if _, ok := progressMsgFor("r1", player.Event{Kind: player.EventClearCheckpoint}); ok {
		t.Error("clear-checkpoint event should not produce a TUI progress message")
	}
}

// TestCheckpointEventsWriteHistoryFromTask: checkpoint events inside the
// player call persist through HistoryStore.UpdateCheckpoint.
func TestCheckpointEventsWriteHistoryFromTask(t *testing.T) {
	hist := &trackingHistory{}
	plays := &progressPlayer{events: []player.Event{
		{Kind: player.EventCheckpoint, PositionMs: 12000, DurationMs: 300000},
	}}
	m := browseModel(t, Deps{Player: plays, History: hist})

	_, cmd := startPlay(m, playItem{Title: "A", URL: "https://youtu.be/a"})
	runCmd(t, cmd)
	if hist.checkpointCount() != 1 {
		t.Fatalf("checkpoint writes = %d, want 1", hist.checkpointCount())
	}
	hist.mu.Lock()
	url := hist.checkpointURL[0]
	hist.mu.Unlock()
	if url != "https://youtu.be/a" {
		t.Errorf("checkpoint url = %q, want the played URL", url)
	}
	pos, dur := hist.lastCheckpoint()
	if pos == nil || *pos != 12000 || dur == nil || *dur != 300000 {
		t.Errorf("checkpoint = (%v, %v), want (12000, 300000)", pos, dur)
	}
}

// progressPlayer emits a fixed list of progress Events then completes.
type progressPlayer struct {
	events     []player.Event
	executable string
}

func (p *progressPlayer) Play(ctx context.Context, url string, opts player.Opts) (player.Result, error) {
	for _, e := range p.events {
		if opts.Progress != nil {
			opts.Progress(e)
		}
	}
	return player.Result{Reason: player.ReasonCompleted}, nil
}
func (p *progressPlayer) PlayLocal(ctx context.Context, path string, opts player.Opts) (player.Result, error) {
	return p.Play(ctx, path, opts)
}
func (p *progressPlayer) Executable() string {
	if p.executable != "" {
		return p.executable
	}
	return "progressplayer"
}

// --- review fix coverage ---------------------------------------------------------------

// returnModeFor must map the h/queue modals to their underlying browse modes
// rather than restoring the user INTO the modal (playmark return_mode/2).
func TestReturnModeForMapsModalsToUnderlyingModes(t *testing.T) {
	base := browseModel(t, Deps{})
	base.Mode = ModeHistory
	base.HistoryReturn = ModeVideos
	if got := returnModeFor(base, OriginBrowse); got != ModeVideos {
		t.Errorf("history play return mode = %v, want ModeVideos (the mode history opened over)", got)
	}

	base.Mode = ModeQueueManage
	base.QueueReturn = ModeExplore
	if got := returnModeFor(base, OriginBrowse); got != ModeExplore {
		t.Errorf("queue modal play return mode = %v, want ModeExplore", got)
	}

	base.Mode = ModeList
	if got := returnModeFor(base, OriginBrowse); got != ModeList {
		t.Errorf("list play return mode = %v, want ModeList", got)
	}
}

// A play started from the History modal must restore the mode the modal was
// opened over when it completes while the TUI is still locked.
func TestHistoryPlayReturnModeRestoresUnderlyingMode(t *testing.T) {
	plays := &progressPlayer{}
	m := browseModel(t, Deps{Player: plays, History: &trackingHistory{}})
	m.Mode = ModeHistory
	m.HistoryReturn = ModeVideos
	m.History = []store.HistoryItem{{ID: 1, Title: "A", URL: "https://youtu.be/a"}}
	m.HistorySelected = 0

	m, cmd := replaySelectedHistory(m)
	if m.Playing == nil || m.Playing.ReturnMode != ModeVideos {
		t.Fatalf("Playing = %+v, want return mode ModeVideos", m.Playing)
	}
	go func() { _ = runCmd(t, cmd) }()
	m, _ = m.Update(playResult{Ref: m.Playing.Ref, Status: PlayCompleted})
	if m.Mode != ModeVideos {
		t.Errorf("Mode after history play completed = %v, want ModeVideos (not the history modal)", m.Mode)
	}
}

// When the queue drains, the TUI must leave ModePlaying and return to the
// mode the queue modal opened over (playmark's finished_mode/2).
func TestQueueOriginDrainedRestoresReturnMode(t *testing.T) {
	plays := newBlockingPlayer()
	defer close(plays.release)
	q := &fakeQueueStore{items: []store.QueueItem{
		{ID: 1, Title: "Q1", URL: "https://youtu.be/q1"},
	}}
	m := browseModel(t, Deps{Player: plays, Queue: q, History: &trackingHistory{}})
	m.Mode = ModeExplore
	qm := openQueueLoaded(t, m)
	if qm.QueueReturn != ModeExplore {
		t.Fatalf("QueueReturn = %v, want ModeExplore", qm.QueueReturn)
	}

	qm, cmd := startQueue(qm)
	go func() { _ = runCmd(t, cmd) }()
	awaitPlay(t, plays)

	qm, _ = qm.Update(playResult{Ref: qm.Playing.Ref, Status: PlayCompleted})
	if len(qm.Queue) != 0 {
		t.Fatalf("Queue = %+v, want drained", qm.Queue)
	}
	if qm.Mode != ModeExplore {
		t.Errorf("Mode after drain = %v, want ModeExplore (not ModePlaying)", qm.Mode)
	}
	if qm.Playing != nil {
		t.Errorf("Playing after drain = %+v, want nil", qm.Playing)
	}
}

// advanceQueue removes the exact item that was played (by QueueID), not
// whatever currently sits at the head of the in-memory queue.
func TestQueueAdvanceRemovesPlayedItemByID(t *testing.T) {
	plays := newBlockingPlayer()
	defer close(plays.release)
	q := &fakeQueueStore{items: []store.QueueItem{
		{ID: 10, Title: "Q1", URL: "https://youtu.be/q1"},
		{ID: 20, Title: "Q2", URL: "https://youtu.be/q2"},
	}}
	m := browseModel(t, Deps{Player: plays, Queue: q, History: &trackingHistory{}})
	qm := openQueueLoaded(t, m)

	qm, cmd := startQueue(qm)
	go func() { _ = runCmd(t, cmd) }()
	awaitPlay(t, plays)
	if qm.Playing.QueueID != 10 {
		t.Fatalf("Playing.QueueID = %d, want 10", qm.Playing.QueueID)
	}
	// The queue is reordered while the first item plays: the played item
	// (ID 10) is no longer at the head.
	q.items = []store.QueueItem{
		{ID: 20, Title: "Q2", URL: "https://youtu.be/q2"},
		{ID: 10, Title: "Q1", URL: "https://youtu.be/q1"},
	}
	qm.Queue = append([]store.QueueItem(nil), q.items...)

	qm, _ = qm.Update(playResult{Ref: qm.Playing.Ref, Status: PlayCompleted})
	if len(qm.Queue) != 1 || qm.Queue[0].ID != 20 {
		t.Errorf("Queue = %+v, want the played item (ID 10) removed and Q2 kept", qm.Queue)
	}
	if qm.Playing == nil || qm.Playing.QueueID != 20 {
		t.Errorf("Playing = %+v, want the next queue item (ID 20)", qm.Playing)
	}
}

// ffplay has no end-reason classification and returns ReasonUnknown on a clean
// exit; a queue-origin ffplay play must still advance the queue (playmark's
// playback_actions do_handle_result ffplay clause).
func TestFfplayQueueOriginUnknownExitAdvancesQueue(t *testing.T) {
	plays := &progressPlayer{executable: "ffplay"}
	q := &fakeQueueStore{items: []store.QueueItem{
		{ID: 1, Title: "Q1", URL: "https://youtu.be/q1"},
		{ID: 2, Title: "Q2", URL: "https://youtu.be/q2"},
	}}
	m := browseModel(t, Deps{Player: plays, Queue: q, History: &trackingHistory{}})
	qm := openQueueLoaded(t, m)

	qm, cmd := startQueue(qm)
	go func() { _ = runCmd(t, cmd) }()
	// Wait for the spawned launch to complete so the model reflects the play.
	waitFor(t, "play result", func() bool { return qm.Playing != nil })
	// The queue head completed with an unknown reason (ffplay's clean exit).
	qm, _ = qm.Update(playResult{Ref: qm.Playing.Ref, Status: PlayUnknown})
	if len(qm.Queue) != 1 || qm.Queue[0].URL != "https://youtu.be/q2" {
		t.Errorf("Queue = %+v, want the played head removed and Q2 at the front", qm.Queue)
	}
	if qm.Playing == nil || qm.Playing.Title != "Q2" {
		t.Errorf("Playing = %+v, want Q2 playing next", qm.Playing)
	}
}

// A non-ffplay player's PlayUnknown does NOT advance the queue.
func TestNonFfplayQueueOriginUnknownExitDoesNotAdvance(t *testing.T) {
	plays := newBlockingPlayer()
	defer close(plays.release)
	q := &fakeQueueStore{items: []store.QueueItem{
		{ID: 1, Title: "Q1", URL: "https://youtu.be/q1"},
		{ID: 2, Title: "Q2", URL: "https://youtu.be/q2"},
	}}
	m := browseModel(t, Deps{Player: plays, Queue: q, History: &trackingHistory{}})
	qm := openQueueLoaded(t, m)

	qm, cmd := startQueue(qm)
	go func() { _ = runCmd(t, cmd) }()
	awaitPlay(t, plays)

	qm, _ = qm.Update(playResult{Ref: qm.Playing.Ref, Status: PlayUnknown})
	if len(qm.Queue) != 2 {
		t.Errorf("Queue = %+v, want both items kept for a non-ffplay unknown exit", qm.Queue)
	}
}

// The history Record happens inside the spawned playback task, not
// synchronously in Update.
func TestHistoryRecordHappensInPlaybackTask(t *testing.T) {
	hist := &trackingHistory{}
	plays := newBlockingPlayer()
	defer close(plays.release)
	m := browseModel(t, Deps{Player: plays, History: hist})

	m, cmd := startPlay(m, playItem{Title: "A", URL: "https://youtu.be/a"})
	if n := hist.recordedCount(); n != 0 {
		t.Fatalf("Record called %d times synchronously in startPlay; want it in the playback goroutine", n)
	}
	go func() { _ = runCmd(t, cmd) }()
	awaitPlay(t, plays)
	waitFor(t, "history record", func() bool { return hist.recordedCount() == 1 })
	hist.mu.Lock()
	rec := hist.recorded[0]
	hist.mu.Unlock()
	if rec.URL != "https://youtu.be/a" || rec.Title != "A" {
		t.Errorf("recorded = %+v, want the played item", rec)
	}
}

// A failed history Record is reported as a footer status message through the
// program sender, never by mutating the Model from the goroutine.
func TestHistoryRecordFailureReportsStatusMessage(t *testing.T) {
	hist := &failingHistory{}
	plays := &progressPlayer{}
	m := browseModel(t, Deps{Player: plays, History: hist})

	got := make(chan string, 1)
	setProgramSender(func(msg tea.Msg) {
		if sm, ok := msg.(playStatusMsg); ok {
			select {
			case got <- sm.Text:
			default:
			}
		}
	})
	defer setProgramSender(nil)

	_, cmd := startPlay(m, playItem{Title: "A", URL: "https://youtu.be/a"})
	go func() { _ = runCmd(t, cmd) }()
	select {
	case msg := <-got:
		if !strings.HasPrefix(msg, "Could not record history: ") {
			t.Errorf("status msg = %q, want the record-failure prefix", msg)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no playStatusMsg delivered")
	}
}

// deliverProgress never blocks the playback goroutine even when the program's
// Send is blocked (finding 7): the queue absorbs messages and a dedicated
// goroutine drains it.
func TestDeliverProgressDoesNotBlockWhenSenderBlocks(t *testing.T) {
	release := make(chan struct{})
	calls := make(chan struct{}, 100)
	setProgramSender(func(msg tea.Msg) {
		<-release
		calls <- struct{}{}
	})
	defer func() {
		close(release)
		setProgramSender(nil)
	}()

	done := make(chan struct{})
	go func() {
		for i := 0; i < progressQueueSize+10; i++ {
			deliverProgress(playProgress{Ref: "r", Stage: ProgressPosition})
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("deliverProgress blocked on a blocked program sender")
	}
}

// seedControl uses a positive allow-list: mpv and vlc are pending until their
// control socket reports, everything else (ffplay, unknown, nil) is none.
func TestSeedControlPositiveAllowList(t *testing.T) {
	cases := []struct {
		name string
		p    player.Player
		want ControlState
	}{
		{"mpv", executablesPlayer{"mpv"}, ControlPending},
		{"vlc", executablesPlayer{"vlc"}, ControlPending},
		{"ffplay", executablesPlayer{"ffplay"}, ControlNone},
		{"unknown", executablesPlayer{"mpv-custom"}, ControlNone},
		{"nil", nil, ControlNone},
	}
	for _, tc := range cases {
		if got := seedControl(tc.p); got != tc.want {
			t.Errorf("seedControl(%s) = %v, want %v", tc.name, got, tc.want)
		}
	}
}

type executablesPlayer struct{ name string }

func (p executablesPlayer) Play(ctx context.Context, url string, opts player.Opts) (player.Result, error) {
	return player.Result{}, nil
}
func (p executablesPlayer) PlayLocal(ctx context.Context, path string, opts player.Opts) (player.Result, error) {
	return player.Result{}, nil
}
func (p executablesPlayer) Executable() string { return p.name }

// stopPlayer must wait for the play's final checkpoint (written from the
// progress callback before the player call returns) before returning.
func TestStopPlayerWaitsForCheckpointWrite(t *testing.T) {
	oldWait := stopPlayerWait
	stopPlayerWait = 2 * time.Second
	defer func() { stopPlayerWait = oldWait }()

	hist := &trackingHistory{}
	plays := &checkpointOnStopPlayer{entered: make(chan struct{})}
	m := browseModel(t, Deps{Player: plays, History: hist})

	m, cmd := startPlay(m, playItem{Title: "A", URL: "https://youtu.be/a"})
	go func() { _ = runCmd(t, cmd) }()
	select {
	case <-plays.entered:
	case <-time.After(2 * time.Second):
		t.Fatal("player never entered")
	}
	m, _ = m.Update(playProgress{Ref: m.Playing.Ref, Stage: ProgressControl, Control: ControlReady})

	m, stopCmd := stopPlayer(m)
	if m.Playing != nil {
		t.Errorf("Playing = %+v after stopPlayer, want nil", m.Playing)
	}
	if _, ok := runCmd(t, stopCmd).(tea.QuitMsg); !ok {
		t.Fatal("stopPlayer cmd did not deliver tea.QuitMsg")
	}
	if hist.checkpointCount() != 1 {
		t.Fatalf("checkpoint writes by the time stopPlayer's wait finished = %d, want 1", hist.checkpointCount())
	}
	pos, dur := hist.lastCheckpoint()
	if pos == nil || *pos != 42000 || dur == nil || *dur != 300000 {
		t.Errorf("checkpoint = (%v, %v), want (42000, 300000)", pos, dur)
	}
}

// checkpointOnStopPlayer emits a checkpoint event when its ctx is cancelled,
// then returns ReasonStopped — the shape a real mpv/VLC play has when the
// socket quit lands.
type checkpointOnStopPlayer struct {
	entered chan struct{}
}

func (p *checkpointOnStopPlayer) Play(ctx context.Context, url string, opts player.Opts) (player.Result, error) {
	if p.entered != nil {
		close(p.entered)
	}
	<-ctx.Done()
	if opts.Progress != nil {
		opts.Progress(player.Event{Kind: player.EventCheckpoint, PositionMs: 42000, DurationMs: 300000})
	}
	return player.Result{Reason: player.ReasonStopped}, nil
}
func (p *checkpointOnStopPlayer) PlayLocal(ctx context.Context, path string, opts player.Opts) (player.Result, error) {
	return p.Play(ctx, path, opts)
}
func (p *checkpointOnStopPlayer) Executable() string { return "mpv" }

// failingHistory's Record always errors.
type failingHistory struct{ fakeHistoryStore }

func (f *failingHistory) Record(item store.HistoryItem) (store.HistoryItem, error) {
	return store.HistoryItem{}, errors.New("disk full")
}

// q with a player running stops the player (waiting for its checkpoint) and
// quits, over the playmark @stop_modes allow-list. A q in a text field is not
// intercepted.
func TestQWithRunningPlayerStopsAndQuits(t *testing.T) {
	oldWait := stopPlayerWait
	stopPlayerWait = 10 * time.Millisecond
	defer func() { stopPlayerWait = oldWait }()

	plays := newBlockingPlayer()
	defer close(plays.release)
	hist := &trackingHistory{}
	m := browseModel(t, Deps{Player: plays, History: hist})

	m, cmd := startPlay(m, playItem{Title: "A", URL: "https://youtu.be/a"})
	go func() { _ = runCmd(t, cmd) }()
	awaitPlay(t, plays)
	m, _ = m.Update(playProgress{Ref: m.Playing.Ref, Stage: ProgressControl, Control: ControlReady})
	m, _ = m.Update(playProgress{Ref: m.Playing.Ref, Stage: ProgressPlaybackStage, StageName: player.StagePlaying})

	m2, quitCmd := m.Update(key("q"))
	if m2.Playing != nil {
		t.Errorf("Playing = %+v after q, want nil", m2.Playing)
	}
	if quitCmd == nil {
		t.Fatal("q with a running player returned nil cmd, want tea.Quit")
	}
	if _, ok := quitCmd().(tea.QuitMsg); !ok {
		t.Errorf("q returned %T, want tea.QuitMsg", quitCmd())
	}
	select {
	case <-plays.cancelled:
	case <-time.After(2 * time.Second):
		t.Error("q did not cancel the running play")
	}
}

// X in a browse mode with a player running sends stop and stays; without a
// player it is an ordinary no-op key.
func TestXKeyStopsPlayerAndStays(t *testing.T) {
	plays := newBlockingPlayer()
	defer close(plays.release)
	m := browseModel(t, Deps{Player: plays, History: &trackingHistory{}})

	m, cmd := startPlay(m, playItem{Title: "A", URL: "https://youtu.be/a"})
	go func() { _ = runCmd(t, cmd) }()
	awaitPlay(t, plays)
	m, _ = m.Update(playProgress{Ref: m.Playing.Ref, Stage: ProgressControl, Control: ControlReady})
	m, _ = m.Update(playProgress{Ref: m.Playing.Ref, Stage: ProgressPlaybackStage, StageName: player.StagePlaying})

	m2, _ := m.Update(key("X"))
	if m2.Playing == nil {
		t.Error("X cleared Playing; stopPlaying must leave it for the ordinary result path")
	}
	if m2.Status == nil || *m2.Status != "Stopping playback…" {
		t.Errorf("Status = %v, want the stop acknowledgement", m2.Status)
	}
	select {
	case <-plays.cancelled:
	case <-time.After(2 * time.Second):
		t.Error("X did not cancel the running play")
	}
}

// q in a text field (ModeSearchInput etc.) with a player running is not
// intercepted as a stop; the keystroke edits the text.
func TestQInTextFieldWithRunningPlayerEditsText(t *testing.T) {
	plays := newBlockingPlayer()
	defer close(plays.release)
	m := browseModel(t, Deps{Player: plays, History: &trackingHistory{}})

	m, cmd := startPlay(m, playItem{Title: "A", URL: "https://youtu.be/a"})
	go func() { _ = runCmd(t, cmd) }()
	awaitPlay(t, plays)
	m, _ = m.Update(playProgress{Ref: m.Playing.Ref, Stage: ProgressControl, Control: ControlReady})
	m, _ = m.Update(playProgress{Ref: m.Playing.Ref, Stage: ProgressPlaybackStage, StageName: player.StagePlaying})

	m.Mode = ModeSearchInput
	m.SearchQuery = ""
	m.Input = ""
	m2, _ := m.Update(key("q"))
	if m2.Playing == nil {
		t.Error("q in a text field stopped the player; it should only edit the text")
	}
	if m2.Input != "q" {
		t.Errorf("Input = %q, want q typed into the field", m2.Input)
	}
}

// --- fix round 2 coverage ----------------------------------------------------------------

// History.Record runs in the playback goroutine and its persisted row (with
// the store-assigned ID) is delivered back through Update: the provisional
// zero-ID in-memory row is replaced, so removing it calls Remove(<real id>)
// rather than Remove(0).
func TestHistoryRecordedMessageFillsInRealID(t *testing.T) {
	hist := &idHistoryStore{items: []store.HistoryItem{
		{ID: 1, Title: "Old", URL: "https://youtu.be/old"},
	}}
	plays := &progressPlayer{}
	m := browseModel(t, Deps{Player: plays, History: hist})

	m, cmd := startPlay(m, playItem{Title: "A", URL: "https://youtu.be/a"})
	// The provisional in-memory row exists immediately but has not been persisted yet.
	if len(m.History) == 0 || m.History[0].URL != "https://youtu.be/a" {
		t.Fatalf("History after startPlay = %+v, want the provisional played row on top", m.History)
	}
	if m.History[0].ID != 0 {
		t.Errorf("provisional row ID = %d, want 0 before the store returns", m.History[0].ID)
	}

	msg := runCmd(t, cmd)
	if rec, ok := msg.(playResult); !ok || rec.Err != nil {
		t.Fatalf("play cmd returned %T %+v, want a clean playResult", msg, msg)
	}

	// The persisted row (ID 2, assigned by the store) arrives as its own message.
	persisted := hist.persisted()
	if len(persisted) != 1 || persisted[0].ID != 2 {
		t.Fatalf("store persisted %+v, want one row with ID 2", persisted)
	}
	m, _ = m.Update(historyRecordedMsg{URL: "https://youtu.be/a", Item: persisted[0]})
	if len(m.History) != 2 || m.History[0].URL != "https://youtu.be/a" || m.History[0].ID != 2 {
		t.Fatalf("History after historyRecordedMsg = %+v, want the played row on top with ID 2", m.History)
	}

	// Open the history modal and remove the top row: Remove must be called
	// with the real ID, never 0.
	h := openHistoryLoaded(t, m)
	h.HistorySelected = 0
	h, _ = h.Update(key("d"))
	h, rcmd := h.Update(key("y"))
	h, _ = h.Update(runCmd(t, rcmd))
	if len(hist.removed) != 1 || hist.removed[0] != 2 {
		t.Errorf("removed ids = %v, want [2] (the persisted ID, not 0)", hist.removed)
	}
}

// idHistoryStore assigns real auto-increment IDs on Record and records
// Remove calls, mirroring the concrete HistoryStore's upsert.
type idHistoryStore struct {
	items    []store.HistoryItem
	nextID   int64
	recorded []store.HistoryItem
	removed  []int64
}

func (f *idHistoryStore) List() ([]store.HistoryItem, error) {
	return append([]store.HistoryItem(nil), f.items...), nil
}
func (f *idHistoryStore) Record(item store.HistoryItem) (store.HistoryItem, error) {
	maxID := f.nextID
	for _, it := range f.items {
		if it.ID > maxID {
			maxID = it.ID
		}
	}
	f.nextID = maxID + 1
	item.ID = f.nextID
	for i := range f.items {
		if f.items[i].URL == item.URL {
			item.ResumePositionMs = f.items[i].ResumePositionMs
			item.DurationMs = f.items[i].DurationMs
			f.items[i] = item
			f.recorded = append(f.recorded, item)
			return item, nil
		}
	}
	f.items = append([]store.HistoryItem{item}, f.items...)
	f.recorded = append(f.recorded, item)
	return item, nil
}
func (f *idHistoryStore) UpdateCheckpoint(url string, resumePositionMs, durationMs *int64) error {
	return nil
}
func (f *idHistoryStore) Remove(id int64) error {
	f.removed = append(f.removed, id)
	for i, it := range f.items {
		if it.ID == id {
			f.items = append(f.items[:i], f.items[i+1:]...)
			break
		}
	}
	return nil
}
func (f *idHistoryStore) Clear() error { f.items = nil; return nil }
func (f *idHistoryStore) persisted() []store.HistoryItem {
	return append([]store.HistoryItem(nil), f.recorded...)
}

// q with a running play from inside the history modal stops the player and
// quits (ModeHistory is in the stop-mode allow-list). The modal return mode
// (HistoryReturn) is preserved in the model, though the program is quitting.
func TestQFromHistoryModalWithRunningPlayerStopsAndQuits(t *testing.T) {
	oldWait := stopPlayerWait
	stopPlayerWait = 10 * time.Millisecond
	defer func() { stopPlayerWait = oldWait }()

	plays := newBlockingPlayer()
	defer close(plays.release)
	m := browseModel(t, Deps{Player: plays, History: &trackingHistory{}})

	m, cmd := startPlay(m, playItem{Title: "A", URL: "https://youtu.be/a"})
	go func() { _ = runCmd(t, cmd) }()
	awaitPlay(t, plays)
	m, _ = m.Update(playProgress{Ref: m.Playing.Ref, Stage: ProgressControl, Control: ControlReady})
	m, _ = m.Update(playProgress{Ref: m.Playing.Ref, Stage: ProgressPlaybackStage, StageName: player.StagePlaying})
	m.Mode = ModeVideos
	hm := openHistoryLoaded(t, m)
	if hm.Mode != ModeHistory || hm.HistoryReturn != ModeVideos {
		t.Fatalf("history modal: mode=%v return=%v", hm.Mode, hm.HistoryReturn)
	}

	after, quitCmd := hm.Update(key("q"))
	if after.Playing != nil {
		t.Errorf("Playing = %+v after q, want nil (stopPlayer cleared it)", after.Playing)
	}
	if after.HistoryReturn != ModeVideos {
		t.Errorf("HistoryReturn = %v after q, want ModeVideos preserved", after.HistoryReturn)
	}
	if quitCmd == nil {
		t.Fatal("q from history modal with a running player returned nil cmd, want tea.Quit")
	}
	if _, ok := quitCmd().(tea.QuitMsg); !ok {
		t.Errorf("q returned %T, want tea.QuitMsg", quitCmd())
	}
	select {
	case <-plays.cancelled:
	case <-time.After(2 * time.Second):
		t.Error("q did not cancel the running play")
	}
}

// q with a running play from inside the queue modal behaves the same way.
func TestQFromQueueModalWithRunningPlayerStopsAndQuits(t *testing.T) {
	oldWait := stopPlayerWait
	stopPlayerWait = 10 * time.Millisecond
	defer func() { stopPlayerWait = oldWait }()

	plays := newBlockingPlayer()
	defer close(plays.release)
	m := browseModel(t, Deps{Player: plays, History: &trackingHistory{}})

	m, cmd := startPlay(m, playItem{Title: "A", URL: "https://youtu.be/a"})
	go func() { _ = runCmd(t, cmd) }()
	awaitPlay(t, plays)
	m, _ = m.Update(playProgress{Ref: m.Playing.Ref, Stage: ProgressControl, Control: ControlReady})
	m, _ = m.Update(playProgress{Ref: m.Playing.Ref, Stage: ProgressPlaybackStage, StageName: player.StagePlaying})
	qm := openQueueLoaded(t, m)

	after, quitCmd := qm.Update(key("q"))
	if after.Playing != nil {
		t.Errorf("Playing = %+v after q, want nil", after.Playing)
	}
	if quitCmd == nil {
		t.Fatal("q from queue modal with a running player returned nil cmd, want tea.Quit")
	}
	if _, ok := quitCmd().(tea.QuitMsg); !ok {
		t.Errorf("q returned %T, want tea.QuitMsg", quitCmd())
	}
	select {
	case <-plays.cancelled:
	case <-time.After(2 * time.Second):
		t.Error("q did not cancel the running play")
	}
}

// Esc during preparation of a play started from the history modal restores
// HistoryReturn, not ModeHistory (the resolved ReturnMode is what
// handlePlayingKey uses).
func TestEscDuringPreparationFromHistoryRestoresHistoryReturn(t *testing.T) {
	plays := newBlockingPlayer()
	defer close(plays.release)
	m := browseModel(t, Deps{Player: plays, History: &trackingHistory{}})
	m.Mode = ModeVideos
	m.HistoryReturn = ModeVideos
	m.Mode = ModeHistory
	m.History = []store.HistoryItem{{ID: 1, Title: "A", URL: "https://youtu.be/a"}}
	m.HistorySelected = 0

	m, cmd := replaySelectedHistory(m)
	if m.Mode != ModePlaying || m.Playing == nil {
		t.Fatalf("after replay: mode=%v playing=%+v, want ModePlaying", m.Mode, m.Playing)
	}
	if m.Playing.ReturnMode != ModeVideos {
		t.Fatalf("Playing.ReturnMode = %v, want ModeVideos", m.Playing.ReturnMode)
	}
	go func() { _ = runCmd(t, cmd) }()
	awaitPlay(t, plays)

	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if m.Mode != ModeVideos {
		t.Errorf("Mode after Esc = %v, want ModeVideos (HistoryReturn), not ModeHistory", m.Mode)
	}
}

// returnModeFor with OriginQueue and an empty QueueReturn falls back to the
// current mode rather than discarding it.
func TestReturnModeForQueueOriginWithoutQueueReturnFallsBackToCurrentMode(t *testing.T) {
	m := browseModel(t, Deps{})
	m.Mode = ModeVideos
	m.QueueReturn = ""
	if got := returnModeFor(m, OriginQueue); got != ModeVideos {
		t.Errorf("returnModeFor(OriginQueue, empty QueueReturn) = %v, want ModeVideos", got)
	}
}

// The persisted history row is delivered through the program sender (the
// same path Run installs) and folded by Update: end-to-end, a play whose
// store assigns ID 2 leaves the in-memory row with ID 2.
func TestHistoryRecordedDeliveredThroughProgramSender(t *testing.T) {
	hist := &idHistoryStore{items: []store.HistoryItem{
		{ID: 1, Title: "Old", URL: "https://youtu.be/old"},
	}}
	plays := &progressPlayer{}
	m := browseModel(t, Deps{Player: plays, History: hist})

	delivered := make(chan tea.Msg, 16)
	setProgramSender(func(msg tea.Msg) { delivered <- msg })
	defer setProgramSender(nil)

	m, cmd := startPlay(m, playItem{Title: "A", URL: "https://youtu.be/a"})
	go func() { _ = runCmd(t, cmd) }()

	var recorded tea.Msg
	deadline := time.After(2 * time.Second)
	for recorded == nil {
		select {
		case msg := <-delivered:
			if _, ok := msg.(historyRecordedMsg); ok {
				recorded = msg
			}
		case <-deadline:
			t.Fatal("historyRecordedMsg was never delivered")
		}
	}
	m, _ = m.Update(recorded)
	if m.History[0].URL != "https://youtu.be/a" || m.History[0].ID != 2 {
		t.Errorf("History[0] = %+v, want URL A with ID 2", m.History[0])
	}
}

// TestProgressChaptersEventMapsAndRenders: the caption probe's chapter count
// travels as an EventChapters progress event, lands on Playing.Chapters, and
// renders in the preparation panel.
func TestProgressChaptersEventMapsAndRenders(t *testing.T) {
	raw, ok := progressMsgFor("r1", player.Event{Kind: player.EventChapters, Chapters: 12})
	msg, _ := raw.(playProgress)
	if !ok || msg.Stage != ProgressChapters || msg.Chapters != 12 || msg.Ref != "r1" {
		t.Fatalf("chapters event → %+v, ok=%v", raw, ok)
	}

	m := browseModel(t, Deps{})
	ref := "play-1"
	m.Mode = ModePlaying
	m.Playing = &Playing{Ref: ref, Title: "Long Video", Control: ControlPending}
	m, _ = m.Update(playProgress{Ref: ref, Stage: ProgressChapters, Chapters: 12})
	if m.Playing.Chapters == nil || *m.Playing.Chapters != 12 {
		t.Fatalf("Playing.Chapters = %v, want 12", m.Playing.Chapters)
	}
	out := View(m)
	if !strings.Contains(out, "12 chapters") {
		t.Errorf("View output missing chapter count:\n%s", out)
	}
}
