//go:build live

package live

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/drolosoft/cmux-resurrect/internal/model"
	"github.com/drolosoft/cmux-resurrect/internal/persist"
)

// `crex watch` followed by a crash and by more work, which is what used to
// push the good autosave out of reach (GitHub #12), and then `crex rescue`.
// The watcher is stopped while the workspaces disappear, so a tick can never
// land between two of them and turn the crash into a few single closings.

// rescueDirs are the scratch folders of a rescue scenario. The Blueprint is
// there because the watcher also writes it, and without a path it would be
// the user's.
type rescueDirs struct {
	layouts   string
	blueprint string
}

// newRescueDirs returns empty scratch folders.
func newRescueDirs(t *testing.T) rescueDirs {
	t.Helper()

	dir := t.TempDir()
	return rescueDirs{
		layouts:   filepath.Join(dir, "layouts"),
		blueprint: filepath.Join(dir, "workspaces.md"),
	}
}

// watchArgs is the command line of the watcher, after the crex binary.
func (dirs rescueDirs) watchArgs() []string {
	return []string{
		"--layouts-dir", dirs.layouts,
		"--config", crexConf,
		"--workspace-file", dirs.blueprint,
		"watch", "--interval", "2s",
	}
}

// autosave returns the titles in the current autosave, nil before the first.
func (dirs rescueDirs) autosave(t *testing.T) []string {
	t.Helper()

	store, err := persist.NewFileStore(dirs.layouts)
	if err != nil {
		t.Fatal(err)
	}
	layout, err := store.Load("autosave")
	if err != nil {
		return nil
	}
	return layoutTitles(layout)
}

// layoutTitles returns the workspace titles of a layout in order.
func layoutTitles(layout *model.Layout) []string {
	var titles []string
	for _, workspace := range layout.Workspaces {
		titles = append(titles, workspace.Title)
	}
	return titles
}

// waitAutosave waits until the autosave has every title in with and none of
// those in without.
func (dirs rescueDirs) waitAutosave(t *testing.T, with, without []string) {
	t.Helper()

	var titles []string
	matches := waitFor(60*time.Second, 500*time.Millisecond, func() bool {
		titles = dirs.autosave(t)
		for _, title := range with {
			if !slices.Contains(titles, title) {
				return false
			}
		}
		for _, title := range without {
			if slices.Contains(titles, title) {
				return false
			}
		}
		return titles != nil
	})
	if !matches {
		t.Fatalf("the autosave holds %q, want all of %q and none of %q", titles, with, without)
	}
}

// requireOutOfReach proves the scenario is the one of the issue: neither the
// autosave nor its previous version has any of the lost workspaces.
func (dirs rescueDirs) requireOutOfReach(t *testing.T, lost []string) {
	t.Helper()

	for _, file := range []string{"autosave.toml", "autosave.toml.prev"} {
		data, err := os.ReadFile(filepath.Join(dirs.layouts, file))
		if err != nil {
			t.Fatal(err)
		}
		for _, title := range lost {
			if strings.Contains(string(data), title) {
				t.Fatalf("%s still has %q, so this run proves nothing:\n%s", file, title, data)
			}
		}
	}
}

// startCmuxWatch runs the watcher in the background of a window's shell, so
// it saves that window, and returns the function that stops it.
func startCmuxWatch(t *testing.T, surfaceRef string, dirs rescueDirs) func() {
	t.Helper()

	scratch := t.TempDir()
	pidFile := filepath.Join(scratch, "pid")
	logFile := filepath.Join(scratch, "log")
	typeLine(t, surfaceRef, fmt.Sprintf("%s %s >%s 2>&1 & echo $! >%s",
		shellQuoted(crexBin), strings.Join(dirs.watchArgs(), " "), logFile, pidFile))

	var pid string
	waitFor(30*time.Second, 200*time.Millisecond, func() bool {
		data, _ := os.ReadFile(pidFile)
		pid = strings.TrimSpace(string(data))
		return pid != ""
	})
	if pid == "" {
		t.Fatal("the watcher never started")
	}

	stopped := false
	stop := func() {
		if stopped {
			return
		}
		stopped = true
		sh(t, "kill -INT "+pid)
		if !waitFor(30*time.Second, 200*time.Millisecond, func() bool { return sh(t, "ps -o pid= -p "+pid) == "" }) {
			sh(t, "kill -KILL "+pid)
			t.Errorf("the watcher ignored the interrupt")
		}
		log, _ := os.ReadFile(logFile)
		t.Logf("watcher:\n%s", log)
	}
	t.Cleanup(stop)
	return stop
}

