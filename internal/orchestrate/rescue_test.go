package orchestrate

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/drolosoft/cmux-resurrect/internal/client"
	"github.com/drolosoft/cmux-resurrect/internal/model"
	"github.com/drolosoft/cmux-resurrect/internal/persist"
)

// rescueStart is the moment of the first version in these tests; each next one
// is five minutes later, like the default interval of `crex watch`.
var rescueStart = time.Date(2026, time.November, 10, 9, 0, 0, 0, time.UTC)

// sessionOf builds workspaces from specs of the form "title", "title@id" or
// "title@id:folder". The id and the folder default to the title. An id of "-"
// means the backend reported none.
func sessionOf(specs ...string) []model.Workspace {
	var workspaces []model.Workspace
	for index, spec := range specs {
		spec, folder, hasFolder := strings.Cut(spec, ":")
		title, id, hasID := strings.Cut(spec, "@")
		if !hasID {
			id = title
		}
		if id == "-" {
			id = ""
		}
		if !hasFolder {
			folder = title
		}
		workspaces = append(workspaces, model.Workspace{ID: id, Title: title, CWD: "/w/" + folder, Index: index})
	}
	return workspaces
}

// versionsOf turns a list of sessions into saved versions, oldest first.
func versionsOf(sessions ...[]model.Workspace) []*model.Layout {
	var versions []*model.Layout
	for index, workspaces := range sessions {
		versions = append(versions, &model.Layout{
			Name:       "autosave",
			SavedAt:    rescueStart.Add(time.Duration(index) * 5 * time.Minute),
			Workspaces: workspaces,
		})
	}
	return versions
}

// lostTitles returns the titles of a crash joined by spaces, "" for none.
func lostTitles(crash *Crash) string {
	if crash == nil {
		return ""
	}

	var titles []string
	for _, workspace := range crash.Layout.Workspaces {
		titles = append(titles, workspace.Title)
	}
	return strings.Join(titles, " ")
}

