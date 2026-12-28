package source

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLocalFilesListEntriesDirsBeforeFilesNaturalOrder(t *testing.T) {
	dir := t.TempDir()

	for _, name := range []string{"zeta_folder", "alpha_folder", "folder10", "folder2"} {
		if err := os.MkdirAll(filepath.Join(dir, name), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", name, err)
		}
	}
	for _, name := range []string{"zebra.mp4", "apple.mp3", "banana.wav", "notes.txt"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o644); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}
	// A symlink to a child directory: omitted from the listing.
	if err := os.Symlink(filepath.Join(dir, "alpha_folder"), filepath.Join(dir, "linkdir")); err != nil {
		t.Fatalf("symlink linkdir: %v", err)
	}
	// A symlink to a regular media file: kept as a file entry.
	if err := os.Symlink(filepath.Join(dir, "zebra.mp4"), filepath.Join(dir, "link.mp4")); err != nil {
		t.Fatalf("symlink link.mp4: %v", err)
	}

	store := NewLocalFilesStore()
	entries, err := store.ListEntries(context.Background(), dir)
	if err != nil {
		t.Fatalf("ListEntries: %v", err)
	}

	want := []LocalEntry{
		// Directories first, in natural (not lexicographic) filename order:
		// folder2 sorts before folder10.
		{Name: "alpha_folder", Path: filepath.Join(dir, "alpha_folder"), IsDir: true},
		{Name: "folder2", Path: filepath.Join(dir, "folder2"), IsDir: true},
		{Name: "folder10", Path: filepath.Join(dir, "folder10"), IsDir: true},
		{Name: "zeta_folder", Path: filepath.Join(dir, "zeta_folder"), IsDir: true},
		// Then media files; notes.txt (non-media) and linkdir (dir symlink)
		// are dropped, link.mp4 (symlink to a regular file) is kept.
		{Name: "apple.mp3", Path: filepath.Join(dir, "apple.mp3")},
		{Name: "banana.wav", Path: filepath.Join(dir, "banana.wav")},
		{Name: "link.mp4", Path: filepath.Join(dir, "link.mp4")},
		{Name: "zebra.mp4", Path: filepath.Join(dir, "zebra.mp4")},
	}
	if len(entries) != len(want) {
		t.Fatalf("ListEntries returned %d entries, want %d: %+v", len(entries), len(want), entries)
	}
	for i, got := range entries {
		if got != want[i] {
			t.Errorf("entry %d = %+v, want %+v", i, got, want[i])
		}
	}
}

func TestLocalFilesDeleteRemovesFile(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"clip.mp4", "keep.mp3"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o644); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}

	store := NewLocalFilesStore()
	if err := store.Delete(context.Background(), dir, "clip.mp4"); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "clip.mp4")); !os.IsNotExist(err) {
		t.Errorf("clip.mp4 still exists (stat err = %v), want not-exist", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "keep.mp3")); err != nil {
		t.Errorf("keep.mp3 should be untouched: %v", err)
	}
}

func TestLocalFilesDeleteRefusesDirectory(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "folder"), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}

	store := NewLocalFilesStore()
	err := store.Delete(context.Background(), dir, "folder")
	if err == nil {
		t.Fatal("Delete on a directory succeeded, want refusal")
	}
	if !strings.Contains(err.Error(), "could not delete") {
		t.Errorf("err = %q, want a %q message", err, "could not delete")
	}
	if info, statErr := os.Stat(filepath.Join(dir, "folder")); statErr != nil || !info.IsDir() {
		t.Errorf("folder should still exist as a directory: %v", statErr)
	}
}

func TestLocalFilesDeleteSymlinkRemovesLinkNotTarget(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "target.mp4")
	link := filepath.Join(dir, "link.mp4")
	if err := os.WriteFile(target, []byte("payload"), 0o644); err != nil {
		t.Fatalf("write target: %v", err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Fatalf("symlink: %v", err)
	}

	store := NewLocalFilesStore()
	if err := store.Delete(context.Background(), dir, "link.mp4"); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := os.Lstat(link); !os.IsNotExist(err) {
		t.Errorf("link still exists (lstat err = %v), want the link removed", err)
	}
	if _, err := os.Stat(target); err != nil {
		t.Errorf("symlink target should survive: %v", err)
	}
}

func TestLocalFilesDeleteRejectsPathEscapingRoot(t *testing.T) {
	dir := t.TempDir()

	store := NewLocalFilesStore()
	err := store.Delete(context.Background(), dir, "../escape.mp4")
	if err == nil {
		t.Fatal("Delete with an escaping path succeeded, want rejection")
	}
	if !strings.Contains(err.Error(), "could not delete") {
		t.Errorf("err = %q, want a %q message", err, "could not delete")
	}
	// Nothing was created or removed outside the root by the attempt.
	if _, statErr := os.Stat(filepath.Join(filepath.Dir(dir), "escape.mp4")); !os.IsNotExist(statErr) {
		t.Errorf("escape.mp4 appeared outside the root: %v", statErr)
	}
}

func TestLocalFilesDeleteNestedFile(t *testing.T) {
	dir := t.TempDir()
	sub := filepath.Join(dir, "sub")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(sub, "inner.mp4"), []byte("x"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}

	store := NewLocalFilesStore()
	if err := store.Delete(context.Background(), dir, "sub/inner.mp4"); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := os.Stat(filepath.Join(sub, "inner.mp4")); !os.IsNotExist(err) {
		t.Errorf("inner.mp4 still exists (stat err = %v), want removed", err)
	}
}
