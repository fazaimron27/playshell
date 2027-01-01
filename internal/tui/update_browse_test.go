package tui

import (
	"context"
	"errors"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/fazaimron27/playshell/internal/source"
	"github.com/fazaimron27/playshell/internal/store"
)

// --- fakes ------------------------------------------------------------------

// deletingLocalFiles is a LocalFilesSource fake that records every call and
// drops a deleted entry from its listing, so a re-read after a delete shows
// the file gone the way the real filesystem would.
type deletingLocalFiles struct {
	entries   []source.LocalEntry
	listDirs  []string
	deletes   [][2]string
	listErr   error
	deleteErr error
}

func (f *deletingLocalFiles) ListEntries(ctx context.Context, dir string) ([]source.LocalEntry, error) {
	f.listDirs = append(f.listDirs, dir)
	if f.listErr != nil {
		return nil, f.listErr
	}
	return append([]source.LocalEntry(nil), f.entries...), nil
}

func (f *deletingLocalFiles) Delete(ctx context.Context, dir, name string) error {
	f.deletes = append(f.deletes, [2]string{dir, name})
	if f.deleteErr != nil {
		return f.deleteErr
	}
	kept := make([]source.LocalEntry, 0, len(f.entries))
	for _, e := range f.entries {
		if e.Name != name {
			kept = append(kept, e)
		}
	}
	f.entries = kept
	return nil
}

// localFolderModel builds a model browsing one folder of a registered local
// directory: ModeVideos on ViewLocals, with the given rows and path.
func localFolderModel(t *testing.T, lf LocalFilesSource, root, dir string, rows []source.LocalEntry) Model {
	t.Helper()
	m := browseModel(t, Deps{LocalFiles: lf})
	m.View = ViewLocals
	m.Mode = ModeVideos
	m.LocalRoot = &root
	rootName := "media"
	m.LocalRootName = &rootName
	m.LocalPath = &dir
	m.LocalRows = rows
	m.VideosReturn = ModeList
	return m
}

// --- local file delete -----------------------------------------------------

func TestLocalFileDeleteStagesConfirm(t *testing.T) {
	rows := []source.LocalEntry{{Name: "a.mp4", Path: "/media/a.mp4"}}
	lf := &deletingLocalFiles{entries: rows}
	m := localFolderModel(t, lf, "/media", "/media", rows)
	old := "old status"
	m.Status = &old

	m, _ = m.Update(key("d"))
	if m.Mode != ModeConfirm {
		t.Fatalf("Mode = %v, want ModeConfirm", m.Mode)
	}
	if m.Confirm == nil || m.Confirm.Action != "delete_local_entry" || m.Confirm.Prompt != `Delete file "a.mp4" from disk?` {
		t.Fatalf("Confirm = %+v, want the local-file delete prompt", m.Confirm)
	}
	if m.ConfirmReturn != ModeVideos {
		t.Errorf("ConfirmReturn = %v, want ModeVideos", m.ConfirmReturn)
	}
	if m.Status != nil {
		t.Errorf("Status = %q, want cleared when staging the confirm", *m.Status)
	}
	if len(lf.deletes) != 0 || len(lf.listDirs) != 0 {
		t.Errorf("staging called LocalFiles: deletes=%v lists=%v, want none until y", lf.deletes, lf.listDirs)
	}
}

