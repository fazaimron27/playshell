package player

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Kind names a player backend with a stable control API. ffplay is absent by
// construction: it has no control socket, so a paused ffplay is
// indistinguishable from a playing one.
type Kind int

const (
	KindMpv Kind = iota
	KindVlc
)

// Control timing defaults, mirroring playmark's Playmark.Player.Control
// module attributes. They are constants rather than config keys because
// playmark hardcodes them and config.Settings carries no control-specific
// settings; the struct fields are overridable so tests can shrink them.
const (
	defaultConnectTimeout     = 5 * time.Second
	defaultConnectRetry       = 100 * time.Millisecond
	defaultCheckpointInterval = 10 * time.Second
	defaultPollInterval       = 5 * time.Second
	defaultQueryTimeout       = 1 * time.Second

	defaultMinimumPositionMs  = int64(10_000)
	defaultCompletionWindowMs = int64(30_000)
)

// maxErrorOutput caps the player output kept for an exit error message,
// mirroring playmark's @max_error_output.
const maxErrorOutput = 8_192

// cappedBuffer collects the tail of the player's stdout/stderr for error
// messages, capped at maxErrorOutput bytes.
type cappedBuffer struct {
	mu  sync.Mutex
	buf []byte
}

func (b *cappedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.buf = append(b.buf, p...)
	if len(b.buf) > maxErrorOutput {
		b.buf = b.buf[len(b.buf)-maxErrorOutput:]
	}
	return len(p), nil
}

func (b *cappedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return string(b.buf)
}

func (b *cappedBuffer) Reset() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.buf = nil
}

// endpointSeq makes generated mpv socket paths unique across plays in the
// same nanosecond.
var endpointSeq int64

// Control owns a player process's lifecycle and its local control socket: it
// launches the player, connects to a per-play control endpoint (a unique Unix
// socket for mpv, an ephemeral loopback TCP port for VLC), throttles position
// checkpoints, reports controllability, and classifies how playback ended.
//
// A controllability event is reported through the progress callback:
// ControlReady once the socket is up (a quit can be delivered from this
// point), or ControlNone when the connect deadline passed or the player exited
// before connecting. An established socket that later drops is a lost
// connection, not a second controllability transition, so at most one Ready
// and one None can arrive per play (Ready then None on a later drop). That
// report — not the playing stage — is what tells the UI a quit can be
// delivered, because both backends report the playing stage before Control
// opens the port.
type Control struct {
	kind       Kind
	executable string

	// launch runs the player with the built args, blocking until exit. A seam
	// so tests run the full lifecycle without spawning a player.
	launch func(ctx context.Context, args []string) error
	// dial connects to the control endpoint. A seam so tests can inject a
	// fake conn (net.Pipe) without a real socket.
	dial func(network, address string) (net.Conn, error)

	// Timing knobs, defaulted by NewControl.
	connectTimeout     time.Duration
	connectRetry       time.Duration
	checkpointInterval time.Duration
	pollInterval       time.Duration
	queryTimeout       time.Duration
	minimumPositionMs  int64
	completionWindowMs int64

	// output captures the player's stdout/stderr for exit error messages.
	output cappedBuffer
}

// NewControl builds a Control for kind ("mpv" or "vlc") with playmark's
// default timings. launch defaults to running the kind's executable; dial
// defaults to net.Dial.
func NewControl(kind Kind) *Control {
	executable := "mpv"
	if kind == KindVlc {
		executable = "vlc"
	}
	c := &Control{
		kind:               kind,
		executable:         executable,
		dial:               net.Dial,
		connectTimeout:     defaultConnectTimeout,
		connectRetry:       defaultConnectRetry,
		checkpointInterval: defaultCheckpointInterval,
		pollInterval:       defaultPollInterval,
		queryTimeout:       defaultQueryTimeout,
		minimumPositionMs:  defaultMinimumPositionMs,
		completionWindowMs: defaultCompletionWindowMs,
	}
	c.launch = func(ctx context.Context, args []string) error {
		cmd := exec.CommandContext(ctx, executable, args...)
		cmd.Stdout = &c.output
		cmd.Stderr = &c.output
		return cmd.Run()
	}
	return c
}

