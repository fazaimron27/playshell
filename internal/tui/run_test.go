package tui

import (
	"bytes"
	"context"
	"strings"
	"testing"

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
	err := Run(smokeDeps(), tea.WithInput(input), tea.WithOutput(out))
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