func TestLocalFileDeleteConfirmDeletesAndRereads(t *testing.T) {
	lf := &deletingLocalFiles{entries: []source.LocalEntry{
		{Name: "a.mp4", Path: "/media/a.mp4"},
		{Name: "b.mp4", Path: "/media/b.mp4"},
	}}
	m := localFolderModel(t, lf, "/media", "/media", []source.LocalEntry{
		{Name: "a.mp4", Path: "/media/a.mp4"},
		{Name: "b.mp4", Path: "/media/b.mp4"},
	})

	m, _ = m.Update(key("d"))
	m, cmd := m.Update(key("y"))
	if m.Mode != ModeLoading {
		t.Fatalf("Mode after y = %v, want ModeLoading", m.Mode)
	}
	if m.PendingRefresh == nil || !m.PendingRefresh.Delete {
		t.Fatalf("PendingRefresh = %+v, want the delete marker set for the re-read", m.PendingRefresh)
	}
	if m.LoadingReturn != ModeVideos {
		t.Errorf("LoadingReturn = %v, want ModeVideos", m.LoadingReturn)
	}
	if cmd == nil {
		t.Fatal("y returned nil cmd, want one delete+re-read task")
	}
	msg := runCmd(t, cmd).(localResult)
	if len(lf.deletes) != 1 || lf.deletes[0] != [2]string{"/media", "a.mp4"} {
		t.Errorf("deletes = %v, want [[/media a.mp4]]", lf.deletes)
	}
	if len(lf.listDirs) != 1 || lf.listDirs[0] != "/media" {
		t.Errorf("ListEntries dirs = %v, want [/media] (one re-read after delete)", lf.listDirs)
	}
	m, _ = m.Update(msg)
	if m.Mode != ModeVideos {
		t.Errorf("Mode after commit = %v, want ModeVideos", m.Mode)
	}
	if len(m.LocalRows) != 1 || m.LocalRows[0].Name != "b.mp4" {
		t.Errorf("LocalRows = %+v, want [b.mp4]", m.LocalRows)
	}
	if m.PendingRefresh != nil {
		t.Errorf("PendingRefresh = %+v, want cleared after commit", m.PendingRefresh)
	}
	if m.LocalRequestRef != "" {
		t.Errorf("LocalRequestRef = %q, want cleared after commit", m.LocalRequestRef)
	}
	if m.Status == nil || *m.Status != "Deleted a.mp4. 1 file in media" {
		t.Errorf("Status = %v, want Deleted a.mp4. 1 file in media", m.Status)
	}
}

func TestLocalFileDeleteOnFolderRowRefuses(t *testing.T) {
	rows := []source.LocalEntry{
		{Name: "sub", Path: "/media/sub", IsDir: true},
		{Name: "a.mp4", Path: "/media/a.mp4"},
	}
	lf := &deletingLocalFiles{entries: rows}
	m := localFolderModel(t, lf, "/media", "/media", rows)

	m, cmd := m.Update(key("d"))
	if m.Mode != ModeVideos {
		t.Errorf("Mode = %v, want ModeVideos (folder refused, not staged)", m.Mode)
	}
	if m.Confirm != nil {
		t.Errorf("Confirm = %+v, want nil", m.Confirm)
	}
	if m.Status == nil || *m.Status != "Only files can be deleted" {
		t.Errorf("Status = %v, want Only files can be deleted", m.Status)
	}
	if cmd == nil {
		t.Error("cmd = nil, want the status self-clear armed")
	}
	if len(lf.deletes) != 0 {
		t.Errorf("deletes = %v, want none", lf.deletes)
	}
}

func TestLocalDeleteOnListRowUnregistersWithoutTouchingDisk(t *testing.T) {
	locals := &recordingLocalStore{}
	lf := &deletingLocalFiles{entries: []source.LocalEntry{{Name: "a.mp4", Path: "/media/a.mp4"}}}
	m := browseModel(t, Deps{Locals: locals, LocalFiles: lf})
	m.View = ViewLocals
	m.Mode = ModeList

	m, _ = m.Update(key("d"))
	if m.Confirm == nil || m.Confirm.Prompt != `Remove local directory "media"?` {
		t.Fatalf("Confirm = %+v, want the local-directory remove prompt", m.Confirm)
	}
	m, _ = m.Update(key("y"))
	if m.Mode != ModeList {
		t.Errorf("Mode = %v, want ModeList after unregistering", m.Mode)
	}
	if len(locals.deleted) != 1 || locals.deleted[0] != 1 {
		t.Errorf("Locals.Delete calls = %v, want [1]", locals.deleted)
	}
	if len(lf.deletes) != 0 || len(lf.listDirs) != 0 {
		t.Errorf("LocalFiles touched: deletes=%v lists=%v, want none", lf.deletes, lf.listDirs)
	}
	if m.Status == nil || *m.Status != "Removed" {
		t.Errorf("Status = %v, want Removed", m.Status)
	}
}

