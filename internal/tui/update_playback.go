package tui

import (
	"context"
	"sync"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/fazaimron27/playshell/internal/config"
	"github.com/fazaimron27/playshell/internal/player"
	"github.com/fazaimron27/playshell/internal/source"
	"github.com/fazaimron27/playshell/internal/store"
)

// This file owns the playback funnel: the single path every play routes
// through, the resume prompt, takeover, stop, and the two handlers that fold
// progress stages and commit an exit. It mirrors playmark's
// Playmark.TUI.PlaybackActions (start_play/4, launch_play/6, takeover/2,
// stop_playing/1, stop_player/1, handle_progress/2, handle_result/2) minus
// the Discord presence, which is out of scope for the port.
//
// The two facts that shape everything here:
//
//   - ":playing" is a *preparation* mode, not a playback mode. Once the player
//     is up (the backend reported the playing stage and controllability
//     settled), foldProgress restores the browse mode and leaves Playing
//     populated — "a player is running" and "the TUI is locked" are
//     deliberately separate facts.
//   - Playback does not kill tasks. Cancelling (Esc, X) or replacing
//     (takeover) cancels the play's context, which makes Control's monitor loop
//     write a socket quit so the player exits cleanly, and any late report
//     under the old ref fails the stale-ref guard in Update.

// PlayOrigin names where a play came from, which decides how its exit is
// committed: a queue-origin play advances the queue silently, a browse-origin
// play returns the user to the mode it was started from.
type PlayOrigin int

const (
	// OriginBrowse is a play started from a browse list, the videos listing,
	// a search or explore row, or a replay from the history modal.
	OriginBrowse PlayOrigin = iota
	// OriginQueue is a play started from the queue modal (Enter on its head)
	// or a queue auto-advance.
	OriginQueue
)

// pendingResume is the staged resume prompt: what to play, where it came
// from, the checkpoint on offer, and the mode to restore on Esc. A player may
// still be running behind the prompt, so staging never touches Playing.
type pendingResume struct {
	Item        playItem
	Origin      PlayOrigin
	ReturnMode  Mode
	DisplayMode Mode
	PositionMs  *int64
}

// playHandle is the live state of one played item: its cancellable context
// (the ":playmark_stop" seam — cancelling it makes Control's monitor loop ask
// the player to quit) and a done channel closed when the player call returns.
type playHandle struct {
	cancel context.CancelFunc
	done   chan struct{}
}

// playHandles holds each live play's handle, keyed by its ref. A package-level
// map rather than a Model field because the handle holds funcs/channels, which
// would make Model uncomparable (the runtime copies models on every
// transition), exactly as playmark keeps the task pid in its playing map.
var playHandles = map[string]*playHandle{}

// playHandlesMu guards playHandles: the playback goroutine interacts with the
// map only via cancel (the cancel functions are safe for concurrent use), but
// tests and the runtime may run concurrently with a player call's return.
var playHandlesMu sync.Mutex

// programSender delivers a playProgress message from a player goroutine into
// the Bubble Tea program. Run installs Program.Send for the duration of the
// loop; nil outside Run (unit tests call Update directly). Writes run on a
// dedicated goroutine fed by a buffered channel, so a playback goroutine can
// never block on a program whose Update loop is busy (e.g. inside stopPlayer's
// bounded wait).
var (
	programSenderMu sync.Mutex
	programSender   func(tea.Msg)
	progressQueue   chan tea.Msg
)

// progressQueueSize bounds how many progress messages may be buffered while
// the Update loop is busy. Old messages are dropped when full (progress is
// best-effort; the next report carries the current state).
const progressQueueSize = 64

func setProgramSender(fn func(tea.Msg)) {
	programSenderMu.Lock()
	defer programSenderMu.Unlock()
	programSender = fn
	if progressQueue != nil {
		// Closing the old queue ends its draining goroutine after it flushes
		// whatever is buffered; the delivery goroutine below finishes its
		// current fn call before exiting, so an old sender is never invoked
		// concurrently with a new one from the same goroutine.
		close(progressQueue)
		progressQueue = nil
	}
	if fn == nil {
		return
	}
	progressQueue = make(chan tea.Msg, progressQueueSize)
	queue := progressQueue
	go func() {
		for msg := range queue {
			fn(msg)
		}
	}()
}

