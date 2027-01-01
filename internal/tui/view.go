package tui

import (
	"fmt"
	"math"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/mattn/go-runewidth"

	"github.com/fazaimron27/playshell/internal/player"
	"github.com/fazaimron27/playshell/internal/source"
	"github.com/fazaimron27/playshell/internal/store"
)

// This file is the render half of the TUI: View(m) is a pure state -> string
// function with no side effects and no state transitions, mirroring playmark's
// Playmark.TUI.View (which returns {widget, rect} pairs for the runtime; here
// the Bubble Tea program owns the frame). Layout is the same stack playmark
// assembles: header, body, the input row when a text field is open, the
// now-playing strip while a player runs, and the footer last.
//
// The model carries the terminal size from tea.WindowSizeMsg (Model.Width /
// Model.Height); every widget lays out to effectiveWidth(m), falling back to
// 80 columns before the first size report.

// Styles. playmark styles its widgets per widget; the same palette is kept
// here with lipgloss.
var (
	tableHeadStyle = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("51"))
	stripStyle     = lipgloss.NewStyle().Foreground(lipgloss.Color("51"))
	warnStyle      = lipgloss.NewStyle().Foreground(lipgloss.Color("220"))
	hintStyle      = lipgloss.NewStyle().Foreground(lipgloss.Color("252"))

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

// defaultHeight is the fallback terminal height before the first
// tea.WindowSizeMsg arrives (and in tests that build a zero-value Model).
const defaultHeight = 24

// effectiveHeight returns the terminal height to lay out against: the reported
// height when known, else the default.
func effectiveHeight(m Model) int {
	if m.Height > 0 {
		return m.Height
	}
	return defaultHeight
}

// lineCount reports how many display rows s occupies.
func lineCount(s string) int {
	if s == "" {
		return 0
	}
	return strings.Count(s, "\n") + 1
}

// visibleRowBudget is how many table rows fit on screen once the header,
// footer, an open input row and the now-playing strip are accounted for. used
// is the line count of those already-rendered parts, so a frame renders each
// of them once. The table block itself costs 4 lines of chrome (top border,
// title, header row, bottom border) plus one row of breathing room. Mirrors
// ratatui's TableState scrolling: the list window follows the cursor instead
// of overflowing the terminal.
func visibleRowBudget(m Model, used int) int {
	const chrome = 4
	budget := effectiveHeight(m) - used - chrome - 1
	if budget < 1 {
		budget = 1
	}
	return budget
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
	head := header(m)
	row := inputRow(m)
	foot := footer(m)
	used := lineCount(head) + lineCount(foot)
	if row != "" {
		used += lineCount(row)
	}
	if m.Playing != nil && m.Mode != ModePlaying {
		used++ // the one-row now-playing strip
	}
	parts := []string{head, body(m, visibleRowBudget(m, used))}
	if row != "" {
		parts = append(parts, row)
	}
	if m.Playing != nil && m.Mode != ModePlaying {
		parts = append(parts, nowPlayingStrip(m))
	}
	parts = append(parts, foot)
	return strings.Join(parts, "\n")
}

// --- header ---------------------------------------------------------------------

func header(m Model) string {
	title := "playshell — " + section(m)
	width := effectiveWidth(m) - 2 // -2 for the border columns
	// The box is never narrower than its title: lipgloss would otherwise wrap
	// the title onto several rows and the header would grow past 3 rows.
	if titleWidth := runewidth.StringWidth(title); width < titleWidth {
		width = titleWidth
	}
	return headerBoxStyle.Width(width).Render(title)
}