func TestLocalFileDeleteFailureSurfacesStatusAndKeepsListing(t *testing.T) {
	rows := []source.LocalEntry{
		{Name: "a.mp4", Path: "/media/a.mp4"},
		{Name: "b.mp4", Path: "/media/b.mp4"},
	}
	lf := &deletingLocalFiles{entries: rows, deleteErr: errors.New("could not delete /media/a.mp4: permission denied")}
	m := localFolderModel(t, lf, "/media", "/media", rows)

	m, _ = m.Update(key("d"))
	m, cmd := m.Update(key("y"))
	msg := runCmd(t, cmd).(localResult)
	m, _ = m.Update(msg)

	if m.Mode != ModeVideos {
		t.Errorf("Mode = %v, want ModeVideos (back to the folder, not the list)", m.Mode)
	}
	if len(m.LocalRows) != 2 || m.LocalRows[0].Name != "a.mp4" {
		t.Errorf("LocalRows = %+v, want the listing kept", m.LocalRows)
	}
	if m.Status == nil || *m.Status != "could not delete /media/a.mp4: permission denied" {
		t.Errorf("Status = %v, want the delete error verbatim", m.Status)
	}
	if m.PendingRefresh != nil {
		t.Errorf("PendingRefresh = %+v, want cleared after the failed delete", m.PendingRefresh)
	}
	if m.LocalRequestRef != "" {
		t.Errorf("LocalRequestRef = %q, want cleared", m.LocalRequestRef)
	}
	if len(lf.listDirs) != 0 {
		t.Errorf("ListEntries calls = %v, want none after a failed delete", lf.listDirs)
	}
}

func TestLocalFileDeletePreservesFilterSelectionAndStack(t *testing.T) {
	lf := &deletingLocalFiles{entries: []source.LocalEntry{
		{Name: "a.mp4", Path: "/media/a.mp4"},
		{Name: "ab.mp4", Path: "/media/ab.mp4"},
		{Name: "ab2.mp4", Path: "/media/ab2.mp4"},
	}}
	m := localFolderModel(t, lf, "/media", "/media", lf.entries)
	// "ab" narrows the three rows to [ab.mp4, ab2.mp4] (natural order), so
	// the filter is a real subset and the cursor index means something.
	m.Filter = "ab"
	m.Selected = 1 // ab2.mp4
	m.LocalStack = []LocalSnapshot{{Path: "/parent", Rows: []source.LocalEntry{
		{Name: "media", Path: "/media", IsDir: true},
	}}}

	m, _ = m.Update(key("d"))
	if m.Confirm == nil || m.Confirm.Prompt != `Delete file "ab2.mp4" from disk?` {
		t.Fatalf("Confirm = %+v, want the ab2.mp4 delete prompt", m.Confirm)
	}
	m, cmd := m.Update(key("y"))
	m, _ = m.Update(runCmd(t, cmd).(localResult))

	if m.Filter != "ab" {
		t.Errorf("Filter = %q, want ab preserved across the re-read", m.Filter)
	}
	if m.Selected != 0 {
		t.Errorf("Selected = %d, want clamped to 0 over the 1 remaining filtered row", m.Selected)
	}
	if len(m.LocalRows) != 2 {
		t.Errorf("LocalRows = %+v, want [a.mp4 ab.mp4]", m.LocalRows)
	}
	if len(m.LocalStack) != 1 || m.LocalStack[0].Path != "/parent" {
		t.Errorf("LocalStack = %+v, want the parent frame preserved", m.LocalStack)
	}
	if m.Status == nil || *m.Status != "Deleted ab2.mp4. 2 files in media" {
		t.Errorf("Status = %v, want Deleted ab2.mp4. 2 files in media", m.Status)
	}
}

