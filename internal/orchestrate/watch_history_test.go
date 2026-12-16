package orchestrate

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/drolosoft/cmux-resurrect/internal/client"
	"github.com/drolosoft/cmux-resurrect/internal/model"
	"github.com/drolosoft/cmux-resurrect/internal/persist"
)

// openWorkspaces makes the mock show one window with these workspaces, each
// with its own id and folder, named after its title.
func openWorkspaces(mc *mockClient, titles ...string) {
	window := client.TreeWindow{Ref: "window:1"}
	mc.sidebarCWDs = make(map[string]string)
	for index, title := range titles {
		ref := "workspace:" + title
		mc.sidebarCWDs[ref] = "/w/" + title
		window.Workspaces = append(window.Workspaces, client.TreeWorkspace{
			Ref:   ref,
			ID:    "id-" + title,
			Title: title,
			Index: index,
			Panes: []client.TreePane{{Surfaces: []client.TreeSurface{{Type: "terminal"}}}},
		})
	}
	mc.treeResp = &client.TreeResponse{Windows: []client.TreeWindow{window}}
}

// newHistoryWatcher returns a quiet watcher over an empty store.
func newHistoryWatcher(t *testing.T, mc *mockClient, historyDays int) (*Watcher, *persist.FileStore) {
	t.Helper()
	store, err := persist.NewFileStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	return &Watcher{
		Client:      mc,
		Store:       store,
		Name:        "autosave",
		Interval:    time.Second,
		HistoryDays: historyDays,
		LogWriter:   io.Discard,
	}, store
}

// versionTitles returns the titles of every saved version, oldest first.
func versionTitles(t *testing.T, store *persist.FileStore) []string {
	t.Helper()
	versions, err := store.Versions("autosave")
	if err != nil {
		t.Fatal(err)
	}

	var titles []string
	for _, version := range versions {
		var names []string
		for _, workspace := range version.Workspaces {
			names = append(names, workspace.Title)
		}
		titles = append(titles, strings.Join(names, " "))
	}
	return titles
}

// GitHub #12: two changes after a crash, neither the autosave nor its
// previous version had the lost workspaces any more.
func TestWatcher_KeepsTheLayoutFromBeforeACrash(t *testing.T) {
	mc := &mockClient{}
	watcher, store := newHistoryWatcher(t, mc, 7)

	openWorkspaces(mc, "api", "web", "docs")
	watcher.saveOnce()
	openWorkspaces(mc, "api")
	watcher.saveOnce()
	openWorkspaces(mc, "api", "notes")
	watcher.saveOnce()
	openWorkspaces(mc, "api", "notes", "mail")
	watcher.saveOnce()

	titles := versionTitles(t, store)
	for _, version := range titles {
		if version == "api web docs" {
			return
		}
	}
	t.Errorf("versions = %q, none has the workspaces from before the crash", titles)
}

func TestWatcher_StoresWorkspaceIDs(t *testing.T) {
	mc := &mockClient{}
	watcher, store := newHistoryWatcher(t, mc, 0)

	openWorkspaces(mc, "api")
	watcher.saveOnce()

	layout, err := store.Load("autosave")
	if err != nil {
		t.Fatal(err)
	}
	if got := layout.Workspaces[0].ID; got != "id-api" {
		t.Errorf("workspace id = %q, want id-api", got)
	}
}

// Ids mean nothing on another machine, and a layout saved by hand is made to
// be shared and edited, so only the watcher stores them.
func TestSave_LeavesWorkspaceIDsOut(t *testing.T) {
	mc := &mockClient{}
	openWorkspaces(mc, "api")
	store, err := persist.NewFileStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	layout, err := (&Saver{Client: mc, Store: store}).Save("work", "")
	if err != nil {
		t.Fatal(err)
	}
	if got := layout.Workspaces[0].ID; got != "" {
		t.Errorf("workspace id = %q, want none", got)
	}
}

// writeOldHistory puts count versions from a month ago in the history.
func writeOldHistory(t *testing.T, store *persist.FileStore, count int) string {
	t.Helper()
	folder := filepath.Join(store.Dir, "history", "autosave")
	if err := os.MkdirAll(folder, 0o700); err != nil {
		t.Fatal(err)
	}

	monthAgo := time.Now().UTC().AddDate(0, -1, 0)
	for index := range count {
		savedAt := monthAgo.Add(time.Duration(index) * time.Minute)
		path := filepath.Join(folder, savedAt.Format("20060102T150405.000Z")+".toml")
		if err := os.WriteFile(path, []byte(fmt.Sprintf("name = \"old %d\"\n", index)), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return folder
}

// countFiles returns how many files a folder holds.
func countFiles(t *testing.T, folder string) int {
	t.Helper()
	entries, err := os.ReadDir(folder)
	if err != nil {
		t.Fatal(err)
	}
	return len(entries)
}

func TestWatcher_PrunesOldHistory(t *testing.T) {
	mc := &mockClient{}
	watcher, store := newHistoryWatcher(t, mc, 7)
	folder := writeOldHistory(t, store, 30)

	openWorkspaces(mc, "api")
	watcher.saveOnce()

	// The newest 20 stay whatever their age.
	if got := countFiles(t, folder); got != 20 {
		t.Errorf("history files = %d, want 20", got)
	}
}

func TestWatcher_HistoryOffKeepsAndDeletesNothing(t *testing.T) {
	mc := &mockClient{}
	watcher, store := newHistoryWatcher(t, mc, 0)
	folder := writeOldHistory(t, store, 30)

	openWorkspaces(mc, "api", "web")
	watcher.saveOnce()
	openWorkspaces(mc, "api")
	watcher.saveOnce()

	if got := countFiles(t, folder); got != 30 {
		t.Errorf("history files = %d, want the 30 that were there", got)
	}
}

// failingHistoryStore cannot write history, like a full disk.
type failingHistoryStore struct {
	*persist.FileStore
}

func (s failingHistoryStore) KeepHistory(string, *model.Layout) error {
	return fmt.Errorf("no space left on device")
}

// Saving over the only copy of a version that could not be kept would lose
// it, so the save waits for a tick where both work.
func TestWatcher_DoesNotReplaceWhatItCouldNotKeep(t *testing.T) {
	mc := &mockClient{}
	watcher, store := newHistoryWatcher(t, mc, 7)
	openWorkspaces(mc, "api", "web")
	watcher.saveOnce()

	var log strings.Builder
	watcher.LogWriter = &log
	watcher.Store = failingHistoryStore{store}
	openWorkspaces(mc, "api")
	watcher.saveOnce()

	if titles := versionTitles(t, store); len(titles) != 1 || titles[0] != "api web" {
		t.Errorf("versions = %q, want only the first one", titles)
	}
	if !strings.Contains(log.String(), "no space left") {
		t.Errorf("log = %q, want the reason", log.String())
	}
}
