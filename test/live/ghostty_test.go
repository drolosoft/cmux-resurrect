//go:build live

package live

import (
	"fmt"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/drolosoft/cmux-resurrect/internal/model"
	"github.com/drolosoft/cmux-resurrect/internal/persist"
)

// ---------------------------------------------------------------------------
// Ghostty ground-truth helpers. The AppleScript `working directory` property
// depends on OSC 7, which not every shell setup emits — so the harness
// verifies cwds via lsof on the shells' real PIDs instead.
// ---------------------------------------------------------------------------

func osa(t *testing.T, script string) string {
	t.Helper()
	out, _ := exec.Command("osascript", "-e", script).Output()
	return strings.TrimSpace(string(out))
}

func ghosttyAppRunning(t *testing.T) bool {
	return osa(t, `tell application "System Events" to (name of processes) contains "Ghostty"`) == "true"
}

func requireGhostty(t *testing.T) {
	t.Helper()
	if !ghosttyAppRunning(t) {
		_ = exec.Command("open", "-a", "Ghostty").Run()
		if !waitFor(15*time.Second, time.Second, func() bool { return ghosttyAppRunning(t) }) {
			backendMissing(t, "Ghostty", "install/launch the Ghostty app and retry")
		}
	}
	if osa(t, `tell application "Ghostty" to count of windows`) == "0" {
		osa(t, `tell application "Ghostty" to make new window`)
		waitFor(10*time.Second, 500*time.Millisecond, func() bool { return tabCount(t) > 0 })
	}
}

func tabCount(t *testing.T) int {
	n, _ := strconv.Atoi(osa(t, `tell application "Ghostty" to count of tabs of front window`))
	return n
}

func terminalsInTab(t *testing.T, tab int) int {
	n, _ := strconv.Atoi(osa(t, fmt.Sprintf(`tell application "Ghostty" to count of terminals of tab %d of front window`, tab)))
	return n
}

// zshPids returns the zsh processes that run inside Ghostty: the ones with
// the Ghostty app among their ancestors. Every zsh on the machine used to
// count, so these tests failed whenever another program (an editor, an agent
// session) started a shell of its own while they ran.
func zshPids(t *testing.T) map[string]bool {
	parents := map[string]string{}
	commands := map[string]string{}
	for _, line := range strings.Split(sh(t, `ps -axo pid=,ppid=,comm=`), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 3 {
			continue
		}

		// comm is a path and an app bundle can have spaces in its name, so
		// the command is everything after the two numbers.
		parents[fields[0]] = fields[1]
		commands[fields[0]] = strings.Join(fields[2:], " ")
	}

	pids := map[string]bool{}
	for pid, command := range commands {
		if strings.HasSuffix(command, "zsh") && descendsFromGhostty(pid, parents, commands) {
			pids[pid] = true
		}
	}
	return pids
}

// descendsFromGhostty walks up the parents of a process and reports whether
// one of them is the Ghostty app. parents and commands are keyed by pid.
func descendsFromGhostty(pid string, parents, commands map[string]string) bool {
	// Ghostty starts a shell through login, two levels up. The limit only
	// keeps a process table read halfway from sending the walk in circles.
	const maxDepth = 32

	for depth := 0; depth < maxDepth; depth++ {
		parent, known := parents[pid]
		if !known {
			return false
		}

		if strings.HasSuffix(commands[parent], "/MacOS/ghostty") {
			return true
		}
		pid = parent
	}
	return false
}

func lsofCWD(t *testing.T, pid string) string {
	out := sh(t, fmt.Sprintf(`lsof -a -p %s -d cwd -Fn 2>/dev/null | grep '^n' | sed 's/^n//'`, pid))
	return canonPath(out)
}

// waitShellCWDs polls the real cwds (lsof) of the shells that appeared since
// `before` until they match the wanted multiset.
func waitShellCWDs(t *testing.T, before map[string]bool, want []string) []string {
	t.Helper()
	var got []string
	waitFor(90*time.Second, time.Second, func() bool {
		got = got[:0]
		for pid := range zshPids(t) {
			if !before[pid] {
				got = append(got, lsofCWD(t, pid))
			}
		}
		return multisetEqual(got, want)
	})
	return got
}