func TestLocalFileDeleteLastFileReportsEmptyFolder(t *testing.T) {
	lf := &deletingLocalFiles{entries: []source.LocalEntry{{Name: "only.mp4", Path: "/media/only.mp4"}}}
	m := localFolderModel(t, lf, "/media", "/media", lf.entries)

	m, _ = m.Update(key("d"))
	m, cmd := m.Update(key("y"))
	m, _ = m.Update(runCmd(t, cmd).(localResult))

	if m.Mode != ModeVideos || len(m.LocalRows) != 0 {
		t.Errorf("after commit: mode=%v rows=%+v, want videos mode with no rows", m.Mode, m.LocalRows)
	}
	if m.Status == nil || *m.Status != "Deleted only.mp4. No media files or folders in media" {
		t.Errorf("Status = %v, want Deleted only.mp4. No media files or folders in media", m.Status)
	}
}

func TestLocalFileDeleteCancelKeepsListing(t *testing.T) {
	rows := []source.LocalEntry{{Name: "a.mp4", Path: "/media/a.mp4"}}
	lf := &deletingLocalFiles{entries: rows}
	m := localFolderModel(t, lf, "/media", "/media", rows)

	m, _ = m.Update(key("d"))
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if m.Mode != ModeVideos {
		t.Errorf("Mode = %v, want ModeVideos after cancel", m.Mode)
	}
	if m.Confirm != nil {
		t.Errorf("Confirm = %+v, want nil after cancel", m.Confirm)
	}
	if len(lf.deletes) != 0 || len(lf.listDirs) != 0 {
		t.Errorf("cancel called LocalFiles: deletes=%v lists=%v, want none", lf.deletes, lf.listDirs)
	}
	if m.Status == nil || *m.Status != "Canceled" {
		t.Errorf("Status = %v, want Canceled", m.Status)
	}
}

func TestLocalFileDeleteEscDuringLoadingDropsPendingMarker(t *testing.T) {
	rows := []source.LocalEntry{{Name: "a.mp4", Path: "/media/a.mp4"}}
	lf := &deletingLocalFiles{entries: rows}
	m := localFolderModel(t, lf, "/media", "/media", rows)

	m, _ = m.Update(key("d"))
	m, _ = m.Update(key("y"))
	if m.PendingRefresh == nil {
		t.Fatal("PendingRefresh = nil, want the delete marker while loading")
	}
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if m.Mode != ModeVideos {
		t.Errorf("Mode = %v, want ModeVideos after Esc", m.Mode)
	}
	if m.PendingRefresh != nil {
		t.Errorf("PendingRefresh = %+v, want cleared on cancel", m.PendingRefresh)
	}
	if m.LocalRequestRef != "" {
		t.Errorf("LocalRequestRef = %q, want invalidated on cancel", m.LocalRequestRef)
	}
}