// Run launches the player with the args argsFun builds for a generated
// control endpoint (a Unix socket path for mpv, "127.0.0.1:<port>" for VLC),
// monitors the play until the process exits, and returns the classified end
// reason. Cancelling ctx asks the running player to quit (requestQuit); the
// player's own exit is what actually ends playback, so finish classifies it
// as stopped and checkpoints the position as usual. A ctx already cancelled
// before Run returns stopped without launching — a cancelled play must not
// flash a player window open and shut.
func (c *Control) Run(ctx context.Context, argsFun func(endpoint string) []string, progress ProgressFunc) (Result, error) {
	if progress == nil {
		progress = func(Event) {}
	}
	if ctx.Err() != nil {
		return Result{Reason: ReasonStopped}, nil
	}

	endpoint, cleanup, err := c.endpoint()
	if err != nil {
		return Result{Reason: ReasonUnknown}, err
	}
	defer cleanup()

	// The process is deliberately launched on a context that is NOT the
	// play's ctx. Cancelling the play's ctx is the stop signal: the monitor
	// loop reacts to it by writing a quit command to the player's control
	// socket (requestQuit) so the player exits cleanly and `finish`
	// classifies it as stopped and checkpoints as usual. If the process
	// itself inherited the cancellable ctx, exec.CommandContext would SIGKILL
	// it the moment the play was cancelled, the socket quit would never be
	// delivered, and the play would surface as a failure ("signal: killed")
	// with no final checkpoint. The pre-launch ctx.Err() check above is still
	// what keeps an already-cancelled play from flashing a player open.
	c.output.Reset()
	proc := c.launchProc(context.WithoutCancel(ctx), argsFun(endpoint))

	conn := c.connect(endpoint, proc, progress)
	st := &controlState{kind: c.kind, seekable: c.kind == KindVlc}
	if conn != nil {
		st.socket = conn
		defer conn.Close()
		c.initialize(conn)
		progress(Event{Kind: EventControl, Control: ControlReady})
	}
	return c.monitor(ctx, conn, proc, st, progress)
}

// playProc tracks the launched player process. exited is closed when the
// process exits — a close, not a send, so both the connect phase and the
// monitor loop can observe it without consuming it from the other. err holds
// the launch result and is valid once exited is closed.
type playProc struct {
	exited chan struct{}
	err    error
}

func (c *Control) launchProc(ctx context.Context, args []string) *playProc {
	p := &playProc{exited: make(chan struct{})}
	go func() {
		p.err = c.launch(ctx, args)
		close(p.exited)
	}()
	return p
}

