package persist

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/drolosoft/cmux-resurrect/internal/model"
)

// historyStart is when the first version of every test history was saved.
var historyStart = time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)

// autosaveAt returns an autosave with one workspace per title. Every
// workspace gets an id made from its title, as `crex watch` stores them.
func autosaveAt(minutes int, titles ...string) *model.Layout {
	layout := &model.Layout{
		Name:    "autosave",
		Version: 1,
		SavedAt: historyStart.Add(time.Duration(minutes) * time.Minute),
	}
	for index, title := range titles {
		layout.Workspaces = append(layout.Workspaces, model.Workspace{
			ID:    "id-" + title,
			Title: title,
			CWD:   "/tmp/" + title,
			Index: index,
			Panes: []model.Pane{{Type: "terminal", CWD: "/tmp/" + title}},
		})
	}

	return layout
}

// watchSave does what one autosave does: keep the version about to be
// replaced, then save the new one.
func watchSave(t *testing.T, store *FileStore, layout *model.Layout) {
	t.Helper()

	if err := store.KeepHistory(layout.Name, layout); err != nil {
		t.Fatalf("keep history: %v", err)
	}
	if err := store.Save(layout.Name, layout); err != nil {
		t.Fatalf("save: %v", err)
	}
}

// historyFiles lists the files kept for a layout.
func historyFiles(t *testing.T, store *FileStore, name string) []string {
	t.Helper()

	entries, err := os.ReadDir(filepath.Join(store.Dir, "history", name))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatalf("read history: %v", err)
	}

	names := make([]string, len(entries))
	for index, entry := range entries {
		names[index] = entry.Name()
	}
	return names
}

func newHistoryStore(t *testing.T) *FileStore {
	t.Helper()

	store, err := NewFileStore(t.TempDir())
	if err != nil {
		t.Fatalf("new store: %v", err)
	}
	return store
}

// The case of GitHub #12: with one previous version, the second change after
// the crash loses the good layout.
func TestKeepHistory_GoodLayoutSurvivesLaterSaves(t *testing.T) {
	store := newHistoryStore(t)
	watchSave(t, store, autosaveAt(0, "a", "b", "c", "d"))
	watchSave(t, store, autosaveAt(5, "a"))
	watchSave(t, store, autosaveAt(10, "a", "new"))

	versions, err := store.Versions("autosave")
	if err != nil {
		t.Fatalf("versions: %v", err)
	}

	if len(versions) == 0 || len(versions[0].Workspaces) != 4 {
		t.Fatalf("oldest version should be the good layout, got %d versions", len(versions))
	}
	last := versions[len(versions)-1]
	if len(last.Workspaces) != 2 {
		t.Errorf("newest version should be the current autosave, got %d workspaces", len(last.Workspaces))
	}
}

func TestKeepHistory_IgnoresChangesThatLoseNothing(t *testing.T) {
	cases := []struct {
		name   string
		change func(layout *model.Layout)
	}{
		{"nothing", func(layout *model.Layout) {}},
		{"selected workspace", func(layout *model.Layout) { layout.Workspaces[1].Active = true }},
		{"title of the same workspace", func(layout *model.Layout) { layout.Workspaces[0].Title = "◐ a" }},
		{"focused pane", func(layout *model.Layout) { layout.Workspaces[0].Panes[0].Focus = true }},
		{"split size", func(layout *model.Layout) { layout.Workspaces[0].Panes[0].SplitRatio = 0.7 }},
		{"revision", func(layout *model.Layout) { layout.Revision = 9 }},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store := newHistoryStore(t)
			watchSave(t, store, autosaveAt(0, "a", "b"))

			next := autosaveAt(5, "a", "b")
			tc.change(next)
			watchSave(t, store, next)

			if files := historyFiles(t, store, "autosave"); len(files) != 0 {
				t.Errorf("history = %v, want no files", files)
			}
		})
	}
}