// section names the page in the header: an overlay names itself, browsing a
// channel's listings keeps the channel as source context, and a local folder
// keeps its breadcrumb. A confirmation names whatever page staged it, the
// same re-dispatch body/1 does.
func section(m Model) string {
	if m.Mode == ModeConfirm && m.ConfirmReturn != "" && m.ConfirmReturn != ModeConfirm {
		m.Mode = m.ConfirmReturn
	}
	// A resume prompt names the page that requested the play, exactly as the
	// body behind it renders that page (playmark's section/1 resume clause).
	if m.Mode == ModeResume && m.PendingResume != nil && m.PendingResume.DisplayMode != "" &&
		m.PendingResume.DisplayMode != ModeResume {
		m.Mode = m.PendingResume.DisplayMode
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
	case ModePlaying:
		// Preparation from Search or Explore keeps that overlay named in the
		// header (playmark's section/1 :playing clauses).
		if m.Playing != nil {
			switch m.Playing.ReturnMode {
			case ModeSearchResults:
				return "Search"
			case ModeExplore:
				return "Explore"
			}
		}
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
func body(m Model, budget int) string {
	page := m
	// A resume decision is an overlay over the exact page that requested the
	// play: render that page while the footer carries the prompt (playmark's
	// body/1 resume branch).
	if page.Mode == ModeResume && page.PendingResume != nil && page.PendingResume.DisplayMode != "" &&
		page.PendingResume.DisplayMode != ModeResume {
		page.Mode = page.PendingResume.DisplayMode
	}
	if page.Mode == ModeConfirm && page.ConfirmReturn != "" && page.ConfirmReturn != ModeConfirm {
		page.Mode = page.ConfirmReturn
	}
	switch {
	case page.Mode == ModePlaying:
		return nowPlayingPanel(page)
	case showingVideos(page):
		return videosBody(page, budget)
	case isSearchMode(page.Mode):
		return searchBody(page, budget)
	case page.Mode == ModeExplore || page.Mode == ModeExploreLoading:
		return exploreBody(page, budget)
	case page.Mode == ModeQueueManage:
		return queueBody(page, budget)
	case page.Mode == ModeHistory:
		return historyBody(page, budget)
	case page.Mode == ModeHelp:
		return helpBody()
	case page.Mode == ModeChannelPlaylistsLoading:
		return channelPlaylistsLoadingBody(page)
	case page.Mode == ModeChannelPlaylists || page.Mode == ModeChannelPlaylistsFilter:
		return channelPlaylistsBody(page, budget)
	default:
		return baseBody(page, budget)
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
		return paragraphBox(m, " Playlists ", "Loading playlists…", infoStyle)
	}
	return paragraphBox(m, " Playlists ", "Loading playlists from "+name+"…", infoStyle)
}

// paragraphBox renders a centered paragraph inside the rounded info box with
// a title line, mirroring playmark's Paragraph block (loading states, search
// input hint, now-playing panel).
func paragraphBox(m Model, title, text string, style lipgloss.Style) string {
	inner := effectiveWidth(m) - 4
	if inner < 10 {
		inner = 10
	}
	var lines []string
	if title != "" {
		lines = append(lines, tableTitleStyle.Render(title))
	}
	lines = append(lines, style.Align(lipgloss.Center).Width(inner).Render(text))
	return infoBoxStyle.Width(inner + 2).Render(strings.Join(lines, "\n"))
}

// channelPlaylistsBody renders the channel's non-playable playlist containers,
// narrowed by the container level's own filter term and marked with its own
// cursor — mirroring playmark's channel_playlists_body/1 (one Playlist column).
func channelPlaylistsBody(m Model, budget int) string {
	playlists := visibleChannelPlaylists(m)
	title := " Playlists "
	if m.ChannelPlaylistFilter != "" {
		title = fmt.Sprintf(`Playlists — "%s" (%d/%d)`, m.ChannelPlaylistFilter, len(playlists), len(m.ChannelPlaylists))
	}
	empty := "No playlists found for this channel."
	if m.ChannelPlaylistFilter != "" {
		empty = `No matches for "` + m.ChannelPlaylistFilter + `".`
	}
	return tableFor(m, budget, playlists, m.ChannelPlaylistSelected, title, []string{"Playlist"}, []int{100}, empty,
		func(c source.PlaylistContainer) []string { return []string{c.Title} })
}

// baseBody renders the four base lists, each narrowed by the active filter
// term so the rows shown are exactly the rows the cursor and actions resolve
// (visibleListWith / playmark's Filter.visible). Columns mirror playmark's
// body/1: bookmarks Title/Channel, subscriptions Channel/URL, playlists
// Playlist/Channel, locals Name/Directory.
func baseBody(m Model, budget int) string {
	switch m.View {
	case ViewBookmarks:
		bookmarks := narrow(m.Bookmarks, m.Filter, bookmarkFields())
		title := filterTitle(m, " Bookmarks ", len(bookmarks), len(m.Bookmarks))
		empty := filterEmpty(m, "No bookmarks yet.\n\nPress \"a\" to add one, or Tab for Subscriptions.")
		return tableFor(m, budget, bookmarks, m.Selected, title, []string{"Title", "Channel"}, []int{65, 35}, empty,
			func(b store.Bookmark) []string { return []string{b.Title, b.Channel} })
	case ViewSubscriptions:
		subscriptions := narrow(m.Subscriptions, m.Filter, subscriptionFields())
		title := filterTitle(m, " Subscriptions ", len(subscriptions), len(m.Subscriptions))
		empty := filterEmpty(m, "No subscriptions yet.\n\nPress \"a\" to add a channel, or Tab for Playlists.")
		return tableFor(m, budget, subscriptions, m.Selected, title, []string{"Channel", "URL"}, []int{40, 60}, empty,
			func(s store.Subscription) []string { return []string{s.Name, s.URL} })
	case ViewPlaylists:
		playlists := narrow(m.Playlists, m.Filter, playlistFields())
		title := filterTitle(m, " Playlists ", len(playlists), len(m.Playlists))
		empty := filterEmpty(m, "No playlists yet.\n\nPress \"a\" to add a YouTube playlist, or Tab for Locals.")
		return tableFor(m, budget, playlists, m.Selected, title, []string{"Playlist", "Channel"}, []int{40, 60}, empty,
			func(p store.Playlist) []string { return []string{p.Title, p.Channel} })
	case ViewLocals:
		locals := narrow(m.Locals, m.Filter, localFields())
		title := filterTitle(m, " Locals ", len(locals), len(m.Locals))
		empty := filterEmpty(m, "No local directories yet.\n\nPress \"a\" to register one, or Tab for Bookmarks.")
		return tableFor(m, budget, locals, m.Selected, title, []string{"Name", "Directory"}, []int{40, 60}, empty,
			func(l store.Local) []string { return []string{l.Name, l.Path} })
	default:
		return warnStyle.Render("No items.")
	}
}

// filterTitle appends the active filter term and the shown/total count to a
// table title (playmark's filter_title/3). An empty filter leaves the title
// untouched.
func filterTitle(m Model, title string, shown, total int) string {
	if m.Filter == "" {
		return title
	}
	return fmt.Sprintf(`%s — "%s" (%d/%d)`, strings.TrimSpace(title), m.Filter, shown, total)
}

// filterEmpty swaps the empty-state text for a no-matches message when a
// filter term is active (playmark's filter_empty/2).
func filterEmpty(m Model, text string) string {
	if m.Filter == "" {
		return text
	}
	return fmt.Sprintf(`No matches for "%s".`, m.Filter)
}

// videosBody renders the videos listing in one of three layouts, mirroring
// playmark's body/1 videos branch: local folders expose Name/Type, the
// Streams tab badges each row's live status, and every other source list
// carries the Duration/Views columns. Rows are narrowed by the active filter
// term, matching visibleListWith (local entries match their file name; videos
// match their title) so the cursor and rendering never diverge.
func videosBody(m Model, budget int) string {
	title, empty := videosLabels(m)
	switch {
	case m.View == ViewLocals:
		localRows := narrow(m.LocalRows, m.Filter, []func(source.LocalEntry) string{
			func(e source.LocalEntry) string { return e.Name },
		})
		return tableFor(m, budget, localRows, m.Selected, filterTitle(m, title, len(localRows), len(m.LocalRows)),
			[]string{"Name", "Type"}, []int{80, 20}, filterEmpty(m, empty),
			func(e source.LocalEntry) []string { return []string{e.Name, localEntryType(e)} })
	case m.VideoTab == source.TabStreams:
		videos := narrow(m.Videos, m.Filter, videoFields())
		return tableFor(m, budget, videos, m.Selected, filterTitle(m, title, len(videos), len(m.Videos)),
			[]string{"Title", "Status"}, []int{85, 15}, filterEmpty(m, empty),
			func(v source.Video) []string { return []string{v.Title, liveBadge(v.Live)} })
	default:
		videos := narrow(m.Videos, m.Filter, videoFields())
		return tableFor(m, budget, videos, m.Selected, filterTitle(m, title, len(videos), len(m.Videos)),
			[]string{"Title", "Duration", "Views"}, []int{64, 16, 20}, filterEmpty(m, empty), videoRow)
	}
}

// videosLabels names the videos listing's table title and empty-state text,
// mirroring playmark's videos_labels/1: a playlist's videos (opened from a
// saved playlist or a channel-playlist container) say "Playlist videos", a
// local folder uses its breadcrumb, the Streams tab badges live status, and
// the ordinary channel listing is "Videos".
func videosLabels(m Model) (title, empty string) {
	switch {
	case m.VideosReturn == ModeChannelPlaylists || m.View == ViewPlaylists:
		return " Playlist videos ", "No available videos."
	case m.View == ViewLocals:
		return " " + localBreadcrumb(m) + " ", "No media files or folders in this directory."
	case m.VideoTab == source.TabStreams:
		return " Streams ", "No streams in this channel."
	default:
		return " Videos ", "No videos in this channel."
	}
}

// searchBody renders the search results table: Title/Duration/Views over the
// overlay's own list, narrowed by its own filter term, with its own cursor.
// The loading state renders an empty table with a hint.
func searchBody(m Model, budget int) string {
	if m.Mode == ModeSearchInput {
		return paragraphBox(m, " Search ", "Search YouTube.\n\nType a query below and press Enter.", warnStyle)
	}
	if m.Mode == ModeSearchLoading {
		return paragraphBox(m, " Search ", "Searching for "+m.SearchQuery+"…", infoStyle)
	}
	results := visibleSearch(m)
	title := " Search results — " + m.SearchQuery + " "
	empty := "No results."
	if m.SearchFilter != "" {
		title = fmt.Sprintf(`Search results — "%s" (%d/%d)`, m.SearchFilter, len(results), len(m.SearchVideos))
		empty = fmt.Sprintf(`No matches for "%s".`, m.SearchFilter)
	}
	return tableFor(m, budget, results, m.SearchSelected, title, []string{"Title", "Duration", "Views"}, []int{64, 16, 20}, empty, videoRow)
}

// exploreBody renders the explore recommendations table: the same
// Title/Duration/Views columns the videos listing uses, over the overlay's own
// list. The loading state renders an empty table with a hint.
func exploreBody(m Model, budget int) string {
	if m.Mode == ModeExploreLoading {
		return paragraphBox(m, " Explore ", "Loading YouTube recommendations…", infoStyle)
	}
	return tableFor(m, budget, m.ExploreVideos, m.ExploreSelected, " Explore ", []string{"Title", "Duration", "Views"}, []int{64, 16, 20},
		"No recommendations found.\n\nPress Esc to return, then E to try again.", videoRow)
}

// queueBody renders the queue-manage table: # / Title / Source over the
// modal's own list, with the modal's own cursor. Local rows are badged so the
// play-path fork is visible; empty renders a hint.
func queueBody(m Model, budget int) string {
	return tableFor(m, budget, m.Queue, m.QueueSelected, " Queue ", []string{"Title", "Source"}, []int{80, 20},
		"Queue is empty.\n\nPress \"e\" on a bookmark, video, or file to add it here.",
		func(q store.QueueItem) []string {
			source := "YouTube"
			if q.Local {
				source = "Local"
			}
			return []string{q.Title, source}
		})
}

// historyBody renders the watch-history table: Title / Played over the
// modal's own list. Played is the stored played_at rendered as a short date;
// empty renders a hint.
func historyBody(m Model, budget int) string {
	if m.HistoryLoading && len(m.History) == 0 {
		return paragraphBox(m, " History ", "Loading history…", infoStyle)
	}
	return tableFor(m, budget, m.History, m.HistorySelected, " History ", []string{"Title", "When"}, []int{80, 20},
		"No history yet.\n\nPlay something to see it here.",
		func(h store.HistoryItem) []string { return []string{h.Title, historyWhen(h.PlayedAt)} })
}

// historyWhen renders a played_at as a compact relative age ("just now",
// "5m ago", "3h ago", "2d ago"), mirroring playmark's history_when/1. A zero
// timestamp renders blank.
func historyWhen(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	secs := int(time.Since(t).Seconds())
	switch {
	case secs < 60:
		return "just now"
	case secs < 3600:
		return fmt.Sprintf("%dm ago", secs/60)
	case secs < 86_400:
		return fmt.Sprintf("%dh ago", secs/3600)
	default:
		return fmt.Sprintf("%dd ago", secs/86_400)
	}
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
		"  j/k or ↑/↓: move        g/Home: top     G/End: bottom",
		"  PageUp/PageDown: page   /: filter       Enter: play/open",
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
		"  j/k: move   [ / ]: reorder   d: remove   c: clear",
		"  Enter: play from top   Esc: close",
		"",
		"History (H)",
		"  j/k: move   Enter: replay   e: queue   n: play next",
		"  d: remove   c: clear   Esc: close",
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

	box := infoBoxStyle.Width(inner + 2)
	if len(rows) == 0 {
		lines := []string{}
		if title != "" {
			lines = append(lines, tableTitleStyle.Render(title))
		}
		// Centered in yellow, like playmark's empty-state Paragraph
		// (alignment: :center); lipgloss wraps long text instead of clipping it.
		lines = append(lines, warnStyle.Align(lipgloss.Center).Width(inner).Render(empty))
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
	lines = append(lines, "  "+tableHeadStyle.Render(joinRow(headers, colWidths)))
	for i, row := range rows {
		if i == selected {
			// The highlight bar spans the full content width (inner+2: the
			// two-column ▶ marker plus the row), like playmark's table row
			// highlight; lipgloss pads the remainder with the background.
			lines = append(lines, selectedStyle.Width(inner+2).Render("▶ "+joinRow(row, colWidths)))
		} else {
			lines = append(lines, "  "+joinRow(row, colWidths))
		}
	}
	return box.Render(strings.Join(lines, "\n"))
}

// rowWindow computes the [start, end) slice of rows visible for a list of
// total rows with the cursor at selected in a budget of maxRows. The window
// follows the cursor so the selected row stays on screen, like ratatui's
// TableState.
func rowWindow(total, selected, maxRows int) (start, end int) {
	if total <= 0 {
		return 0, 0
	}
	if maxRows <= 0 || total <= maxRows {
		return 0, total
	}
	if selected < 0 {
		selected = 0
	}
	if selected >= total {
		selected = total - 1
	}
	if selected >= maxRows {
		start = selected - maxRows + 1
	}
	if start > total-maxRows {
		start = total - maxRows
	}
	return start, start + maxRows
}

// windowTitle appends the visible range to a table title when the window is
// clipped, so a partially shown list is never mistaken for the whole list.
func windowTitle(title string, total, start, end int) string {
	if title == "" || end-start >= total {
		return title
	}
	return fmt.Sprintf("%s (%d-%d of %d) ", strings.TrimSpace(title), start+1, end, total)
}

// tableFor windows items to the visible budget and formats only the rows that
// will actually be drawn — a 10k-row history must not pay for 10k formatted
// rows every frame — then hands the windowed rows to table.
func tableFor[T any](m Model, budget int, items []T, selected int, title string, headers []string, widths []int, empty string, row func(T) []string) string {
	start, end := rowWindow(len(items), selected, budget)
	rows := make([][]string, 0, end-start)
	for _, it := range items[start:end] {
		rows = append(rows, row(it))
	}
	return table(effectiveWidth(m), windowTitle(title, len(items), start, end), headers, rows, widths, selected-start, empty)
}

// scaleWidths turns percentage shares into concrete column widths totaling at
// most inner after reserving the two-space gap between columns. Every caller
// passes playmark's percentage shares (rows summing to 100), e.g. {65, 35} or
// {64, 16, 20}; shares are proportional, so any positive total works. Each
// column gets at least 1 column and the rounding remainder goes to the first.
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
	playerName := p.Player
	if playerName == "" && m.Deps.Player != nil {
		playerName = m.Deps.Player.Executable()
	}
	if playerName != "" {
		line += "  [" + playerName + "]"
	}
	return stripStyle.Render(line)
}

// nowPlayingPanel is the body during playback preparation: the video title,
// where it is playing, any resume offset, the chapter count, and the ordered
// step checklist (playmark's now_playing/1 and now_playing_text/1). The
// checklist advances as the backend reports each stage: steps before the
// current one read "done", the current one "in progress", the rest "waiting".
func nowPlayingPanel(m Model) string {
	p := m.Playing
	if p == nil {
		return paragraphBox(m, " Now playing ", "Playing…", infoStyle)
	}
	playerName := p.Player
	if playerName == "" && m.Deps.Player != nil {
		playerName = m.Deps.Player.Executable()
	}
	lines := []string{p.Title, "", "in " + playerName + resumeDetail(p) + chaptersDetail(p), "", stepChecklist(p)}
	return paragraphBox(m, " Now playing ", strings.Join(lines, "\n"), lipgloss.NewStyle())
}

// resumeDetail is the "resuming at M:SS" line fragment when the play launched
// from a positive checkpoint; empty otherwise.
func resumeDetail(p *Playing) string {
	if p.StartPositionMs != nil && *p.StartPositionMs > 0 {
		return "\n\nresuming at " + playbackTime(*p.StartPositionMs)
	}
	return ""
}

// chaptersDetail is the chapter-count fragment when the caption probe
// reported one; empty otherwise.
func chaptersDetail(p *Playing) string {
	if p.Chapters != nil && *p.Chapters > 0 {
		noun := "chapters"
		if *p.Chapters == 1 {
			noun = "chapter"
		}
		return fmt.Sprintf("\n\n%d %s", *p.Chapters, noun)
	}
	return ""
}

// stepChecklist renders one "[status     ] label" line per planned step,
// relative to the stage the backend last reported (playmark's step_line/4).
func stepChecklist(p *Playing) string {
	stage := p.Stage
	lines := make([]string, 0, len(p.Steps))
	for _, step := range p.Steps {
		status := "waiting"
		if step == stage {
			status = "in progress"
		} else if stepIndex(p.Steps, step) < stepIndex(p.Steps, stage) {
			status = "done"
		}
		lines = append(lines, fmt.Sprintf("[%-11s] %s", status, stepLabel(step, p)))
	}
	return strings.Join(lines, "\n")
}

func stepIndex(steps []string, step string) int {
	for i, s := range steps {
		if s == step {
			return i
		}
	}
	return -1
}

// stepLabel names one step, with detail where the plan carries it: the
// resolving step shows the quality cap and (once reported) the resolved
// shape; the captions step shows the language preference and (once reported)
// the concrete track.
func stepLabel(step string, p *Playing) string {
	switch step {
	case "playing":
		return "Playing"
	case "resolving":
		if p.Stream == nil {
			return "Resolving stream"
		}
		return "Resolving stream — " + streamDetail(p.Stream)
	case "captions":
		if p.Captions == nil {
			return "Captions"
		}
		return "Captions — " + captionDetail(p.Captions)
	}
	return step
}

func streamDetail(s *StreamPlan) string {
	switch s.Result {
	case "":
		return fmt.Sprintf("up to %dp", s.MaxHeight)
	case "split":
		return fmt.Sprintf("%dp cap, video+audio", s.MaxHeight)
	case "muxed":
		return fmt.Sprintf("%dp cap, muxed", s.MaxHeight)
	default:
		return "resolving"
	}
}

func captionDetail(c *CaptionsPlan) string {
	switch {
	case c.Result == "":
		detail := "seeking " + langOrUnknown(c.Default)
		if c.Fallback != "" {
			detail += ", fallback " + langOrUnknown(c.Fallback)
		}
		return detail
	case c.Result == "none":
		return "none available"
	}
	kind, key, _ := strings.Cut(c.Result, ":")
	switch kind {
	case "manual":
		return langOrUnknown(key) + ", uploader-provided"
	case "translated":
		return langOrUnknown(key) + ", auto-translated"
	case "auto":
		return langOrUnknown(key) + ", auto-generated"
	}
	return c.Result
}

func langOrUnknown(code string) string {
	if code == "" {
		return "?"
	}
	return code
}

// playbackTime formats a millisecond offset as M:SS under an hour or
// H:MM:SS beyond, mirroring playmark's playback_time/1.
func playbackTime(milliseconds int64) string {
	if milliseconds < 0 {
		milliseconds = 0
	}
	seconds := milliseconds / 1000
	hours := seconds / 3600
	minutes := (seconds % 3600) / 60
	secs := seconds % 60
	if hours > 0 {
		return fmt.Sprintf("%d:%02d:%02d", hours, minutes, secs)
	}
	return fmt.Sprintf("%d:%02d", minutes, secs)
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
	if m.Mode == ModeFetching {
		// playmark renders the fetching state as a centered cyan paragraph in
		// the input-row slot (input_widget/1's :fetching clause).
		inner := effectiveWidth(m) - 4
		if inner < 10 {
			inner = 10
		}
		text := fetchingText(m.View)
		return infoBoxStyle.Width(inner + 2).Align(lipgloss.Center).Render(
			lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("14")).Render(text))
	}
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
	inner := effectiveWidth(m) - 6 // border (2) + the cursor cell (1) + margin
	if inner < 1 {
		inner = 1
	}
	var text string
	if m.Input == "" && placeholder != "" {
		// The placeholder is plain text; clip it BEFORE styling so an escape
		// sequence can never be cut in half.
		text = cursorStyle.Render(" ") + placeholderStyle.Render(clipTo(placeholder, inner))
	} else {
		text = inputField(m.Input, m.InputCursor, inner)
	}
	boxWidth := effectiveWidth(m) - 2
	if boxWidth < 10 {
		boxWidth = 10
	}
	return inputBoxStyle.Width(boxWidth).Render(clipTo(title, boxWidth) + "\n" + text)
}

// fetchingText is the fetching paragraph's text per view, mirroring
// playmark's fetching_text/1.
func fetchingText(v BaseView) string {
	switch v {
	case ViewSubscriptions:
		return "Adding channel… (Esc to cancel)"
	case ViewPlaylists:
		return "Adding playlist… (Esc to cancel)"
	case ViewLocals:
		return "Registering directory… (Esc to cancel)"
	default:
		return "Fetching metadata… (Esc to cancel)"
	}
}

// inputField renders the editing text with a reversed cursor block at cursor
// (a rune index), windowing the text so the cursor stays visible: leading
// runes are dropped until the part up to and including the cursor fits, and
// the tail is clipped to the remaining width. Styles are applied to complete
// cells only, so an escape sequence can never be cut in half.
func inputField(input string, cursor, width int) string {
	runes := []rune(input)
	if cursor < 0 {
		cursor = 0
	}
	if cursor > len(runes) {
		cursor = len(runes)
	}
	start := 0
	for start < cursor && runewidth.StringWidth(string(runes[start:cursor]))+1 > width {
		start++
	}
	before := string(runes[start:cursor])
	at := " "
	var after string
	if cursor < len(runes) {
		at = string(runes[cursor])
		after = string(runes[cursor+1:])
	}
	used := runewidth.StringWidth(before) + runewidth.StringWidth(at)
	remain := width - used
	if remain < 0 {
		remain = 0
	}
	return before + cursorStyle.Render(at) + clipTo(after, remain)
}

// tailTo returns the longest suffix of s that fits in width display columns,
// dropping whole runes from the front. Used to keep the editing cursor visible
// at the end of a long input field.
func tailTo(s string, width int) string {
	if runewidth.StringWidth(s) <= width {
		return s
	}
	runes := []rune(s)
	start := 0
	for start < len(runes) && runewidth.StringWidth(string(runes[start:])) > width {
		start++
	}
	return string(runes[start:])
}

// inputLabels returns the bordered-field title and placeholder for the add
// field, mirroring playmark's input_labels/1.
func inputLabels(v BaseView) (title, placeholder string) {
	switch v {
	case ViewSubscriptions:
		return " Add subscription — paste a channel URL ", "https://www.youtube.com/@handle/videos"
	case ViewPlaylists:
		return " Add playlist — paste a YouTube playlist URL ", "https://www.youtube.com/playlist?list=…"
	case ViewLocals:
		return " Register directory — type a path ", "~/Videos"
	default:
		return " Add bookmark — paste a YouTube URL ", "https://www.youtube.com/watch?v=…"
	}
}

// --- footer ------------------------------------------------------------------------

// footer renders the mode's key hints, or the transient status / staged
// prompt when one is set — both take precedence over the hints, as in
// playmark's footer_content/1.
func footer(m Model) string {
	text, style := footerContent(m)
	// Lay out to the terminal width like the tables; the longest hint rows are
	// wider than 80 columns, so lipgloss wraps them inside the border and the
	// block grows in height rather than overflowing the terminal (playmark's
	// footer_height/1 does the same).
	width := effectiveWidth(m) - 2
	if width < 10 {
		width = 10
	}
	return footerBoxStyle.Width(width).Render(style.Render(text))
}

// statusStyle picks the footer color for a transient status from its kind,
// mirroring playmark's {:info, msg} → :green / {:error, msg} → :red and its
// :cyan loading hints. StatusKind is set where the status is set, not inferred
// from the message text.
func statusStyle(kind StatusKind) lipgloss.Style {
	switch kind {
	case StatusError:
		return errorStyle
	case StatusLoading:
		return infoStyle
	default:
		return successStyle
	}
}

func footerContent(m Model) (string, lipgloss.Style) {
	if m.Status != nil && *m.Status != "" {
		if m.StatusKind == StatusError {
			return shortError(*m.Status), errorStyle
		}
		return *m.Status, statusStyle(m.StatusKind)
	}
	if m.Confirm != nil {
		return fmt.Sprintf("%s  (y: yes | any other key: cancel)", m.Confirm.Prompt), warnStyle
	}
	if m.Resume != nil {
		position := int64(0)
		if m.PendingResume != nil && m.PendingResume.PositionMs != nil {
			position = *m.PendingResume.PositionMs
		}
		return fmt.Sprintf("Resume %q from %s?  (y: resume | n: start over | Esc: cancel)", m.Resume.Title, playbackTime(position)), warnStyle
	}
	// With an active filter, base and video lists surface the clear/edit keys
	// instead of the full hint row (playmark's footer_content/1 order: local
	// videos first, then the generic clause).
	if m.Filter != "" && m.Mode == ModeVideos && m.View == ViewLocals {
		return fmt.Sprintf(`filtering "%s" | /: edit | Esc: clear | j/k | Enter: open/play | r: refresh`, m.Filter), hintStyle
	}
	if m.Filter != "" && (m.Mode == ModeList || m.Mode == ModeVideos) {
		return fmt.Sprintf(`filtering "%s" | /: edit | Esc: clear | j/k | Enter: select`, m.Filter), hintStyle
	}

	switch m.Mode {
	case ModeInput:
		return "Enter: add | Esc: cancel", hintStyle
	case ModeSearchInput:
		return "Enter: search | Esc: back", hintStyle
	case ModeFetching:
		return "Working… (Esc to cancel)", infoStyle
	case ModeLoading:
		return "Loading… (Esc to cancel)", infoStyle
	case ModeSearchLoading:
		return "Searching… (Esc to cancel)", infoStyle
	case ModeExploreLoading, ModeChannelPlaylistsLoading:
		return "Loading… (Esc to cancel)", infoStyle
	case ModeFilter, ModeSearchFilter, ModeChannelPlaylistsFilter:
		return "type to filter | Enter/Esc: keep | backspace: edit", hintStyle
	case ModeQueueManage:
		return "j/k | [/]: move | d: remove | c: clear | Enter: play | Esc: back | q: quit", hintStyle
	case ModeHelp:
		return "Esc/?: close | q: quit", hintStyle
	case ModeHistory:
		return "j/k | Enter: play | e: queue | n: play next | d: remove | c: clear | Esc: back | q: quit", hintStyle
	case ModeExplore:
		return "j/k | Enter: play | b: bookmark | e: queue | n: play next | Esc: back\nQ: queue | H: history | q: quit", hintStyle
	case ModeSearchResults:
		if m.SearchFilter != "" {
			return fmt.Sprintf("filtering \"%s\" | /: edit | Esc: clear | j/k | Enter: play\nS: new | Q: queue | H: history | q: quit", m.SearchFilter), hintStyle
		}
		return "j/k | Enter: play | b: bookmark | e: queue | n: play next | /: filter | S: new | Esc: back\nQ: queue | H: history | q: quit", hintStyle
	case ModePlaying:
		if m.Playing != nil && m.Playing.Stage == player.StagePlaying {
			return "Starting player… (Esc to cancel)", infoStyle
		}
		return "Preparing playback… (Esc to cancel)", infoStyle
	case ModeChannelPlaylists:
		if m.ChannelPlaylistFilter != "" {
			return fmt.Sprintf("filtering \"%s\" | /: edit | Esc: clear | j/k | Enter: open\np: save | v: videos | s: streams\nS: search | E: explore | Q: queue | H: history | q: quit", m.ChannelPlaylistFilter), hintStyle
		}
		return "j/k | Enter: open | p: save | /: filter | Esc: back\nv: videos | s: streams\nS: search | E: explore | Q: queue | H: history | q: quit", hintStyle
	case ModeList:
		return browseFooter(m.View), hintStyle
	case ModeVideos:
		return videoFooter(m), hintStyle
	case ModeConfirm:
		return "y: yes | any other key: cancel", hintStyle
	case ModeResume:
		return "y: resume | n: start over | Esc: cancel", hintStyle
	default:
		return "q: quit", hintStyle
	}
}

// errorMaxLen caps a collapsed error status (playmark's @error_max_len).
const errorMaxLen = 120

// shortError collapses a multi-line error status (often raw stderr) to its
// first non-blank trimmed line, capped at errorMaxLen runes with an ellipsis,
// so it fits the footer (playmark's short_error/1).
func shortError(msg string) string {
	first := ""
	for _, line := range strings.Split(msg, "\n") {
		if trimmed := strings.TrimSpace(line); trimmed != "" {
			first = trimmed
			break
		}
	}
	if runes := []rune(first); len(runes) > errorMaxLen {
		return string(runes[:errorMaxLen-1]) + "…"
	}
	return first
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
