package cmd

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/drolosoft/cmux-resurrect/internal/client"
	"github.com/drolosoft/cmux-resurrect/internal/model"
	"github.com/drolosoft/cmux-resurrect/internal/persist"
)

// rescueBackend is a terminal with one window whose workspaces are all in
// /w/<title>. It answers what a rescue needs; any other call panics on the
// nil Backend.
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

func (b *rescueBackend) ListWorkspaces() ([]client.WorkspaceInfo, error) { return nil, nil }

func (b *rescueBackend) SidebarState(ref string) (*client.SidebarState, error) {
	var index int
	if _, err := fmt.Sscanf(ref, "workspace:%d", &index); err != nil {
		return nil, err
	}
	return &client.SidebarState{CWD: "/w/" + b.open[index]}, nil
}

func (b *rescueBackend) NewWorkspace(client.NewWorkspaceOpts) (string, error) {
	b.open = append(b.open, "")
	return fmt.Sprintf("workspace:%d", len(b.open)-1), nil
}

func (b *rescueBackend) RenameWorkspace(_, title string) error {
	b.open[len(b.open)-1] = title
	return nil
}

func (b *rescueBackend) SelectWorkspace(string) error            { return nil }
func (b *rescueBackend) DryRunFormatter() client.DryRunFormatter { return client.CmuxDryRun{} }

// rescueStore returns a store whose autosave has these workspaces.
func rescueStore(t *testing.T, titles ...string) *persist.FileStore {
	t.Helper()
	store, err := persist.NewFileStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	layout := &model.Layout{
		Name:    "autosave",
		SavedAt: time.Date(2026, time.November, 10, 9, 5, 0, 0, time.Local),
	}
	for index, title := range titles {
		layout.Workspaces = append(layout.Workspaces, model.Workspace{
			Title: title, CWD: "/w/" + title, Index: index,
			Panes: []model.Pane{{Type: "terminal", FocusTarget: -1}},
		})
	}
	if err := store.Save("autosave", layout); err != nil {
		t.Fatal(err)
	}
	return store
}

// rescueRun is what one run of the command printed and how it ended.
type rescueRun struct {
	messages string
	commands string
	err      error
}

// runRescueWith runs the rescue of "autosave" with an answer typed in.
func runRescueWith(t *testing.T, backend client.Backend, store persist.Store, answer string, options rescueOptions) rescueRun {
	t.Helper()
	useCmuxUnits(t)
	var messages, commands bytes.Buffer
	options.name = "autosave"
	options.in = strings.NewReader(answer)
	options.messages = &messages
	options.commands = &commands
	err := rescue(backend, store, options)
	return rescueRun{messages: messages.String(), commands: commands.String(), err: err}
}

func TestRescue_AsksAndRestores(t *testing.T) {
	backend := &rescueBackend{open: []string{"mail"}}
	store := rescueStore(t, "api", "web", "mail")

	run := runRescueWith(t, backend, store, "y\n", rescueOptions{})
	if run.err != nil {
		t.Fatal(run.err)
	}

	for _, want := range []string{"2 workspaces", "Nov 10 09:05", "api", "/w/api", "web", "/w/web", "[y/N]", "Restored 2/2"} {
		if !strings.Contains(run.messages, want) {
			t.Errorf("output lacks %q:\n%s", want, run.messages)
		}
	}
	if strings.Contains(run.messages, "mail") {
		t.Errorf("output lists a workspace that is open:\n%s", run.messages)
	}
	if got := strings.Join(backend.open, " "); got != "mail api web" {
		t.Errorf("open = %q, want %q", got, "mail api web")
	}
}

// Only a clear yes opens anything. No answer at all is what a script without
// a terminal gives.
func TestRescue_AnythingButYesCancels(t *testing.T) {
	for _, answer := range []string{"n\n", "\n", "", "what\n"} {
		t.Run(fmt.Sprintf("%q", answer), func(t *testing.T) {
			backend := &rescueBackend{open: []string{"mail"}}

			run := runRescueWith(t, backend, rescueStore(t, "api", "web", "mail"), answer, rescueOptions{})
			if run.err != nil {
				t.Fatal(run.err)
			}

			if !strings.Contains(run.messages, "Cancelled") {
				t.Errorf("output lacks Cancelled:\n%s", run.messages)
			}
			if len(backend.open) != 1 {
				t.Errorf("open = %q, nothing should have been opened", backend.open)
			}
		})
	}
}