func TestKeepHistory_KeepsChangesThatMatter(t *testing.T) {
	cases := []struct {
		name   string
		change func(layout *model.Layout)
	}{
		{"closed workspace", func(layout *model.Layout) { layout.Workspaces = layout.Workspaces[:1] }},
		{"another workspace with the same shape", func(layout *model.Layout) { layout.Workspaces[1].ID = "other" }},
		{"folder", func(layout *model.Layout) { layout.Workspaces[0].Panes[0].CWD = "/elsewhere" }},
		{"AI session", func(layout *model.Layout) { layout.Workspaces[0].Panes[0].Command = "claude --resume 1" }},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store := newHistoryStore(t)
			watchSave(t, store, autosaveAt(0, "a", "b"))

			next := autosaveAt(5, "a", "b")
			tc.change(next)
			watchSave(t, store, next)

			files := historyFiles(t, store, "autosave")
			if len(files) != 1 || files[0] != "20261216T100000.000Z.toml" {
				t.Errorf("history = %v, want the replaced version named after its save time", files)
			}
		})
	}
}

// Without ids (Ghostty before they were stored, hand-edited files) the title
// is all there is, but the status icon of an AI tool still says nothing.
func TestKeepHistory_WithoutIDsComparesTitles(t *testing.T) {
	store := newHistoryStore(t)
	first := autosaveAt(0, "✳ a")
	first.Workspaces[0].ID = ""
	watchSave(t, store, first)

	second := autosaveAt(5, "✳ a")
	second.Workspaces[0].ID = ""
	second.Workspaces[0].Title = "◐ a"
	watchSave(t, store, second)
	if files := historyFiles(t, store, "autosave"); len(files) != 0 {
		t.Fatalf("history after an icon change = %v, want no files", files)
	}

	third := autosaveAt(10, "✳ a")
	third.Workspaces[0].ID = ""
	third.Workspaces[0].Title = "b"
	watchSave(t, store, third)
	if files := historyFiles(t, store, "autosave"); len(files) != 1 {
		t.Errorf("history after a new title = %v, want 1 file", files)
	}
}

func TestKeepHistory_FilesArePrivateAndStayOutOfList(t *testing.T) {
	store := newHistoryStore(t)
	watchSave(t, store, autosaveAt(0, "a", "b"))
	watchSave(t, store, autosaveAt(5, "a"))

	path := filepath.Join(store.Dir, "history", "autosave", historyFiles(t, store, "autosave")[0])
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("permissions = %o, want 600", info.Mode().Perm())
	}

	metas, err := store.List()
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(metas) != 1 || metas[0].Name != "autosave" {
		t.Errorf("List() = %v, want only autosave", metas)
	}
}

func TestKeepHistory_RejectsNamesOutsideTheDirectory(t *testing.T) {
	store := newHistoryStore(t)
	if err := store.KeepHistory("../escape", autosaveAt(0, "a")); err == nil {
		t.Error("KeepHistory should reject a name with a path in it")
	}
	if _, err := store.Versions("../escape"); err == nil {
		t.Error("Versions should reject a name with a path in it")
	}
}