func TestCmux_RescueBringsBackWhatACrashClosed(t *testing.T) {
	requireCmux(t)
	fenceUserConfig(t)

	const prefix = "crex-audit-rescue"
	kept, after, later := prefix+"-kept", prefix+"-after", prefix+"-later"
	api, web, loose := prefix+"-api", prefix+"-web", prefix+"-loose"
	lost := []string{api, web, loose}
	refuseLeftovers(t, append([]string{kept, after, later}, lost...)...)

	window, surface := openAuditWindow(t)
	dirs := newRescueDirs(t)
	looseDir := realTempDir(t)

	keptRef, _ := addAuditWorkspace(t, window, kept, "/usr")
	groupName := "🛟 " + prefix
	setup := groupShell + fmt.Sprintf(`
A=$(cmux new-workspace --name %s --cwd /tmp | ref)
G=$(wrap %q "$A")
cmux new-workspace --name %s --cwd /usr --group "$G" --group-placement end >/dev/null
`, api, groupName, web)
	runInWindow(t, surface, setup, 60*time.Second)
	addAuditWorkspace(t, window, loose, looseDir)

	stopWatch := startCmuxWatch(t, surface, dirs)
	dirs.waitAutosave(t, append([]string{kept}, lost...), nil)
	stopWatch()

	for _, title := range lost {
		closeWorkspace(t, wsByTitle(t, title).Ref)
	}

	// Two more changes after the crash, each one saved.
	stopWatch = startCmuxWatch(t, surface, dirs)
	dirs.waitAutosave(t, []string{kept}, lost)
	_, afterSurface := addAuditWorkspace(t, window, after, "/tmp")
	dirs.waitAutosave(t, []string{after}, lost)
	addAuditWorkspace(t, window, later, "/usr")
	dirs.waitAutosave(t, []string{later}, lost)
	stopWatch()
	dirs.requireOutOfReach(t, lost)

	dryRun := crexInWindow(t, afterSurface, dirs.layouts, crexConf, "rescue", "--dry-run")
	for _, want := range append([]string{"3 workspaces", groupName, looseDir}, lost...) {
		if !strings.Contains(dryRun, want) {
			t.Errorf("--dry-run lacks %q", want)
		}
	}
	for _, title := range []string{kept, after, later} {
		if strings.Contains(dryRun, title) {
			t.Errorf("--dry-run offers %q, which is open", title)
		}
	}
	if got := wsByTitle(t, loose); got != nil {
		t.Fatalf("--dry-run opened %s", got.Ref)
	}

	crexInWindow(t, afterSurface, dirs.layouts, crexConf, "rescue", "--yes")

	titles := workspaceTitlesIn(t, window)
	for _, title := range append([]string{kept, after, later}, lost...) {
		count := 0
		for _, open := range titles {
			if open == title {
				count++
			}
		}
		if count != 1 {
			t.Errorf("%q is open %d times, want once: %q", title, count, titles)
		}
	}
	if titles[keptRef] != kept {
		t.Errorf("%s is now %q: rescue touched an open workspace", keptRef, titles[keptRef])
	}

	groups := windowGroups(t, window)
	if len(groups) != 1 || groups[0].Name != groupName || !slices.Equal(groups[0].Members, []string{api, web}) {
		t.Errorf("groups = %+v, want %q with %q and %q", groups, groupName, api, web)
	}
	if back := wsByTitle(t, loose); back != nil {
		geoms := waitPaneCWDs(t, back.Ref, []string{looseDir})
		if got := geomCWDs(geoms); !slices.Equal(got, []string{looseDir}) {
			t.Errorf("%q came back in %q, want %q", loose, got, looseDir)
		}
	}

	again := crexInWindow(t, afterSurface, dirs.layouts, crexConf, "rescue", "--yes")
	if !strings.Contains(again, "Nothing to rescue") {
		t.Errorf("a second rescue found something else to restore:\n%s", again)
	}
}

