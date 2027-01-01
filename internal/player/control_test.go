package player

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"os/exec"
	"testing"
	"time"
)

// pipePair returns a connected net.Pipe pair plus a goroutine draining the
// player end's lines into received. Control holds one end (the conn its dial
// seam returns); the test owns the other and plays the player's side of the
// protocol. net.Pipe is unbuffered, so the drain keeps Control's writes from
// blocking while the test asserts on reads.
func pipePair(t *testing.T) (controlEnd net.Conn, playerEnd net.Conn, received chan string) {
	t.Helper()
	controlEnd, playerEnd = net.Pipe()
	received = make(chan string, 32)
	go func() {
		defer close(received)
		sc := bufio.NewScanner(playerEnd)
		for sc.Scan() {
			received <- sc.Text()
		}
	}()
	return controlEnd, playerEnd, received
}

// collectProgress returns a ProgressFunc sending every Event to a buffered
// channel, plus that channel.
func collectProgress() (ProgressFunc, chan Event) {
	ch := make(chan Event, 64)
	return func(e Event) { ch <- e }, ch
}

// waitForEvent pulls the next Event of the given kind, failing the test if
// none arrives within a bounded wait — no real-time sleeps in assertions.
func waitForEvent(t *testing.T, events chan Event, kind EventKind) Event {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		select {
		case e := <-events:
			if e.Kind == kind {
				return e
			}
		case <-deadline:
			t.Fatalf("no EventKind %d event within 5s", kind)
		}
	}
}

// drainEvents collects whatever Events are already buffered, for assertions
// after Run has returned.
func drainEvents(events chan Event) []Event {
	var out []Event
	for {
		select {
		case e := <-events:
			out = append(out, e)
		default:
			return out
		}
	}
}

// writeLine writes one protocol line to the player end of a pipe pair.
func writeLine(t *testing.T, playerEnd net.Conn, line string) {
	t.Helper()
	if _, err := io.WriteString(playerEnd, line+"\n"); err != nil {
		t.Fatalf("write %q to player end: %v", line, err)
	}
}

func int64Ptr(v int64) *int64 { return &v }

