package tui

import (
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"

	"github.com/fazaimron27/playshell/internal/source"
	"github.com/fazaimron27/playshell/internal/store"
	"github.com/mattn/go-runewidth"
)

// --- helpers ------------------------------------------------------------------

func intPtr(n int) *int       { return &n }
func strPtr(s string) *string { return &s }

// assertContains fails unless every fragment appears in out.
func assertContains(t *testing.T, out string, wants []string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(out, want) {
			t.Errorf("View output missing %q:\n%s", want, out)
		}
	}
}

// --- formatters -----------------------------------------------------------------

func TestFormatDuration(t *testing.T) {
	tests := []struct {
		name string
		secs *int
		want string
	}{
		{"nil renders blank", nil, ""},
		{"negative renders blank", intPtr(-5), ""},
		{"zero", intPtr(0), "0:00"},
		{"under an hour", intPtr(65), "1:05"},
		{"just under ten minutes", intPtr(599), "9:59"},
		{"exactly an hour", intPtr(3600), "1:00:00"},
		{"hours with remainder", intPtr(3661), "1:01:01"},
		{"ten hours", intPtr(36000), "10:00:00"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := formatDuration(tt.secs); got != tt.want {
				t.Errorf("formatDuration = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestFormatViews(t *testing.T) {
	tests := []struct {
		name string
		n    *int
		want string
	}{
		{"nil renders blank", nil, ""},
		{"negative renders blank", intPtr(-1), ""},
		{"zero", intPtr(0), "0"},
		{"raw under 1K", intPtr(999), "999"},
		{"exact thousand", intPtr(1000), "1K"},
		{"trailing .0 trimmed", intPtr(12000), "12K"},
		{"one decimal kept", intPtr(12400), "12.4K"},
		{"rounds up at the boundary", intPtr(999999), "1000K"},
		{"millions", intPtr(4000000), "4M"},
		{"millions with decimal", intPtr(1240000), "1.2M"},
		{"billions", intPtr(1240000000), "1.2B"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := formatViews(tt.n); got != tt.want {
				t.Errorf("formatViews = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestVideoRow(t *testing.T) {
	got := videoRow(source.Video{Title: "Talk", Duration: intPtr(125), Views: intPtr(12400)})
	want := []string{"Talk", "2:05", "12.4K"}
	if !slices.Equal(got, want) {
		t.Errorf("videoRow = %q, want %q", got, want)
	}

	// A source omitting the metadata renders blank cells, never a crash.
	bare := videoRow(source.Video{Title: "Bare"})
	wantBare := []string{"Bare", "", ""}
	if !slices.Equal(bare, wantBare) {
		t.Errorf("videoRow (bare) = %q, want %q", bare, wantBare)
	}
}

func TestLiveBadge(t *testing.T) {
	tests := []struct {
		l    source.LiveStatus
		want string
	}{
		{source.Live, "LIVE"},
		{source.Ended, "ENDED"},
		{source.Upcoming, "SOON"},
		{source.None, ""},
	}
	for _, tt := range tests {
		if got := liveBadge(tt.l); got != tt.want {
			t.Errorf("liveBadge(%v) = %q, want %q", tt.l, got, tt.want)
		}
	}
}

// --- View ------------------------------------------------------------------------

func TestViewVideosListRendersDurationAndViews(t *testing.T) {
	m := Model{
		Mode: ModeVideos,
		Videos: []source.Video{
			{ID: "v1", Title: "Intro to Go", Duration: intPtr(65), Views: intPtr(12400)},
			{ID: "v2", Title: "Deep Dive", Duration: intPtr(3661), Views: intPtr(4000000)},
		},
	}
	out := View(m)
	assertContains(t, out, []string{
		"Title", "Duration", "Views",
		"Intro to Go", "1:05", "12.4K",
		"Deep Dive", "1:01:01", "4M",
	})
}

func TestViewNilDurationViewsRenderBlank(t *testing.T) {
	m := Model{
		Mode:   ModeVideos,
		Videos: []source.Video{{ID: "v1", Title: "No Metadata"}},
	}
	out := View(m)
	assertContains(t, out, []string{"No Metadata", "Duration", "Views"})
	if strings.Contains(out, "0:00") {
		t.Errorf("nil duration rendered as 0:00:\n%s", out)
	}
}

func TestViewStreamsTabShowsLiveStatus(t *testing.T) {
	m := Model{
		Mode:     ModeVideos,
		VideoTab: source.TabStreams,
		Videos: []source.Video{
			{ID: "s1", Title: "Live Now", Live: source.Live},
			{ID: "s2", Title: "Past Stream", Live: source.Ended},
			{ID: "s3", Title: "Next Stream", Live: source.Upcoming},
			{ID: "s4", Title: "Regular Upload", Live: source.None},
		},
	}
	out := View(m)
	assertContains(t, out, []string{
		"Title", "Status",
		"Live Now", "LIVE",
		"Past Stream", "ENDED",
		"Next Stream", "SOON",
		"Regular Upload",
	})
}

func TestViewLocalFolderRendersNameAndType(t *testing.T) {
	m := Model{
		Mode:      ModeVideos,
		View:      ViewLocals,
		LocalPath: strPtr("/media/videos"),
		LocalRows: []source.LocalEntry{
			{Name: "Talks", Path: "/media/videos/Talks", IsDir: true},
			{Name: "clip.mp4", Path: "/media/videos/clip.mp4"},
		},
	}
	out := View(m)
	assertContains(t, out, []string{"Name", "Type", "Talks", "Folder", "clip.mp4", "File"})
}

func TestViewBaseLists(t *testing.T) {
	tests := []struct {
		name  string
		model Model
		want  []string
	}{
		{
			"bookmarks",
			Model{Mode: ModeList, View: ViewBookmarks, Bookmarks: []store.Bookmark{
				{Title: "Go Talk", Channel: "Gopher"},
			}},
			[]string{"Title", "Channel", "Go Talk", "Gopher"},
		},
		{
			"subscriptions",
			Model{Mode: ModeList, View: ViewSubscriptions, Subscriptions: []store.Subscription{
				{Name: "Go Channel", URL: "https://youtube.com/@go"},
			}},
			[]string{"Channel", "URL", "Go Channel", "https://youtube.com/@go"},
		},
		{
			"playlists",
			Model{Mode: ModeList, View: ViewPlaylists, Playlists: []store.Playlist{
				{Title: "Watch Later", Channel: "YT"},
			}},
			[]string{"Playlist", "Channel", "Watch Later", "YT"},
		},
		{
			"locals",
			Model{Mode: ModeList, View: ViewLocals, Locals: []store.Local{
				{Name: "media", Path: "/media"},
			}},
			[]string{"Name", "Directory", "media", "/media"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assertContains(t, View(tt.model), tt.want)
		})
	}
}

func TestViewFilteredBaseListRendersOnlyMatchingRows(t *testing.T) {
	m := Model{
		Mode:   ModeList,
		View:   ViewBookmarks,
		Filter: "go",
		Bookmarks: []store.Bookmark{
			{ID: 1, URL: "https://youtu.be/a", Title: "Go Talk", Channel: "Gopher"},
			{ID: 2, URL: "https://youtu.be/b", Title: "Rust Conf", Channel: "Rustaceans"},
			{ID: 3, URL: "https://youtu.be/c", Title: "Elixir School", Channel: "Dojo"},
		},
	}
	out := View(m)
	assertContains(t, out, []string{"Go Talk"})
	for _, hidden := range []string{"Rust Conf", "Elixir School"} {
		if strings.Contains(out, hidden) {
			t.Errorf("filtered view rendered non-matching row %q:\n%s", hidden, out)
		}
	}
}

func TestViewFilteredBaseListSelectedRowMatchesVisibleList(t *testing.T) {
	m := Model{
		Mode:     ModeList,
		View:     ViewBookmarks,
		Filter:   "go",
		Selected: 1,
		Bookmarks: []store.Bookmark{
			{ID: 1, URL: "https://youtu.be/a", Title: "Go Talk", Channel: "Gopher"},
			{ID: 2, URL: "https://youtu.be/b", Title: "Another Go", Channel: "Gopher"},
			{ID: 3, URL: "https://youtu.be/c", Title: "Rust Conf", Channel: "Rustaceans"},
		},
	}
	out := View(m)
	var marked string
	for _, line := range strings.Split(out, "\n") {
		if strings.Contains(line, "▶") {
			marked = line
		}
	}
	if !strings.Contains(marked, "Another Go") {
		t.Errorf("selected row = %q, want the second visible row %q:\n%s", marked, "Another Go", out)
	}
	row, ok := selectedRow(m)
	if !ok || row.Title != "Another Go" {
		t.Errorf("selectedRow = %+v (ok=%v), want Another Go", row, ok)
	}
	if strings.Contains(out, "Rust Conf") {
		t.Errorf("filtered view rendered non-matching row:\n%s", out)
	}
}

func TestViewFilteredBaseListsOtherViews(t *testing.T) {
	tests := []struct {
		name   string
		model  Model
		shown  []string
		hidden []string
	}{
		{
			"subscriptions",
			Model{Mode: ModeList, View: ViewSubscriptions, Filter: "go",
				Subscriptions: []store.Subscription{
					{Name: "Go Channel", URL: "https://youtube.com/@go"},
					{Name: "Rust Channel", URL: "https://youtube.com/@rust"},
				}},
			[]string{"Go Channel"}, []string{"Rust Channel"},
		},
		{
			"playlists",
			Model{Mode: ModeList, View: ViewPlaylists, Filter: "watch",
				Playlists: []store.Playlist{
					{Title: "Watch Later", Channel: "YT"},
					{Title: "Favorites", Channel: "YT"},
				}},
			[]string{"Watch Later"}, []string{"Favorites"},
		},
		{
			"locals",
			Model{Mode: ModeList, View: ViewLocals, Filter: "media",
				Locals: []store.Local{
					{Name: "media", Path: "/media"},
					{Name: "music", Path: "/music"},
				}},
			[]string{"media"}, []string{"/music"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out := View(tt.model)
			assertContains(t, out, tt.shown)
			for _, hidden := range tt.hidden {
				if strings.Contains(out, hidden) {
					t.Errorf("filtered view rendered non-matching row %q:\n%s", hidden, out)
				}
			}
		})
	}
}

func TestViewFilteredVideosRendersOnlyMatchingRows(t *testing.T) {
	m := Model{
		Mode:     ModeVideos,
		Filter:   "go",
		Selected: 1,
		Videos: []source.Video{
			{ID: "v1", Title: "Go Basics", Duration: intPtr(60), Views: intPtr(10)},
			{ID: "v2", Title: "Rust Deep Dive"},
			{ID: "v3", Title: "Advanced Go", Duration: intPtr(120), Views: intPtr(20)},
		},
	}
	out := View(m)
	assertContains(t, out, []string{"Go Basics", "Advanced Go"})
	if strings.Contains(out, "Rust Deep Dive") {
		t.Errorf("filtered videos rendered non-matching row:\n%s", out)
	}
	var marked string
	for _, line := range strings.Split(out, "\n") {
		if strings.Contains(line, "▶") {
			marked = line
		}
	}
	if !strings.Contains(marked, "Advanced Go") {
		t.Errorf("selected row = %q, want the second visible row %q:\n%s", marked, "Advanced Go", out)
	}
}

func TestViewFilteredStreamsAndLocalRows(t *testing.T) {
	streams := Model{
		Mode:     ModeVideos,
		VideoTab: source.TabStreams,
		Filter:   "live",
		Videos: []source.Video{
			{ID: "s1", Title: "Live Now", Live: source.Live},
			{ID: "s2", Title: "Past Stream", Live: source.Ended},
		},
	}
	out := View(streams)
	assertContains(t, out, []string{"Live Now"})
	if strings.Contains(out, "Past Stream") {
		t.Errorf("filtered streams rendered non-matching row:\n%s", out)
	}

	local := Model{
		Mode:      ModeVideos,
		View:      ViewLocals,
		Filter:    "mp4",
		LocalPath: strPtr("/media"),
		LocalRows: []source.LocalEntry{
			{Name: "clip.mp4", Path: "/media/clip.mp4"},
			{Name: "song.mp3", Path: "/media/song.mp3"},
		},
	}
	out = View(local)
	assertContains(t, out, []string{"clip.mp4"})
	if strings.Contains(out, "song.mp3") {
		t.Errorf("filtered local folder rendered non-matching row:\n%s", out)
	}
}

func TestViewChannelPlaylistsRendersNarrowedRows(t *testing.T) {
	m := Model{
		Mode: ModeChannelPlaylists,
		ChannelPlaylists: []source.PlaylistContainer{
			{ID: "PL1", Title: "Go Guides", URL: "https://youtube.com/playlist?list=PL1"},
			{ID: "PL2", Title: "Rust Guides", URL: "https://youtube.com/playlist?list=PL2"},
		},
		ChannelPlaylistFilter:   "go",
		ChannelPlaylistSelected: 0,
	}
	out := View(m)
	assertContains(t, out, []string{"Playlist", "Go Guides"})
	if strings.Contains(out, "Rust Guides") {
		t.Errorf("filtered channel playlists rendered non-matching row:\n%s", out)
	}
	if strings.Contains(out, "Title") {
		t.Errorf("channel playlists rendered a non-playlist table:\n%s", out)
	}

	// Without a filter, all containers render and the container cursor marks.
	m.ChannelPlaylistFilter = ""
	m.ChannelPlaylistSelected = 1
	out = View(m)
	assertContains(t, out, []string{"Go Guides", "Rust Guides"})
	var marked string
	for _, line := range strings.Split(out, "\n") {
		if strings.Contains(line, "▶") {
			marked = line
		}
	}
	if !strings.Contains(marked, "Rust Guides") {
		t.Errorf("selected row = %q, want Rust Guides:\n%s", marked, out)
	}
}

func TestViewChannelPlaylistsLoadingShowsHint(t *testing.T) {
	m := Model{Mode: ModeChannelPlaylistsLoading, ChannelPlaylistChannelName: strPtr("Go Channel")}
	assertContains(t, View(m), []string{"Loading playlists from Go Channel…"})
}

func TestViewEmptyListShowsHint(t *testing.T) {
	m := Model{Mode: ModeList, View: ViewBookmarks}
	assertContains(t, View(m), []string{"No bookmarks yet"})
}

func TestViewMarksSelectedRow(t *testing.T) {
	m := Model{
		Mode:     ModeVideos,
		Selected: 1,
		Videos: []source.Video{
			{ID: "v1", Title: "First"},
			{ID: "v2", Title: "Second"},
		},
	}
	out := View(m)
	var marked string
	for _, line := range strings.Split(out, "\n") {
		if strings.Contains(line, "▶") {
			marked = line
		}
	}
	if marked == "" {
		t.Fatalf("no row marked as selected:\n%s", out)
	}
	if !strings.Contains(marked, "Second") {
		t.Errorf("selected row = %q, want the row carrying %q", marked, "Second")
	}
}

func TestViewPlayingStrip(t *testing.T) {
	author := "Go Channel"
	base := Model{
		Mode: ModeList,
		Deps: Deps{Player: fakePlayer{}},
		Playing: &Playing{
			Ref:     "r1",
			Title:   "Strip Video",
			Author:  &author,
			Control: ControlReady,
		},
	}

	out := View(base)
	assertContains(t, out, []string{"Strip Video", "Go Channel", "[fakeplayer]"})

	// The strip appears only when a play is running.
	idle := base
	idle.Playing = nil
	out = View(idle)
	for _, unwanted := range []string{"Strip Video", "[fakeplayer]"} {
		if strings.Contains(out, unwanted) {
			t.Errorf("now-playing strip shown with Playing == nil (%q present):\n%s", unwanted, out)
		}
	}
}

func TestViewPlayingModeShowsPanelNotStrip(t *testing.T) {
	author := "Go Channel"
	m := Model{
		Mode: ModePlaying,
		Deps: Deps{Player: fakePlayer{}},
		Playing: &Playing{
			Ref:     "r1",
			Title:   "Prep Video",
			Author:  &author,
			Control: ControlReady,
		},
	}
	out := View(m)
	assertContains(t, out, []string{"Prep Video", "in fakeplayer"})
	if strings.Contains(out, "[fakeplayer]") {
		t.Errorf("now-playing strip rendered during preparation:\n%s", out)
	}
}

func TestViewInputRow(t *testing.T) {
	m := Model{Mode: ModeInput, View: ViewBookmarks, Input: "https://youtu.be/x"}
	assertContains(t, View(m), []string{"Add bookmark", "https://youtu.be/x"})
}

func TestViewHeaderNamesSection(t *testing.T) {
	tests := []struct {
		name  string
		model Model
		want  string
	}{
		{
			"base view",
			Model{Mode: ModeList, View: ViewBookmarks},
			"playshell — Bookmarks",
		},
		{
			"channel name while browsing its videos",
			Model{Mode: ModeVideos, ChannelName: strPtr("Go Channel")},
			"playshell — Go Channel",
		},
		{
			"local folder breadcrumb",
			Model{
				Mode:          ModeVideos,
				View:          ViewLocals,
				LocalRoot:     strPtr("/media"),
				LocalRootName: strPtr("media"),
				LocalPath:     strPtr("/media/videos"),
			},
			"playshell — media/videos",
		},
		{
			"queue overlay names itself",
			Model{Mode: ModeQueueManage},
			"playshell — Queue",
		},
		{
			"search overlay names itself",
			Model{Mode: ModeSearchResults, View: ViewBookmarks},
			"playshell — Search",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if out := View(tt.model); !strings.Contains(out, tt.want) {
				t.Errorf("View output missing %q:\n%s", tt.want, out)
			}
		})
	}
}

func TestViewFooter(t *testing.T) {
	tests := []struct {
		name    string
		model   Model
		want    []string
		notWant []string
	}{
		{
			"list shows browse keys",
			Model{Mode: ModeList, View: ViewBookmarks},
			[]string{"a: add", "Tab: Subscriptions", "q: quit"},
			nil,
		},
		{
			"videos shows play keys",
			Model{Mode: ModeVideos, Width: 120},
			[]string{"Enter: play", "Esc: back"},
			nil,
		},
		{
			"videos over locals shows file keys",
			Model{Mode: ModeVideos, View: ViewLocals},
			[]string{"del file", "r: refresh"},
			nil,
		},
		{
			"channel videos shows tab keys",
			Model{Mode: ModeVideos, ChannelURL: strPtr("https://youtube.com/@ch")},
			[]string{"v: videos | s: streams"},
			nil,
		},
		{
			"input",
			Model{Mode: ModeInput},
			[]string{"Enter: add"},
			nil,
		},
		{
			"filter",
			Model{Mode: ModeFilter, FilterReturn: ModeList, View: ViewBookmarks},
			[]string{"type to filter"},
			nil,
		},
		{
			"playing",
			Model{Mode: ModePlaying},
			[]string{"Preparing playback"},
			nil,
		},
		{
			"confirm prompt",
			Model{Mode: ModeConfirm, Confirm: &Confirm{Action: "delete", Prompt: `Delete "x"?`}},
			[]string{`Delete "x"?`, "y: yes"},
			nil,
		},
		{
			"resume prompt",
			Model{Mode: ModeResume, Resume: &source.Video{Title: "Old Watch"}},
			[]string{"Resume", "start over"},
			nil,
		},
		{
			"status wins over mode hints",
			Model{Mode: ModeList, View: ViewBookmarks, Status: strPtr("loaded 3 lists")},
			[]string{"loaded 3 lists"},
			[]string{"a: add"},
		},
		{
			"queue overlay",
			Model{Mode: ModeQueueManage},
			[]string{"d: remove", "q: quit"},
			nil,
		},
		{
			"history overlay",
			Model{Mode: ModeHistory},
			[]string{"q: quit"},
			nil,
		},
		{
			"help overlay",
			Model{Mode: ModeHelp},
			[]string{"Esc/?: close"},
			nil,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out := View(tt.model)
			assertContains(t, out, tt.want)
			for _, unwanted := range tt.notWant {
				if strings.Contains(out, unwanted) {
					t.Errorf("View output should not contain %q:\n%s", unwanted, out)
				}
			}
		})
	}
}

func TestViewSearchResultsRendersRows(t *testing.T) {
	m := Model{
		Mode: ModeSearchResults,
		SearchVideos: []source.Video{
			{ID: "s1", Title: "Elixir Explained", Duration: intPtr(600), Views: intPtr(5000)},
			{ID: "s2", Title: "OTP Deep Dive"},
		},
		SearchSelected: 1,
	}
	out := View(m)
	assertContains(t, out, []string{
		"Search",
		"Title", "Duration", "Views",
		"Elixir Explained", "10:00", "5K",
		"OTP Deep Dive",
	})
}

func TestViewExploreRendersRows(t *testing.T) {
	m := Model{
		Mode: ModeExplore,
		ExploreVideos: []source.Video{
			{ID: "e1", Title: "Trending Video", Duration: intPtr(185), Views: intPtr(1200000)},
		},
	}
	out := View(m)
	assertContains(t, out, []string{
		"Explore",
		"Title", "Duration", "Views",
		"Trending Video", "3:05", "1.2M",
	})
}

func TestQueueAndHistoryModesRender(t *testing.T) {
	m := browseModel(t, Deps{
		Queue: &fakeQueueStore{items: []store.QueueItem{
			{ID: 1, Position: 1, Title: "First video", URL: "https://youtu.be/1"},
			{ID: 2, Position: 2, Title: "Second video", URL: "https://youtu.be/2", Local: true},
		}},
		History: fakeHistoryStore{items: []store.HistoryItem{
			{ID: 1, Title: "Watched thing", URL: "https://youtu.be/w", PlayedAt: time.Now()},
		}},
	})

	q, _ := m.Update(key("Q"))
	out := View(q)
	if !strings.Contains(out, "Queue") {
		t.Errorf("queue render missing section:\n%s", out)
	}
	if !strings.Contains(out, "First video") {
		t.Errorf("queue render missing row:\n%s", out)
	}
	h, hcmd := m.Update(key("H"))
	if hcmd != nil {
		h, _ = h.Update(hcmd())
	}
	out = View(h)
	if !strings.Contains(out, "History") {
		t.Errorf("history render missing section:\n%s", out)
	}
	if !strings.Contains(out, "Watched thing") {
		t.Errorf("history render missing row:\n%s", out)
	}
}

// --- visual chrome -------------------------------------------------------------------

func TestViewHeaderIsRoundedBorderedAndCentered(t *testing.T) {
	out := View(Model{Mode: ModeList, View: ViewBookmarks})
	if !strings.Contains(out, "╭") || !strings.Contains(out, "╮") || !strings.Contains(out, "╰") || !strings.Contains(out, "╯") {
		t.Errorf("View output missing rounded border corners:\n%s", out)
	}
	if !strings.Contains(out, "playshell — Bookmarks") {
		t.Errorf("View output missing header text:\n%s", out)
	}
	// Header text has padding on both sides inside the border (centered).
	for _, line := range strings.Split(out, "\n") {
		if strings.Contains(line, "playshell — Bookmarks") {
			inner := strings.TrimPrefix(strings.TrimSuffix(line, "│"), "│")
			idx := strings.Index(inner, "playshell — Bookmarks")
			leftPad := idx
			rightPad := len(inner) - idx - len("playshell — Bookmarks")
			if leftPad < 2 || rightPad < 2 {
				t.Errorf("header text not centered: %q", line)
			}
			if leftPad-rightPad > 1 || rightPad-leftPad > 1 {
				t.Errorf("header padding asymmetric (%d vs %d): %q", leftPad, rightPad, line)
			}
		}
	}
}

// withTrueColor forces lipgloss to emit ANSI styling for the duration of fn.
// In a non-TTY test run lipgloss defaults to the Ascii profile, which strips
// every color/style escape — so assertions about the highlight or the footer
// colors must force TrueColor or they are vacuous.
func withTrueColor(t *testing.T, fn func()) {
	t.Helper()
	old := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.TrueColor)
	defer lipgloss.SetColorProfile(old)
	fn()
}

func TestViewTableHasTitleAndSelectedHighlight(t *testing.T) {
	m := Model{
		Mode: ModeList, View: ViewBookmarks, Width: 80, Selected: 1,
		Bookmarks: []store.Bookmark{
			{Title: "First", Channel: "A"},
			{Title: "Second", Channel: "B"},
		},
	}
	out := View(m)
	if !strings.Contains(out, " Bookmarks ") {
		t.Errorf("table title missing:\n%s", out)
	}
	if !strings.Contains(out, "▶ Second") {
		t.Errorf("selected row missing ▶ marker:\n%s", out)
	}
	if strings.Contains(out, "▶ First") {
		t.Errorf("non-selected row has ▶ marker:\n%s", out)
	}

	withTrueColor(t, func() {
		colored := View(m)
		var selectedLine, otherLine string
		for _, line := range strings.Split(colored, "\n") {
			if strings.Contains(line, "Second") {
				selectedLine = line
			}
			if strings.Contains(line, "First") {
				otherLine = line
			}
		}
		// The selected row carries the black-on-cyan highlight (lipgloss emits
		// 30;48;5;51 for Foreground 0 / Background 51), the other row does not.
		if !strings.Contains(selectedLine, "48;5;51") || !strings.Contains(selectedLine, "1;") {
			t.Errorf("selected line lacks bold black-on-cyan highlight: %q", selectedLine)
		}
		if strings.Contains(otherLine, "48;5;51") {
			t.Errorf("non-selected line has the selected background: %q", otherLine)
		}
		// The highlight bar reaches the end of the inner content width: the
		// styled segment ends right before the closing border. Strip ANSI and
		// compare visible widths of selected vs plain inner rows.
		strip := func(v string) string {
			var b strings.Builder
			inEsc := false
			for _, r := range v {
				if r == '\x1b' {
					inEsc = true
					continue
				}
				if inEsc {
					if r == 'm' {
						inEsc = false
					}
					continue
				}
				b.WriteRune(r)
			}
			return b.String()
		}
		selVisible := strip(selectedLine)
		othVisible := strip(otherLine)
		if len([]rune(selVisible)) != len([]rune(othVisible)) {
			t.Errorf("selected row width %d != plain row width %d", len([]rune(selVisible)), len([]rune(othVisible)))
		}
	})
}

func TestViewEmptyTableRendersBorderedEmptyHint(t *testing.T) {
	out := View(Model{Mode: ModeList, View: ViewBookmarks})
	if !strings.Contains(out, "╭") || !strings.Contains(out, `No bookmarks yet`) {
		t.Errorf("empty table missing border or hint:\n%s", out)
	}
}

func TestViewInputRowIsBorderedWithTitleAndPlaceholder(t *testing.T) {
	m := Model{Mode: ModeInput, View: ViewBookmarks, Width: 80}
	out := View(m)
	if !strings.Contains(out, "Add bookmark") {
		t.Errorf("input title missing:\n%s", out)
	}
	if !strings.Contains(out, "https://www.youtube.com/watch?v=") {
		t.Errorf("input placeholder missing:\n%s", out)
	}
	// Typed input replaces the placeholder.
	m.Input = "https://youtu.be/x"
	out = View(m)
	if !strings.Contains(out, "https://youtu.be/x") {
		t.Errorf("typed input missing:\n%s", out)
	}
	if strings.Contains(out, "placeholder") {
		t.Errorf("unexpected placeholder text:\n%s", out)
	}
}

func TestViewSearchInputPlaceholder(t *testing.T) {
	out := View(Model{Mode: ModeSearchInput, Width: 80})
	if !strings.Contains(out, "Search YouTube") || !strings.Contains(out, "today's news") {
		t.Errorf("search input row missing title/placeholder:\n%s", out)
	}
}

func TestViewWindowSizeMsgSetsModelAndWidth(t *testing.T) {
	m := Model{Mode: ModeList, View: ViewBookmarks}
	m, cmd := m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	if cmd != nil {
		t.Errorf("WindowSizeMsg returned a cmd, want nil")
	}
	if m.Width != 120 || m.Height != 40 {
		t.Errorf("Model size = %dx%d, want 120x40", m.Width, m.Height)
	}
	out := View(m)
	// The header border grows to the reported width (120 incl. border).
	headerLine := strings.SplitN(out, "\n", 2)[0]
	if got := len([]rune(headerLine)); got != 120 {
		t.Errorf("header width = %d runes, want 120; line:\n%s", got, headerLine)
	}
}

func TestViewDefaultWidthIs80(t *testing.T) {
	if effectiveWidth(Model{}) != 80 {
		t.Errorf("effectiveWidth(zero Model) = %d, want 80", effectiveWidth(Model{}))
	}
	if effectiveWidth(Model{Width: 132}) != 132 {
		t.Errorf("effectiveWidth(132) = %d, want 132", effectiveWidth(Model{Width: 132}))
	}
}

func TestViewHeaderClampsToTitleOnTinyWidth(t *testing.T) {
	// A terminal narrower than the title must not wrap the header into extra rows:
	// the first bordered block stays exactly three rows (top, title, bottom).
	out := View(Model{Mode: ModeList, View: ViewBookmarks, Width: 10})
	lines := strings.Split(out, "\n")
	if len(lines) < 3 {
		t.Fatalf("too few lines:\n%s", out)
	}
	headerBlock := lines[:3]
	if !strings.HasPrefix(lines[0], "╭") || !strings.HasPrefix(lines[2], "╰") {
		t.Errorf("header is not a 3-row block at Width 10:\n%s", strings.Join(headerBlock, "\n"))
	}
	if strings.Count(out, "playshell — Bookmarks") != 1 {
		t.Errorf("header title should appear once on a tiny terminal, got:\n%s", out)
	}
	if !strings.Contains(lines[1], "playshell — Bookmarks") {
		t.Errorf("title not on the header's second row: %q", lines[1])
	}
}

func TestViewInputRowLongTextDoesNotCorruptEscapes(t *testing.T) {
	long := strings.Repeat("a", 100)
	m := Model{Mode: ModeInput, View: ViewBookmarks, Width: 40, Input: long}
	withTrueColor(t, func() {
		out := View(m)
		for _, line := range strings.Split(out, "\n") {
			// Every escape sequence started must be complete (a CSI ending in 'm').
			for i := 0; i < len(line); i++ {
				if line[i] == '\x1b' {
					j := strings.IndexByte(line[i:], 'm')
					if j == -1 {
						t.Fatalf("unterminated escape in line %q", line)
					}
					i += j
				}
			}
			if strings.Contains(line, "\x1b[7...") {
				t.Fatalf("clipped escape sequence in line %q", line)
			}
		}
	})
}

func TestViewFooterFitsTerminalWidth(t *testing.T) {
	for _, width := range []int{80, 120} {
		for _, mode := range []Mode{ModeList, ModeVideos, ModeHistory, ModeSearchResults} {
			out := View(Model{Mode: mode, View: ViewBookmarks, Width: width})
			lines := strings.Split(out, "\n")
			// The footer is the last bordered block; its lines must not exceed the
			// terminal width (Bubble Tea truncates longer lines).
			var footerLines []string
			for i := len(lines) - 1; i >= 0; i-- {
				if strings.TrimSpace(lines[i]) == "" {
					continue
				}
				footerLines = append([]string{lines[i]}, footerLines...)
				if strings.HasPrefix(strings.TrimSpace(lines[i]), "╭") {
					break
				}
			}
			for _, line := range footerLines {
				if w := runewidth.StringWidth(line); w > width {
					t.Errorf("width %d mode %s: footer line is %d display columns (overflows): %q", width, mode, w, line)
				}
			}
		}
	}
}

func TestViewStatusKindReachesFooterColor(t *testing.T) {
	withTrueColor(t, func() {
		errOut := View(Model{Mode: ModeList, View: ViewBookmarks, Width: 80, Status: strPtr("boom"), StatusKind: StatusError})
		if !strings.Contains(errOut, "\x1b[91mboom\x1b[0m") {
			t.Errorf("error status not rendered red:\n%q", errOut)
		}
		infoOut := View(Model{Mode: ModeList, View: ViewBookmarks, Width: 80, Status: strPtr("ok"), StatusKind: StatusInfo})
		if !strings.Contains(infoOut, "\x1b[92mok\x1b[0m") {
			t.Errorf("info status not rendered green:\n%q", infoOut)
		}
		loadOut := View(Model{Mode: ModeList, View: ViewBookmarks, Width: 80, Status: strPtr("loading"), StatusKind: StatusLoading})
		if !strings.Contains(loadOut, "\x1b[96mloading\x1b[0m") {
			t.Errorf("loading status not rendered cyan:\n%q", loadOut)
		}
	})
}

func TestFooterBorderedCenteredAndColored(t *testing.T) {
	out := View(Model{Mode: ModeList, View: ViewBookmarks, Width: 80})
	if !strings.Contains(out, "╭") || !strings.Contains(out, "╯") {
		t.Errorf("footer missing rounded border:\n%s", out)
	}
	// Footer text is centered: the line carrying it has visible padding on both
	// sides inside the border.
	for _, line := range strings.Split(out, "\n") {
		if strings.Contains(line, "q: quit") && strings.HasPrefix(strings.TrimSpace(line), "│") {
			inner := strings.TrimPrefix(strings.TrimSuffix(line, "│"), "│")
			idx := strings.Index(inner, "q: quit")
			if idx < 4 || len(inner)-idx-len("q: quit") < 4 {
				t.Errorf("footer text not centered: %q", line)
			}
		}
	}
	// Info status → green; error-looking status → red; both rendered in the footer.
	ok := View(Model{Mode: ModeList, View: ViewBookmarks, Width: 80, Status: strPtr("Added: Go Talk")})
	if !strings.Contains(ok, "Added: Go Talk") {
		t.Errorf("info status missing:\n%s", ok)
	}
	if errOut := View(Model{Mode: ModeList, View: ViewBookmarks, Width: 80, Status: strPtr("Could not load videos: boom")}); !strings.Contains(errOut, "Could not load videos: boom") {
		t.Errorf("error status missing:\n%s", errOut)
	}
	// statusStyle picks the footer color from the status kind (playmark's
	// {:info, msg} -> green, {:error, msg} -> red, loading -> cyan), not by
	// sniffing the message text.
	if statusStyle(StatusInfo).GetForeground() != successStyle.GetForeground() {
		t.Errorf("info status not colored as success")
	}
	if statusStyle(StatusError).GetForeground() != errorStyle.GetForeground() {
		t.Errorf("error status not colored as error")
	}
	if statusStyle(StatusLoading).GetForeground() != infoStyle.GetForeground() {
		t.Errorf("loading status not colored as info")
	}
	if statusStyle("").GetForeground() != successStyle.GetForeground() {
		t.Errorf("empty kind not defaulted to success/info")
	}
	if errorStyle.GetForeground() == successStyle.GetForeground() {
		t.Errorf("errorStyle and successStyle share a foreground")
	}
	// The kind reaches the rendered footer: StatusError renders the error color,
	// StatusInfo the success color (with colors forced on).
	mErr := View(Model{Mode: ModeList, View: ViewBookmarks, Width: 80, Status: strPtr("boom"), StatusKind: StatusError})
	if !strings.Contains(mErr, errorStyle.Render("boom")) {
		t.Errorf("error status not rendered with errorStyle:\n%q", mErr)
	}
	mInfo := View(Model{Mode: ModeList, View: ViewBookmarks, Width: 80, Status: strPtr("ok"), StatusKind: StatusInfo})
	if !strings.Contains(mInfo, successStyle.Render("ok")) {
		t.Errorf("info status not rendered with successStyle:\n%q", mInfo)
	}
}

func TestViewPlaybackPanelAndHelpAreBordered(t *testing.T) {
	out := View(Model{Mode: ModeHelp, Width: 80})
	if !strings.Contains(out, "Help") || !strings.Contains(out, "╭") {
		t.Errorf("help overlay missing border/title:\n%s", out)
	}
	panel := View(Model{Mode: ModePlaying, Width: 80, Playing: &Playing{Title: "A video", Control: ControlReady}})
	if !strings.Contains(panel, "A video") || !strings.Contains(panel, "╭") {
		t.Errorf("now playing panel missing border/title:\n%s", panel)
	}
}

func TestScaleWidthsEdgeCases(t *testing.T) {
	tests := []struct {
		name   string
		widths []int
		inner  int
	}{
		{"single column fills", []int{100}, 76},
		{"two column playmark shares", []int{65, 35}, 76},
		{"three column playmark shares", []int{64, 16, 20}, 76},
		{"narrow inner below column count", []int{50, 50}, 4},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := scaleWidths(tt.widths, tt.inner)
			total := 0
			for _, w := range got {
				if w < 1 {
					t.Errorf("column width %d < 1", w)
				}
				total += w
			}
			gaps := 2 * (len(tt.widths) - 1)
			if total+gaps > tt.inner && tt.inner >= len(tt.widths) {
				t.Errorf("scaleWidths(%v, %d) = %v: total %d + gaps %d > inner %d", tt.widths, tt.inner, got, total, gaps, tt.inner)
			}
		})
	}
}

func TestScaleWidthsZeroTotalIsIdentity(t *testing.T) {
	got := scaleWidths([]int{0, 0}, 76)
	if len(got) != 2 || got[0] != 0 || got[1] != 0 {
		t.Errorf("scaleWidths([0 0], 76) = %v, want [0 0]", got)
	}
}

func TestClipTo(t *testing.T) {
	// runewidth.Truncate counts the ellipsis toward the limit, so a 3-char
	// "..." leaves room for only 3 more display columns of text.
	if got := clipTo("hello", 10); got != "hello" {
		t.Errorf("clipTo short = %q, want %q", got, "hello")
	}
	if got := clipTo("hello world", 8); got != "hello..." {
		t.Errorf("clipTo truncated = %q, want %q", got, "hello...")
	}
	// Wide runes are 2 columns each; width 6 leaves room for one 宽 plus the
	// 3-column ellipsis.
	if got := clipTo("宽宽宽宽", 6); got != "宽..." {
		t.Errorf("clipTo wide runes = %q, want %q", got, "宽...")
	}
	if got := runewidth.StringWidth(clipTo("hello world", 8)); got != 8 {
		t.Errorf("clipTo result width = %d, want 8", got)
	}
}

func TestTailTo(t *testing.T) {
	if got := tailTo("short", 10); got != "short" {
		t.Errorf("tailTo short = %q, want %q", got, "short")
	}
	if got := tailTo("abcdefghij", 4); got != "ghij" {
		t.Errorf("tailTo truncated = %q, want %q", got, "ghij")
	}
	// Wide runes: width 3 keeps exactly one 宽 (2 columns) before dropping
	// the next (the third would exceed 3).
	if got := tailTo("宽宽宽宽", 3); got != "宽" {
		t.Errorf("tailTo wide runes = %q, want %q", got, "宽")
	}
	if got := runewidth.StringWidth(tailTo("abcdefghij", 4)); got != 4 {
		t.Errorf("tailTo result width = %d, want 4", got)
	}
}

// --- viewport scrolling --------------------------------------------------------------

func TestViewLongListWindowsToTerminalHeight(t *testing.T) {
	var rows []store.Bookmark
	for i := 1; i <= 100; i++ {
		rows = append(rows, store.Bookmark{Title: "Item " + strconv.Itoa(i), Channel: "Ch"})
	}
	m := Model{Mode: ModeList, View: ViewBookmarks, Width: 80, Height: 24, Bookmarks: rows, Selected: 0}
	out := View(m)
	lines := strings.Split(out, "\n")
	if len(lines) > 24 {
		t.Errorf("100-row list rendered %d lines at Height 24; must fit the terminal", len(lines))
	}
	if !strings.Contains(out, "of 100") {
		t.Errorf("windowed title missing the range indicator:\n%s", out)
	}
	if !strings.Contains(out, "▶ Item 1 ") {
		t.Errorf("selected row not visible at top:\n%s", out)
	}
	if strings.Contains(out, "Item 100") {
		t.Errorf("off-window row rendered:\n%s", out)
	}
}

func TestViewLongListScrollsToSelectedRow(t *testing.T) {
	var rows []store.Bookmark
	for i := 1; i <= 100; i++ {
		rows = append(rows, store.Bookmark{Title: "Item " + strconv.Itoa(i), Channel: "Ch"})
	}
	m := Model{Mode: ModeList, View: ViewBookmarks, Width: 80, Height: 24, Bookmarks: rows, Selected: 99}
	out := View(m)
	lines := strings.Split(out, "\n")
	if len(lines) > 24 {
		t.Errorf("rendered %d lines at Height 24; must fit", len(lines))
	}
	if !strings.Contains(out, "▶ Item 100 ") {
		t.Errorf("selected row 100 not scrolled into view:\n%s", out)
	}
	if !strings.Contains(out, "(90-100 of 100)") {
		t.Errorf("window range not shown:\n%s", out)
	}
	if strings.Contains(out, "Item 1 ") {
		t.Errorf("top row still rendered when scrolled to the end:\n%s", out)
	}
}

func TestViewLongListScrollFollowsKeys(t *testing.T) {
	var rows []store.Bookmark
	for i := 1; i <= 100; i++ {
		rows = append(rows, store.Bookmark{Title: "Item " + strconv.Itoa(i), Channel: "Ch"})
	}
	m := Model{Mode: ModeList, View: ViewBookmarks, Width: 80, Height: 24, Bookmarks: rows}
	for i := 0; i < 50; i++ {
		m, _ = m.Update(key("j"))
	}
	out := View(m)
	if !strings.Contains(out, "▶ Item 51 ") {
		t.Errorf("after 50 j presses the selected row is not visible:\n%s", out)
	}
	if len(strings.Split(out, "\n")) > 24 {
		t.Errorf("view grew past Height 24 after scrolling")
	}
}