func TestFindLost(t *testing.T) {
	everything := sessionOf("api", "web", "docs", "mail")

	cases := []struct {
		name     string
		versions []*model.Layout
		live     []model.Workspace
		want     string
	}{
		{
			name:     "nothing is missing",
			versions: versionsOf(everything, everything),
			live:     everything,
			want:     "",
		},
		{
			name:     "crash before the next save",
			versions: versionsOf(everything),
			live:     sessionOf("mail"),
			want:     "api web docs",
		},
		{
			name:     "crash and several saves since",
			versions: versionsOf(everything, sessionOf("mail"), sessionOf("mail", "notes"), sessionOf("notes")),
			live:     sessionOf("mail", "notes"),
			want:     "api web docs",
		},
		{
			name:     "nothing open at all",
			versions: versionsOf(everything),
			live:     nil,
			want:     "api web docs mail",
		},
		{
			name:     "closed one at a time",
			versions: versionsOf(everything, sessionOf("web", "docs", "mail"), sessionOf("docs", "mail"), sessionOf("mail")),
			live:     sessionOf("mail"),
			want:     "",
		},
		{
			name:     "one closed on purpose after the crash",
			versions: versionsOf(everything, sessionOf("docs", "mail"), sessionOf("mail")),
			live:     sessionOf("mail"),
			want:     "api web",
		},
		{
			name:     "one closed on purpose before the crash",
			versions: versionsOf(everything, sessionOf("web", "docs", "mail"), sessionOf("mail")),
			live:     sessionOf("mail"),
			want:     "web docs",
		},
		{
			name:     "the latest of two crashes",
			versions: versionsOf(everything, sessionOf("docs", "mail"), sessionOf("docs", "mail", "x", "y"), sessionOf("docs", "mail")),
			live:     sessionOf("docs", "mail"),
			want:     "x y",
		},
		{
			name:     "rebuilt by hand, so the ids are new",
			versions: versionsOf(everything, sessionOf("mail"), sessionOf("mail", "api@new")),
			live:     sessionOf("mail", "api@new"),
			want:     "web docs",
		},
		{
			name:     "all rescued already",
			versions: versionsOf(everything, sessionOf("mail")),
			live:     sessionOf("mail", "api@new1", "web@new2", "docs@new3"),
			want:     "",
		},
		{
			name:     "rescued already and renamed since",
			versions: versionsOf(everything, sessionOf("mail"), sessionOf("mail", "api@new1", "web@new2", "docs@new3")),
			live:     sessionOf("mail", "vim@new1:else", "top@new2:else", "man@new3:else"),
			want:     "",
		},
		{
			name:     "renamed and moved to another folder, same workspace",
			versions: versionsOf(everything),
			live:     sessionOf("vim@api:else", "top@web:else", "docs", "mail"),
			want:     "",
		},
		{
			name:     "only the status icon differs and there are no ids",
			versions: versionsOf(sessionOf("✳ fix login@-:a", "◐ write docs@-:b")),
			live:     sessionOf("✶ fix login@-:a", "⠋ write docs@-:b"),
			want:     "",
		},
		{
			name:     "generic titles in different folders",
			versions: versionsOf(sessionOf("Claude Code@1:a", "Claude Code@2:b")),
			live:     sessionOf("Claude Code@8:c", "Claude Code@9:d"),
			want:     "Claude Code Claude Code",
		},
		{
			name:     "two equal workspaces lost and one of them back",
			versions: versionsOf(sessionOf("api@1", "api@2", "web"), sessionOf("api@9")),
			live:     sessionOf("api@9"),
			want:     "api web",
		},
		{
			name:     "an equal workspace was open all along",
			versions: versionsOf(sessionOf("api@1", "api@2", "web"), sessionOf("api@2")),
			live:     sessionOf("api@2"),
			want:     "api web",
		},
		{
			name:     "no ids anywhere, with repeated titles",
			versions: versionsOf(sessionOf("api@-", "api@-", "api@-", "web@-")),
			live:     sessionOf("api@-", "web@-"),
			want:     "api api",
		},
		{
			name:     "saved without ids before an update",
			versions: versionsOf(sessionOf("api@-", "web@-", "docs@-"), sessionOf("docs")),
			live:     sessionOf("docs"),
			want:     "api web",
		},
		{
			name:     "focus moves between two windows that are both open",
			versions: versionsOf(sessionOf("a1", "a2", "a3"), sessionOf("b1", "b2"), sessionOf("a1", "a2", "a3")),
			live:     sessionOf("a1", "a2", "a3", "b1", "b2"),
			want:     "",
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := lostTitles(findLost(c.versions, c.live)); got != c.want {
				t.Errorf("lost = %q, want %q", got, c.want)
			}
		})
	}
}

func TestFindLost_TellsWhenTheyWereLastOpen(t *testing.T) {
	versions := versionsOf(sessionOf("api"), sessionOf("api", "web", "docs"), sessionOf("docs"))

	crash := findLost(versions, sessionOf("docs"))
	if crash == nil {
		t.Fatal("no crash found")
	}

	want := rescueStart.Add(5 * time.Minute)
	if !crash.SeenAt.Equal(want) {
		t.Errorf("SeenAt = %v, want %v", crash.SeenAt, want)
	}
}

// What comes back must read and group like a layout saved by hand: no ids of
// closed workspaces, no frozen spinner in a title, no group nobody uses.
func TestFindLost_PreparesTheLayoutToRestore(t *testing.T) {
	version := versionsOf(sessionOf("✳ fix login@1", "Group 4@2", "mail@3"))[0]
	version.Groups = []model.Group{{Name: "Work", Color: "#AA0000"}, {Name: "Home"}}
	version.Workspaces[0].Group = "Work"
	version.Workspaces[1].Group = "Work"
	version.Workspaces[1].GroupAnchor = true
	version.Workspaces[2].Group = "Home"

	crash := findLost([]*model.Layout{version}, sessionOf("mail@3"))
	if crash == nil {
		t.Fatal("no crash found")
	}

	if got := lostTitles(crash); got != "fix login Work" {
		t.Errorf("titles = %q, want %q", got, "fix login Work")
	}
	for _, workspace := range crash.Layout.Workspaces {
		if workspace.ID != "" {
			t.Errorf("%s still has the id %q", workspace.Title, workspace.ID)
		}
	}
	if groups := crash.Layout.Groups; len(groups) != 1 || groups[0].Name != "Work" || groups[0].Color != "#AA0000" {
		t.Errorf("groups = %+v, want only Work", groups)
	}
}