// endpoint generates the per-play control endpoint and its cleanup: mpv gets
// a unique Unix socket path (the player binds it via --input-ipc-server, and
// the file is removed after the play), VLC an ephemeral loopback TCP port
// (exposed via --rc-host; nothing to clean up).
func (c *Control) endpoint() (string, func(), error) {
	if c.kind == KindMpv {
		path := filepath.Join(os.TempDir(),
			fmt.Sprintf("playshell-mpv-%d-%d.sock", time.Now().UnixNano(), atomic.AddInt64(&endpointSeq, 1)))
		return path, func() { os.Remove(path) }, nil
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", func() {}, fmt.Errorf("control endpoint: %w", err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	ln.Close()
	return fmt.Sprintf("127.0.0.1:%d", port), func() {}, nil
}

// connect dials the control endpoint until the connect deadline, retrying on
// failure. On success it returns the conn (the caller reports ready after
// initialize); on deadline — or when the player exits before connecting, so
// no socket will ever come — it reports ControlNone and returns nil. Exactly
// one controllability event fires per play.
func (c *Control) connect(endpoint string, proc *playProc, progress ProgressFunc) net.Conn {
	deadline := time.Now().Add(c.connectTimeout)
	retry := time.NewTimer(c.connectRetry)
	defer retry.Stop()
	for {
		conn, err := c.dial(c.network(), endpoint)
		if err == nil {
			return conn
		}
		select {
		case <-proc.exited:
			progress(Event{Kind: EventControl, Control: ControlNone})
			return nil
		case <-retry.C:
			if !time.Now().Before(deadline) {
				progress(Event{Kind: EventControl, Control: ControlNone})
				return nil
			}
			retry.Reset(c.connectRetry)
		}
	}
}

func (c *Control) network() string {
	if c.kind == KindMpv {
		return "unix"
	}
	return "tcp"
}

// initialize sends the per-player setup once the socket is up. mpv observes
// four properties — time-pos, duration, seekable, pause — so changes push to
// us; VLC needs nothing here because its first poll is fired by the monitor
// loop. mpv emits each property's current value on subscribe, which is why
// pause reporting keys on transitions, not observations.
func (c *Control) initialize(conn net.Conn) {
	if c.kind != KindMpv {
		return
	}
	for _, command := range []string{
		"{\"command\":[\"observe_property\",1,\"time-pos\"]}\n",
		"{\"command\":[\"observe_property\",2,\"duration\"]}\n",
		"{\"command\":[\"observe_property\",3,\"seekable\"]}\n",
		"{\"command\":[\"observe_property\",4,\"pause\"]}\n",
	} {
		// A failed send is swallowed: the player plays regardless, and a
		// broken control socket degrades to ControlNone, not an error.
		_, _ = io.WriteString(conn, command)
	}
}

// controlState is the mutable state of one monitored play.
type controlState struct {
	kind   Kind
	socket net.Conn

	positionMs *int64
	durationMs *int64
	seekable   bool
	paused     bool
	endReason  string

	lastCheckpointMs *int64

	// pending is VLC's position-cycle step: "time" awaiting get_time, "length"
	// awaiting get_length, "state" awaiting the status reply. Empty means no
	// query is outstanding.
	pending string
}

// monitor runs the read loop until the player exits: control lines from the
// socket (or their absence), poll ticks and query timeouts for VLC, context
// cancellation as the stop request, and the process exit itself.
func (c *Control) monitor(ctx context.Context, conn net.Conn, proc *playProc, st *controlState, progress ProgressFunc) (Result, error) {
	lines := make(chan string, 32)
	if conn != nil {
		go func() {
			defer close(lines)
			sc := bufio.NewScanner(conn)
			for sc.Scan() {
				lines <- sc.Text()
			}
		}()
	}

	// VLC's first poll fires immediately; the status query rides the position
	// cycle that is already happening — one extra command, no second timer.
	// Nil channels block forever in a select, which is how a stopped poll is
	// removed from the loop without a flag.
	var (
		pollCh  <-chan time.Time
		queryCh <-chan time.Time
	)
	if st.kind == KindVlc && conn != nil {
		c.sendVlc(conn, "get_time\n")
		st.pending = "time"
		queryCh = time.After(c.queryTimeout)
	}

	stopRequested := false
	for {
		select {
		case <-proc.exited:
			return c.finish(st, proc.err, progress)

		case <-ctx.Done():
			// The UI is replacing this play or quitting. Ask the player to
			// exit cleanly; its own exit is what actually ends playback, so
			// finish classifies it as stopped and checkpoints as usual. A
			// stop to a player with no socket is a no-op (requestQuit).
			if !stopRequested {
				stopRequested = true
				requestQuit(st.kind, st.socket)
			}

		case line, ok := <-lines:
			if !ok {
				// The established socket dropped: the player still plays but
				// can no longer be controlled. Polling stops with it.
				st.socket = nil
				st.pending = ""
				progress(Event{Kind: EventControl, Control: ControlNone})
				lines = nil
				pollCh = nil
				queryCh = nil
				continue
			}
			if st.kind == KindMpv {
				c.handleMpvLine(line, st, progress)
			} else {
				c.handleVlcLine(line, st, progress)
				if st.pending == "" {
					// The state reply closed the cycle: the next poll is
					// scheduled pollInterval from now (playmark's
					// schedule_poll(@poll_interval_ms)).
					queryCh = nil
					pollCh = time.After(c.pollInterval)
				}
			}

		case <-pollCh:
			pollCh = nil
			if st.socket != nil {
				c.sendVlc(st.socket, "get_time\n")
				st.pending = "time"
				queryCh = time.After(c.queryTimeout)
			}

		case <-queryCh:
			// A query went unanswered within the timeout: reset the cycle and
			// retry the poll after the query timeout (playmark's
			// schedule_poll(@query_timeout_ms)).
			st.pending = ""
			queryCh = nil
			pollCh = time.After(c.queryTimeout)
		}
	}
}

// handleMpvLine applies one JSON IPC line to the state. Position, duration,
// and seekable updates feed the checkpoint gate; end-file feeds the completion
// classification; pause goes through handlePause (transitions only).
func (c *Control) handleMpvLine(line string, st *controlState, progress ProgressFunc) {
	kind, value, ok := parseMpvLine(line)
	if !ok {
		return
	}
	switch kind {
	case "position":
		ms := value.(int64)
		st.positionMs = &ms
	case "duration":
		ms := value.(int64)
		st.durationMs = &ms
	case "seekable":
		st.seekable = value.(bool)
	case "pause":
		c.handlePause(value.(bool), st, progress)
		return
	case "end-file":
		st.endReason = value.(string)
	}
	c.maybeCheckpoint(st, false, progress)
}

// handlePause reports a pause or a resume only when it *changes* what we
// believed. mpv emits the property's current value the moment it is
// subscribed to, so reporting every observation would announce a resume on
// every play. Resuming also forces the position report the UI re-anchors to,
// because mpv sends nothing of its own while the position is not moving; the
// pause event is reported *before* that forced checkpoint, because
// republishing resets the anchor and a position report that arrived first
// would be discarded.
func (c *Control) handlePause(paused bool, st *controlState, progress ProgressFunc) {
	if st.paused == paused {
		c.maybeCheckpoint(st, false, progress)
		return
	}
	progress(Event{Kind: EventPaused, Paused: paused})
	st.paused = paused
	c.maybeCheckpoint(st, !paused, progress)
}

// handleVlcLine advances the position cycle: get_time's answer (seconds) is
// followed by get_length, whose answer is followed by status — the state query
// rides along with the position one that is happening anyway, so a pause costs
// a command rather than a second timer. The state reply is read by
// parseVlcState, which acts only on playing and paused.
func (c *Control) handleVlcLine(line string, st *controlState, progress ProgressFunc) {
	switch st.pending {
	case "time":
		if seconds, ok := parseVlcValue(line); ok {
			ms := seconds * 1000
			st.positionMs = &ms
			c.sendVlc(st.socket, "get_length\n")
			st.pending = "length"
		}
	case "length":
		if seconds, ok := parseVlcValue(line); ok {
			ms := seconds * 1000
			st.durationMs = &ms
			c.sendVlc(st.socket, "status\n")
			st.pending = "state"
		}
	case "state":
		if state, ok := parseVlcState(line); ok {
			// Resuming forces a position report, sent after the resume is
			// reported: republishing resets the anchor, so a position report
			// that arrived first would be thrown away.
			resumed := st.paused && state == "playing"
			c.reportVlcState(state, st, progress)
			c.maybeCheckpoint(st, resumed, progress)
			st.pending = ""
		}
		// An unrecognised reply leaves pending alone and lets the next line
		// through; the query timeout resets the cycle if none ever does.
	}
}

// reportVlcState acts only on the two states a pause feature reads. A poll
// that keeps answering playing is the state playback is already in, not a
// resume — and since the poll repeats every few seconds, reporting every
// answer would re-anchor the bar on each one. Guessing at an unrecognised
// state would clear the card of a video still playing, so everything else
// degrades to "no pause detection".
func (c *Control) reportVlcState(state string, st *controlState, progress ProgressFunc) {
	paused := state == "paused"
	if st.paused == paused {
		return
	}
	progress(Event{Kind: EventPaused, Paused: paused})
	st.paused = paused
}

// sendVlc writes one RC command, swallowing failures: the port exit is what
// actually ends playback, so a lost command must never crash the monitor loop.
func (c *Control) sendVlc(conn net.Conn, command string) {
	if conn == nil {
		return
	}
	_, _ = io.WriteString(conn, command)
}

// maybeCheckpoint reports a resume checkpoint when one is due: the media must
// be seekable with a known position and duration. The first checkpoint fires
// only at or past the minimum position (a few seconds of startup playback is
// not worth persisting); later ones fire every checkpoint interval or when
// forced. Near the end of the media the checkpoint clears instead — there is
// nothing left to resume.
func (c *Control) maybeCheckpoint(st *controlState, force bool, progress ProgressFunc) {
	if !st.seekable || st.positionMs == nil || st.durationMs == nil || *st.durationMs <= 0 {
		return
	}
	position := *st.positionMs

	due := force
	if !due {
		switch {
		case st.lastCheckpointMs == nil:
			due = position >= c.minimumPositionMs
		default:
			due = abs(position-*st.lastCheckpointMs) >= int64(c.checkpointInterval/time.Millisecond)
		}
	}
	if !due {
		return
	}

	if position >= c.minimumPositionMs && *st.durationMs-position > c.completionWindowMs {
		progress(Event{Kind: EventCheckpoint, PositionMs: position, DurationMs: *st.durationMs})
	} else {
		progress(Event{Kind: EventClearCheckpoint})
	}
	st.lastCheckpointMs = &position
}

func abs(v int64) int64 {
	if v < 0 {
		return -v
	}
	return v
}

// finish classifies how playback ended and writes the final checkpoint. A
// launch error is an error (with a forced checkpoint first). Otherwise: mpv's
// end-file eof is an exact completion signal; a position within the completion
// window of the duration completes on either player; a valid seekable position
// is a clean stop (checkpointed); anything else is unknown.
func (c *Control) finish(st *controlState, launchErr error, progress ProgressFunc) (Result, error) {
	if st.socket != nil {
		st.socket.Close()
		st.socket = nil
	}
	if launchErr != nil {
		c.maybeCheckpoint(st, true, progress)
		return Result{Reason: ReasonUnknown}, c.exitError(launchErr)
	}

	completed := (st.kind == KindMpv && st.endReason == "eof") ||
		(st.positionMs != nil && st.durationMs != nil && *st.durationMs > 0 &&
			*st.durationMs-*st.positionMs <= c.completionWindowMs)
	if completed {
		progress(Event{Kind: EventClearCheckpoint})
		return Result{Reason: ReasonCompleted}, nil
	}

	if st.seekable && st.positionMs != nil && st.durationMs != nil && *st.durationMs > 0 {
		c.maybeCheckpoint(st, true, progress)
		return Result{Reason: ReasonStopped}, nil
	}
	return Result{Reason: ReasonUnknown}, nil
}

// exitError words a player's launch/exit failure like playmark's
// error_message/2: "<executable> exited with <status>: <output>" (the output
// suffix omitted when empty), or "<executable> executable not found" when the
// binary is missing from PATH.
func (c *Control) exitError(err error) error {
	if errors.Is(err, exec.ErrNotFound) {
		return fmt.Errorf("%s executable not found", c.executable)
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		detail := strings.TrimSpace(c.output.String())
		suffix := ""
		if detail != "" {
			suffix = ": " + detail
		}
		return fmt.Errorf("%s exited with %d%s", c.executable, exitErr.ExitCode(), suffix)
	}
	return err
}

// mpvQuitCommand is the exact JSON IPC byte sequence mpv's quit takes.
const mpvQuitCommand = "{\"command\":[\"quit\"]}\n"

// vlcQuitCommand is VLC's RC shutdown word. VLC's is the trap: its RC `quit`
// ends the *control session*, not the player — measured against VLC 3.0.23 it
// left the process playing indefinitely and merely dropped the socket (which
// then reported ControlNone, so takeover silently stopped working), while
// `shutdown` exited it in 6ms. mpv's IPC quit does exit mpv, so it keeps the
// obvious spelling. The two words must not collapse into one.
const vlcQuitCommand = "shutdown\n"

// requestQuit asks a running player to exit cleanly over its control socket.
// A nil conn (never connected, or dropped mid-play) is a no-op, and a failed
// send is swallowed — a stop request must never crash the monitor loop,
// because the port exit is what actually ends playback either way.
func requestQuit(kind Kind, conn net.Conn) {
	if conn == nil {
		return
	}
	var command string
	switch kind {
	case KindMpv:
		command = mpvQuitCommand
	case KindVlc:
		command = vlcQuitCommand
	}
	_, _ = io.WriteString(conn, command)
}

// parseMpvLine decodes one mpv JSON IPC line into the pieces Control tracks.
// It returns a kind ("position", "duration", "seekable", "pause", "end-file")
// and its value, or ok=false for malformed JSON and unrecognised events —
// degrading to "no update" rather than a wrong state.
func parseMpvLine(line string) (string, any, bool) {
	var msg struct {
		Event  string `json:"event"`
		Name   string `json:"name"`
		Data   any    `json:"data"`
		Reason string `json:"reason"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(line)), &msg); err != nil {
		return "", nil, false
	}
	if msg.Event != "property-change" {
		if msg.Event == "end-file" && msg.Reason != "" {
			return "end-file", msg.Reason, true
		}
		return "", nil, false
	}
	switch msg.Name {
	case "time-pos", "duration":
		if f, ok := msg.Data.(float64); ok && f >= 0 {
			kind := "position"
			if msg.Name == "duration" {
				kind = "duration"
			}
			return kind, int64(math.Round(f * 1000)), true
		}
	case "seekable", "pause":
		if b, ok := msg.Data.(bool); ok {
			return msg.Name, b, true
		}
	}
	return "", nil, false
}

// parseVlcValue extracts the non-negative integer a VLC RC reply line
// carries. The echoed command ("> 42") is trimmed away; anything else
// yields ok=false.
func parseVlcValue(line string) (int64, bool) {
	s := strings.TrimSpace(line)
	s = strings.TrimSpace(strings.TrimPrefix(s, ">"))
	v, err := strconv.ParseInt(s, 10, 64)
	if err != nil || v < 0 {
		return 0, false
	}
	return v, true
}

// vlcStateRe matches the state token in a VLC status reply, whether it
// arrives as "state: paused" or inside the parenthesised "( state playing )"
// form. Only playing and paused are recognised states; everything else
// (stopped, startup chatter, a bare prompt) yields ok=false — "no pause
// detection" rather than a wrong card.
var vlcStateRe = regexp.MustCompile(`state[:\s]+([a-z]+)`)

func parseVlcState(line string) (string, bool) {
	m := vlcStateRe.FindStringSubmatch(line)
	if m == nil {
		return "", false
	}
	switch m[1] {
	case "playing", "paused":
		return m[1], true
	}
	return "", false
}