func TestVersions_IncludesPreviousAndSkipsDamagedFiles(t *testing.T) {
	store := newHistoryStore(t)

	// Saves without history, as before this feature, leave only .prev.
	for _, layout := range []*model.Layout{autosaveAt(0, "a", "b", "c"), autosaveAt(5, "a")} {
		if err := store.Save("autosave", layout); err != nil {
			t.Fatalf("save: %v", err)
		}
	}
	folder := filepath.Join(store.Dir, "history", "autosave")
	if err := os.MkdirAll(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	damaged := filepath.Join(folder, "20261216T090000.000Z.toml")
	if err := os.WriteFile(damaged, []byte("not = = toml"), 0o600); err != nil {
		t.Fatal(err)
	}

	versions, err := store.Versions("autosave")
	if err != nil {
		t.Fatalf("versions: %v", err)
	}
	if len(versions) != 2 || len(versions[0].Workspaces) != 3 {
		t.Errorf("got %d versions, want .prev and then the current file", len(versions))
	}
}

func TestVersions_UnknownLayoutHasNone(t *testing.T) {
	versions, err := newHistoryStore(t).Versions("nothing")
	if err != nil || len(versions) != 0 {
		t.Errorf("Versions() = %d versions, %v; want none and no error", len(versions), err)
	}
}

// writeHistory puts count empty versions in a history, one per hour up to
// newest.
func writeHistory(t *testing.T, store *FileStore, name string, count int, newest time.Time) {
	t.Helper()

	folder := filepath.Join(store.Dir, "history", name)
	if err := os.MkdirAll(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	for hour := range count {
		savedAt := newest.Add(-time.Duration(hour) * time.Hour)
		path := filepath.Join(folder, savedAt.Format("20060102T150405.000Z")+".toml")
		if err := os.WriteFile(path, []byte("name = \"x\"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestPruneHistory(t *testing.T) {
	now := historyStart
	week := now.AddDate(0, 0, -7)

	cases := []struct {
		name    string
		newest  time.Time
		count   int
		deleted bool
		want    int
	}{
		{"recent files all stay", now, 100, false, 100},
		{"files past the limit go", now, 200, false, 169},
		{"the newest stay after a long break", now.AddDate(0, 0, -30), 50, false, 20},
		{"a deleted layout keeps its recent files", now, 30, true, 30},
		{"a deleted layout ends with none", now.AddDate(0, 0, -30), 50, true, 0},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store := newHistoryStore(t)
			if !tc.deleted {
				if err := store.Save("autosave", autosaveAt(0, "a")); err != nil {
					t.Fatal(err)
				}
			}
			writeHistory(t, store, "autosave", tc.count, tc.newest)

			if err := store.PruneHistory(week); err != nil {
				t.Fatalf("prune: %v", err)
			}
			if got := len(historyFiles(t, store, "autosave")); got != tc.want {
				t.Errorf("files left = %d, want %d", got, tc.want)
			}
		})
	}
}

func TestPruneHistory_LeavesOtherFilesAlone(t *testing.T) {
	store := newHistoryStore(t)
	writeHistory(t, store, "autosave", 3, historyStart.AddDate(0, 0, -30))
	mine := filepath.Join(store.Dir, "history", "autosave", "my-copy.toml")
	if err := os.WriteFile(mine, []byte("name = \"mine\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := store.PruneHistory(historyStart); err != nil {
		t.Fatalf("prune: %v", err)
	}
	if files := historyFiles(t, store, "autosave"); len(files) != 1 || files[0] != "my-copy.toml" {
		t.Errorf("files left = %v, want only the one crex did not write", files)
	}
}

func TestPruneHistory_WithoutHistoryIsFine(t *testing.T) {
	if err := newHistoryStore(t).PruneHistory(historyStart); err != nil {
		t.Errorf("prune: %v", err)
	}
}

func TestRename_MovesHistory(t *testing.T) {
	store := newHistoryStore(t)
	watchSave(t, store, autosaveAt(0, "a", "b"))
	watchSave(t, store, autosaveAt(5, "a"))

	// A layout deleted under the new name left some history behind.
	writeHistory(t, store, "work", 2, historyStart.AddDate(0, 0, -1))

	if err := store.Rename("autosave", "work"); err != nil {
		t.Fatalf("rename: %v", err)
	}
	if files := historyFiles(t, store, "autosave"); len(files) != 0 {
		t.Errorf("old name still has %v", files)
	}
	if files := historyFiles(t, store, "work"); len(files) != 3 {
		t.Errorf("new name has %v, want both histories", files)
	}
}

func TestDelete_KeepsHistory(t *testing.T) {
	store := newHistoryStore(t)
	watchSave(t, store, autosaveAt(0, "a", "b"))
	watchSave(t, store, autosaveAt(5, "a"))

	if err := store.Delete("autosave"); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if files := historyFiles(t, store, "autosave"); len(files) != 1 {
		t.Errorf("history = %v, want it kept until it expires", files)
	}
}

// A workspace restored by crex gets a new id. That alone must not push the
// good copy out of .prev.
func TestSave_NewIDsAreNotAChange(t *testing.T) {
	store := newHistoryStore(t)
	for _, layout := range []*model.Layout{autosaveAt(0, "a", "b"), autosaveAt(5, "a")} {
		if err := store.Save("autosave", layout); err != nil {
			t.Fatal(err)
		}
	}

	again := autosaveAt(10, "a")
	again.Workspaces[0].ID = "after-restore"
	if err := store.Save("autosave", again); err != nil {
		t.Fatal(err)
	}

	previous, err := os.ReadFile(store.PreviousPath("autosave"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(previous), "/tmp/b") {
		t.Error("the previous version with both workspaces was pushed out")
	}
}