// stopPlayerWait bounds how long stopPlayer waits for the outgoing play to
// finish (and write its checkpoint) before the caller proceeds to halt. A
// variable so tests can shorten it.
var stopPlayerWait = 3 * time.Second

// --- the start_play funnel ---------------------------------------------------------------

// startPlay is the single funnel every play routes through (playmark's
// PlaybackActions.start_play/4): decides takeover, reads any saved
// checkpoint, and either launches straight away or stages the resume prompt.
// The return mode is captured before entering the prompt so Search, Explore,
// History, nested video lists, and Queue all restore exactly where the play
// was requested.
//
// Takeover: while a play is running, a same-URL play is refused ("Already
// playing"), a player that isn't controllable (control none, ffplay's shape;
// or still pending) is refused because no stop can be delivered to it, and a
// controllable play is replaced. The stop is sent from launchPlay rather than
// here because a resume prompt sits between the two and cancelling it must not
// have killed anything.
func startPlay(m Model, item playItem) (Model, tea.Cmd) {
	if refused, msg := takeover(m, item); refused {
		return setErrorStatus(m, msg)
	}

	origin := OriginBrowse
	if m.Mode == ModeQueueManage {
		// A play started from the queue modal keeps the queue's origin: its
		// exit advances the queue instead of returning to the modal.
		origin = OriginQueue
	}

	returnMode := returnModeFor(m, origin)
	checkpoint := checkpointFor(m, item)

	switch {
	case checkpoint == nil || item.Local:
		return launchPlay(m, item, origin, returnMode, nil)
	case origin == OriginQueue:
		// The queue never stops to ask: unattended sequential playback.
		// A checkpoint is simply honoured.
		return launchPlay(m, item, origin, returnMode, checkpoint)
	default:
		// Stage the prompt. Playing is left untouched: a player may still be
		// running behind this prompt, and cancelling must not disturb it.
		displayMode := m.Mode
		m.Mode = ModeResume
		m.Resume = &source.Video{Title: item.Title, URL: item.URL, Author: item.Author}
		m.PendingResume = &pendingResume{
			Item:        item,
			Origin:      origin,
			ReturnMode:  returnMode,
			DisplayMode: displayMode,
			PositionMs:  checkpoint,
		}
		m.Status = nil
		m.StatusKind = ""
		return m, nil
	}
}

// takeover decides whether a play request may proceed while another is
// running (playmark's takeover/2). Replacing a video with itself would read
// its own checkpoint, stop it (writing a fresh one), then start from a stale
// position, so it is refused outright. A player with no control socket (or
// one whose socket has not connected yet) can't be asked to quit, so it is
// refused too.
func takeover(m Model, item playItem) (bool, string) {
	if m.Playing == nil {
		return false, ""
	}
	if m.Playing.URL == item.URL {
		return true, "Already playing"
	}
	if m.Playing.Control == ControlReady {
		return false, ""
	}
	playerName := m.Playing.Player
	if playerName == "" && m.Deps.Player != nil {
		playerName = m.Deps.Player.Executable()
	}
	return true, playerName + " can't be interrupted — press e to queue"
}

