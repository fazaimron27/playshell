package tui

import (
	"fmt"
	"math"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/mattn/go-runewidth"

	"github.com/fazaimron27/playshell/internal/source"
)

// This file is the render half of the TUI: View(m) is a pure state -> string
// function with no side effects and no state transitions, mirroring playmark's
// Playmark.TUI.View (which returns {widget, rect} pairs for the runtime; here
// the Bubble Tea program owns the frame). Layout is the same stack playmark
// assembles: header, body, the input row when a text field is open, the
// now-playing strip while a player runs, and the footer last.
//
// Terminal width is not part of the Model yet, so columns are fixed widths and
// borders are skipped; width-aware layout arrives when the model carries a
// tea.WindowSizeMsg.

// Styles. playmark styles its widgets per widget; the same palette is kept
// here with lipgloss.
var (
	headerStyle    = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("212"))
	tableHeadStyle = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("51"))
	stripStyle     = lipgloss.NewStyle().Foreground(lipgloss.Color("51"))
	warnStyle      = lipgloss.NewStyle().Foreground(lipgloss.Color("220"))
	hintStyle      = lipgloss.NewStyle().Foreground(lipgloss.Color("252"))
	inputStyle     = lipgloss.NewStyle().Foreground(lipgloss.Color("10"))

	// selectedStyle is playmark's highlight_style: black text on a cyan
	// background, bold, so the cursor row is a full-width bar.
	selectedStyle = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("0")).Background(lipgloss.Color("51"))
	// tableTitleStyle names the bordered table block, e.g. " Bookmarks ".
	tableTitleStyle = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("51"))
	// placeholderStyle colors an empty text field's hint (playmark's
	// placeholder_style: dark gray) and cursorStyle is the editing cursor
	// (playmark's reversed block).
	placeholderStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("8"))
	cursorStyle      = lipgloss.NewStyle().Reverse(true)
	// errorStyle is playmark's :red footer status; successStyle is :green.
	errorStyle   = lipgloss.NewStyle().Foreground(lipgloss.Color("9"))
	successStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("10"))
	infoStyle    = lipgloss.NewStyle().Foreground(lipgloss.Color("14"))

	// Box styles: every widget in playmark is a rounded bordered block.
	headerBoxStyle = lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(lipgloss.Color("212")).
			Foreground(lipgloss.Color("212")).
			Bold(true).
			Align(lipgloss.Center)
	tableBoxStyle = lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder())
	inputBoxStyle = lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(lipgloss.Color("10"))
	footerBoxStyle = lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(lipgloss.Color("12")).
			Align(lipgloss.Center)
	// infoBoxStyle is the cyan-bordered block playmark uses for the help,
	// queue, history and now-playing panel.
	infoBoxStyle = lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(lipgloss.Color("51"))

	// selectedMark is the row marker for the cursor row; plainMark keeps the
	// other rows' columns aligned under it.
	selectedMark = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("51")).Render("▶ ")
	plainMark    = "  "
)

// defaultWidth is the fallback terminal width before the first
// tea.WindowSizeMsg arrives (and in tests that build a zero-value Model).
const defaultWidth = 80

// effectiveWidth returns the terminal width to lay out against: the reported
// width when known, else the default.
func effectiveWidth(m Model) int {
	if m.Width > 0 {
		return m.Width
	}
	return defaultWidth
}

// View renders the model as the TUI's screen: the header line, the body for
// the current mode, the input row when a text field is open, the one-row
// now-playing strip while a player is running, and the footer. Pure — state
// in, string out.
//
// The footer's transient status is rendered here but not armed or cleared
// here: clearing a status is a state transition (playmark arms a one-shot
// timer from its subscriptions/1 reconciliation), so it belongs to Update's
// side of the boundary, not to rendering.
func View(m Model) string {
	parts := []string{header(m), body(m)}
	if row := inputRow(m); row != "" {
		parts = append(parts, row)
	}
	if m.Playing != nil && m.Mode != ModePlaying {
		parts = append(parts, nowPlayingStrip(m))
	}
	parts = append(parts, footer(m))
	return strings.Join(parts, "\n")
}

// --- header ---------------------------------------------------------------------

func header(m Model) string {
	style := headerBoxStyle.Width(effectiveWidth(m) - 2) // -2 for the border columns
	return style.Render("playshell — " + section(m))
}

