package orchestrate

import (
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/drolosoft/cmux-resurrect/internal/client"
	"github.com/drolosoft/cmux-resurrect/internal/model"
	"github.com/drolosoft/cmux-resurrect/internal/persist"
)

// ErrNoVersions means there is nothing to look for a crash in, because the
// layout was never saved.
var ErrNoVersions = errors.New("no saved versions")

// minLostWorkspaces is how many workspaces have to disappear at once to look
// like a crash. One alone is somebody closing it.
const minLostWorkspaces = 2

// Crash is a set of workspaces that were open together and are gone now.
type Crash struct {
	// Layout holds only the lost workspaces and the groups they were in,
	// ready for Restorer.RestoreLayout.
	Layout *model.Layout

	// SeenAt is when the version that still had them was saved.
	SeenAt time.Time
}

// FindCrash compares the saved versions of a layout with what is open now and
// returns the latest group of workspaces that disappeared at once, or nil
// when nothing like that happened. It only reads.
func FindCrash(c client.Backend, store persist.Store, name string) (*Crash, error) {
	versions, err := store.Versions(name)
	if err != nil {
		return nil, fmt.Errorf("read versions: %w", err)
	}
	if len(versions) == 0 {
		return nil, ErrNoVersions
	}

	live, err := liveWorkspaces(c)
	if err != nil {
		return nil, fmt.Errorf("list open workspaces: %w", err)
	}

	return findLost(versions, live), nil
}

// liveWorkspaces returns the workspaces open in every window, with only what
// tells one from another: id, title and folder. `crex watch` follows the
// window in front, so a workspace of another window may be missing from the
// latest version and still be open.
func liveWorkspaces(c client.Backend) ([]model.Workspace, error) {
	tree, err := (&Saver{Client: c}).tree()
	if err != nil {
		return nil, err
	}

	var live []model.Workspace
	for _, window := range tree.Windows {
		_, memberships := liveMemberships(c, window)
		for index, workspace := range window.Workspaces {
			member := model.Workspace{
				ID:          workspace.ID,
				Title:       workspace.Title,
				CWD:         liveFolder(c, workspace),
				Group:       memberships[index].Group,
				GroupAnchor: memberships[index].Anchor,
			}
			member.Title = member.EffectiveTitle()
			live = append(live, member)
		}
	}

	return live, nil
}

// liveFolder returns the folder of an open workspace, "" when the backend
// cannot tell.
func liveFolder(c client.Backend, workspace client.TreeWorkspace) string {
	// Ghostty reports it in the tree. Its tab refs repeat in each window, so
	// asking by ref could answer for another window's tab.
	for _, pane := range workspace.Panes {
		for _, surface := range pane.Surfaces {
			if surface.CWD != "" {
				return surface.CWD
			}
		}
	}

	sidebar, err := c.SidebarState(workspace.Ref)
	if err != nil {
		return ""
	}

	return sidebar.CWD
}

// sightingKey recognises a workspace that came back with another id, because
// it was restored or opened again by hand. The folder is there because AI
// tools give the same title to many workspaces.
type sightingKey struct {
	title  string
	folder string
}

// keyOf returns the key of a workspace.
func keyOf(workspace model.Workspace) sightingKey {
	return sightingKey{
		title:  model.TrimStatusIcon(workspace.Title),
		folder: workspace.CWD,
	}
}

// workspaceIDs returns the id of each workspace, in the same order. Those
// without one, from an older version of crex or of the terminal, get a made-up
// id that is the same in every version: the key and the position among the
// workspaces that share it.
func workspaceIDs(workspaces []model.Workspace) []string {
	ids := make([]string, len(workspaces))
	repeated := make(map[sightingKey]int)
	for index, workspace := range workspaces {
		if workspace.ID != "" {
			ids[index] = workspace.ID
			continue
		}

		key := keyOf(workspace)
		ids[index] = fmt.Sprintf("%q %q %d", key.title, key.folder, repeated[key])
		repeated[key]++
	}

	return ids
}

// sightings remembers the workspaces found so far while findLost goes back in
// time: their ids, and under which keys each id was seen.
type sightings struct {
	ids   map[string]bool
	byKey map[sightingKey][]string
}

// add records the workspaces of one version, or the ones open now.
func (s *sightings) add(workspaces []model.Workspace) {
	for index, id := range workspaceIDs(workspaces) {
		s.ids[id] = true

		key := keyOf(workspaces[index])
		if !slices.Contains(s.byKey[key], id) {
			s.byKey[key] = append(s.byKey[key], id)
		}
	}
}

// missingFrom returns the workspaces of a version that were not seen after
// it, neither with the same id nor back under a new one.
func (s *sightings) missingFrom(workspaces []model.Workspace) []model.Workspace {
	ids := workspaceIDs(workspaces)

	// An id that is in this version is another workspace that looks the same,
	// not this one coming back. An id that already stood for one lost
	// workspace cannot stand for a second one either.
	taken := make(map[string]bool)
	for _, id := range ids {
		taken[id] = true
	}

	var missing []model.Workspace
	for index, workspace := range workspaces {
		if s.ids[ids[index]] {
			continue
		}

		sameKey := s.byKey[keyOf(workspace)]
		replacement := slices.IndexFunc(sameKey, func(id string) bool {
			return !taken[id]
		})
		if replacement >= 0 {
			taken[sameKey[replacement]] = true
			continue
		}

		missing = append(missing, workspace)
	}

	return missing
}

// findLost goes through the versions from the newest to the oldest looking
// for workspaces that nobody has seen since. The first version where two or
// more of them were last seen is the one from just before the crash;
// workspaces closed one at a time were last seen in different versions. The
// versions come oldest first, and their anchors are renamed on the way.
func findLost(versions []*model.Layout, live []model.Workspace) *Crash {
	seen := &sightings{
		ids:   make(map[string]bool),
		byKey: make(map[sightingKey][]string),
	}
	seen.add(live)

	for _, version := range slices.Backward(versions) {
		version.NameAnchorsAfterGroups()

		lost := seen.missingFrom(version.Workspaces)
		if len(lost) >= minLostWorkspaces {
			return &Crash{
				Layout: lostLayout(version, lost),
				SeenAt: version.SavedAt,
			}
		}
		seen.add(version.Workspaces)
	}

	return nil
}

// lostLayout returns a version with only its lost workspaces and the groups
// they belong to.
func lostLayout(version *model.Layout, lost []model.Workspace) *model.Layout {
	layout := *version
	layout.Workspaces = nil
	layout.Groups = nil

	usedGroups := make(map[string]bool)
	for _, workspace := range lost {
		// The id belongs to a workspace that no longer exists, and a status
		// icon kept in the title would stay there for ever.
		workspace.ID = ""
		workspace.Title = model.TrimStatusIcon(workspace.Title)

		usedGroups[workspace.Group] = true
		layout.Workspaces = append(layout.Workspaces, workspace)
	}

	for _, group := range version.Groups {
		if usedGroups[group.Name] {
			layout.Groups = append(layout.Groups, group)
		}
	}

	return &layout
}