// launchPlay starts the play for real: stops any outgoing player, stamps the
// fresh Playing, records history, and spawns the blocking player call. The
// history write happens after any resume choice and immediately before the
// playback task starts (playmark's start_play/4); a failed write is a footer
// status, never a failed play — the video still plays.
func launchPlay(m Model, item playItem, origin PlayOrigin, returnMode Mode, startPosition *int64) (Model, tea.Cmd) {
	// The outgoing player goes down here rather than in startPlay: this is
	// the point where a play actually commits. A resume prompt sits between
	// the two, and cancelling it must not have killed anything.
	m = stopCurrent(m)

	ref := newRef()
	ctx, cancel := context.WithCancel(contextOf())
	handle := &playHandle{cancel: cancel, done: make(chan struct{})}
	playHandlesMu.Lock()
	playHandles[ref] = handle
	playHandlesMu.Unlock()

	state := seedControl(m.Deps.Player)
	settings := m.Deps.Settings
	if settings.Player == "" {
		settings = config.DefaultSettings()
	}
	playerName := ""
	if m.Deps.Player != nil {
		playerName = m.Deps.Player.Executable()
	}
	title, author := item.Title, item.Author
	m.Playing = &Playing{
		Ref:             ref,
		URL:             item.URL,
		Title:           title,
		Author:          author,
		Local:           item.Local,
		Origin:          origin,
		QueueID:         item.QueueID,
		ReturnMode:      returnMode,
		Control:         state,
		Paused:          false,
		Presence:        PresenceOff,
		Chapters:        nil,
		PositionMs:      nil,
		DurationMs:      nil,
		StartPositionMs: startPosition,
		Stage:           "starting",
		Player:          playerName,
		Steps:           playSteps(playerName, item.Local, settings.Subtitles),
		Stream:          streamPlan(playerName, item.Local, settings.MaxHeight),
		Captions:        captionsPlan(playerName, item.Local, settings),
	}
	m.Mode = ModePlaying
	m.Resume = nil
	m.PendingResume = nil
	m.Status = nil
	m.StatusKind = ""

	history := m.Deps.History
	url := item.URL
	// Keep the in-memory history list (the history modal's rows and the
	// checkpoint lookup) in step with the store's upsert: the play is
	// prepended, an existing row for the same URL replaced, and any stored
	// checkpoint preserved.
	m = rememberPlayed(m, item)
	progress := func(e player.Event) {
		// Checkpoints are persisted from inside the playback task (playmark's
		// `{:checkpoint, ...}` callback), so a stop that races the VM halt
		// never loses the position.
		if history != nil {
			switch e.Kind {
			case player.EventCheckpoint:
				pos, dur := e.PositionMs, e.DurationMs
				_ = history.UpdateCheckpoint(url, &pos, &dur)
			case player.EventClearCheckpoint:
				_ = history.UpdateCheckpoint(url, nil, nil)
			}
		}
		if msg, ok := progressMsgFor(ref, e); ok {
			deliverProgress(msg)
		}
	}

	cmd := spawn(ref, func() tea.Msg {
		// History record runs inside the playback task, not in Update: the
		// non-blocking task model says Update never blocks on I/O. It happens
		// after any resume choice (this function is only reached post-choice)
		// and immediately before the player call starts; a failed write is
		// reported to the UI but never fails the play. The persisted row
		// (with its real store-assigned ID) is delivered back to Update so
		// the in-memory history row never keeps a fabricated zero ID.
		if history != nil {
			recorded, err := history.Record(store.HistoryItem{
				Title:  item.Title,
				URL:    item.URL,
				Author: item.Author,
				Local:  item.Local,
			})
			if err != nil {
				deliverProgress(playStatusMsg{Text: "Could not record history: " + err.Error()})
			} else {
				deliverProgress(historyRecordedMsg{URL: item.URL, Item: recorded})
			}
		}
		res, err := callPlayer(m.Deps.Player, item, ctx, player.Opts{
			Title:           &title,
			Author:          author,
			StartPositionMs: startPosition,
			Progress:        progress,
		})
		close(handle.done)
		return playResult{Status: res.Status, Err: err}
	})
	return m, cmd
}

// playSteps is the ordered stages this play will report, used to render the
// Now Playing panel's checklist (playmark's play_steps/2): a local file goes
// straight to playing; VLC and ffplay resolve a stream first; captions are
// attempted only when enabled and the player supports them (mpv, VLC). mpv
// drives yt-dlp itself, so it has no resolving stage.
func playSteps(playerName string, local bool, subtitles bool) []string {
	if local {
		return []string{player.StagePlaying}
	}
	var steps []string
	if playerName == "vlc" || playerName == "ffplay" {
		steps = append(steps, player.StageResolving)
	}
	if playerName != "ffplay" && subtitles {
		steps = append(steps, player.StageCaptions)
	}
	return append(steps, player.StagePlaying)
}

// streamPlan seeds the stream step's detail for the pre-resolving players
// (VLC, ffplay): the configured quality cap, with Result filled in when the
// backend reports the resolved shape. nil when there is no resolving step.
func streamPlan(playerName string, local bool, maxHeight int) *StreamPlan {
	if local || (playerName != "vlc" && playerName != "ffplay") {
		return nil
	}
	return &StreamPlan{MaxHeight: maxHeight}
}