// section names the page in the header: an overlay names itself, browsing a
// channel's listings keeps the channel as source context, and a local folder
// keeps its breadcrumb. A confirmation names whatever page staged it, the
// same re-dispatch body/1 does.
func section(m Model) string {
	if m.Mode == ModeConfirm && m.ConfirmReturn != "" && m.ConfirmReturn != ModeConfirm {
		m.Mode = m.ConfirmReturn
	}
	switch m.Mode {
	case ModeQueueManage:
		return "Queue"
	case ModeHistory:
		return "History"
	case ModeHelp:
		return "Help"
	case ModeExplore, ModeExploreLoading:
		return "Explore"
	case ModeSearchInput, ModeSearchLoading, ModeSearchResults, ModeSearchFilter:
		return "Search"
	case ModeChannelPlaylists, ModeChannelPlaylistsLoading, ModeChannelPlaylistsFilter:
		if name := m.ChannelPlaylistChannelName; name != nil && *name != "" {
			return *name
		}
		return "Playlists"
	}
	if m.View == ViewLocals && m.LocalPath != nil {
		return localBreadcrumb(m)
	}
	if (showingVideos(m) || m.Mode == ModePlaying) && m.ChannelName != nil && *m.ChannelName != "" {
		return *m.ChannelName
	}
	return viewSection(m.View)
}

func viewSection(v BaseView) string {
	switch v {
	case ViewBookmarks:
		return "Bookmarks"
	case ViewSubscriptions:
		return "Subscriptions"
	case ViewPlaylists:
		return "Playlists"
	case ViewLocals:
		return "Locals"
	default:
		if v != "" {
			return string(v)
		}
		return "Playshell"
	}
}

// localBreadcrumb names the folder currently open: the registered root's name
// (or its basename) with the path below it appended, mirroring playmark's
// local_breadcrumb/1.
func localBreadcrumb(m Model) string {
	rootName := ""
	switch {
	case m.LocalRootName != nil && *m.LocalRootName != "":
		rootName = *m.LocalRootName
	case m.LocalRoot != nil:
		rootName = filepath.Base(*m.LocalRoot)
	}
	if m.LocalPath == nil {
		if rootName != "" {
			return rootName
		}
		return "Files"
	}
	if m.LocalRoot == nil || *m.LocalPath == *m.LocalRoot {
		if rootName != "" {
			return rootName
		}
		return filepath.Base(*m.LocalPath)
	}
	rel, err := filepath.Rel(*m.LocalRoot, *m.LocalPath)
	if err != nil {
		return filepath.Base(*m.LocalPath)
	}
	return filepath.Join(rootName, rel)
}

// showingVideos reports whether the body is a source video list — the videos
// mode itself, or a filter open over it (FilterReturn names the mode the
// filter was staged from).
func showingVideos(m Model) bool {
	if m.Mode == ModeVideos {
		return true
	}
	return m.Mode == ModeFilter && m.FilterReturn == ModeVideos
}

// --- body -----------------------------------------------------------------------

// body renders the active mode's content. A confirmation re-dispatches on the
// mode it will return to — the page it was staged from stays on screen with
// the prompt in the footer, mirroring playmark's body/1.
func body(m Model) string {
	page := m
	if page.Mode == ModeConfirm && page.ConfirmReturn != "" && page.ConfirmReturn != ModeConfirm {
		page.Mode = page.ConfirmReturn
	}
	switch {
	case page.Mode == ModePlaying:
		return nowPlayingPanel(page.Playing)
	case showingVideos(page):
		return videosBody(page)
	case isSearchMode(page.Mode):
		return searchBody(page)
	case page.Mode == ModeExplore || page.Mode == ModeExploreLoading:
		return exploreBody(page)
	case page.Mode == ModeQueueManage:
		return queueBody(page)
	case page.Mode == ModeHistory:
		return historyBody(page)
	case page.Mode == ModeHelp:
		return helpBody()
	case page.Mode == ModeChannelPlaylistsLoading:
		return channelPlaylistsLoadingBody(page)
	case page.Mode == ModeChannelPlaylists || page.Mode == ModeChannelPlaylistsFilter:
		return channelPlaylistsBody(page)
	default:
		return baseBody(page)
	}
}