// closeTabsFrom closes front-window tabs from the highest index down to
// (and including) idxFrom — the harness's cleanup for tabs it created.
func closeTabsFrom(t *testing.T, idxFrom int) {
	t.Helper()
	for i := 0; tabCount(t) >= idxFrom && i < 20; i++ {
		osa(t, fmt.Sprintf(`tell application "Ghostty" to close tab (a reference to tab %d of front window)`, tabCount(t)))
		time.Sleep(800 * time.Millisecond)
	}
}

// writeLayout persists a fixture layout into the harness layouts dir.
func writeLayout(t *testing.T, dir string, layout *model.Layout) {
	t.Helper()
	store, err := persist.NewFileStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Save(layout.Name, layout); err != nil {
		t.Fatal(err)
	}
}

func loadLayout(t *testing.T, dir, name string) *model.Layout {
	t.Helper()
	store, err := persist.NewFileStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	layout, err := store.Load(name)
	if err != nil {
		t.Fatalf("loading saved-back layout %q: %v", name, err)
	}
	return layout
}

func singlePaneWorkspace(title, cwd string, index int) model.Workspace {
	return model.Workspace{
		Title: title, CWD: cwd, Index: index,
		Panes: []model.Pane{{Type: "terminal", Focus: true, FocusTarget: -1}},
	}
}

// ---------------------------------------------------------------------------
// Matrix: Ghostty
// ---------------------------------------------------------------------------

// TestGhostty_DetectionSurvivesDeadCmuxEnv reproduces the leaked-env failure:
// a Ghostty shell inheriting CMUX_* vars from a cmux that is no longer
// reachable. crex must fall back to the live Ghostty instead of dying with
// "backend not reachable".
// cmuxAppRunning asks the OS (not crex) whether the cmux app is up.
func cmuxAppRunning(t *testing.T) bool {
	t.Helper()
	return strings.TrimSpace(osa(t,
		`tell application "System Events" to (name of processes) contains "cmux"`)) == "true"
}

// TestGhostty_DeadCmuxEnvNeverRetargetsSilently pins the rule that a command
// stays on the terminal it was typed in.
//
// A shell can carry CMUX_* variables that no longer lead anywhere: Ghostty
// windows launched from cmux inherit them, and the socket also goes quiet when
// cmux has Socket Control Mode disabled. What crex must do depends on whether
// cmux is actually THERE:
//
//   - cmux running → keep the command on cmux, even though the socket is
//     unreachable. Rebuilding the user's workspaces in Ghostty because their own
//     terminal did not answer is the worst possible outcome (field report);
//   - cmux absent → fall back to the live Ghostty instead of dying with
//     "backend not reachable" (the original leaked-env edge).
//
// The audit machine usually runs cmux, so both branches are asserted from the
// real state rather than assuming one.
func TestGhostty_DeadCmuxEnvNeverRetargetsSilently(t *testing.T) {
	requireGhostty(t)
	layouts := t.TempDir()
	docs := filepath.Join(homeDir, "Documents")
	writeLayout(t, layouts, &model.Layout{
		Name: "audit-det", Version: 1, SavedAt: time.Now(),
		Workspaces: []model.Workspace{singlePaneWorkspace("audit-det", docs, 0)},
	})

	baseTabs := tabCount(t)
	before := zshPids(t)
	env := crexEnv(
		"CMUX_SOCKET_PATH=/tmp/crex-audit-dead.sock", // dead on purpose
		"CMUX_WORKSPACE_ID=workspace:999",
	)

	if cmuxAppRunning(t) {
		// cmux is up: the command must not leak into Ghostty.
		cmuxBefore := wsRefs(t)
		_, _ = runCrex(t, layouts, env, "restore", "audit-det", "--mode", "add")
		t.Cleanup(func() {
			for ref := range wsRefs(t) {
				if !cmuxBefore[ref] {
					closeWorkspace(t, ref)
				}
			}
		})
		if got := tabCount(t); got != baseTabs {
			closeTabsFrom(t, baseTabs+1)
			t.Fatalf("Ghostty gained %d tab(s) while cmux was running — a dead cmux socket must never retarget the user's command", got-baseTabs)
		}
		return
	}

	// cmux is not running: the live Ghostty is the only sensible target.
	out, err := runCrex(t, layouts, env, "restore", "audit-det", "--mode", "add")
	t.Cleanup(func() { closeTabsFrom(t, baseTabs+1) })
	if err != nil {
		t.Fatalf("restore with dead CMUX_* env must fall back to Ghostty, got error: %v\n%s", err, out)
	}
	got := waitShellCWDs(t, before, []string{docs})
	if !multisetEqual(got, []string{docs}) {
		t.Fatalf("restored shell cwd wrong: want [%s], got %v", docs, got)
	}
}