// captionsPlan seeds the caption step's detail when captions will run (mpv or
// VLC, non-local, subtitles enabled): the preference chain, with Result filled
// in when the probe resolves what actually matched. nil otherwise.
func captionsPlan(playerName string, local bool, s config.Settings) *CaptionsPlan {
	if local || playerName == "ffplay" || !s.Subtitles {
		return nil
	}
	fallback := ""
	if s.SubtitleFallback != nil {
		fallback = *s.SubtitleFallback
	}
	return &CaptionsPlan{Default: s.SubtitleDefault, Fallback: fallback}
}

// seedControl is whether a player can be asked to quit over a control socket
// (playmark's seed_control/1): mpv and VLC go through Control, which reports
// when its socket is up (or that it never came); ffplay has no control
// interface at all, so it is uncontrollable from the start. Anything
// unrecognised is assumed uncontrollable — refusing takeover is recoverable,
// waiting forever for a report that never arrives is not.
func seedControl(p player.Player) ControlState {
	if p == nil {
		return ControlNone
	}
	switch p.Executable() {
	case "mpv", "vlc":
		return ControlPending
	default:
		return ControlNone
	}
}

// progressMsgFor converts one player progress Event into the TUI's progress
// message. Position and checkpoint events both update the displayed position;
// duration and checkpoint-clears carry nothing the TUI shows.
func progressMsgFor(ref string, e player.Event) (tea.Msg, bool) {
	switch e.Kind {
	case player.EventStage:
		return playProgress{Ref: ref, Stage: ProgressPlaybackStage, StageName: e.Stage}, true
	case player.EventControl:
		if e.Control == player.ControlReady {
			return playProgress{Ref: ref, Stage: ProgressControl, Control: ControlReady}, true
		}
		return playProgress{Ref: ref, Stage: ProgressControl, Control: ControlNone}, true
	case player.EventPosition, player.EventCheckpoint:
		return playProgress{Ref: ref, Stage: ProgressPosition, PositionMs: e.PositionMs, DurationMs: e.DurationMs}, true
	case player.EventPaused:
		return playProgress{Ref: ref, Stage: ProgressPaused, Paused: e.Paused}, true
	case player.EventChapters:
		return playProgress{Ref: ref, Stage: ProgressChapters, Chapters: e.Chapters}, true
	case player.EventStream:
		return playProgress{Ref: ref, Stage: ProgressStream, Shape: e.Shape}, true
	case player.EventCaption:
		caption := "none"
		if e.Caption.Kind != "" {
			caption = string(e.Caption.Kind) + ":" + e.Caption.Key
		}
		return playProgress{Ref: ref, Stage: ProgressCaption, Caption: caption}, true
	}
	return nil, false
}

// playStatusMsg reports a non-fatal message from the playback goroutine to the
// Update loop as a footer status. Delivered the same way as progress, so a
// goroutine never mutates the Model.
type playStatusMsg struct {
	Text string
}

// historyRecordedMsg carries the row History.Record persisted back to Update.
// The play funnel prepends a provisional in-memory row the moment playback
// starts; this fills in the store-assigned ID (and any checkpoint the upsert
// preserved) so history actions like remove resolve the real row, not ID 0.
type historyRecordedMsg struct {
	URL  string
	Item store.HistoryItem
}

// rememberRecorded replaces the provisional in-memory history row for URL
// with the persisted one, keeping its position in the list (the played row
// stays at the top) and folding in any checkpoint the store says it has.
func rememberRecorded(m Model, msg historyRecordedMsg) Model {
	for i := range m.History {
		if m.History[i].URL == msg.URL {
			if msg.Item.PlayedAt.IsZero() {
				// A test/stub store may echo the input row without stamping
				// PlayedAt; keep the provisional timestamp then.
				msg.Item.PlayedAt = m.History[i].PlayedAt
			}
			m.History[i] = msg.Item
			return m
		}
	}
	// No provisional row (e.g. the list was reloaded meanwhile): prepend the
	// persisted row so the history modal still shows the play.
	m.History = append([]store.HistoryItem{msg.Item}, m.History...)
	return m
}