// channelPlaylistsLoadingBody renders the channel playlist container while it
// loads, naming the channel when known (playmark's
// channel_playlists_loading_body/1).
func channelPlaylistsLoadingBody(m Model) string {
	name := ""
	if m.ChannelPlaylistChannelName != nil {
		name = *m.ChannelPlaylistChannelName
	}
	if name == "" {
		return warnStyle.Render("Loading playlists...")
	}
	return warnStyle.Render("Loading playlists from " + name + "...")
}

// channelPlaylistsBody renders the channel's non-playable playlist containers,
// narrowed by the container level's own filter term and marked with its own
// cursor — mirroring playmark's channel_playlists_body/1 (one Playlist column).
func channelPlaylistsBody(m Model) string {
	playlists := visibleChannelPlaylists(m)
	rows := make([][]string, 0, len(playlists))
	for _, c := range playlists {
		rows = append(rows, []string{c.Title})
	}
	empty := "No playlists found for this channel."
	if m.ChannelPlaylistFilter != "" {
		empty = `No matches for "` + m.ChannelPlaylistFilter + `".`
	}
	return table(effectiveWidth(m), " Channel playlists ", []string{"Playlist"}, rows, []int{100}, m.ChannelPlaylistSelected, empty)
}

// baseBody renders the four base lists, each narrowed by the active filter
// term so the rows shown are exactly the rows the cursor and actions resolve
// (visibleListWith / playmark's Filter.visible). Columns mirror playmark's
// body/1: bookmarks Title/Channel, subscriptions Channel/URL, playlists
// Playlist/Channel, locals Name/Directory.
func baseBody(m Model) string {
	switch m.View {
	case ViewBookmarks:
		bookmarks := narrow(m.Bookmarks, m.Filter, bookmarkFields())
		rows := make([][]string, 0, len(bookmarks))
		for _, b := range bookmarks {
			rows = append(rows, []string{b.Title, b.Channel})
		}
		return table(effectiveWidth(m), " Bookmarks ", []string{"Title", "Channel"}, rows, []int{65, 35}, m.Selected,
			`No bookmarks yet. Press "a" to add one.`)
	case ViewSubscriptions:
		subscriptions := narrow(m.Subscriptions, m.Filter, subscriptionFields())
		rows := make([][]string, 0, len(subscriptions))
		for _, s := range subscriptions {
			rows = append(rows, []string{s.Name, s.URL})
		}
		return table(effectiveWidth(m), " Subscriptions ", []string{"Channel", "URL"}, rows, []int{40, 60}, m.Selected,
			`No subscriptions yet. Press "a" to add a channel.`)
	case ViewPlaylists:
		playlists := narrow(m.Playlists, m.Filter, playlistFields())
		rows := make([][]string, 0, len(playlists))
		for _, p := range playlists {
			rows = append(rows, []string{p.Title, p.Channel})
		}
		return table(effectiveWidth(m), " Playlists ", []string{"Playlist", "Channel"}, rows, []int{40, 60}, m.Selected,
			`No playlists yet. Press "a" to add a YouTube playlist.`)
	case ViewLocals:
		locals := narrow(m.Locals, m.Filter, localFields())
		rows := make([][]string, 0, len(locals))
		for _, l := range locals {
			rows = append(rows, []string{l.Name, l.Path})
		}
		return table(effectiveWidth(m), " Locals ", []string{"Name", "Directory"}, rows, []int{40, 60}, m.Selected,
			`No local directories yet. Press "a" to register one.`)
	default:
		return warnStyle.Render("No items.")
	}
}

// videosBody renders the videos listing in one of three layouts, mirroring
// playmark's body/1 videos branch: local folders expose Name/Type, the
// Streams tab badges each row's live status, and every other source list
// carries the Duration/Views columns. Rows are narrowed by the active filter
// term, matching visibleListWith (local entries match their file name; videos
// match their title) so the cursor and rendering never diverge.
func videosBody(m Model) string {
	switch {
	case m.View == ViewLocals:
		localRows := narrow(m.LocalRows, m.Filter, []func(source.LocalEntry) string{
			func(e source.LocalEntry) string { return e.Name },
		})
		rows := make([][]string, 0, len(localRows))
		for _, e := range localRows {
			rows = append(rows, []string{e.Name, localEntryType(e)})
		}
		return table(effectiveWidth(m), " Files ", []string{"Name", "Type"}, rows, []int{80, 20}, m.Selected,
			"No media files or folders in this directory.")
	case m.VideoTab == source.TabStreams:
		videos := narrow(m.Videos, m.Filter, videoFields())
		rows := make([][]string, 0, len(videos))
		for _, v := range videos {
			rows = append(rows, []string{v.Title, liveBadge(v.Live)})
		}
		return table(effectiveWidth(m), " Streams ", []string{"Title", "Status"}, rows, []int{85, 15}, m.Selected,
			"No streams in this channel.")
	default:
		videos := narrow(m.Videos, m.Filter, videoFields())
		rows := make([][]string, 0, len(videos))
		for _, v := range videos {
			rows = append(rows, videoRow(v))
		}
		return table(effectiveWidth(m), " Videos ", []string{"Title", "Duration", "Views"}, rows, []int{64, 16, 20}, m.Selected,
			"No videos in this channel.")
	}
}