// TestGhostty_DemoQuad restores the bundled demo layout on Ghostty and
// asserts the home tab plus a 4-terminal files tab, each shell in its own
// folder (verified via lsof, not the OSC7-fed AppleScript property).
func TestGhostty_DemoQuad(t *testing.T) {
	requireGhostty(t)
	// `--mode add` skips workspaces whose titles are already open.
	tabNames := osa(t, `tell application "Ghostty"
  set outp to ""
  repeat with tt in tabs of front window
    set outp to outp & (name of tt) & linefeed
  end repeat
  return outp
end tell`)
	for _, title := range []string{"🏠 home", "📁 files"} {
		if strings.Contains(tabNames, title) {
			t.Fatalf("a tab titled %q is already open in Ghostty — close it and rerun the audit", title)
		}
	}
	layouts := t.TempDir()
	installDemo(t, layouts)

	baseTabs := tabCount(t)
	before := zshPids(t)
	if _, err := runCrex(t, layouts, crexEnv("CREX_BACKEND=ghostty"), "restore", "demo", "--mode", "add"); err != nil {
		t.Fatalf("restore demo: %v", err)
	}
	t.Cleanup(func() { closeTabsFrom(t, baseTabs+1) })

	if !waitFor(30*time.Second, time.Second, func() bool { return tabCount(t) == baseTabs+2 }) {
		t.Fatalf("expected %d tabs after demo restore, got %d", baseTabs+2, tabCount(t))
	}
	if n := terminalsInTab(t, baseTabs+2); n != 4 {
		t.Fatalf("📁 files tab should have 4 terminals, has %d", n)
	}
	if n := terminalsInTab(t, baseTabs+1); n != 1 {
		t.Fatalf("🏠 home tab should have 1 terminal, has %d", n)
	}
	want := append(demoQuadCWDs(), homeDir) // quad + the home tab's shell
	got := waitShellCWDs(t, before, want)
	if !multisetEqual(got, want) {
		t.Fatalf("per-shell cwds wrong.\nwant %v\ngot  %v", want, got)
	}

	// Placement: Ghostty enumerates a tab's terminals in split-tree (DFS)
	// order, so a correctly built demo quad — H(V(Documents,~),
	// V(Downloads,Desktop)) — reports exactly this sequence. Catches splits
	// landing on the wrong pane (panes in the wrong corner) which the cwd
	// multiset can't see. Needs OSC 7 (`working directory`); skipped when
	// the shells don't report it.
	order := tabWorkingDirs(t, baseTabs+2)
	allReported := len(order) == 4
	for _, c := range order {
		if c == "" {
			allReported = false
		}
	}
	if allReported {
		wantOrder := []string{
			filepath.Join(homeDir, "Documents"),
			homeDir,
			filepath.Join(homeDir, "Downloads"),
			filepath.Join(homeDir, "Desktop"),
		}
		for i := range wantOrder {
			if canonPath(order[i]) != wantOrder[i] {
				t.Fatalf("quad placement wrong (split landed on the wrong pane).\nwant DFS order %v\ngot            %v", wantOrder, order)
			}
		}
	} else {
		t.Logf("OSC 7 not reported by shells; skipping placement-order assertion (got %v)", order)
	}
}

// tabWorkingDirs returns each terminal's `working directory` (OSC 7-fed) in
// Ghostty's enumeration order for the given tab.
func tabWorkingDirs(t *testing.T, tab int) []string {
	t.Helper()
	out := osa(t, fmt.Sprintf(`tell application "Ghostty"
  set outp to ""
  repeat with tt in terminals of tab %d of front window
    set outp to outp & (working directory of tt) & linefeed
  end repeat
  return outp
end tell`, tab))
	var dirs []string
	for _, line := range strings.Split(out, "\n") {
		dirs = append(dirs, strings.TrimSpace(line))
	}
	// osascript's trailing linefeed produces one empty tail entry — drop it.
	if n := len(dirs); n > 0 && dirs[n-1] == "" {
		dirs = dirs[:n-1]
	}
	return dirs
}

