package tui

import (
	"bytes"
	"context"
	"io"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/fazaimron27/playshell/internal/source"
)

// --- fakes for Run ------------------------------------------------------------

type fakeSearchSource struct {
	videos []source.Video
	err    error
}

func (f fakeSearchSource) Search(ctx context.Context, query string) ([]source.Video, error) {
	return f.videos, f.err
}

type fakeExploreSource struct {
	videos []source.Video
	err    error
}

func (f fakeExploreSource) Explore(ctx context.Context) ([]source.Video, error) {
	return f.videos, f.err
}

func smokeDeps() Deps {
	return Deps{
		Bookmarks:       fakeBookmarkStore{},
		Subscriptions:   fakeSubscriptionStore{},
		Playlists:       fakePlaylistStore{},
		Locals:          fakeLocalStore{},
		Queue:           &fakeQueueStore{},
		History:         fakeHistoryStore{},
		Channel:         &recordingChannel{},
		Search:          fakeSearchSource{},
		Explore:         fakeExploreSource{},
		YouTubePlaylist: &recordingYouTubePlaylist{},
		LocalFiles:      &recordingLocalFiles{},
		Metadata:        fakeMetadata{},
		Player:          &recordingPlayer{},
	}
}

// --- tests ------------------------------------------------------------------

func TestRunQuitsOnQ(t *testing.T) {
	input := strings.NewReader("q")
	out := &bytes.Buffer{}

	// The smoke seam: a real tea.Program driven by test doubles instead of
	// the terminal. `q` must reach the Model's Update, return tea.Quit, and
	// end the loop — Run returning nil proves the quit path worked end to
	// through the program, not just through Update.
	err := Run(context.Background(), smokeDeps(), tea.WithInput(input), tea.WithOutput(out))
	if err != nil {
		t.Fatalf("Run returned error: %v", err)
	}

	rendered := out.String()
	if !strings.Contains(rendered, "playshell") {
		t.Errorf("View output missing header:\n%s", rendered)
	}
}

func TestRunQuitsOnQViaUpdate(t *testing.T) {
	// Proves `q` reaches tea.Quit through Update — the mechanism the smoke
	// test above depends on.
	m, _ := Init(smokeDeps())

	m2, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("q")})
	if cmd == nil {
		t.Fatal("q should return a quit command, got nil")
	}
	msg := cmd()
	if _, ok := msg.(tea.QuitMsg); !ok {
		t.Errorf("q command returned %T, want tea.QuitMsg", msg)
	}
	if m2.Mode != ModeList {
		t.Errorf("Mode after q = %v, want ModeList (q quits, does not change mode)", m2.Mode)
	}
}

func TestRunEntersAndLeavesAltScreen(t *testing.T) {
	// Opening must take over the terminal (alternate screen) and quitting must
	// restore it, like playmark's ex_ratatui shell and bmark-tui. Without this
	// the UI renders inline below the prompt and stays in scrollback on exit.
	input := strings.NewReader("q")
	out := &bytes.Buffer{}

	if err := Run(context.Background(), smokeDeps(), tea.WithInput(input), tea.WithOutput(out)); err != nil {
		t.Fatalf("Run returned error: %v", err)
	}

	rendered := out.String()
	if !strings.Contains(rendered, "\x1b[?1049h") {
		t.Errorf("output missing alternate-screen enter sequence:\n%q", rendered)
	}
	if !strings.Contains(rendered, "\x1b[?1049l") {
		t.Errorf("output missing alternate-screen leave sequence:\n%q", rendered)
	}
}

func TestRunCancelContextReturnsNil(t *testing.T) {
	// A signal cancels the context (main wires SIGINT/SIGTERM via
	// signal.NotifyContext); the program must exit cleanly with no error.
	pr, pw := io.Pipe()
	defer pw.Close()
	out := &bytes.Buffer{}
	ctx, cancel := context.WithCancel(context.Background())

	done := make(chan error, 1)
	go func() {
		done <- Run(ctx, smokeDeps(), tea.WithInput(pr), tea.WithOutput(out))
	}()
	time.Sleep(50 * time.Millisecond)
	cancel()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run returned error after cancel: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Run did not return after context cancel")
	}
}

func TestUpdateCtrlCQuitsFromAnyMode(t *testing.T) {
	// Ctrl+C is a key in raw mode, not a signal. It must quit everywhere —
	// including a text field where `q` types a letter — and stop a running
	// player first, exactly as `q` does.
	m, _ := Init(smokeDeps())
	m.Mode = ModeInput
	m.Input = "queen"

	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyCtrlC})
	if cmd == nil {
		t.Fatal("ctrl+c returned nil cmd, want tea.Quit")
	}
	if msg := cmd(); msg != tea.Quit() {
		t.Errorf("ctrl+c cmd delivered %v, want tea.Quit", msg)
	}

	oldWait := stopPlayerWait
	stopPlayerWait = 10 * time.Millisecond
	defer func() { stopPlayerWait = oldWait }()

	m.Playing = &Playing{Ref: "r1"}
	after, cmd := m.Update(tea.KeyMsg{Type: tea.KeyCtrlC})
	if after.Playing != nil {
		t.Errorf("Playing = %+v after ctrl+c, want nil (stopPlayer cleared it)", after.Playing)
	}
	if cmd == nil {
		t.Fatal("ctrl+c with player returned nil cmd, want tea.Quit")
	}
	if _, ok := cmd().(tea.QuitMsg); !ok {
		t.Errorf("ctrl+c returned %T, want tea.QuitMsg", cmd())
	}
}
