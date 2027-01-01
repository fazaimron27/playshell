package tui

import (
	"errors"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/fazaimron27/playshell/internal/source"
	"github.com/fazaimron27/playshell/internal/store"
)

// The error paths of the three browse commits: each must restore the
// mode it was loading over and clear the request ref, never stranding the
// TUI in ModeLoading with a dangling ref.

func TestChannelLoadErrorRestoresList(t *testing.T) {
	ch := &recordingChannel{listErr: errors.New("channel offline")}
	deps := smokeDeps()
	deps.Channel = ch
	deps.Subscriptions = fakeSubscriptionStore{subs: []store.Subscription{
		{ID: 1, URL: "https://youtube.com/c/x", Name: "X"},
	}}
	m := browseModel(t, deps)
	m.View = ViewSubscriptions

	m, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.Mode != ModeLoading {
		t.Fatalf("Mode = %v, want ModeLoading", m.Mode)
	}
	msg := runCmd(t, cmd).(channelResult)
	if msg.Err == nil {
		t.Fatalf("channelResult.Err = nil, want the injected error")
	}
	m, _ = m.Update(msg)
	if m.Mode != ModeList {
		t.Errorf("Mode = %v, want ModeList restored", m.Mode)
	}
	if m.ChannelRequestRef != "" {
		t.Errorf("ChannelRequestRef = %q, want cleared", m.ChannelRequestRef)
	}
	if m.Status == nil || !strings.Contains(*m.Status, "Could not load videos:") ||
		!strings.Contains(*m.Status, "channel offline") {
		t.Errorf("Status = %v, want Could not load videos: channel offline", m.Status)
	}
}

func TestChannelTabSwitchErrorKeepsVideosOpen(t *testing.T) {
	ch := &recordingChannel{listErr: errors.New("streams unavailable")}
	m := videosModel(t)
	m.Deps.Channel = ch

	m, cmd := m.Update(key("s"))
	if m.Mode != ModeLoading {
		t.Fatalf("Mode = %v, want ModeLoading", m.Mode)
	}
	msg := runCmd(t, cmd).(channelResult)
	m, _ = m.Update(msg)
	if m.Mode != ModeVideos {
		t.Errorf("Mode = %v, want ModeVideos (the open listing stays)", m.Mode)
	}
	if m.ChannelRequestRef != "" {
		t.Errorf("ChannelRequestRef = %q, want cleared", m.ChannelRequestRef)
	}
	if m.Status == nil || !strings.Contains(*m.Status, "Could not load streams:") {
		t.Errorf("Status = %v, want Could not load streams:", m.Status)
	}
	if len(m.Videos) != 2 || m.Videos[0].ID != "v1" {
		t.Errorf("Videos = %+v, want the current list kept", m.Videos)
	}
}

func TestChannelPlaylistsErrorRestoresReturnMode(t *testing.T) {
	ch := &recordingChannel{playlistsErr: errors.New("playlists unavailable")}
	m := videosModel(t)
	m.Deps.Channel = ch

	m, cmd := m.Update(key("p"))
	if m.Mode != ModeChannelPlaylistsLoading {
		t.Fatalf("Mode = %v, want ModeChannelPlaylistsLoading", m.Mode)
	}
	msg := runCmd(t, cmd).(channelResult)
	m, _ = m.Update(msg)
	if m.Mode != ModeVideos {
		t.Errorf("Mode = %v, want ModeVideos (ChannelPlaylistsReturn)", m.Mode)
	}
	if m.ChannelRequestRef != "" || m.ChannelPlaylistsRequestRef != "" {
		t.Errorf("refs = %q/%q, want both cleared", m.ChannelRequestRef, m.ChannelPlaylistsRequestRef)
	}
	if m.Status == nil || !strings.Contains(*m.Status, "Could not load playlists:") {
		t.Errorf("Status = %v, want Could not load playlists:", m.Status)
	}
}