// searchBody renders the search results table: Title/Duration/Views over the
// overlay's own list, narrowed by its own filter term, with its own cursor.
// The loading state renders an empty table with a hint.
func searchBody(m Model) string {
	if m.Mode == ModeSearchInput || m.Mode == ModeSearchLoading {
		hint := "Type a query and press Enter."
		if m.Mode == ModeSearchLoading {
			hint = "Searching…"
		}
		return table(effectiveWidth(m), " Search ", []string{"Title", "Duration", "Views"}, nil, []int{64, 16, 20}, 0, hint)
	}
	rows := make([][]string, 0, len(m.SearchVideos))
	for _, v := range visibleSearch(m) {
		rows = append(rows, videoRow(v))
	}
	return table(effectiveWidth(m), " Search ", []string{"Title", "Duration", "Views"}, rows, []int{64, 16, 20}, m.SearchSelected,
		"No search results.")
}

// exploreBody renders the explore recommendations table: the same
// Title/Duration/Views columns the videos listing uses, over the overlay's own
// list. The loading state renders an empty table with a hint.
func exploreBody(m Model) string {
	if m.Mode == ModeExploreLoading {
		return table(effectiveWidth(m), " Explore ", []string{"Title", "Duration", "Views"}, nil, []int{64, 16, 20}, 0,
			"Loading YouTube recommendations…")
	}
	rows := make([][]string, 0, len(m.ExploreVideos))
	for _, v := range m.ExploreVideos {
		rows = append(rows, videoRow(v))
	}
	return table(effectiveWidth(m), " Explore ", []string{"Title", "Duration", "Views"}, rows, []int{64, 16, 20}, m.ExploreSelected,
		"No recommendations.")
}

// queueBody renders the queue-manage table: # / Title / Source over the
// modal's own list, with the modal's own cursor. Local rows are badged so the
// play-path fork is visible; empty renders a hint.
func queueBody(m Model) string {
	rows := make([][]string, 0, len(m.Queue))
	for i, q := range m.Queue {
		source := "YouTube"
		if q.Local {
			source = "Local"
		}
		rows = append(rows, []string{strconv.Itoa(i + 1), q.Title, source})
	}
	return table(effectiveWidth(m), " Queue ", []string{"#", "Title", "Source"}, rows, []int{5, 75, 20}, m.QueueSelected,
		"Queue is empty. Press \"e\" on a video to enqueue it.")
}

// historyBody renders the watch-history table: Title / Played over the
// modal's own list. Played is the stored played_at rendered as a short date;
// empty renders a hint.
func historyBody(m Model) string {
	rows := make([][]string, 0, len(m.History))
	for _, h := range m.History {
		rows = append(rows, []string{h.Title, h.PlayedAt.Format("2006-01-02 15:04")})
	}
	return table(effectiveWidth(m), " History ", []string{"Title", "Played"}, rows, []int{75, 25}, m.HistorySelected,
		"No watch history yet. Plays land here automatically.")
}

