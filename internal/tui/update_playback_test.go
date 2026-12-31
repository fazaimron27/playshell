package tui

import (
	"context"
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
	plays   chan string
	release chan struct{} // closed once to let everything through
}

func newBlockingPlayer() *blockingPlayer {
	return &blockingPlayer{plays: make(chan string, 8), release: make(chan struct{})}
}

func (f *blockingPlayer) play(ctx context.Context, target string) (player.Result, error) {
	select {
	case f.plays <- target:
	case <-ctx.Done():
		return player.Result{Reason: player.ReasonStopped}, ctx.Err()
	}
	select {
	case <-f.release:
		return player.Result{Reason: player.ReasonCompleted}, nil
	case <-ctx.Done():
		return player.Result{Reason: player.ReasonStopped}, nil
	}
}

func (f *blockingPlayer) Play(ctx context.Context, url string, opts player.Opts) (player.Result, error) {
	return f.play(ctx, url)
}

func (f *blockingPlayer) PlayLocal(ctx context.Context, path string, opts player.Opts) (player.Result, error) {
	return f.play(ctx, path)
}

func (f *blockingPlayer) Executable() string { return "blockplayer" }

// trackingHistory records the Record and UpdateCheckpoint calls the play funnel
// must make, with the payloads they carried.
type trackingHistory struct {
	items         []store.HistoryItem
	recorded      []store.HistoryItem
	checkpointURL []string
	checkpointPos []*int64
	checkpointDur []*int64
}

func (f *trackingHistory) List() ([]store.HistoryItem, error) { return f.items, nil }
func (f *trackingHistory) Record(item store.HistoryItem) (store.HistoryItem, error) {
	f.recorded = append(f.recorded, item)
	item.ID = int64(len(f.recorded))
	f.items = append(f.items, item)
	return item, nil
}
func (f *trackingHistory) UpdateCheckpoint(url string, resumePositionMs, durationMs *int64) error {
	f.checkpointURL = append(f.checkpointURL, url)
	f.checkpointPos = append(f.checkpointPos, resumePositionMs)
	f.checkpointDur = append(f.checkpointDur, durationMs)
	return nil
}
func (f *trackingHistory) Remove(id int64) error { return nil }
func (f *trackingHistory) Clear() error          { return nil }