func ghosttyWindowCount(t *testing.T) int {
	n, _ := strconv.Atoi(osa(t, `tell application "Ghostty" to count of windows`))
	return n
}

// TestGhostty_RestoreAddsTabsNotWindows: a multi-workspace restore must
// produce TABS in one window — never one window per workspace (field report
// 2026-07-11: three workspaces came back as three separate windows because
// tab creation was addressed at the focus/Space-dependent "front window").
func TestGhostty_RestoreAddsTabsNotWindows(t *testing.T) {
	requireGhostty(t)
	layouts := t.TempDir()
	dirs := []string{
		filepath.Join(homeDir, "Documents"),
		filepath.Join(homeDir, "Downloads"),
		filepath.Join(homeDir, "Desktop"),
	}
	layout := &model.Layout{Name: "audit-onewin", Version: 1, SavedAt: time.Now()}
	for i, d := range dirs {
		layout.Workspaces = append(layout.Workspaces, singlePaneWorkspace(fmt.Sprintf("audit-onewin-%d", i), d, i))
	}
	writeLayout(t, layouts, layout)

	winsBefore := ghosttyWindowCount(t)
	baseTabs := tabCount(t)
	before := zshPids(t)
	if _, err := runCrex(t, layouts, crexEnv("CREX_BACKEND=ghostty"), "restore", "audit-onewin", "--mode", "add"); err != nil {
		t.Fatalf("restore: %v", err)
	}
	t.Cleanup(func() { closeTabsFrom(t, baseTabs+1) })

	if got := ghosttyWindowCount(t); got != winsBefore {
		t.Fatalf("restore changed the WINDOW count %d → %d — workspaces must open as tabs in one window", winsBefore, got)
	}
	if !waitFor(30*time.Second, time.Second, func() bool { return tabCount(t) == baseTabs+3 }) {
		t.Fatalf("expected %d tabs in the anchor window, got %d", baseTabs+3, tabCount(t))
	}
	got := waitShellCWDs(t, before, dirs)
	if !multisetEqual(got, dirs) {
		t.Fatalf("per-tab cwds wrong: want %v, got %v", dirs, got)
	}
}

// TestGhostty_TabsPerTabCWDRoundtrip is the original issue-8 scenario on
// Ghostty: tabs at different paths must restore to their own cwds AND a
// save-back must capture each tab's cwd again.
func TestGhostty_TabsPerTabCWDRoundtrip(t *testing.T) {
	requireGhostty(t)
	layouts := t.TempDir()
	dirs := []string{
		filepath.Join(homeDir, "Documents"),
		filepath.Join(homeDir, "Downloads"),
		filepath.Join(homeDir, "Desktop"),
	}
	layout := &model.Layout{Name: "audit-gtabs", Version: 1, SavedAt: time.Now()}
	for i, d := range dirs {
		layout.Workspaces = append(layout.Workspaces, singlePaneWorkspace(fmt.Sprintf("audit-gtabs-%d", i), d, i))
	}
	writeLayout(t, layouts, layout)

	baseTabs := tabCount(t)
	before := zshPids(t)
	env := crexEnv("CREX_BACKEND=ghostty")
	if _, err := runCrex(t, layouts, env, "restore", "audit-gtabs", "--mode", "add"); err != nil {
		t.Fatalf("restore: %v", err)
	}
	t.Cleanup(func() { closeTabsFrom(t, baseTabs+1) })
	got := waitShellCWDs(t, before, dirs)
	if !multisetEqual(got, dirs) {
		t.Fatalf("per-tab cwds wrong: want %v, got %v", dirs, got)
	}

	// Save back and require each tab's cwd to be captured again.
	if _, err := runCrex(t, layouts, env, "save", "audit-gtabs-back"); err != nil {
		t.Fatalf("save-back: %v", err)
	}
	saved := loadLayout(t, layouts, "audit-gtabs-back")
	captured := map[string]int{}
	for _, ws := range saved.Workspaces {
		captured[canonPath(expandFixtureHome(ws.CWD))]++
	}
	for _, d := range dirs {
		if captured[d] == 0 {
			t.Fatalf("save-back lost per-tab cwd %s; captured %v", d, captured)
		}
	}
}

