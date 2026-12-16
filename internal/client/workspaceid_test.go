package client

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// installFakeTool writes an executable shell script called name into a fresh
// folder and returns its path.
func installFakeTool(t *testing.T, name, script string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+script), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestTreeAllWindows_ReadsWorkspaceIDs(t *testing.T) {
	// Like the real cmux: the id is only there when the format is asked for.
	binary := installFakeTool(t, "cmux", `
case "$*" in
  *"--id-format both"*)
    echo '{"windows":[{"ref":"window:1","workspaces":[{"ref":"workspace:4","id":"7ABC8FEB","title":"api"}]}]}' ;;
  *)
    echo '{"windows":[{"ref":"window:1","workspaces":[{"ref":"workspace:4","title":"api"}]}]}' ;;
esac
`)
	c := &CLIClient{Binary: binary, Timeout: 5 * time.Second}

	tree, err := c.TreeAllWindows()
	if err != nil {
		t.Fatalf("TreeAllWindows: %v", err)
	}

	if got := tree.Windows[0].Workspaces[0].ID; got != "7ABC8FEB" {
		t.Errorf("workspace id = %q, want 7ABC8FEB", got)
	}
}

// A cmux that does not know the flag must keep listing every window, as it
// did before crex asked for ids.
func TestTreeAllWindows_WorksWithoutTheIDFormat(t *testing.T) {
	binary := installFakeTool(t, "cmux", `
case "$*" in
  *"--id-format"*)
    echo "unknown flag" >&2
    exit 1 ;;
  *"--all"*)
    echo '{"windows":[{"ref":"window:1"},{"ref":"window:2"}]}' ;;
esac
`)
	c := &CLIClient{Binary: binary, Timeout: 5 * time.Second}

	tree, err := c.TreeAllWindows()
	if err != nil {
		t.Fatalf("TreeAllWindows: %v", err)
	}
	if len(tree.Windows) != 2 {
		t.Errorf("windows = %d, want 2", len(tree.Windows))
	}
}

func TestGhosttyTree_IdentifiesTabsByTheirFirstTerminal(t *testing.T) {
	osascript := installFakeTool(t, "osascript", `
cat <<'OUT'
WIN|window-1|2
TAB|1|api|true|1
ID|B9C3D698
TERM|1|/w/api|zsh
TAB|2|web|false|1
ID|326D4E0F
TERM|1|/w/web|zsh
OUT
`)
	t.Setenv("PATH", filepath.Dir(osascript)+string(os.PathListSeparator)+os.Getenv("PATH"))

	tree, err := NewGhosttyClient().Tree()
	if err != nil {
		t.Fatalf("Tree: %v", err)
	}

	var ids []string
	for _, workspace := range tree.Windows[0].Workspaces {
		ids = append(ids, workspace.Title+"="+workspace.ID)
	}
	want := "api=B9C3D698 web=326D4E0F"
	if got := strings.Join(ids, " "); got != want {
		t.Errorf("tabs = %q, want %q", got, want)
	}
}