// deliverProgress hands a message from a playback goroutine to the program
// without blocking the goroutine. Outside Run (unit tests) the messages drop,
// and tests deliver progress through Update directly.
func deliverProgress(msg tea.Msg) {
	programSenderMu.Lock()
	defer programSenderMu.Unlock()
	if progressQueue == nil {
		return
	}
	select {
	case progressQueue <- msg:
	default:
		// The queue is full: the Update loop is busy. Progress is
		// best-effort and may be dropped (the next report carries the
		// current state), but a status or history-record notice must not
		// be: make room by dropping the oldest queued message for those.
		if _, isProgress := msg.(playProgress); !isProgress {
			select {
			case <-progressQueue:
			default:
			}
			select {
			case progressQueue <- msg:
			default:
			}
		}
	}
}

// returnModeFor resolves the mode an ended play restores the user to
// (playmark's return_mode/2): a queue-origin play returns to the queue's saved
// mode (QueueReturn, falling back to the current mode when the modal was
// opened without one), a history play returns to what the history modal was
// opened over, the queue modal returns to what it was opened over, and
// anything else returns to the current mode. A play that ends on its own does
// not move the user.
func returnModeFor(m Model, origin PlayOrigin) Mode {
	if origin == OriginQueue {
		if m.QueueReturn != "" {
			return m.QueueReturn
		}
		return modeOrList(m.Mode)
	}
	switch m.Mode {
	case ModeHistory:
		if m.HistoryReturn != "" {
			return m.HistoryReturn
		}
		return ModeList
	case ModeQueueManage:
		if m.QueueReturn != "" {
			return m.QueueReturn
		}
		return ModeList
	case ModeSearchResults, ModeSearchFilter:
		return ModeSearchResults
	}
	return modeOrList(m.Mode)
}

// --- the resume prompt ----------------------------------------------------------------------

// handleResumeKey: "y" honours the checkpoint, "n" starts over (clearing the
// stored checkpoint), Esc cancels without recording a new history play.
// Staging never touched Playing, so a player running behind the prompt keeps
// running untouched on Esc. Any other key is a no-op.
func handleResumeKey(m Model, msg tea.KeyMsg) (Model, tea.Cmd) {
	if m.PendingResume == nil {
		// Defensive: a ModeResume with no staged prompt cannot really
		// happen, but if it did, Esc/y/n must still release the mode rather
		// than leaving the TUI stuck with no working key.
		if msg.Type == tea.KeyEsc ||
			(msg.Type == tea.KeyRunes && (string(msg.Runes) == "y" || string(msg.Runes) == "n")) {
			m.Resume = nil
			m.Mode = ModeList
			return setStatus(m, "Canceled")
		}
		return m, nil
	}
	pending := m.PendingResume
	if msg.Type == tea.KeyEsc {
		m.Resume = nil
		m.PendingResume = nil
		m.Mode = pending.DisplayMode
		return setStatus(m, "Canceled")
	}
	if msg.Type != tea.KeyRunes {
		return m, nil
	}
	switch string(msg.Runes) {
	case "y":
		m.Resume = nil
		m.PendingResume = nil
		return launchPlay(m, pending.Item, pending.Origin, pending.ReturnMode, pending.PositionMs)
	case "n":
		// "n" clears the checkpoint before starting over so the saved
		// position does not survive (playmark's handle_resume_key("n", ...)).
		if m.Deps.History != nil {
			_ = m.Deps.History.UpdateCheckpoint(pending.Item.URL, nil, nil)
		}
		m = rememberCheckpoint(m, pending.Item.URL, nil, nil)
		m.Resume = nil
		m.PendingResume = nil
		return launchPlay(m, pending.Item, pending.Origin, pending.ReturnMode, nil)
	}
	return m, nil
}

// --- stop ------------------------------------------------------------------------------------

// stopPlaying asks the running player to stop, leaving the TUI running
// (playmark's stop_playing/1). Unlike stopPlayer this does not wait: the
// playback task delivers its playResult normally and commitPlayResult clears
// Playing and writes the checkpoint. Playing is deliberately not cleared here
// — the player is still up until it actually exits. A player with no control
// socket can't be asked, so it reports instead of pretending.
func stopPlaying(m Model) (Model, tea.Cmd) {
	if m.Playing == nil {
		return m, nil
	}
	if m.Playing.Control != ControlReady {
		playerName := m.Playing.Player
		if playerName == "" && m.Deps.Player != nil {
			playerName = m.Deps.Player.Executable()
		}
		return setErrorStatus(m, playerName+" can't be interrupted")
	}
	cancelHandle(m.Playing.Ref)
	return setStatus(m, "Stopping playback…")
}