// helpBody renders the static keybinding reference. It is hand-authored and
// kept in lockstep with the key handlers by hand (playmark's help_body/0) —
// the footer only surfaces a mode's most relevant keys, this lists them all.
func helpBody() string {
	lines := []string{
		"Global (from any browse list)",
		"  S: search   E: explore   Q: queue   H: history",
		"  ?: this help   q: quit",
		"",
		"Lists (bookmarks, subscriptions, playlists, locals, videos)",
		"  j/k or up/down: move   g/Home: top   G/End: bottom",
		"  PageUp/PageDown: page   /: filter   Enter: play/open",
		"  a: add   d: delete   Tab: next view",
		"  b: bookmark (video lists)",
		"  e: queue (tail)   n: play next (after head)",
		"  r: refresh (local folder)",
		"  d in a local folder: delete that file from disk (permanent)",
		"",
		"Channel",
		"  v: videos   s: streams   p: playlists",
		"  Enter on a playlist: open   p on a playlist: save",
		"",
		"Queue (Q)",
		"  j/k: move   [/]: reorder   d: remove   c: clear",
		"  Enter: play from top   e/n: enqueue   Esc: close",
		"",
		"History (H)",
		"  j/k: move   Enter: replay   e: queue   n: play next",
		"  d: remove   c: clear   Esc: close",
		"",
		"Search (S) / Explore (E)",
		"  Enter: play   b: bookmark   e: queue   n: play next",
		"  Esc: back",
		"",
		"Filter (/)",
		"  type to narrow   Enter/Esc: keep   Esc again: clear",
		"",
		"While something is playing",
		"  browsing stays open; the strip above the footer names the video",
		"  Enter on another video: replaces it (mpv/VLC only)",
		"  X: stop the player, stay in playshell (mpv/VLC only)",
		"  q: stop the player and quit",
		"",
		"While a play is being prepared",
		"  Esc: cancel and go back (the player never starts)",
		"",
		"Esc / ?: close this help",
	}
	return infoBoxStyle.Align(lipgloss.Left).Render(tableTitleStyle.Render(" Help ") + "\n" + strings.Join(lines, "\n"))
}

// table renders rows under a header inside a rounded bordered block, marking
// the selected row with a full-width black-on-cyan highlight bar and a ▶
// symbol. title names the block (playmark's table titles, e.g. " Bookmarks ");
// width is the terminal width the block lays out to. Column widths are
// percentages of the inner width: widths[i] is the percentage share of that
// column. Cells are padded to their column's width (long cells are truncated
// with an ellipsis) so columns stay aligned whatever the content. An empty
// list renders the empty message centered in yellow inside the same border.
func table(width int, title string, headers []string, rows [][]string, widths []int, selected int, empty string) string {
	inner := width - 4 // two border columns plus two padding columns
	if inner < 10 {
		inner = 10
	}
	colWidths := scaleWidths(widths, inner)

	if len(rows) == 0 {
		box := infoBoxStyle.Width(inner + 2)
		lines := []string{}
		if title != "" {
			lines = append(lines, tableTitleStyle.Render(title))
		}
		lines = append(lines, warnStyle.Render(clipTo(empty, inner)))
		return box.Render(strings.Join(lines, "\n"))
	}
	if selected < 0 {
		selected = 0
	}
	if selected >= len(rows) {
		selected = len(rows) - 1
	}

	var lines []string
	if title != "" {
		lines = append(lines, tableTitleStyle.Render(title))
	}
	lines = append(lines, tableHeadStyle.Render(joinRow(headers, colWidths)))
	for i, row := range rows {
		if i == selected {
			lines = append(lines, selectedStyle.Render("▶ "+joinRow(row, colWidths)))
		} else {
			lines = append(lines, "  "+joinRow(row, colWidths))
		}
	}
	return infoBoxStyle.Width(inner + 2).Render(strings.Join(lines, "\n"))
}

// scaleWidths turns percentage shares into concrete column widths totaling
// at most inner (leaving room for the two-space gaps between columns). A
// widths slice whose entries are already pixel-ish (total <= 100 and not all
// small) is treated as percentages regardless: playmark uses percentages, so
// every column is a share.
func scaleWidths(widths []int, inner int) []int {
	if len(widths) == 0 {
		return widths
	}
	total := 0
	for _, w := range widths {
		total += w
	}
	if total <= 0 {
		return widths
	}
	gaps := 2 * (len(widths) - 1)
	avail := inner - gaps
	if avail < len(widths) {
		avail = len(widths)
	}
	out := make([]int, len(widths))
	used := 0
	for i, w := range widths {
		share := w * avail / total
		if share < 1 {
			share = 1
		}
		out[i] = share
		used += share
	}
	// Give any rounding remainder to the first column.
	if used < avail {
		out[0] += avail - used
	}
	return out
}

// clipTo truncates s to width display columns.
func clipTo(s string, width int) string {
	if runewidth.StringWidth(s) > width {
		return runewidth.Truncate(s, width, "...")
	}
	return s
}