func TestRequestQuitMpvWritesQuitCommand(t *testing.T) {
	// A bare net.Pipe, not pipePair: its drain goroutine would race this
	// test's own reader for the single write.
	controlEnd, playerEnd := net.Pipe()
	read := make(chan string, 1)
	go func() {
		buf := make([]byte, 64)
		n, _ := playerEnd.Read(buf)
		read <- string(buf[:n])
	}()

	requestQuit(KindMpv, controlEnd)

	select {
	case got := <-read:
		want := "{\"command\":[\"quit\"]}\n"
		if got != want {
			t.Errorf("mpv quit bytes = %q, want %q", got, want)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("mpv quit never arrived")
	}
}

// TestRequestQuitVlcWritesShutdown pins the VLC-vs-mpv difference: VLC's RC
// `quit` ends the control session, not the player (measured against VLC
// 3.0.23 it left the process playing indefinitely), so VLC gets `shutdown`.
// The two quit words must not collapse into one.
func TestRequestQuitVlcWritesShutdown(t *testing.T) {
	// A bare net.Pipe, not pipePair: its drain goroutine would race this
	// test's own reader for the single write.
	controlEnd, playerEnd := net.Pipe()
	read := make(chan string, 1)
	go func() {
		buf := make([]byte, 64)
		n, _ := playerEnd.Read(buf)
		read <- string(buf[:n])
	}()

	requestQuit(KindVlc, controlEnd)

	select {
	case got := <-read:
		if got != "shutdown\n" {
			t.Errorf("vlc quit bytes = %q, want %q", got, "shutdown\n")
		}
		if got == "{\"command\":[\"quit\"]}\n" {
			t.Error("vlc quit collapsed into mpv's JSON IPC command")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("vlc quit never arrived")
	}
}

func TestRequestQuitNilConnNoOp(t *testing.T) {
	requestQuit(KindMpv, nil)
	requestQuit(KindVlc, nil)
}

func TestControlConnectDeadlineReportsNone(t *testing.T) {
	c := NewControl(KindMpv)
	c.connectTimeout = 100 * time.Millisecond
	c.connectRetry = 20 * time.Millisecond
	c.dial = func(network, address string) (net.Conn, error) {
		return nil, errors.New("no control socket")
	}
	c.launch = func(ctx context.Context, args []string) error { return nil }

	progress, events := collectProgress()
	got, err := c.Run(context.Background(), func(endpoint string) []string {
		return []string{endpoint}
	}, progress)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if got.Reason != ReasonUnknown {
		t.Errorf("Run reason = %q, want %q (a play that never reported a position has no checkpoint to classify)", got.Reason, ReasonUnknown)
	}

	var controls []string
	for _, e := range drainEvents(events) {
		if e.Kind == EventControl {
			controls = append(controls, e.Control)
		}
	}
	if len(controls) != 1 || controls[0] != ControlNone {
		t.Errorf("control events = %v, want exactly [%s]", controls, ControlNone)
	}
}

func TestControlSocketDropReportsNone(t *testing.T) {
	c := NewControl(KindMpv)
	controlEnd, playerEnd, _ := pipePair(t)
	c.dial = func(network, address string) (net.Conn, error) { return controlEnd, nil }
	release := make(chan struct{})
	c.launch = func(ctx context.Context, args []string) error {
		<-release
		return nil
	}

	progress, events := collectProgress()
	type runResult struct {
		result Result
		err    error
	}
	runs := make(chan runResult, 1)
	go func() {
		r, err := c.Run(context.Background(), func(endpoint string) []string {
			return []string{endpoint}
		}, progress)
		runs <- runResult{r, err}
	}()

	// The socket connects, so the first control report is ready.
	first := waitForEvent(t, events, EventControl)
	if first.Control != ControlReady {
		t.Errorf("first control event = %q, want %q", first.Control, ControlReady)
	}

	// The established socket drops: the player still plays but can no longer
	// be controlled.
	playerEnd.Close()
	second := waitForEvent(t, events, EventControl)
	if second.Control != ControlNone {
		t.Errorf("control event after drop = %q, want %q", second.Control, ControlNone)
	}

	close(release)
	rr := <-runs
	if rr.err != nil {
		t.Fatalf("Run: %v", rr.err)
	}
	if rr.result.Reason != ReasonUnknown {
		t.Errorf("Run reason = %q, want %q", rr.result.Reason, ReasonUnknown)
	}
}

func TestControlMpvPauseReporting(t *testing.T) {
	c := NewControl(KindMpv)
	controlEnd, playerEnd, received := pipePair(t)
	c.dial = func(network, address string) (net.Conn, error) { return controlEnd, nil }
	release := make(chan struct{})
	c.launch = func(ctx context.Context, args []string) error {
		<-release
		return nil
	}

	progress, events := collectProgress()
	type runResult struct {
		result Result
		err    error
	}
	runs := make(chan runResult, 1)
	go func() {
		r, err := c.Run(context.Background(), func(endpoint string) []string {
			return []string{endpoint}
		}, progress)
		runs <- runResult{r, err}
	}()

	// Control subscribes mpv to the four properties it tracks — pause among
	// them, as property id 4.
	for _, want := range []string{
		`{"command":["observe_property",1,"time-pos"]}`,
		`{"command":["observe_property",2,"duration"]}`,
		`{"command":["observe_property",3,"seekable"]}`,
		`{"command":["observe_property",4,"pause"]}`,
	} {
		select {
		case got := <-received:
			if got != want {
				t.Fatalf("mpv observe command = %q, want %q", got, want)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("mpv never sent %q", want)
		}
	}

	// mpv pushes the property's current value on subscribe; only a *change*
	// is reported, so the first true is a transition.
	writeLine(t, playerEnd, `{"event":"property-change","name":"pause","data":true}`)
	e := waitForEvent(t, events, EventPaused)
	if !e.Paused {
		t.Errorf("pause event = %+v, want Paused=true", e)
	}

	// The same value again is the state playback is already in: no report.
	writeLine(t, playerEnd, `{"event":"property-change","name":"pause","data":true}`)
	select {
	case e := <-events:
		t.Errorf("unexpected event after unchanged pause: %+v", e)
	case <-time.After(300 * time.Millisecond):
	}

	// A resume is a transition too.
	writeLine(t, playerEnd, `{"event":"property-change","name":"pause","data":false}`)
	e = waitForEvent(t, events, EventPaused)
	if e.Paused {
		t.Errorf("resume event = %+v, want Paused=false", e)
	}

	playerEnd.Close()
	close(release)
	rr := <-runs
	if rr.err != nil {
		t.Fatalf("Run: %v", rr.err)
	}
	if rr.result.Reason != ReasonUnknown {
		t.Errorf("Run reason = %q, want %q", rr.result.Reason, ReasonUnknown)
	}
}

func TestControlVlcPollCycle(t *testing.T) {
	c := NewControl(KindVlc)
	c.pollInterval = 50 * time.Millisecond
	controlEnd, playerEnd, received := pipePair(t)
	c.dial = func(network, address string) (net.Conn, error) { return controlEnd, nil }
	release := make(chan struct{})
	c.launch = func(ctx context.Context, args []string) error {
		<-release
		return nil
	}

	progress, events := collectProgress()
	type runResult struct {
		result Result
		err    error
	}
	runs := make(chan runResult, 1)
	go func() {
		r, err := c.Run(context.Background(), func(endpoint string) []string {
			return []string{endpoint}
		}, progress)
		runs <- runResult{r, err}
	}()

	// The position cycle: get_time -> get_length -> status (the third step in
	// the cycle that is already happening, no second timer).
	for _, want := range []string{"get_time", "get_length", "status"} {
		select {
		case got := <-received:
			if got != want {
				t.Fatalf("vlc command = %q, want %q", got, want)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("vlc never sent %q", want)
		}
		switch want {
		case "get_time":
			writeLine(t, playerEnd, "> 42")
		case "get_length":
			writeLine(t, playerEnd, "> 300")
		case "status":
			writeLine(t, playerEnd, "( state paused )")
		}
	}

	// The state reply drives the pause report.
	e := waitForEvent(t, events, EventPaused)
	if !e.Paused {
		t.Errorf("state event = %+v, want Paused=true", e)
	}

	// The next poll fires on the interval.
	select {
	case got := <-received:
		if got != "get_time" {
			t.Errorf("second poll command = %q, want %q", got, "get_time")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("vlc never polled a second time")
	}

	playerEnd.Close()
	close(release)
	rr := <-runs
	if rr.err != nil {
		t.Fatalf("Run: %v", rr.err)
	}
	// A valid position far from the end classifies as stopped.
	if rr.result.Reason != ReasonStopped {
		t.Errorf("Run reason = %q, want %q", rr.result.Reason, ReasonStopped)
	}
}

func TestParseMpvLine(t *testing.T) {
	tests := []struct {
		line string
		kind string
		val  any
		ok   bool
	}{
		{`{"event":"property-change","name":"time-pos","data":12.5}`, "position", int64(12500), true},
		{`{"event":"property-change","name":"duration","data":300}`, "duration", int64(300000), true},
		{`{"event":"property-change","name":"seekable","data":true}`, "seekable", true, true},
		{`{"event":"property-change","name":"pause","data":false}`, "pause", false, true},
		{`{"event":"end-file","reason":"eof"}`, "end-file", "eof", true},
		{`{"event":"property-change","name":"mystery","data":1}`, "", nil, false},
		{`not json`, "", nil, false},
		{`{"event":"property-change","name":"pause","data":"yes"}`, "", nil, false},
	}
	for _, tc := range tests {
		kind, val, ok := parseMpvLine(tc.line)
		if ok != tc.ok || kind != tc.kind {
			t.Errorf("parseMpvLine(%q) = (%q, %v, %v), want (%q, _, %v)", tc.line, kind, val, ok, tc.kind, tc.ok)
			continue
		}
		if ok && val != tc.val {
			t.Errorf("parseMpvLine(%q) value = %v (%T), want %v (%T)", tc.line, val, val, tc.val, tc.val)
		}
	}
}

func TestParseVlcValue(t *testing.T) {
	tests := []struct {
		line string
		val  int64
		ok   bool
	}{
		{"42", 42, true},
		{"> 123", 123, true},
		{"  >7 \n", 7, true},
		{"-5", 0, false},
		{"abc", 0, false},
		{"", 0, false},
	}
	for _, tc := range tests {
		val, ok := parseVlcValue(tc.line)
		if ok != tc.ok || (ok && val != tc.val) {
			t.Errorf("parseVlcValue(%q) = (%d, %v), want (%d, %v)", tc.line, val, ok, tc.val, tc.ok)
		}
	}
}

func TestParseVlcState(t *testing.T) {
	tests := []struct {
		line  string
		state string
		ok    bool
	}{
		{"state: paused", "paused", true},
		{"state: playing", "playing", true},
		{"( state playing )", "playing", true},
		{"( state paused )", "paused", true},
		// Everything else — stopped, startup chatter, a bare prompt — is
		// ignored rather than guessed: "no pause detection", not a wrong card.
		{"state: stopped", "", false},
		{"[cli] vlc 3.0.23 Vetinari", "", false},
		{"", "", false},
	}
	for _, tc := range tests {
		state, ok := parseVlcState(tc.line)
		if ok != tc.ok || (ok && state != tc.state) {
			t.Errorf("parseVlcState(%q) = (%q, %v), want (%q, %v)", tc.line, state, ok, tc.state, tc.ok)
		}
	}
}

func TestMaybeCheckpointThrottle(t *testing.T) {
	c := NewControl(KindMpv)
	progress, events := collectProgress()
	st := &controlState{kind: KindMpv, seekable: true}

	// Below the minimum position: no checkpoint yet.
	st.positionMs = int64Ptr(5000)
	st.durationMs = int64Ptr(300000)
	c.maybeCheckpoint(st, false, progress)
	assertNoEvents(t, events)

	// At the minimum: the first checkpoint fires.
	st.positionMs = int64Ptr(12000)
	c.maybeCheckpoint(st, false, progress)
	e := waitForEvent(t, events, EventCheckpoint)
	if e.PositionMs != 12000 || e.DurationMs != 300000 {
		t.Errorf("checkpoint = %+v, want {12000, 300000}", e)
	}

	// A small move is throttled by the checkpoint interval.
	st.positionMs = int64Ptr(15000)
	c.maybeCheckpoint(st, false, progress)
	assertNoEvents(t, events)

	// A move past the interval is due again.
	st.positionMs = int64Ptr(25000)
	c.maybeCheckpoint(st, false, progress)
	waitForEvent(t, events, EventCheckpoint)

	// Forced reports fire even when not due.
	st.positionMs = int64Ptr(26000)
	c.maybeCheckpoint(st, true, progress)
	waitForEvent(t, events, EventCheckpoint)

	// Near the end the checkpoint clears instead.
	st.durationMs = int64Ptr(28000) // 28000-26000 = 2000 <= completion window
	c.maybeCheckpoint(st, true, progress)
	e = waitForEvent(t, events, EventClearCheckpoint)
	_ = e

	// Not seekable: nothing is ever checkpointed.
	st2 := &controlState{kind: KindMpv, seekable: false, positionMs: int64Ptr(60000), durationMs: int64Ptr(300000)}
	c.maybeCheckpoint(st2, true, progress)
	assertNoEvents(t, events)
}

func assertNoEvents(t *testing.T, events chan Event) {
	t.Helper()
	select {
	case e := <-events:
		t.Errorf("unexpected event: %+v", e)
	default:
	}
}

func TestFinishClassification(t *testing.T) {
	progress, events := collectProgress()

	// mpv's end-file eof is an exact completion signal.
	c := NewControl(KindMpv)
	st := &controlState{kind: KindMpv, endReason: "eof"}
	got, err := c.finish(st, nil, progress)
	if err != nil || got.Reason != ReasonCompleted {
		t.Errorf("mpv eof finish = (%+v, %v), want completed", got, err)
	}
	e := waitForEvent(t, events, EventClearCheckpoint)
	_ = e

	// A position within the completion window of the duration completes too.
	c = NewControl(KindVlc)
	st = &controlState{kind: KindVlc, seekable: true, positionMs: int64Ptr(295000), durationMs: int64Ptr(300000)}
	got, err = c.finish(st, nil, progress)
	if err != nil || got.Reason != ReasonCompleted {
		t.Errorf("near-end finish = (%+v, %v), want completed", got, err)
	}

	// A valid position far from the end is a clean stop, checkpointed.
	st = &controlState{kind: KindVlc, seekable: true, positionMs: int64Ptr(100000), durationMs: int64Ptr(300000)}
	got, err = c.finish(st, nil, progress)
	if err != nil || got.Reason != ReasonStopped {
		t.Errorf("mid-play finish = (%+v, %v), want stopped", got, err)
	}
	e = waitForEvent(t, events, EventCheckpoint)
	if e.PositionMs != 100000 || e.DurationMs != 300000 {
		t.Errorf("stop checkpoint = %+v, want {100000, 300000}", e)
	}

	// No position data at all: unknown, no checkpoint.
	st = &controlState{kind: KindMpv}
	got, err = c.finish(st, nil, progress)
	if err != nil || got.Reason != ReasonUnknown {
		t.Errorf("bare finish = (%+v, %v), want unknown", got, err)
	}
	assertNoEvents(t, events)

	// A launch error surfaces as an error, with a forced checkpoint.
	st = &controlState{kind: KindMpv, seekable: true, positionMs: int64Ptr(50000), durationMs: int64Ptr(300000)}
	got, err = c.finish(st, errors.New("exit status 1"), progress)
	if err == nil {
		t.Error("finish with launch error = nil error, want the launch error")
	}
	if got.Reason != ReasonUnknown {
		t.Errorf("error finish reason = %q, want %q", got.Reason, ReasonUnknown)
	}
	e = waitForEvent(t, events, EventCheckpoint)
	if e.PositionMs != 50000 {
		t.Errorf("error-path checkpoint = %+v, want position 50000", e)
	}
}

// TestControlStopAsksPlayerToQuitRatherThanKillingIt pins the Critical fix:
// cancelling the play's ctx must be a stop signal delivered over the control
// socket, not a process kill. The launcher is shaped like the real backends'
// `exec.CommandContext(ctx, ...)` — its process is bound to the ctx it was
// given, so if Control handed it the cancellable play ctx the process would be
// killed the moment the play was cancelled. Instead the launcher must receive
// a ctx that stays alive, and cancelling the play ctx must make the monitor
// loop write the quit command to the socket so finish classifies a clean stop.
func TestControlStopAsksPlayerToQuitRatherThanKillingIt(t *testing.T) {
	c := NewControl(KindMpv)
	controlEnd, playerEnd, received := pipePair(t)
	c.dial = func(network, address string) (net.Conn, error) { return controlEnd, nil }

	launched := make(chan struct{})
	launchCtxErr := make(chan error, 1)
	release := make(chan struct{})
	c.launch = func(ctx context.Context, args []string) error {
		close(launched)
		// Like exec.CommandContext's process wait: the launcher notices the
		// ctx it was given if it is cancelled. It stays blocked until the
		// test releases it (playing the player's own exit after quit).
		select {
		case <-release:
			return nil
		case <-ctx.Done():
			launchCtxErr <- ctx.Err()
			return ctx.Err()
		}
	}

	playCtx, cancel := context.WithCancel(context.Background())
	progress, events := collectProgress()
	type runResult struct {
		result Result
		err    error
	}
	runs := make(chan runResult, 1)
	go func() {
		r, err := c.Run(playCtx, func(endpoint string) []string {
			return []string{endpoint}
		}, progress)
		runs <- runResult{r, err}
	}()

	<-launched
	// The socket connects; drain the observe commands.
	for i := 0; i < 4; i++ {
		select {
		case <-received:
		case <-time.After(5 * time.Second):
			t.Fatal("mpv observe commands never arrived")
		}
	}
	// Feed a seekable position so finish classifies the exit as stopped and
	// checkpoints it.
	writeLine(t, playerEnd, `{"event":"property-change","name":"seekable","data":true}`)
	writeLine(t, playerEnd, `{"event":"property-change","name":"time-pos","data":30}`)
	writeLine(t, playerEnd, `{"event":"property-change","name":"duration","data":300}`)
	waitForEvent(t, events, EventCheckpoint)

	// Now cancel the play: this is the stop signal.
	cancel()

	// The monitor loop must write the quit command to the socket.
	select {
	case line := <-received:
		if line != `{"command":["quit"]}` {
			t.Errorf("quit command = %q, want %q", line, `{"command":["quit"]}`)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("monitor loop never wrote the quit command after cancel")
	}
	// The process launcher must NOT have observed the play ctx cancelled.
	select {
	case err := <-launchCtxErr:
		t.Fatalf("launcher's ctx was cancelled (%v) — the player would be killed, not asked to quit", err)
	case <-time.After(100 * time.Millisecond):
	}

	// The player exits cleanly on its own (as mpv does after quit).
	close(release)
	select {
	case rr := <-runs:
		if rr.err != nil {
			t.Fatalf("Run error = %v, want a clean stopped result", rr.err)
		}
		if rr.result.Reason != ReasonStopped {
			t.Errorf("Run reason = %q, want %q", rr.result.Reason, ReasonStopped)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Run never returned after the player closed")
	}
}

// TestControlCancelledBeforeRunDoesNotLaunch: a play cancelled during
// preparation must not flash a player open (the pre-launch ctx.Err() check).
func TestControlCancelledBeforeRunDoesNotLaunch(t *testing.T) {
	c := NewControl(KindMpv)
	launched := false
	c.launch = func(ctx context.Context, args []string) error {
		launched = true
		return nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	got, err := c.Run(ctx, func(endpoint string) []string { return []string{endpoint} }, nil)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if got.Reason != ReasonStopped {
		t.Errorf("Run reason = %q, want %q", got.Reason, ReasonStopped)
	}
	if launched {
		t.Error("player was launched for an already-cancelled play")
	}
}

func TestControlExitErrorWording(t *testing.T) {
	// A non-zero exit is worded like playmark's error_message/2:
	// "<executable> exited with <status>: <captured output>".
	c := NewControl(KindMpv)
	cmd := exec.Command("sh", "-c", "echo boom >&2; exit 3")
	cmd.Stdout = &c.output
	cmd.Stderr = &c.output
	err := cmd.Run()
	if err == nil {
		t.Fatal("expected a non-zero exit")
	}
	got := c.exitError(err)
	want := "mpv exited with 3: boom"
	if got == nil || got.Error() != want {
		t.Errorf("exitError = %v, want %q", got, want)
	}

	// Empty output drops the ": detail" suffix.
	c.output.Reset()
	cmd = exec.Command("sh", "-c", "exit 2")
	cmd.Stdout = &c.output
	cmd.Stderr = &c.output
	err = cmd.Run()
	if got := c.exitError(err); got == nil || got.Error() != "mpv exited with 2" {
		t.Errorf("exitError with empty output = %v, want %q", got, "mpv exited with 2")
	}

	// A missing binary reports "<executable> executable not found".
	missing := exec.Command("playshell-definitely-not-a-real-binary").Run()
	if got := c.exitError(missing); got == nil || got.Error() != "mpv executable not found" {
		t.Errorf("exitError for missing binary = %v, want %q", got, "mpv executable not found")
	}
}