func TestGhostty_RescueBringsBackWhatACrashClosed(t *testing.T) {
	requireGhostty(t)
	fenceUserConfig(t)

	// Tab titles follow the shell, so folders are what tells these tabs
	// apart here.
	keptDir := realTempDir(t)
	lostDirs := []string{realTempDir(t), realTempDir(t)}
	dirs := newRescueDirs(t)

	window := openGhosttyWindow(t, keptDir)
	var lostTerminals []string
	for _, dir := range lostDirs {
		lostTerminals = append(lostTerminals, addGhosttyTab(t, window, dir))
	}

	env := crexEnv("CREX_BACKEND=ghostty")
	watchOnce := func(want, gone []string) {
		t.Helper()
		watchGhosttyWindow(t, dirs, window, want, gone)
	}

	watchOnce(append([]string{keptDir}, lostDirs...), nil)
	for _, terminal := range lostTerminals {
		closeGhosttyTerminal(t, terminal)
	}
	watchOnce([]string{keptDir}, lostDirs)
	laterDir := realTempDir(t)
	addGhosttyTab(t, window, laterDir)
	watchOnce([]string{laterDir}, lostDirs)
	lastDir := realTempDir(t)
	addGhosttyTab(t, window, lastDir)
	watchOnce([]string{lastDir}, lostDirs)
	dirs.requireOutOfReach(t, lostDirs)

	before := ghosttyTerminalIDs(t)
	bringGhosttyWindowToFront(t, window)
	out, err := runCrex(t, dirs.layouts, env, "rescue", "--yes")
	if err != nil {
		t.Fatalf("rescue: %v", err)
	}

	var opened []string
	waitFor(30*time.Second, time.Second, func() bool {
		opened = nil
		for id := range ghosttyTerminalIDs(t) {
			if !before[id] {
				opened = append(opened, id)
			}
		}
		return len(opened) >= len(lostDirs)
	})
	for _, id := range opened {
		t.Cleanup(func() { closeGhosttyTerminal(t, id) })
	}
	if !strings.Contains(out, "2 tabs") {
		t.Errorf("rescue did not find the two tabs:\n%s", out)
	}

	// A restored tab gets to its folder with a cd, which takes a moment.
	var folders []string
	if !waitFor(30*time.Second, time.Second, func() bool {
		folders = nil
		for _, id := range opened {
			folders = append(folders, osa(t, fmt.Sprintf(`tell application "Ghostty" to working directory of terminal id %q`, id)))
		}
		return multisetEqual(folders, lostDirs)
	}) {
		t.Errorf("rescue opened tabs in %q, want %q", folders, lostDirs)
	}
	for id := range before {
		if !ghosttyTerminalExists(t, id) {
			t.Errorf("rescue closed terminal %s", id)
		}
	}
}

// watchGhosttyWindow runs the watcher for a few seconds over the window that
// holds a terminal, and checks that the autosave ends with every folder in
// want and none of those in gone. Ghostty saves the window in front, and now
// and then it reports another one, or only part of its tabs, while windows
// change places. That is retried, and logged, as saveGhosttyWindow does.
func watchGhosttyWindow(t *testing.T, dirs rescueDirs, terminalID string, want, gone []string) {
	t.Helper()

	// The interrupt makes the watcher save once more and leave.
	script := fmt.Sprintf("CREX_BACKEND=ghostty %s %s 2>&1 & pid=$!; sleep 6; kill -INT $pid; wait $pid",
		shellQuoted(crexBin), strings.Join(dirs.watchArgs(), " "))

	var folders []string
	for attempt := 1; attempt <= 3; attempt++ {
		bringGhosttyWindowToFront(t, terminalID)
		t.Logf("watcher, attempt %d:\n%s", attempt, sh(t, script))

		folders = ghosttyAutosaveFolders(t, dirs)
		isOpen := func(dir string) bool { return slices.Contains(folders, dir) }
		allThere := !slices.ContainsFunc(want, func(dir string) bool { return !isOpen(dir) })
		if allThere && !slices.ContainsFunc(gone, isOpen) {
			return
		}
	}
	t.Fatalf("the autosave holds %q, want all of %q and none of %q", folders, want, gone)
}

// ghosttyAutosaveFolders returns the folder of each tab in the autosave.
func ghosttyAutosaveFolders(t *testing.T, dirs rescueDirs) []string {
	t.Helper()

	var folders []string
	for _, workspace := range loadLayout(t, dirs.layouts, "autosave").Workspaces {
		folders = append(folders, workspace.CWD)
	}
	return folders
}

// ghosttyTerminalIDs returns the id of every terminal Ghostty has open.
func ghosttyTerminalIDs(t *testing.T) map[string]bool {
	t.Helper()

	ids := map[string]bool{}
	for _, id := range strings.Split(osa(t, `tell application "Ghostty" to id of terminals`), ", ") {
		if id != "" {
			ids[id] = true
		}
	}
	return ids
}