// stopPlayer stops the running player, clears Playing (playmark's
// stop_player/1), and returns a command that waits briefly for the player to
// finish (and write its checkpoint) and then quits. Called straight from `q`
// and Ctrl+C, with no confirmation: `X` is the key whose job is stopping
// playback, and a prompt here would duplicate it while offering a choice that
// isn't real (the player goes down with the VM either way). The wait buys the
// position, not the choice: the checkpoint is written from the playback task,
// so quitting immediately could let the VM halt before that write lands. The
// wait is bounded so a player that ignores the quit delays the exit by at
// most stopPlayerWait instead of hanging it. It runs in the returned command
// rather than in Update, so a player slow to exit never freezes the UI.
func stopPlayer(m Model) (Model, tea.Cmd) {
	if m.Playing == nil {
		return m, tea.Quit
	}
	ref := m.Playing.Ref
	playHandlesMu.Lock()
	handle, ok := playHandles[ref]
	playHandlesMu.Unlock()
	cancelHandle(ref)
	m.Playing = nil
	wait := func() tea.Msg {
		if ok {
			select {
			case <-handle.done:
			case <-time.After(stopPlayerWait):
			}
		}
		return tea.QuitMsg{}
	}
	return m, wait
}

// cancelHandle cancels a play's context, which makes Control's monitor loop
// write a quit command to the player socket.
func cancelHandle(ref string) {
	playHandlesMu.Lock()
	handle, ok := playHandles[ref]
	if ok {
		delete(playHandles, ref)
	}
	playHandlesMu.Unlock()
	if ok {
		handle.cancel()
	}
}

// stopCurrent asks a controllable outgoing player to exit (playmark's
// stop_current/1). The handle is removed from the map here; the outgoing
// result still arrives under its old ref and is dropped by the stale-ref
// guard because Playing now carries the new ref.
func stopCurrent(m Model) Model {
	if m.Playing != nil && m.Playing.Control == ControlReady {
		cancelHandle(m.Playing.Ref)
	}
	return m
}

// --- progress and result handlers -----------------------------------------------------------

// foldProgress folds one progress stage into Playing: control reports
// controllability, stage names the backend's stage, position/chapters/paused
// carry the playback state. When the player is up, maybeUnlock restores the
// browse mode (playmark's handle_progress/2: "a player is running" ≠ "the TUI
// is locked"). A stale ref is dropped by the guard in Update before this runs.
func foldProgress(m Model, msg playProgress) (Model, tea.Cmd) {
	if m.Playing == nil {
		return m, nil
	}
	switch msg.Stage {
	case ProgressControl:
		m.Playing.Control = msg.Control
	case ProgressPlaybackStage:
		m.Playing.Stage = msg.StageName
	case ProgressPosition:
		m.Playing.PositionMs = &msg.PositionMs
		m.Playing.DurationMs = &msg.DurationMs
	case ProgressChapters:
		m.Playing.Chapters = &msg.Chapters
	case ProgressPaused:
		m.Playing.Paused = msg.Paused
	case ProgressStream:
		if m.Playing.Stream != nil {
			m.Playing.Stream.Result = msg.Shape
		}
	case ProgressCaption:
		if m.Playing.Captions != nil {
			m.Playing.Captions.Result = msg.Caption
		}
	}
	return maybeUnlock(m), nil
}

// maybeUnlock restores the browse mode once playback is actually up: the
// backend reported the playing stage and controllability settled (control !=
// pending). Both are needed because the backends report :playing before
// Control opens the port, so that stage alone doesn't mean a quit can be
// delivered. Guarded on ModePlaying so a late report can't yank a user who
// has since navigated elsewhere back to the mode the play started from.
func maybeUnlock(m Model) Model {
	if m.Mode != ModePlaying || m.Playing == nil {
		return m
	}
	if m.Playing.Stage != player.StagePlaying || m.Playing.Control == ControlPending {
		return m
	}
	m.Mode = unlockMode(*m.Playing)
	return m
}