func TestRescue_YesSkipsTheQuestion(t *testing.T) {
	backend := &rescueBackend{open: []string{"mail"}}

	run := runRescueWith(t, backend, rescueStore(t, "api", "web", "mail"), "", rescueOptions{yes: true})
	if run.err != nil {
		t.Fatal(run.err)
	}

	if strings.Contains(run.messages, "[y/N]") {
		t.Errorf("--yes still asks:\n%s", run.messages)
	}
	if len(backend.open) != 3 {
		t.Errorf("open = %q, want the two lost ones too", backend.open)
	}
}

func TestRescue_DryRunOnlyPrints(t *testing.T) {
	backend := &rescueBackend{open: []string{"mail"}}

	run := runRescueWith(t, backend, rescueStore(t, "api", "web", "mail"), "y\n", rescueOptions{dryRun: true})
	if run.err != nil {
		t.Fatal(run.err)
	}

	if !strings.Contains(run.commands, "/w/api") || !strings.Contains(run.commands, "/w/web") {
		t.Errorf("commands lack a lost workspace:\n%s", run.commands)
	}
	if strings.Contains(run.messages, "[y/N]") {
		t.Errorf("--dry-run asks:\n%s", run.messages)
	}
	if len(backend.open) != 1 {
		t.Errorf("open = %q, --dry-run must not open anything", backend.open)
	}
}

func TestRescue_NothingLost(t *testing.T) {
	backend := &rescueBackend{open: []string{"api", "web", "mail"}}

	run := runRescueWith(t, backend, rescueStore(t, "api", "web", "mail"), "y\n", rescueOptions{})
	if run.err != nil {
		t.Fatal(run.err)
	}
	if !strings.Contains(run.messages, "Nothing to rescue") {
		t.Errorf("output lacks the reason:\n%s", run.messages)
	}
}

func TestRescue_WithoutAutosavesSaysHowToStart(t *testing.T) {
	store, err := persist.NewFileStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	run := runRescueWith(t, &rescueBackend{}, store, "", rescueOptions{})
	if run.err == nil || !strings.Contains(run.err.Error(), "crex watch") {
		t.Errorf("error = %v, want it to point to crex watch", run.err)
	}
}

func TestRescue_ListsGroupsLikeShow(t *testing.T) {
	useCmuxUnits(t)
	lost := &model.Layout{
		Groups: []model.Group{{Name: "Work"}},
		Workspaces: []model.Workspace{
			{Title: "Work", Group: "Work", GroupAnchor: true, CWD: "/w", Index: 0},
			{Title: "api", Group: "Work", CWD: "/w/api", Index: 1, Panes: make([]model.Pane, 3)},
			{Title: "mail", CWD: "/m", Index: 2},
		},
	}

	var out bytes.Buffer
	renderLost(&out, lost)

	want := "   Work\n" +
		"     (anchor)  /w\n" +
		"     api  /w/api  (3 panes)\n" +
		"   mail  /m\n"
	if out.String() != want {
		t.Errorf("list:\n%s\nwant:\n%s", out.String(), want)
	}
}

func TestStyledHelp_ListsRescue(t *testing.T) {
	if !strings.Contains(styledHelp(), "rescue") {
		t.Error("the help screen does not list rescue")
	}
}

// formatAge gives a date from a week on, which would only repeat the one
// already there.
func TestLastSeenText(t *testing.T) {
	recent := time.Now().Add(-2 * time.Hour)
	if got, want := lastSeenText(recent), recent.Local().Format("Jan 02 15:04")+" (2h ago)"; got != want {
		t.Errorf("recent = %q, want %q", got, want)
	}

	old := time.Now().AddDate(0, 0, -20)
	if got, want := lastSeenText(old), old.Local().Format("Jan 02 15:04"); got != want {
		t.Errorf("old = %q, want %q", got, want)
	}
}