func joinRow(cells []string, widths []int) string {
	padded := make([]string, 0, len(widths))
	for i, w := range widths {
		cell := ""
		if i < len(cells) {
			cell = cells[i]
		}
		padded = append(padded, padCell(cell, w))
	}
	return strings.Join(padded, "  ")
}

// padCell pads s to width display columns, truncating with an ellipsis when
// it is longer. Width is measured in display cells so wide runes (CJK, emoji)
// keep the column aligned.
func padCell(s string, width int) string {
	w := runewidth.StringWidth(s)
	if w > width {
		return runewidth.Truncate(s, width, "…")
	}
	return s + strings.Repeat(" ", width-w)
}

// --- row helpers -----------------------------------------------------------------

// videoRow renders one video's cells for the playable video lists: Title,
// Duration, Views. The metadata is read defensively — a source that omits it
// (nil Duration/Views, or an older row shape) renders a blank cell, never a
// crash. The live tag is rendered by liveBadge for the Streams tab's Status
// column.
func videoRow(v source.Video) []string {
	return []string{v.Title, formatDuration(v.Duration), formatViews(v.Views)}
}

// formatDuration renders a runtime in seconds as "M:SS" under an hour and
// "H:MM:SS" beyond; nil or negative renders blank.
func formatDuration(secs *int) string {
	if secs == nil || *secs < 0 {
		return ""
	}
	h, m, s := *secs/3600, (*secs%3600)/60, *secs%60
	if h > 0 {
		return fmt.Sprintf("%d:%02d:%02d", h, m, s)
	}
	return fmt.Sprintf("%d:%02d", m, s)
}

// formatViews renders a view count compactly: raw under 1K, else one decimal
// with a K/M/B suffix and a trailing ".0" trimmed (12400 → "12.4K",
// 4000000 → "4M"); nil or negative renders blank.
func formatViews(n *int) string {
	if n == nil || *n < 0 {
		return ""
	}
	v := int64(*n)
	switch {
	case v < 1_000:
		return strconv.Itoa(*n)
	case v < 1_000_000:
		return compactViews(v, 1_000, "K")
	case v < 1_000_000_000:
		return compactViews(v, 1_000_000, "M")
	default:
		return compactViews(v, 1_000_000_000, "B")
	}
}

func compactViews(n, unit int64, suffix string) string {
	scaled := math.Round(float64(n)/float64(unit)*10) / 10
	return strconv.FormatFloat(scaled, 'f', -1, 64) + suffix
}

// liveBadge names a video's broadcast state for the Streams tab's Status
// column. None (a regular upload) renders blank rather than a badge.
func liveBadge(l source.LiveStatus) string {
	switch l {
	case source.Live:
		return "LIVE"
	case source.Ended:
		return "ENDED"
	case source.Upcoming:
		return "SOON"
	default:
		return ""
	}
}

// localEntryType is the Type column of a local folder frame.
func localEntryType(e source.LocalEntry) string {
	if e.IsDir {
		return "Folder"
	}
	return "File"
}

// --- playing ----------------------------------------------------------------------

// nowPlayingStrip is the one-row strip above the footer naming what is
// playing, shown once the player is up and browsing has resumed. Absent
// during preparation (ModePlaying), where the body's panel already reports
// it, and absent when nothing plays.
//
// The player is named through the injected seam: the model carries no player
// name, and Executable() is a pure config read.
func nowPlayingStrip(m Model) string {
	p := m.Playing
	line := "▶ " + orUnknown(p.Title)
	if p.Author != nil && strings.TrimSpace(*p.Author) != "" {
		line += " — " + strings.TrimSpace(*p.Author)
	}
	if m.Deps.Player != nil {
		if exe := m.Deps.Player.Executable(); exe != "" {
			line += "  [" + exe + "]"
		}
	}
	return stripStyle.Render(line)
}

// nowPlayingPanel is the body during playback preparation: what is playing,
// who made it, and whether the player can be controlled yet. playmark's panel
// additionally walks a checklist of play steps; the Go model carries no step
// list, so the panel stays minimal.
func nowPlayingPanel(p *Playing) string {
	if p == nil {
		return infoBoxStyle.Render("Playing…")
	}
	lines := []string{stripStyle.Render("▶ " + orUnknown(p.Title))}
	if p.Author != nil && strings.TrimSpace(*p.Author) != "" {
		lines = append(lines, strings.TrimSpace(*p.Author))
	}
	lines = append(lines, "control: "+controlLabel(p.Control))
	if p.Chapters != nil && *p.Chapters > 0 {
		noun := "chapters"
		if *p.Chapters == 1 {
			noun = "chapter"
		}
		lines = append(lines, fmt.Sprintf("%d %s", *p.Chapters, noun))
	}
	return infoBoxStyle.Align(lipgloss.Center).Render(strings.Join(lines, "\n"))
}