// unlockMode is where browsing resumes. The ModePlaying floor is a guard
// against relocking the TUI with a live player and no key that works. No live
// path reaches it: preparation accepts no keys at all.
func unlockMode(playing Playing) Mode {
	if playing.ReturnMode == ModePlaying {
		return ModeList
	}
	return modeOrList(playing.ReturnMode)
}

// commitPlayResult ends a play (playmark's handle_result/2): a launch failure
// reports through the status; an ordinary exit writes the final checkpoint,
// advances a queue-origin play, and returns a browse-origin play to the mode
// it was started from. A play that ends on its own does not move the user
// unless the queue advances it. A result whose ref is not the active play's
// is dropped (the ref guard in Update).
func (m Model) commitPlayResult(msg playResult) (Model, tea.Cmd) {
	if m.Playing == nil || msg.Ref != m.Playing.Ref {
		return m, nil
	}
	playing := m.Playing
	m.Playing = nil
	playHandlesMu.Lock()
	if handle, ok := playHandles[playing.Ref]; ok {
		delete(playHandles, playing.Ref)
		handle.cancel()
	}
	playHandlesMu.Unlock()
	if msg.Err != nil {
		if playing.Origin == OriginQueue && m.Deps.Queue != nil {
			// A failed queued item stays in place; refresh the in-memory copy
			// so the queue modal shows the current list (playmark's
			// handle_result error clause for queue origin).
			if queue, err := m.Deps.Queue.List(); err == nil {
				m.Queue = queue
			}
		}
		m.Mode = playReturnMode(m, playing.ReturnMode)
		return setErrorStatus(m, "Playback failed: "+msg.Err.Error())
	}

	// The final checkpoint: a stopped play persists its last folded position,
	// but only when one arrived — with no position there is nothing newer to
	// save, and writing nil would wipe an earlier checkpoint. A completed play
	// clears the checkpoint: nothing is left to resume. An unknown exit leaves
	// history untouched rather than guessing.
	if m.Deps.History != nil {
		switch msg.Status {
		case PlayStopped:
			if playing.PositionMs != nil {
				_ = m.Deps.History.UpdateCheckpoint(playing.URL, playing.PositionMs, playing.DurationMs)
				m = rememberCheckpoint(m, playing.URL, playing.PositionMs, playing.DurationMs)
			}
		case PlayCompleted:
			_ = m.Deps.History.UpdateCheckpoint(playing.URL, nil, nil)
			m = rememberCheckpoint(m, playing.URL, nil, nil)
		}
	}

	if playing.Origin == OriginQueue {
		// ffplay has no stable position/end-reason API, so a clean exit from
		// it is ReasonUnknown; playmark treats that as a completed queued
		// play so the queue still advances (playback_actions.ex:687-691).
		ffplayCleanExit := msg.Status == PlayUnknown && m.Deps.Player != nil && m.Deps.Player.Executable() == "ffplay"
		if msg.Status == PlayCompleted || ffplayCleanExit {
			return advanceQueue(m, playing)
		}
		// A stopped queued item reports the reason in the footer and returns
		// to browse with the queue refreshed, without forcing the queue modal
		// open (playmark's stopped/failed queue items rule). The progress
		// wording depends on whether anything was actually saved.
		if m.Deps.Queue != nil {
			if queue, err := m.Deps.Queue.List(); err == nil {
				m.Queue = queue
			}
		}
		m.Mode = playReturnMode(m, playing.ReturnMode)
		return setStatus(m, "Playback stopped; progress saved")
	}

	m.Mode = playReturnMode(m, playing.ReturnMode)
	// A browse-origin play that ends (completed, stopped, or unknown) clears
	// the footer status rather than leaving a stale one (playmark's
	// handle_result clause sets status: nil).
	m.Status = nil
	m.StatusKind = ""
	return m, nil
}

// playReturnMode decides where a play's exit lands. Only meaningful while the
// TUI is still locked in ModePlaying — i.e. the player never came up — since
// once the player was up the user is already browsing and a play finishing
// must not move them.
func playReturnMode(m Model, returnMode Mode) Mode {
	if m.Mode != ModePlaying {
		return m.Mode
	}
	return modeOrList(returnMode)
}