func TestListEnqueueOnlyOnBookmarks(t *testing.T) {
	views := []struct {
		name string
		view BaseView
		deps func() Deps
	}{
		{"subscriptions", ViewSubscriptions, func() Deps {
			return Deps{Subscriptions: fakeSubscriptionStore{subs: []store.Subscription{{ID: 1, URL: "https://youtube.com/c/x", Name: "X"}}}}
		}},
		{"playlists", ViewPlaylists, func() Deps {
			return Deps{Playlists: fakePlaylistStore{playlists: []store.Playlist{{ID: 1, URL: "https://youtube.com/playlist?list=P", Title: "P"}}}}
		}},
		{"locals", ViewLocals, func() Deps {
			return Deps{Locals: fakeLocalStore{locals: []store.Local{{ID: 1, Path: "/media", Name: "media"}}}}
		}},
	}
	for _, tc := range views {
		for _, k := range []string{"e", "n"} {
			t.Run(tc.name+"/"+k, func(t *testing.T) {
				q := &fakeQueueStore{}
				deps := tc.deps()
				deps.Queue = q
				m := browseModel(t, deps)
				m.View = tc.view

				m2, cmd := m.Update(key(k))
				if cmd != nil {
					t.Errorf("cmd = non-nil after %s on %s; want no-op", k, tc.name)
				}
				if len(q.enqueued) != 0 || len(m2.Queue) != 0 {
					t.Errorf("queue changed after %s on %s: enqueued=%+v items=%+v", k, tc.name, q.enqueued, m2.Queue)
				}
				if m2.Status != m.Status {
					t.Errorf("status changed after %s on %s", k, tc.name)
				}
			})
		}
	}
}

func TestEnqueueStatusWordingAndLocalDirectoryRefusal(t *testing.T) {
	q := &fakeQueueStore{}
	m := browseModel(t, Deps{
		Bookmarks: fakeBookmarkStore{bookmarks: []store.Bookmark{
			{ID: 1, URL: "u1", Title: "A"},
			{ID: 2, URL: "u2", Title: "B"},
		}},
		Queue: q,
	})
	m, _ = m.Update(key("e"))
	if statusText(m) != "Queued: A" {
		t.Errorf("status after e = %q, want %q", statusText(m), "Queued: A")
	}
	m.Selected = 1
	m, _ = m.Update(key("n"))
	if statusText(m) != "Playing next: B" {
		t.Errorf("status after n = %q, want %q", statusText(m), "Playing next: B")
	}

	// A local folder row is a directory: e/n is refused, not queued.
	lf := &recordingLocalFiles{entries: []source.LocalEntry{{Name: "Sub", Path: "/media/Sub", IsDir: true}}}
	deps := smokeDeps()
	deps.LocalFiles = lf
	deps.Queue = &fakeQueueStore{}
	m2 := browseModel(t, deps)
	m2.View = ViewLocals
	m2.Mode = ModeVideos
	m2.LocalPath = strPtr("/media")
	m2.LocalRootName = strPtr("media")
	m2.LocalRows = []source.LocalEntry{{Name: "Sub", Path: "/media/Sub", IsDir: true}}
	for _, k := range []string{"e", "n"} {
		m3, cmd := m2.Update(key(k))
		if cmd == nil {
			t.Fatalf("%s on a local folder returned nil cmd", k)
		}
		if statusText(m3) != "Only media files can be queued" {
			t.Errorf("%s on a local folder: status = %q, want refusal", k, statusText(m3))
		}
		if len(m3.Queue) != 0 {
			t.Errorf("%s on a local folder queued something: %+v", k, m3.Queue)
		}
	}
}

func TestRefreshLocalStatusHasRefreshedPrefix(t *testing.T) {
	lf := &recordingLocalFiles{entries: []source.LocalEntry{{Name: "a.mp4", Path: "/media/a.mp4"}}}
	deps := smokeDeps()
	deps.LocalFiles = lf
	m := browseModel(t, deps)
	m.View = ViewLocals
	m.Mode = ModeVideos
	m.LocalPath = strPtr("/media")
	m.LocalRoot = strPtr("/media")
	m.LocalRootName = strPtr("media")
	m.LocalRows = []source.LocalEntry{{Name: "old.mp4", Path: "/media/old.mp4"}}

	m, cmd := m.Update(key("r"))
	msg := runCmd(t, cmd).(localResult)
	m, _ = m.Update(msg)
	if statusText(m) != "Refreshed: 1 file in media" {
		t.Errorf("status after r = %q, want %q", statusText(m), "Refreshed: 1 file in media")
	}
}