// TestGhostty_SplitsPerPaneCWDRoundtrip: splits inside one tab, each pane at
// its own path — restore must route every cd to the right split (Ghostty
// re-indexes terminals on split insertion) and save-back must keep them.
func TestGhostty_SplitsPerPaneCWDRoundtrip(t *testing.T) {
	requireGhostty(t)
	layouts := t.TempDir()
	docs := filepath.Join(homeDir, "Documents")
	downloads := filepath.Join(homeDir, "Downloads")
	writeLayout(t, layouts, &model.Layout{
		Name: "audit-gaside", Version: 1, SavedAt: time.Now(),
		Workspaces: []model.Workspace{{
			Title: "audit-gaside", CWD: homeDir, Index: 0,
			Panes: []model.Pane{
				{Type: "terminal", Focus: true, FocusTarget: -1},
				{Type: "terminal", Split: "right", CWD: docs, Index: 1, FocusTarget: 0},
				{Type: "terminal", Split: "down", CWD: downloads, Index: 2, FocusTarget: 1},
			},
		}},
	})

	baseTabs := tabCount(t)
	before := zshPids(t)
	env := crexEnv("CREX_BACKEND=ghostty")
	if _, err := runCrex(t, layouts, env, "restore", "audit-gaside", "--mode", "add"); err != nil {
		t.Fatalf("restore: %v", err)
	}
	t.Cleanup(func() { closeTabsFrom(t, baseTabs+1) })

	if n := terminalsInTab(t, baseTabs+1); n != 3 {
		t.Fatalf("split tab should have 3 terminals, has %d", n)
	}
	want := []string{homeDir, docs, downloads}
	got := waitShellCWDs(t, before, want)
	if !multisetEqual(got, want) {
		t.Fatalf("per-split cwds wrong (misrouted cd?): want %v, got %v", want, got)
	}

	if _, err := runCrex(t, layouts, env, "save", "audit-gaside-back"); err != nil {
		t.Fatalf("save-back: %v", err)
	}
	saved := loadLayout(t, layouts, "audit-gaside-back")
	var target *model.Workspace
	for i := range saved.Workspaces {
		if len(saved.Workspaces[i].Panes) == 3 {
			target = &saved.Workspaces[i]
			break
		}
	}
	if target == nil {
		t.Fatal("save-back: no 3-pane workspace found in saved layout")
	}
	paneCWDs := map[string]bool{}
	for _, p := range target.Panes {
		if p.CWD != "" {
			paneCWDs[canonPath(expandFixtureHome(p.CWD))] = true
		}
	}
	for _, d := range []string{docs, downloads} {
		if !paneCWDs[d] {
			t.Fatalf("save-back lost per-split cwd %s; captured %v", d, paneCWDs)
		}
	}
}

// expandFixtureHome expands a leading ~ the same way crex does, so save-back
// assertions tolerate layouts stored with either form.
func expandFixtureHome(p string) string {
	if p == "~" {
		return homeDir
	}
	if strings.HasPrefix(p, "~/") {
		return filepath.Join(homeDir, p[2:])
	}
	return p
}