// The live side has to cover every window: the watcher saves the one in
// front, so a workspace of another window looks missing when it is not.
func TestFindCrash_LooksAtEveryWindow(t *testing.T) {
	window := func(ref, title string) client.TreeWindow {
		return client.TreeWindow{Ref: ref, Workspaces: []client.TreeWorkspace{{
			Ref: "workspace:" + title, ID: title, Title: title,
		}}}
	}
	mc := &allWindowsMock{all: &client.TreeResponse{Windows: []client.TreeWindow{
		window("window:1", "api"), window("window:2", "web"),
	}}}

	store, err := persist.NewFileStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Save("autosave", versionsOf(sessionOf("api", "web", "docs", "mail"))[0]); err != nil {
		t.Fatal(err)
	}

	crash, err := FindCrash(mc, store, "autosave")
	if err != nil {
		t.Fatal(err)
	}
	if got := lostTitles(crash); got != "docs mail" {
		t.Errorf("lost = %q, want %q", got, "docs mail")
	}
}

// inTmp moves every workspace to /tmp, the only folder restoreFake knows.
func inTmp(workspaces []model.Workspace) []model.Workspace {
	for index := range workspaces {
		workspaces[index].CWD = "/tmp"
	}
	return workspaces
}

// A group's anchor is saved under the name of its group while cmux keeps
// calling it "Group 4", so both sides have to go by the same title.
func TestFindCrash_KnowsALiveAnchorByItsGroup(t *testing.T) {
	backend := newRestoreGroupFake()
	backend.livePreset(nil, map[string][]string{"Work": {"Group 4"}}, []string{"Work"})

	store, err := persist.NewFileStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	saved := versionsOf(inTmp(sessionOf("Work", "api", "web")))[0]
	if err := store.Save("autosave", saved); err != nil {
		t.Fatal(err)
	}

	crash, err := FindCrash(backend, store, "autosave")
	if err != nil {
		t.Fatal(err)
	}
	if got := lostTitles(crash); got != "api web" {
		t.Errorf("lost = %q, want %q", got, "api web")
	}
}

func TestFindCrash_WithoutAutosaves(t *testing.T) {
	store, err := persist.NewFileStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	_, err = FindCrash(&mockClient{treeResp: minimalTree()}, store, "autosave")
	if !errors.Is(err, ErrNoVersions) {
		t.Errorf("error = %v, want ErrNoVersions", err)
	}
}

// Crash, two more saves, rescue, and rescue again.
func TestRescue_BringsBackOnlyWhatIsMissing(t *testing.T) {
	store, err := persist.NewFileStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, version := range versionsOf(
		inTmp(sessionOf("api", "web", "docs", "mail")),
		inTmp(sessionOf("mail")),
		inTmp(sessionOf("mail", "notes")),
	) {
		if err := store.KeepHistory("autosave", version); err != nil {
			t.Fatal(err)
		}
		if err := store.Save("autosave", version); err != nil {
			t.Fatal(err)
		}
	}

	backend := newRestoreGroupFake()
	backend.livePreset([]string{"mail", "notes"}, nil, nil)
	crash, err := FindCrash(backend, store, "autosave")
	if err != nil {
		t.Fatal(err)
	}
	if got := lostTitles(crash); got != "api web docs" {
		t.Fatalf("lost = %q, want %q", got, "api web docs")
	}

	restorer := &Restorer{Client: backend, Store: store}
	result, err := restorer.RestoreLayout(crash.Layout, false, RestoreModeAdd, false)
	if err != nil {
		t.Fatal(err)
	}
	if result.WorkspacesOK != 3 {
		t.Errorf("restored = %d, want 3 (errors: %v)", result.WorkspacesOK, result.Errors)
	}

	var open []string
	for _, workspace := range backend.workspaces {
		open = append(open, workspace.title)
	}
	if want := []string{"mail", "notes", "api", "web", "docs"}; !slices.Equal(open, want) {
		t.Errorf("open = %q, want %q", open, want)
	}

	again, err := FindCrash(backend, store, "autosave")
	if err != nil {
		t.Fatal(err)
	}
	if again != nil {
		t.Errorf("a second rescue offers %q again", lostTitles(again))
	}
}