func TestPlaylistLoadErrorRestoresModeAndClearsRef(t *testing.T) {
	yt := &recordingYouTubePlaylist{listErr: errors.New("playlist gone")}
	deps := smokeDeps()
	deps.YouTubePlaylist = yt
	m := browseModel(t, deps)
	m.View = ViewPlaylists

	m.Playlists = []store.Playlist{{ID: 1, URL: "https://youtube.com/playlist?list=P", Title: "P"}}

	m, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.Mode != ModeLoading {
		t.Fatalf("Mode = %v, want ModeLoading", m.Mode)
	}
	msg := runCmd(t, cmd).(playlistResult)
	m, _ = m.Update(msg)
	if m.Mode != ModeList {
		t.Errorf("Mode = %v, want ModeList restored", m.Mode)
	}
	if m.PlaylistRequestRef != "" {
		t.Errorf("PlaylistRequestRef = %q, want cleared", m.PlaylistRequestRef)
	}
	if m.Status == nil || !strings.Contains(*m.Status, "Could not load playlist:") ||
		!strings.Contains(*m.Status, "playlist gone") {
		t.Errorf("Status = %v, want Could not load playlist: playlist gone", m.Status)
	}
}

func TestLocalLoadErrorRestoresModeAndClearsRef(t *testing.T) {
	lf := &recordingLocalFiles{listErr: errors.New("permission denied")}
	deps := smokeDeps()
	deps.LocalFiles = lf
	m := browseModel(t, deps)
	m.View = ViewLocals
	m.Locals = []store.Local{{ID: 1, Path: "/media", Name: "media"}}

	m, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.Mode != ModeLoading {
		t.Fatalf("Mode = %v, want ModeLoading", m.Mode)
	}
	msg := runCmd(t, cmd).(localResult)
	m, _ = m.Update(msg)
	if m.Mode != ModeList {
		t.Errorf("Mode = %v, want ModeList restored", m.Mode)
	}
	if m.LocalRequestRef != "" {
		t.Errorf("LocalRequestRef = %q, want cleared", m.LocalRequestRef)
	}
	if m.Status == nil || !strings.Contains(*m.Status, `Local directory "media" is offline or unavailable`) ||
		!strings.Contains(*m.Status, "permission denied") {
		t.Errorf("Status = %v, want the offline/unavailable wording", m.Status)
	}
}

// Source error path: channel playlists load failure with a nil return mode
// still lands somewhere usable, never ModeLoading.
func TestChannelPlaylistsErrorWithNoReturnFallsBackToList(t *testing.T) {
	m := browseModel(t, smokeDeps())
	m.Mode = ModeChannelPlaylistsLoading
	m.ChannelRequestRef = "r1"
	m.ChannelPlaylistsRequestRef = "r1"
	m.ChannelPlaylistsReturn = ""
	m, _ = m.Update(channelResult{Ref: "r1", Err: errors.New("boom")})
	if m.Mode != ModeList {
		t.Errorf("Mode = %v, want ModeList fallback", m.Mode)
	}
	if m.ChannelRequestRef != "" || m.ChannelPlaylistsRequestRef != "" {
		t.Errorf("refs = %q/%q, want both cleared", m.ChannelRequestRef, m.ChannelPlaylistsRequestRef)
	}
}

func TestChannelPlaylistLoadErrorRestoresContainerContext(t *testing.T) {
	yt := &recordingYouTubePlaylist{listErr: errors.New("container gone")}
	deps := smokeDeps()
	deps.YouTubePlaylist = yt
	m := browseModel(t, deps)
	chName := "Go Channel"
	chURL := "https://youtube.com/c/go"
	m.Mode = ModeChannelPlaylists
	m.ChannelPlaylists = []source.PlaylistContainer{{ID: "PL1", Title: "Mix", URL: "https://youtube.com/playlist?list=PL1"}}
	m.ChannelPlaylistChannelName = &chName
	m.ChannelPlaylistChannelURL = &chURL
	m.ChannelPlaylistsReturn = ModeVideos

	m, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.Mode != ModeLoading {
		t.Fatalf("Mode = %v, want ModeLoading", m.Mode)
	}
	msg := runCmd(t, cmd).(playlistResult)
	m, _ = m.Update(msg)
	if m.Mode != ModeChannelPlaylists {
		t.Errorf("Mode = %v, want ModeChannelPlaylists restored", m.Mode)
	}
	if m.ChannelName == nil || *m.ChannelName != "Go Channel" {
		t.Errorf("ChannelName = %v, want Go Channel restored", m.ChannelName)
	}
	if m.ChannelURL == nil || *m.ChannelURL != "https://youtube.com/c/go" {
		t.Errorf("ChannelURL = %v, want channel URL restored", m.ChannelURL)
	}
	if m.PlaylistRequestRef != "" {
		t.Errorf("PlaylistRequestRef = %q, want cleared", m.PlaylistRequestRef)
	}
	if m.Status == nil || !strings.Contains(*m.Status, "Could not load playlist:") {
		t.Errorf("Status = %v, want Could not load playlist:", m.Status)
	}
}