// advanceQueue removes the item that was actually played (by QueueID, not the
// in-memory head, which may have been reordered meanwhile) and, while items
// remain, starts the next one silently — the queue never prompts for resume
// (playmark's complete_queued_play). When the queue drains, the TUI returns to
// the saved return mode (playmark's finished_mode/2) and reports "Queue
// finished".
func advanceQueue(m Model, played *Playing) (Model, tea.Cmd) {
	queue := m.Queue
	if m.Deps.Queue != nil {
		var removeID int64
		if played != nil {
			removeID = played.QueueID
		}
		if removeID == 0 && len(m.Queue) > 0 {
			removeID = m.Queue[0].ID
		}
		if removeID != 0 {
			if err := m.Deps.Queue.Remove(removeID); err != nil {
				return setErrorStatus(m, "Could not advance queue: "+err.Error())
			}
		}
		var err error
		queue, err = m.Deps.Queue.List()
		if err != nil {
			return setErrorStatus(m, "Could not reload queue: "+err.Error())
		}
	}
	m.Queue = queue
	// The finished play's recorded return mode carries forward into
	// queue_return so a chain keeps the mode it started from even if the
	// queue modal was opened over another page meanwhile (playmark's
	// complete_queued_play/1).
	returnMode := m.QueueReturn
	if played != nil && played.ReturnMode != "" {
		returnMode = played.ReturnMode
	}
	if returnMode == "" {
		returnMode = ModeList
	}
	m.QueueReturn = returnMode

	if len(queue) == 0 {
		// The queue drained: restore the mode the queue modal opened over
		// (playmark's finished_mode/2) so the TUI isn't left locked in
		// ModePlaying with no playing map.
		m.Mode = playReturnMode(m, returnMode)
		return setStatus(m, "Queue finished")
	}
	next := playItem{
		Title:   queue[0].Title,
		URL:     queue[0].URL,
		Author:  queue[0].Author,
		Local:   queue[0].Local,
		QueueID: queue[0].ID,
	}
	// The next item is a fresh launch, not a takeover of an exited player:
	// Playing is already nil here, so launchPlay starts clean.
	return launchPlay(m, next, OriginQueue, returnMode, checkpointFor(m, next))
}

// --- checkpoint lookup ------------------------------------------------------------------------

// checkpointFor reads the resume checkpoint for an item's URL from the
// in-memory history list, returning nil when there is none (a first play, or
// a local file). Update never blocks on store I/O: m.History is loaded at
// Init, refreshed when the history modal opens, and kept current by the play
// funnel (rememberPlayed / rememberCheckpoint).
func checkpointFor(m Model, item playItem) *int64 {
	for _, h := range m.History {
		if h.URL == item.URL {
			return h.ResumePositionMs
		}
	}
	return nil
}

// rememberPlayed mirrors the history store's upsert in memory: the played
// URL moves to the top, its title/author/local refreshed, and any stored
// checkpoint preserved.
func rememberPlayed(m Model, item playItem) Model {
	var checkpoint, duration *int64
	for _, h := range m.History {
		if h.URL == item.URL {
			checkpoint, duration = h.ResumePositionMs, h.DurationMs
			break
		}
	}
	entry := store.HistoryItem{
		Title:            item.Title,
		URL:              item.URL,
		Author:           item.Author,
		Local:            item.Local,
		PlayedAt:         time.Now().UTC(),
		ResumePositionMs: checkpoint,
		DurationMs:       duration,
	}
	next := make([]store.HistoryItem, 0, len(m.History)+1)
	next = append(next, entry)
	for _, h := range m.History {
		if h.URL != item.URL {
			next = append(next, h)
		}
	}
	m.History = next
	return m
}

// rememberCheckpoint mirrors an UpdateCheckpoint write in the in-memory
// history list so a later replay sees the fresh position without a store read.
func rememberCheckpoint(m Model, url string, position, duration *int64) Model {
	for i := range m.History {
		if m.History[i].URL == url {
			m.History[i].ResumePositionMs = position
			m.History[i].DurationMs = duration
			return m
		}
	}
	return m
}
