package source

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// mediaExtensions are the file extensions a local entry counts as playable
// media. It mirrors playmark's Playmark.Source.LocalFiles.
var mediaExtensions = map[string]bool{
	".mp4": true, ".mkv": true, ".webm": true, ".avi": true, ".mov": true,
	".m4v": true, ".mpg": true, ".mpeg": true, ".flv": true, ".wmv": true,
	".mp3": true, ".flac": true, ".wav": true, ".ogg": true, ".opus": true,
	".m4a": true, ".aac": true, ".wma": true,
}

// naturalChunkPattern splits a filename into runs of digits and non-digits for
// natural ordering, so "folder2" sorts before "folder10" the way a person
// reads them.
var naturalChunkPattern = regexp.MustCompile(`\d+|\D+`)

// LocalEntry is one browsable row inside a registered local directory: a child
// directory or a playable media file. IsDir tells the TUI whether to open the
// entry or play it.
type LocalEntry struct {
	Name  string
	Path  string
	IsDir bool
}

// LocalFilesStore reads the browsable entries in a registered local directory
// and deletes files inside it. It mirrors playmark's Playmark.Source.LocalFiles.
type LocalFilesStore interface {
	// ListEntries returns the directory's child directories and playable media
	// files, real directories before media files, each group in natural
	// filename order. Child directory symlinks are omitted so browsing cannot
	// follow a cycle or escape the registered tree.
	ListEntries(ctx context.Context, dir string) ([]LocalEntry, error)
	// Delete permanently removes name, a file directly inside dir. It is the
	// only destructive operation in this layer: the listing's containment
	// check is reused, the target is lstat'd so a directory is refused, and a
	// symlink deletes the link, not its target.
	Delete(ctx context.Context, dir, name string) error
}

// OsLocalFilesStore is the LocalFilesStore backed by the local filesystem.
type OsLocalFilesStore struct{}

var _ LocalFilesStore = (*OsLocalFilesStore)(nil)

// NewLocalFilesStore builds a local-files source. It consumes no settings: the
// listing is pure filesystem, with no yt-dlp involvement.
func NewLocalFilesStore() *OsLocalFilesStore {
	return &OsLocalFilesStore{}
}

// ListEntries reads one folder's top level. Only the requested directory's
// immediate children are listed: child directories and media files, with
// non-media and special files dropped.
func (s *OsLocalFilesStore) ListEntries(ctx context.Context, dir string) ([]LocalEntry, error) {
	// The same containment check Delete reuses; for the root itself it passes
	// trivially, and a registered root may itself be a directory symlink.
	if err := validateDirectory(dir, dir); err != nil {
		return nil, fmt.Errorf("could not read %s: %w", dir, err)
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("could not read %s: %w", dir, err)
	}

	var out []LocalEntry
	for _, e := range entries {
		if entry, ok := localEntry(dir, e); ok {
			out = append(out, entry)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].IsDir != out[j].IsDir {
			return out[i].IsDir // directories sort first
		}
		return naturalLess(out[i].Name, out[j].Name)
	})
	return out, nil
}

// Delete permanently removes dir/name — no trash, no undo; the TUI stages
// confirmation upstream. The containment proof is the listing's: dirname(path)
// must be a real, non-symlinked directory at or below dir. The target is then
// lstat'd so a directory is refused even if a caller's guard let one through,
// and os.Remove on a symlink removes only the link, leaving its target.
func (s *OsLocalFilesStore) Delete(ctx context.Context, dir, name string) error {
	path := filepath.Join(dir, name)
	if err := validateDirectory(filepath.Dir(path), dir); err != nil {
		return fmt.Errorf("could not delete %s: %w", path, err)
	}

	info, err := os.Lstat(path)
	if err != nil {
		return fmt.Errorf("could not delete %s: %w", path, err)
	}
	if !info.Mode().IsRegular() && info.Mode()&os.ModeSymlink == 0 {
		return fmt.Errorf("could not delete %s: not a file", path)
	}

	if err := os.Remove(path); err != nil {
		return fmt.Errorf("could not delete %s: %w", path, err)
	}
	return nil
}

// validateDirectory proves dir is root itself or a real, non-symlinked directory
// beneath it: every path component between the two must lstat as a directory,
// so a symlinked component cannot carry a path outside the tree. The reasons are
// verb-free so ListEntries and Delete can each name their own operation in the
// message they wrap around them.
func validateDirectory(dir, root string) error {
	absDir, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return err
	}
	if absDir == absRoot {
		return nil
	}

	rel, err := filepath.Rel(absRoot, absDir)
	if err != nil {
		return fmt.Errorf("outside registered directory: %w", err)
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		return errors.New("outside registered directory")
	}

	current := absRoot
	for _, part := range strings.Split(rel, string(os.PathSeparator)) {
		current = filepath.Join(current, part)
		info, err := os.Lstat(current)
		if err != nil {
			return err
		}
		if !info.IsDir() {
			return errors.New("not a browsable directory")
		}
	}
	return nil
}

// localEntry classifies one child of dir: a real directory, or a regular file
// (or a symlink to one) whose name carries a media extension. Symlinks to
// directories are dropped, as are non-media files and special files.
func localEntry(dir string, e os.DirEntry) (LocalEntry, bool) {
	path := filepath.Join(dir, e.Name())

	switch {
	case e.IsDir():
		return LocalEntry{Name: e.Name(), Path: path, IsDir: true}, true
	case e.Type().IsRegular():
		return mediaEntry(e.Name(), path)
	case e.Type()&os.ModeSymlink != 0:
		// Follow the link: only symlinks to regular files survive, and a
		// symlink to a directory is dropped like any other child directory
		// symlink.
		info, err := os.Stat(path)
		if err != nil || !info.Mode().IsRegular() {
			return LocalEntry{}, false
		}
		return mediaEntry(e.Name(), path)
	default:
		return LocalEntry{}, false
	}
}

// mediaEntry keeps a file entry only when its name carries a media extension.
func mediaEntry(name, path string) (LocalEntry, bool) {
	if !mediaExtensions[strings.ToLower(filepath.Ext(name))] {
		return LocalEntry{}, false
	}
	return LocalEntry{Name: name, Path: path}, true
}

// naturalLess orders two filenames by natural splitting: each name becomes a
// sequence of digit and non-digit runs (compared case-insensitively), digit
// runs numerically and the rest lexically, so "folder2" precedes "folder10".
func naturalLess(a, b string) bool {
	aChunks := naturalChunkPattern.FindAllString(strings.ToLower(a), -1)
	bChunks := naturalChunkPattern.FindAllString(strings.ToLower(b), -1)
	for i := range min(len(aChunks), len(bChunks)) {
		if c := compareChunk(aChunks[i], bChunks[i]); c != 0 {
			return c < 0
		}
	}
	return len(aChunks) < len(bChunks)
}

// compareChunk orders two natural chunks: both numeric compares numerically,
// otherwise lexically.
func compareChunk(a, b string) int {
	an, aErr := strconv.Atoi(a)
	bn, bErr := strconv.Atoi(b)
	if aErr == nil && bErr == nil {
		return cmp.Compare(an, bn)
	}
	return strings.Compare(a, b)
}