func ptrI64(v int64) *int64 { return &v }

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
	if len(hist.recorded) != 1 || hist.recorded[0].URL != "https://youtu.be/a" || hist.recorded[0].Title != "A" {
		t.Errorf("recorded = %+v, want the play recorded before it starts", hist.recorded)
	}
	if cmd == nil {
		t.Fatal("startPlay returned nil cmd, want a spawned play")
	}
	go func() { _ = runCmd(t, cmd) }()
	if got := awaitPlay(t, plays); got != "https://youtu.be/a" {
		t.Errorf("player got %q, want the play's URL", got)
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
	if len(hist.recorded) != 1 || !hist.recorded[0].Local {
		t.Errorf("recorded = %+v, want the local flag carried", hist.recorded)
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
	if len(hist.recorded) != 1 {
		t.Errorf("recorded = %+v, want only the first play recorded", hist.recorded)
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
	if second.Status == nil || *second.Status != "Can't be interrupted" {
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
	if second.Status == nil || *second.Status != "Can't be interrupted" {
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
	if stopped.Status == nil || *stopped.Status != "Stopping playback..." {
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
	if stopped.Status == nil || *stopped.Status != "Can't be interrupted" {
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
	if len(hist.checkpointURL) != 1 || hist.checkpointURL[0] != "https://youtu.be/a" {
		t.Errorf("checkpoint urls = %v, want the played URL", hist.checkpointURL)
	}
	if hist.checkpointPos[0] == nil || *hist.checkpointPos[0] != 61000 {
		t.Errorf("checkpoint position = %+v, want 61000", hist.checkpointPos[0])
	}
	if hist.checkpointDur[0] == nil || *hist.checkpointDur[0] != 300000 {
		t.Errorf("checkpoint duration = %+v, want 300000", hist.checkpointDur[0])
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
	before := len(hist.checkpointURL)
	// No position ever folds; the play then stops. Writing nil here would
	// wipe whatever checkpoint exists; a stop with no position must not call
	// UpdateCheckpoint at all.
	m, _ = m.Update(playResult{Ref: m.Playing.Ref, Status: PlayStopped})
	if len(hist.checkpointURL) != before {
		t.Errorf("UpdateCheckpoint called (%v) with no position; want no checkpoint write",
			hist.checkpointURL[before:])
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
	if len(hist.checkpointURL) == 0 || hist.checkpointPos[len(hist.checkpointPos)-1] != nil {
		t.Errorf("completion checkpoint = (%v, %+v), want a cleared position",
			hist.checkpointURL, hist.checkpointPos)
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
	if m.Status == nil || *m.Status != "Playback stopped" {
		t.Errorf("Status = %v, want the stopped reason in the footer", m.Status)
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
	qm, _ := openQueue(m)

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
	if len(hist.recorded) != 2 {
		t.Errorf("recorded = %+v, want the first play recorded (the next records on launch)", hist.recorded)
	}
}

func TestQueueOriginDrainedStaysInModal(t *testing.T) {
	plays := newBlockingPlayer()
	defer close(plays.release)
	q := &fakeQueueStore{items: []store.QueueItem{
		{ID: 1, Title: "Q1", URL: "https://youtu.be/q1"},
	}}
	m := browseModel(t, Deps{Player: plays, Queue: q, History: &trackingHistory{}})
	qm, _ := openQueue(m)

	qm, cmd := startQueue(qm)
	go func() { _ = runCmd(t, cmd) }()
	awaitPlay(t, plays)

	qm, _ = qm.Update(playResult{Ref: qm.Playing.Ref, Status: PlayCompleted})
	if len(qm.Queue) != 0 {
		t.Errorf("Queue = %+v, want drained", qm.Queue)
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
	qm, _ := openQueue(m)

	qm, cmd := startQueue(qm)
	go func() { _ = runCmd(t, cmd) }()
	awaitPlay(t, plays)

	// A stopped queued item keeps its place and does not advance the queue.
	// Once the player is up the user is browsing (ModeQueueManage here), so
	// the result does not move them and reports the reason in the footer.
	qm, _ = qm.Update(playResult{Ref: qm.Playing.Ref, Status: PlayStopped})
	if len(qm.Queue) != 2 {
		t.Errorf("Queue = %+v, length %d, want both items kept", qm.Queue, len(qm.Queue))
	}
	if qm.Status == nil || *qm.Status != "Playback stopped; progress saved" {
		t.Errorf("Status = %v, want the stopped reason in the footer", qm.Status)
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
	before := len(hist.recorded)

	m, _ = startPlay(m, playItem{Title: "A", URL: "https://youtu.be/a"})
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if m.Resume != nil {
		t.Errorf("Resume = %+v after Esc, want cleared", m.Resume)
	}
	if m.Mode != ModeList {
		t.Errorf("Mode after Esc = %v, want the mode the play was started from", m.Mode)
	}
	if len(hist.recorded) != before {
		t.Errorf("recorded = %+v, want no new history play on cancel", hist.recorded)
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
	qm, _ := openQueue(m)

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
	msg, ok := progressMsgFor("r1", player.Event{Kind: player.EventStage, Stage: player.StagePlaying})
	if !ok || msg.Stage != ProgressPlaybackStage || msg.StageName != player.StagePlaying || msg.Ref != "r1" {
		t.Errorf("stage event → %+v, ok=%v", msg, ok)
	}
	msg, ok = progressMsgFor("r1", player.Event{Kind: player.EventControl, Control: player.ControlReady})
	if !ok || msg.Stage != ProgressControl || msg.Control != ControlReady {
		t.Errorf("control event → %+v, ok=%v", msg, ok)
	}
	msg, ok = progressMsgFor("r1", player.Event{Kind: player.EventCheckpoint, PositionMs: 1000, DurationMs: 5000})
	if !ok || msg.Stage != ProgressPosition || msg.PositionMs != 1000 || msg.DurationMs != 5000 {
		t.Errorf("checkpoint event → %+v, ok=%v", msg, ok)
	}
	msg, ok = progressMsgFor("r1", player.Event{Kind: player.EventPaused, Paused: true})
	if !ok || msg.Stage != ProgressPaused || !msg.Paused {
		t.Errorf("paused event → %+v, ok=%v", msg, ok)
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
	if len(hist.checkpointURL) != 1 || hist.checkpointURL[0] != "https://youtu.be/a" {
		t.Errorf("checkpoint urls = %v, want the played URL", hist.checkpointURL)
	}
	if hist.checkpointPos[0] == nil || *hist.checkpointPos[0] != 12000 || *hist.checkpointDur[0] != 300000 {
		t.Errorf("checkpoint = (%v, %v), want (12000, 300000)", hist.checkpointPos[0], hist.checkpointDur[0])
	}
}

// progressPlayer emits a fixed list of progress Events then completes.
type progressPlayer struct {
	events []player.Event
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
func (p *progressPlayer) Executable() string { return "progressplayer" }
