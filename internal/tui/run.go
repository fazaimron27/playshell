package tui

import (
	"context"
	"errors"
	"os"

	tea "github.com/charmbracelet/bubbletea"
)

// Run boots the Bubble Tea program and blocks until the user quits. It is the
// single entry point the binary calls: the model, update loop, and view are
// already built (model.go, update.go, view.go); this wires them into a
// program and runs it.
//
// Run takes a context so a SIGINT/SIGTERM from the shell (wired in main via
// signal.NotifyContext) tears the program down cleanly, restoring the terminal
// instead of leaving it in raw mode (bmark-tui does the same).
//
// The program always runs on the alternate screen, like playmark's
// ex_ratatui shell and bmark-tui: opening takes over the terminal and quitting
// restores the shell prompt exactly as it was, with no frame left in
// scrollback. Input/output default to stdin/stdout; tests override them with
// tea.WithInput / tea.WithOutput.
func Run(ctx context.Context, deps Deps, opts ...tea.ProgramOption) error {
	model, cmd := Init(deps)
	opts = append([]tea.ProgramOption{
		tea.WithInput(os.Stdin),
		tea.WithOutput(os.Stdout),
		tea.WithAltScreen(),
		tea.WithContext(ctx),
	}, opts...)
	p := tea.NewProgram(program{Model: model, initCmd: cmd}, opts...)
	// Install the sender so the playback task's progress callback (running on
	// its own goroutine) can deliver playProgress messages into the Update
	// loop, the Go counterpart of playmark's send(parent, {:play_progress, ...}).
	setProgramSender(p.Send)
	defer setProgramSender(nil)
	_, err := p.Run()
	// A cancelled context (SIGINT/SIGTERM via main's signal.NotifyContext) is
	// a clean shutdown: Bubble Tea v1 reports it as ErrProgramKilled, which
	// main would otherwise print and exit 1 on. bmark-tui's v2 Run returns
	// nil here; match that.
	if errors.Is(err, tea.ErrProgramKilled) {
		return nil
	}
	return err
}

// program adapts Model to tea.Model: Bubble Tea's contract wants Init() Cmd,
// Update(Msg) (Model, Cmd), and View() string as *methods* on one value, while
// this package keeps Init and View as package-level functions taking the
// model. The wrapper carries the boot command from Init so the program can
// return it on its first Init call.
type program struct {
	Model

	initCmd tea.Cmd
}

var _ tea.Model = program{}

// Init returns the command Init(deps) produced at boot (nil in practice —
// nothing asynchronous happens at boot) batched with the window title, so the
// terminal's title bar names the app while it runs (bmark-tui sets
// WindowTitle; playmark sets the title through crossterm).
func (p program) Init() tea.Cmd {
	return tea.Batch(p.initCmd, tea.SetWindowTitle("playshell"))
}

// Update delegates to Model.Update, rewrapping the returned model so the
// program keeps its tea.Model identity across updates.
func (p program) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	m, cmd := p.Model.Update(msg)
	return program{Model: m, initCmd: p.initCmd}, cmd
}

// View renders the model through the package's pure View function.
func (p program) View() string { return View(p.Model) }
