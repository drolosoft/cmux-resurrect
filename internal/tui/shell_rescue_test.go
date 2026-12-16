package tui

import (
	"fmt"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/drolosoft/cmux-resurrect/internal/client"
	"github.com/drolosoft/cmux-resurrect/internal/model"
	"github.com/drolosoft/cmux-resurrect/internal/persist"
)

// rescueBackend is a terminal with one window whose workspaces are all in
// /w. It answers what a rescue needs; any other call panics on the nil
// Backend.
type rescueBackend struct {
	client.Backend

	open []string
}

func (b *rescueBackend) Ping() error { return nil }

func (b *rescueBackend) Tree() (*client.TreeResponse, error) {
	window := client.TreeWindow{Ref: "window:1"}
	for index, title := range b.open {
		window.Workspaces = append(window.Workspaces, client.TreeWorkspace{
			Ref: fmt.Sprintf("workspace:%d", index), Title: title,
		})
	}
	return &client.TreeResponse{Windows: []client.TreeWindow{window}}, nil
}

func (b *rescueBackend) SidebarState(string) (*client.SidebarState, error) {
	return &client.SidebarState{CWD: "/w"}, nil
}

func (b *rescueBackend) ListWorkspaces() ([]client.WorkspaceInfo, error) { return nil, nil }

func (b *rescueBackend) NewWorkspace(client.NewWorkspaceOpts) (string, error) {
	b.open = append(b.open, "")
	return fmt.Sprintf("workspace:%d", len(b.open)-1), nil
}

func (b *rescueBackend) RenameWorkspace(_, title string) error {
	b.open[len(b.open)-1] = title
	return nil
}

func (b *rescueBackend) SelectWorkspace(string) error { return nil }

// lostLayout is an autosave with a loose workspace, "mail", and the two of a
// group.
func lostLayout() *model.Layout {
	pane := []model.Pane{{Type: "terminal", FocusTarget: -1}}
	return &model.Layout{
		Name:   "autosave",
		Groups: []model.Group{{Name: "Work"}},
		Workspaces: []model.Workspace{
			{Title: "Work", CWD: "/w", Index: 0, Group: "Work", GroupAnchor: true, Panes: pane},
			{Title: "api", CWD: "/w", Index: 1, Group: "Work", Panes: pane},
			{Title: "mail", CWD: "/w", Index: 2, Panes: pane},
		},
	}
}

// typeCommand writes a command in the prompt and presses Enter.
func typeCommand(m *ShellModel, command string) tea.Cmd {
	m.prompt.SetValue(command)
	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	return cmd
}

// pressKey sends one letter.
func pressKey(m *ShellModel, letter rune) tea.Cmd {
	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{letter}})
	return cmd
}

func TestShellRescue_AsksAndRestores(t *testing.T) {
	backend := &rescueBackend{open: []string{"mail"}}
	m := NewShellModel(storeWith(t, lostLayout()), backend, client.BackendCmux, "", "dev")

	typeCommand(m, "rescue")

	assertLinesInOrder(t, m.lastOutput, []string{
		"  Work",
		"    (anchor)  /w",
		"    api  /w",
	})
	if strings.Contains(m.lastOutput, "mail") {
		t.Errorf("output lists a workspace that is open:\n%s", m.lastOutput)
	}
	if m.mode != modeConfirm {
		t.Fatalf("mode = %d, want the confirmation", m.mode)
	}

	// The question alone would ask for a yes to something nobody has seen.
	assertLinesInOrder(t, m.View(), []string{
		"    api  /w",
		"  Restore them? What is open now stays open. [y/N]",
	})

	cmd := pressKey(m, 'y')
	if cmd == nil {
		t.Fatal("yes did not start the restore")
	}
	if strings.Contains(m.lastOutput, "Done") {
		t.Errorf("says Done before restoring:\n%s", m.lastOutput)
	}
	m.Update(cmd())

	if !strings.Contains(m.lastOutput, "Restored 2/2") {
		t.Errorf("output lacks the result:\n%s", m.lastOutput)
	}
	if got := strings.Join(backend.open, " "); got != "mail Work api" {
		t.Errorf("open = %q, want %q", got, "mail Work api")
	}
}

func TestShellRescue_NoLeavesEverythingAsItIs(t *testing.T) {
	backend := &rescueBackend{open: []string{"mail"}}
	m := NewShellModel(storeWith(t, lostLayout()), backend, client.BackendCmux, "", "dev")

	typeCommand(m, "rescue autosave")
	if cmd := pressKey(m, 'n'); cmd != nil {
		t.Error("no started something")
	}

	if !strings.Contains(m.lastOutput, "Cancelled") {
		t.Errorf("output lacks Cancelled:\n%s", m.lastOutput)
	}
	if len(backend.open) != 1 {
		t.Errorf("open = %q, nothing should have been opened", backend.open)
	}
}

func TestShellRescue_NothingToDo(t *testing.T) {
	emptyStore, err := persist.NewFileStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name    string
		store   persist.Store
		backend client.Backend
		want    string
	}{
		{"nothing lost", storeWith(t, lostLayout()), &rescueBackend{open: []string{"Work", "api", "mail"}}, "Nothing to rescue"},
		{"never saved", emptyStore, &rescueBackend{}, "crex watch"},
		{"no backend", emptyStore, nil, "No backend"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m := NewShellModel(c.store, c.backend, client.BackendCmux, "", "dev")

			typeCommand(m, "rescue")

			if !strings.Contains(m.lastOutput, c.want) {
				t.Errorf("output lacks %q:\n%s", c.want, m.lastOutput)
			}
			if m.mode != modePrompt {
				t.Errorf("mode = %d, want the prompt", m.mode)
			}
		})
	}
}

func TestComplete_Rescue(t *testing.T) {
	engine := &completionEngine{store: storeWith(t, lostLayout())}

	if values := engine.Complete("resc").values; len(values) != 1 || values[0] != "rescue" {
		t.Errorf("completions of resc = %q, want rescue", values)
	}
	if items := engine.Complete("rescue ").items; len(items) != 1 || items[0].value != "autosave" {
		t.Errorf("completions of rescue = %v, want the layout names", items)
	}
}