func controlLabel(c ControlState) string {
	switch c {
	case ControlReady:
		return "ready"
	case ControlNone:
		return "none"
	default:
		return "pending"
	}
}

func orUnknown(s string) string {
	if strings.TrimSpace(s) == "" {
		return "Unknown"
	}
	return s
}

// --- input row ----------------------------------------------------------------------

// inputRow renders the text-field modes: the add input and the filter fields.
// Mirrors playmark's input_widget/1 — a bordered block titled per mode, with
// a placeholder when the field is empty and a visible cursor block at the
// editing position. Empty string for modes without a text field.
func inputRow(m Model) string {
	var title, placeholder string
	switch m.Mode {
	case ModeInput:
		title, placeholder = inputLabels(m.View)
	case ModeFilter:
		title = " Filter "
	case ModeSearchFilter:
		title = " Filter search results "
	case ModeChannelPlaylistsFilter:
		title = " Filter channel playlists "
	case ModeSearchInput:
		title, placeholder = " Search YouTube — type a query ", "today's news"
	default:
		return ""
	}
	inner := effectiveWidth(m) - 4
	if inner < 10 {
		inner = 10
	}
	var text string
	if m.Input == "" && placeholder != "" {
		text = placeholderStyle.Render(placeholder)
		// A cursor ahead of an empty placeholder is how the empty field
		// shows that it is focused.
		text = cursorStyle.Render(" ") + text
	} else {
		text = m.Input + cursorStyle.Render(" ")
	}
	return inputBoxStyle.Width(inner + 2).Render(title + "\n" + clipTo(text, inner))
}

// inputLabels returns the bordered-field title and placeholder for the add
// field, mirroring playmark's input_labels/1.
func inputLabels(v BaseView) (title, placeholder string) {
	switch v {
	case ViewSubscriptions:
		return " Add subscription — paste a channel URL ", "https://www.youtube.com/@handle/videos"
	case ViewPlaylists:
		return " Add playlist — paste a YouTube playlist URL ", "https://www.youtube.com/playlist?list=..."
	case ViewLocals:
		return " Register directory — type a path ", "~/Videos"
	default:
		return " Add bookmark — paste a YouTube URL ", "https://www.youtube.com/watch?v=..."
	}
}

// --- footer ------------------------------------------------------------------------

// footer renders the mode's key hints, or the transient status / staged
// prompt when one is set — both take precedence over the hints, as in
// playmark's footer_content/1.
func footer(m Model) string {
	text, style := footerContent(m)
	// Lay out to the terminal width like the tables, but never narrower than
	// the text plus border and padding: the longest hint row is 87 columns,
	// which would wrap inside an 80-column bordered block.
	width := effectiveWidth(m)
	for _, line := range strings.Split(text, "\n") {
		if w := runewidth.StringWidth(line) + 4; w > width {
			width = w
		}
	}
	return footerBoxStyle.Width(width - 2).Render(style.Render(text))
}

// statusStyle picks the footer color for a transient status line. Go's
// Model.Status is a bare *string (no kind), so a failure is recognized by
// wording — any status that reads as an error (contains "failed", "Could not",
// "error", or "Invalid") is red; everything else is the green info color.
func statusStyle(status string) lipgloss.Style {
	lower := strings.ToLower(status)
	for _, marker := range []string{"failed", "could not", "error", "invalid", "already ", "not a directory", "can't", "cannot"} {
		if strings.Contains(lower, marker) {
			return errorStyle
		}
	}
	return successStyle
}

