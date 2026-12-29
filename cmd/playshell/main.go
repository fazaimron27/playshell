// Command playshell is a terminal-UI app for bookmarking YouTube videos,
// subscribing to channels, saving playlists, and playing any of it in an
// external player. It is a Go port of playmark.
//
// Usage:
//
//	playshell          launch the TUI (the default)
//	playshell debug    run playback diagnostics outside the TUI
package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/jmoiron/sqlx"

	"github.com/fazaimron27/playshell/internal/config"
	"github.com/fazaimron27/playshell/internal/player"
	"github.com/fazaimron27/playshell/internal/source"
	"github.com/fazaimron27/playshell/internal/store"
	"github.com/fazaimron27/playshell/internal/systemcheck"
	"github.com/fazaimron27/playshell/internal/tui"
)

func main() {
	if err := run(os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintf(os.Stderr, "playshell: %v\n", err)
		os.Exit(1)
	}
}

// run parses args and dispatches to a subcommand. It is separate from main so
// the dispatch logic is testable without starting the real TUI.
func run(args []string, stdout io.Writer) error {
	if len(args) == 0 {
		return runTUI(stdout)
	}

	switch args[0] {
	case "debug":
		fmt.Fprintln(stdout, "playshell debug: playback diagnostics stub (implemented in a later phase)")
		return nil
	default:
		return fmt.Errorf("unknown subcommand %q (usage: playshell [debug])", args[0])
	}
}

// defaultConfigPath returns ~/.config/playshell/config.env, the user
// settings file. A missing file is fine — config.Load falls back to defaults.
func defaultConfigPath() string {
	home, err := os.UserHomeDir()
	if err != nil {
		home = ""
	}
	return filepath.Join(home, ".config", "playshell", "config.env")
}

// runTUI loads the user configuration, verifies the required executables are
// on PATH (exiting with install hints if not — mirroring playmark's
// Mix.Tasks.Playmark), opens the database, builds the concrete deps, and boots
// the TUI. Discord Rich Presence is excluded from playshell, so no presence
// check is made.
func runTUI(stdout io.Writer) error {
	settings, err := config.Load(defaultConfigPath())
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}

	// System check before the TUI: only yt-dlp and the configured player are
	// required, not every player (playmark's SystemCheck.verify).
	if missing := systemcheck.Missing(settings.Player); len(missing) > 0 {
		fmt.Fprint(stdout, systemcheck.Message(settings.Player, missing))
		return fmt.Errorf("missing required programs: %v", missing)
	}

	db, err := store.Open(store.DefaultPath())
	if err != nil {
		return fmt.Errorf("open database: %w", err)
	}
	defer db.Close()

	deps := buildDeps(db, settings)
	return tui.Run(deps)
}

// buildDeps wires the concrete stores, sources, and player into the TUI's
// injected seams. Every concrete type satisfies its seam interface by
// construction; the compile-time assertions below catch a drift at build time.
func buildDeps(db *sqlx.DB, settings config.Settings) tui.Deps {
	metadata := source.NewOEmbed(nil, settings)
	channel := source.NewChannelStore(nil, metadata, nil, settings)
	return tui.Deps{
		Bookmarks:       store.NewBookmarkStore(db),
		Subscriptions:   store.NewSubscriptionStore(db),
		Playlists:       store.NewPlaylistStore(db),
		Locals:          store.NewLocalStore(db),
		Queue:           store.NewQueueStore(db),
		History:         store.NewHistoryStore(db),
		Channel:         channel,
		Search:          source.NewSearchStore(nil, settings),
		Explore:         source.NewExploreStore(nil, settings),
		YouTubePlaylist: source.NewYouTubePlaylistStore(nil, settings),
		LocalFiles:      source.NewLocalFilesStore(),
		Metadata:        metadata,
		Player:          player.NewPlayback(settings.Player, settings),
	}
}

// Compile-time check: the concrete stores satisfy the TUI's store seams, so a
// signature drift fails the build here rather than at runtime.
var _ tui.BookmarkStore = (*store.BookmarkStore)(nil)
var _ tui.SubscriptionStore = (*store.SubscriptionStore)(nil)
var _ tui.PlaylistStore = (*store.PlaylistStore)(nil)
var _ tui.LocalStore = (*store.LocalStore)(nil)
var _ tui.QueueStore = (*store.QueueStore)(nil)
var _ tui.HistoryStore = (*store.HistoryStore)(nil)
var _ tui.ChannelSource = (*source.YtDlpChannelStore)(nil)
var _ tui.SearchSource = (*source.YtDlpSearchStore)(nil)
var _ tui.ExploreSource = (*source.YtDlpExploreStore)(nil)
var _ tui.YouTubePlaylistSource = (*source.YtDlpYouTubePlaylistStore)(nil)
var _ tui.LocalFilesSource = (*source.OsLocalFilesStore)(nil)
var _ tui.MetadataSource = source.MetadataStore((*source.OEmbed)(nil))