// TestGhostty_TabsSharingATitleAreAllSaved: two Ghostty tabs in the same
// folder show the same title. Ghostty reports no tty, and dedupe used to take
// every such tab for a stale cmux ref, so save kept one of them (GitHub #11:
// 3 tabs, 2 saved). Save must keep all three, and restoring the saved layout
// must bring the three tabs back, each in its folder.
func TestGhostty_TabsSharingATitleAreAllSaved(t *testing.T) {
	requireGhostty(t)
	layouts := t.TempDir()
	// Shells report their cwd with symlinks resolved (/private/var), so the
	// folders are resolved up front to compare like with like.
	twinDir, _ := filepath.EvalSymlinks(t.TempDir())
	otherDir, _ := filepath.EvalSymlinks(t.TempDir())
	dirs := []string{twinDir, twinDir, otherDir}

	// Restore titles each tab after its workspace, so the twins share one
	// title, as two shells in one folder do.
	titles := []string{"audit-gtwin-twin", "audit-gtwin-twin", "audit-gtwin-other"}
	layout := &model.Layout{Name: "audit-gtwin", Version: 1, SavedAt: time.Now()}
	for index, dir := range dirs {
		layout.Workspaces = append(layout.Workspaces, singlePaneWorkspace(titles[index], dir, index))
	}
	writeLayout(t, layouts, layout)

	baseTabs := tabCount(t)
	before := zshPids(t)
	env := crexEnv("CREX_BACKEND=ghostty")
	if _, err := runCrex(t, layouts, env, "restore", "audit-gtwin", "--mode", "add"); err != nil {
		t.Fatalf("restore: %v", err)
	}
	t.Cleanup(func() { closeTabsFrom(t, baseTabs+1) })
	if got := waitAuditShellCWDs(t, before, dirs); !multisetEqual(got, dirs) {
		t.Fatalf("tabs did not open in their folders: want %v, got %v", dirs, got)
	}

	// The twins must show the same title before saving, or the test would
	// pass without ever reaching the case it is about.
	twinTitle := fmt.Sprintf(`tell application "Ghostty" to name of tab %d of front window`, baseTabs+1)
	nextTitle := fmt.Sprintf(`tell application "Ghostty" to name of tab %d of front window`, baseTabs+2)
	if !waitFor(15*time.Second, 500*time.Millisecond, func() bool { return osa(t, twinTitle) == osa(t, nextTitle) }) {
		t.Fatalf("twin tabs never shared a title: %q vs %q", osa(t, twinTitle), osa(t, nextTitle))
	}

	if _, err := runCrex(t, layouts, env, "save", "audit-gtwin-back"); err != nil {
		t.Fatalf("save-back: %v", err)
	}
	saved := loadLayout(t, layouts, "audit-gtwin-back")
	var savedDirs []string
	for _, ws := range saved.Workspaces {
		dir := canonPath(expandFixtureHome(ws.CWD))
		if dir == twinDir || dir == otherDir {
			savedDirs = append(savedDirs, dir)
		}
	}
	if !multisetEqual(savedDirs, dirs) {
		t.Fatalf("save kept %v of the audit tabs, want %v", savedDirs, dirs)
	}

	// Close the audit tabs, restore the saved layout's audit tabs and
	// require three new shells, each in its folder. Add mode skips a tab
	// whose title is already open, so the originals must be gone first.
	closeTabsFrom(t, baseTabs+1)
	saved.Name = "audit-gtwin-again"
	var auditOnly []model.Workspace
	for _, ws := range saved.Workspaces {
		dir := canonPath(expandFixtureHome(ws.CWD))
		if dir == twinDir || dir == otherDir {
			auditOnly = append(auditOnly, ws)
		}
	}
	saved.Workspaces = auditOnly
	writeLayout(t, layouts, saved)

	again := zshPids(t)
	if _, err := runCrex(t, layouts, env, "restore", "audit-gtwin-again", "--mode", "add"); err != nil {
		t.Fatalf("restore of the saved layout: %v", err)
	}
	if got := waitAuditShellCWDs(t, again, dirs); !multisetEqual(got, dirs) {
		t.Fatalf("restored tabs are not in their folders: want %v, got %v", dirs, got)
	}
}

// waitAuditShellCWDs is waitShellCWDs restricted to the test's own folders:
// any other shell that starts meanwhile (a cmux tab, the user's terminal)
// would otherwise break the exact multiset comparison.
func waitAuditShellCWDs(t *testing.T, before map[string]bool, want []string) []string {
	t.Helper()

	wanted := make(map[string]bool, len(want))
	for _, dir := range want {
		wanted[dir] = true
	}

	var got []string
	waitFor(90*time.Second, time.Second, func() bool {
		got = got[:0]
		for pid := range zshPids(t) {
			if before[pid] {
				continue
			}
			if cwd := lsofCWD(t, pid); wanted[cwd] {
				got = append(got, cwd)
			}
		}
		return multisetEqual(got, want)
	})

	return got
}