func footerContent(m Model) (string, lipgloss.Style) {
	if m.Status != nil && *m.Status != "" {
		return *m.Status, statusStyle(*m.Status)
	}
	if m.Confirm != nil {
		return fmt.Sprintf("%s  (y: yes | any other key: cancel)", m.Confirm.Prompt), warnStyle
	}
	if m.Resume != nil {
		return fmt.Sprintf("Resume %q?  (y: resume | n: start over | Esc: cancel)", m.Resume.Title), warnStyle
	}
	// With an active filter, the base modes surface the clear/edit keys
	// instead of the full hint row.
	if m.Filter != "" && (m.Mode == ModeList || m.Mode == ModeVideos) {
		return fmt.Sprintf("filtering %q | /: edit | Esc: clear | j/k | Enter: select", m.Filter), hintStyle
	}

	switch m.Mode {
	case ModeInput:
		return "Enter: add | Esc: cancel", hintStyle
	case ModeFilter:
		return "type to filter | Enter/Esc: keep | backspace: edit", hintStyle
	case ModePlaying:
		return "Preparing playback… (Esc to cancel)", infoStyle
	case ModeFetching:
		return "Working… (Esc to cancel)", infoStyle
	case ModeLoading, ModeChannelPlaylistsLoading, ModeExploreLoading:
		return "Loading… (Esc to cancel)", infoStyle
	case ModeSearchLoading:
		return "Searching… (Esc to cancel)", infoStyle
	case ModeList:
		return browseFooter(m.View), hintStyle
	case ModeVideos:
		return videoFooter(m), hintStyle
	case ModeQueueManage:
		return "j/k | [/]: move | d: remove | c: clear | Enter: play | Esc: back | q: close", hintStyle
	case ModeHistory:
		return "j/k | Enter: replay | e: queue | n: play next | d: remove | c: clear | Esc: back | q: close", hintStyle
	case ModeHelp:
		return "Esc/?: close | q: quit", hintStyle
	case ModeExplore:
		return "j/k | Enter: play | b: bookmark | e: queue | n: play next | Esc: back\nQ: queue | H: history | q: quit", hintStyle
	case ModeSearchInput:
		return "Enter: search | Esc: back", hintStyle
	case ModeSearchResults, ModeSearchFilter:
		return "j/k | Enter: play | b: bookmark | e: queue | n: play next | /: filter | S: new | Esc: back\nQ: queue | H: history | q: quit", hintStyle
	case ModeChannelPlaylists, ModeChannelPlaylistsFilter:
		return "j/k | Enter: open | p: save | /: filter | Esc: back\nv: videos | s: streams\nS: search | E: explore | Q: queue | H: history | q: quit", hintStyle
	case ModeConfirm:
		return "y: yes | any other key: cancel", hintStyle
	case ModeResume:
		return "y: resume | n: start over | Esc: cancel", hintStyle
	default:
		return "q: quit", hintStyle
	}
}

// browseFooter is the base list footer: the list's own keys over the global
// row, naming the next view Tab cycles to.
func browseFooter(v BaseView) string {
	actions, next := "j/k | a: add | d: del | Enter: play | e: queue | n: play next | /: filter", "Subscriptions"
	// e/n enqueue only from bookmarks; the other base lists are containers
	// (subscribed channel, saved playlist, registered directory), not videos.
	switch v {
	case ViewSubscriptions:
		actions, next = "j/k | a: add | d: del | Enter: open | /: filter", "Playlists"
	case ViewPlaylists:
		actions, next = "j/k | a: add | d: del | Enter: open | /: filter", "Locals"
	case ViewLocals:
		actions, next = "j/k | a: add | d: del | Enter: open | /: filter", "Bookmarks"
	}
	return fmt.Sprintf("%s\nS: search | E: explore | Q: queue | H: history | Tab: %s | ?: help | q: quit", actions, next)
}

// videoFooter is the videos-listing footer. Local files can't be bookmarked
// (no YouTube URL to look up), so that variant drops the bookmark hint and
// names `d`, which there deletes the file from disk; a channel listing
// (ChannelURL set) exposes all three channel tabs.
func videoFooter(m Model) string {
	const global = "S: search | E: explore | Q: queue | H: history | ?: help | q: quit"
	var actions string
	switch {
	case m.View == ViewLocals:
		actions = "j/k | Enter: open/play | e: queue file | d: del file | r: refresh | /: filter | Esc: back"
	case m.ChannelURL != nil:
		actions = "j/k | Enter: play | b: bookmark | e: queue | n: play next | /: filter | Esc: back\nv: videos | s: streams | p: playlists"
	default:
		actions = "j/k | Enter: play | b: bookmark | e: queue | n: play next | /: filter | Esc: back"
	}
	return actions + "\n" + global
}
