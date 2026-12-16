package orchestrate

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/drolosoft/cmux-resurrect/internal/client"
	"github.com/drolosoft/cmux-resurrect/internal/model"
	"github.com/drolosoft/cmux-resurrect/internal/persist"
)

// RestoreMode determines how restore interacts with existing workspaces.
type RestoreMode int

const (
	// RestoreModeReplace closes all existing workspaces before restoring.
	RestoreModeReplace RestoreMode = iota
	// RestoreModeAdd adds restored workspaces on top of existing ones.
	RestoreModeAdd
)

// Restorer recreates a saved layout in cmux.
type Restorer struct {
	Client     client.Backend
	Store      persist.Store
	AutoAccept []string                                 // tool names or ["all"] for auto-accept injection
	SkipPing   bool                                     // skip backend ping check (for external apps like Alfred)
	OnProgress func(title string, panes int, err error) // called after each workspace

	// OnWorkspace, when set, receives each workspace Restore has restored,
	// skipped or failed, together with its group, so a caller can list it
	// under its group header. Those workspaces then no longer reach
	// OnProgress, which keeps carrying the notices only.
	OnWorkspace func(progress WorkspaceProgress)
}

// WorkspaceProgress reports one workspace that Restore has just handled.
type WorkspaceProgress struct {
	// Workspace is the workspace as restored. Its Group is "" when it went in
	// loose, even if the layout put it in a group the backend cannot create.
	Workspace model.Workspace

	// Group is the group the workspace was restored into, nil when loose.
	Group *model.Group

	// Err is why the workspace was skipped or failed, nil on success.
	Err error

	// Skipped marks a workspace left alone because it is already open, so
	// callers do not have to read that out of Err.
	Skipped bool
}

// restoreSurfaces recreates a pane's extra tabs and sends their commands.
//
// Not every backend has sub-tabs. Ghostty doesn't, and these tabs used to be
// dropped outright — the shell, its folder and its AI session disappeared from
// the restored layout with only a warning. Ghostty does have splits, so each
// lost tab is restored as a split instead: the arrangement differs from the
// original, but nothing the user was working on goes missing. anchorSurfaceRef
// is the pane's own surface, which the first split hangs off.
func (r *Restorer) restoreSurfaces(pane model.Pane, paneRef, workspaceRef string, result *RestoreResult, paneIdx int, anchorSurfaceRef string) {
	splitAnchor := anchorSurfaceRef
	for j, surf := range pane.Surfaces {
		surfRef, err := r.Client.NewSurface(paneRef, workspaceRef)
		if err == client.ErrNotSupported {
			// Fall back to a split beside the pane. Each tab hangs off the
			// previous one so they form a row instead of repeatedly halving
			// the original pane.
			sref, serr := r.Client.NewSplit("right", workspaceRef, splitAnchor)
			if serr != nil {
				if r.OnProgress != nil {
					r.OnProgress("⚠ pane tabs not supported on this backend", 0, nil)
				}
				return // this backend can restore neither tabs nor splits
			}
			if j == 0 && r.OnProgress != nil {
				r.OnProgress("ℹ pane tabs restored as splits (no sub-tabs on this backend)", 0, nil)
			}
			surfRef = sref
			splitAnchor = sref
		} else if err != nil {
			result.Errors = append(result.Errors, fmt.Sprintf("  pane %d surface %d: new-surface: %v", paneIdx, j+1, err))
			continue
		}
		r.applyName(workspaceRef, surfRef, surf.Name)
		if surf.Command != "" || surf.CWD != "" {
			// Bring the tab up first: an unrendered tab has no shell yet and
			// silently swallows whatever is sent to it (GitHub #8).
			r.focusSurface(workspaceRef, surfRef)
			if err := waitForShellReady(r.Client, workspaceRef, surfRef); err != nil {
				result.Errors = append(result.Errors, fmt.Sprintf("  pane %d surface %d: shell not ready: %v", paneIdx, j+1, err))
			} else if err := r.Client.Send(workspaceRef, surfRef, noHistoryCmd(cwdCommand(surf.CWD, r.applyAutoAccept(surf.Command)))); err != nil {
				result.Errors = append(result.Errors, fmt.Sprintf("  pane %d surface %d: send command: %v", paneIdx, j+1, err))
			} else {
				r.verifyCWD(workspaceRef, surfRef, surf.CWD)
			}
		}
	}
}

// typeCommands sends each pane's (and extra surface's) command into an
// atomically created workspace. Structure and cwds are already native, so
// only the commands are typed — readiness-gated, without any cd prefix.
// Panes are addressed by their live visual index (from the layout builder);
// each pane's first surface receives the pane command.
func (r *Restorer) typeCommands(ws model.Workspace, ref string, visualIdx []int, result *RestoreResult) {
	// Resolve surface refs per visual pane index from the live tree.
	surfacesByPane := map[int][]string{}
	if tree, err := r.Client.Tree(); err == nil && tree != nil {
		for _, w := range tree.Windows {
			for _, tw := range w.Workspaces {
				if tw.Ref != ref {
					continue
				}
				for _, tp := range tw.Panes {
					for _, s := range tp.Surfaces {
						surfacesByPane[tp.Index] = append(surfacesByPane[tp.Index], s.Ref)
					}
				}
			}
		}
	}

	sendTo := func(surfaceRef, command string, label string) {
		if command == "" {
			return
		}
		// Never fall back to the focused surface: with an empty surfaceRef the
		// backend sends to whatever pane is active, so a failed resolution
		// would type every command into the SAME shell — e.g. pane 1's
		// `codex resume` typed into pane 0's just-started claude session.
		if surfaceRef == "" {
			result.Errors = append(result.Errors, fmt.Sprintf("  %s: surface not resolved, command skipped", label))
			return
		}
		if err := waitForShellReady(r.Client, ref, surfaceRef); err != nil {
			result.Errors = append(result.Errors, fmt.Sprintf("  %s shell not ready: %v", label, err))
			return
		}
		if err := r.Client.Send(ref, surfaceRef, noHistoryCmd(r.applyAutoAccept(command))); err != nil {
			result.Errors = append(result.Errors, fmt.Sprintf("  %s send command: %v", label, err))
		}
	}

	focusedATab := false
	for i, pane := range ws.Panes {
		if pane.Type == "browser" {
			continue // browser surfaces carry their url natively
		}
		vi := i
		if i < len(visualIdx) && visualIdx[i] >= 0 {
			vi = visualIdx[i]
		}
		surfs := surfacesByPane[vi]
		if pane.Command != "" {
			target := ""
			if len(surfs) > 0 {
				target = surfs[0]
			}
			sendTo(target, pane.Command, fmt.Sprintf("pane %d", i))
		}
		typedIntoTab := false
		for j, extra := range pane.Surfaces {
			if extra.Command == "" || extra.Type == "browser" {
				continue
			}
			target := ""
			if j+1 < len(surfs) {
				target = surfs[j+1]
			}
			// Focus the tab so cmux renders it and spawns its shell; without
			// this the command is accepted and then dropped (GitHub #8).
			if target != "" {
				r.focusSurface(ref, target)
				typedIntoTab = true
			}
			sendTo(target, extra.Command, fmt.Sprintf("pane %d tab %d", i, j+1))
		}
		// Leave the pane showing its first tab rather than the last one typed
		// into — the layout describes tab order, not a selected tab.
		if typedIntoTab && len(surfs) > 0 {
			r.focusSurface(ref, surfs[0])
			focusedATab = true
		}
	}

	// Selecting a tab also focuses its pane, so hand focus back to the pane the
	// layout marks focused — otherwise the workspace opens on whichever pane
	// happened to hold the last tab typed into.
	if focusedATab {
		for i, pane := range ws.Panes {
			if !pane.Focus {
				continue
			}
			vi := i
			if i < len(visualIdx) && visualIdx[i] >= 0 {
				vi = visualIdx[i]
			}
			if surfs := surfacesByPane[vi]; len(surfs) > 0 {
				r.focusSurface(ref, surfs[0])
			}
			break
		}
	}
}

// focusSurface selects a surface (tab) when the backend supports it, so its
// shell spawns before anything is typed. No-op on backends without sub-tabs.
func (r *Restorer) focusSurface(workspaceRef, surfaceRef string) {
	if surfaceRef == "" {
		return
	}
	if sf, ok := r.Client.(client.SurfaceFocuser); ok {
		_ = sf.FocusSurface(workspaceRef, surfaceRef)
	}
}

// applyName sets a surface's title from an optional Blueprint name (GitHub #7).
// No-op when the name is empty or the backend can't rename individual surfaces.
func (r *Restorer) applyName(workspaceRef, surfaceRef, name string) {
	if name == "" {
		return
	}
	if rn, ok := r.Client.(client.SurfaceRenamer); ok {
		_ = rn.RenameSurface(workspaceRef, surfaceRef, name)
	}
}

// verifyCWD makes per-pane CWD restore reliable (GitHub #8). A freshly-created
// split's shell can drop the `cd` if it wasn't input-ready, leaving the pane in
// its inherited directory. After the cd-bearing Send, poll the surface's live
// cwd and re-send the BARE cd (never the command — idempotent, never re-runs a
// program) until it sticks or CWDVerifyTimeout passes. No-op when there's no
// target cwd/surface or the backend can't report surface state (e.g. Ghostty).
func (r *Restorer) verifyCWD(workspaceRef, surfaceRef, wantCWD string) {
	if wantCWD == "" || surfaceRef == "" {
		return
	}
	wantCWD = expandHome(wantCWD) // live cwd reports absolute paths
	ss, ok := r.Client.(client.SurfaceStater)
	if !ok {
		return
	}
	// Hard cap on the whole loop; the verify window proper only starts once
	// the shell is READY — typing into a pre-prompt shell is lost (the input
	// gets flushed at init) and leaves visible junk in the pane.
	hardDeadline := time.Now().Add(SurfaceReadyTimeout)
	var verifyDeadline, resendAllowedAt time.Time

	// The same grace period as waitForShellReady: without it a surface whose
	// tty never comes never looks ready, and a lost cd is never sent again.
	var grace ttyGrace
	for time.Now().Before(hardDeadline) {
		st, err := ss.SurfaceState(workspaceRef, surfaceRef)
		if err == nil && st != nil && st.CWD == wantCWD {
			return // cd landed
		}
		if err == nil && grace.ready(st, time.Now()) {
			now := time.Now()
			if verifyDeadline.IsZero() {
				verifyDeadline = now.Add(CWDVerifyTimeout)
				// The original cd was just sent — give it (and the backend's
				// cwd report, which lags the prompt on Ghostty) time to
				// reflect before concluding it was lost. Re-sending on the
				// first stale reading typed a visible duplicate cd.
				resendAllowedAt = now.Add(CWDResendGrace)
			} else if now.After(verifyDeadline) {
				return // the ready shell had its fair chance; stop retrying
			}
			if now.After(resendAllowedAt) {
				_ = r.Client.Send(workspaceRef, surfaceRef, noHistoryCmd(cwdCommand(wantCWD, "")))
				resendAllowedAt = now.Add(CWDResendGrace)
			}
		}
		time.Sleep(CWDVerifyPoll)
	}
}

// applyAutoAccept injects the auto-accept flag into a command if configured.
func (r *Restorer) applyAutoAccept(command string) string {
	cmd, tool := InjectAutoAccept(command, r.AutoAccept)
	if tool != "" && r.OnProgress != nil {
		flag := autoAcceptCache[tool]
		r.OnProgress(fmt.Sprintf("⚡ auto-accept: %s %s", tool, flag), 0, nil)
	}
	return cmd
}

// shellQuote single-quotes a string for safe interpolation into a shell command.
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// expandHome expands a leading "~" or "~/" to the user's home directory, so
// portable layouts (like the shipped demo) can use machine-independent paths.
// "~user" forms and non-tilde paths pass through unchanged.
func expandHome(path string) string {
	if path != "~" && !strings.HasPrefix(path, "~/") {
		return path
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return path
	}
	return home + path[1:]
}

// cwdCommand builds the shell input for a pane/surface, prepending a `cd` into
// the saved per-pane directory when one was captured (GitHub #8). With no saved
// CWD it returns the command unchanged, so panes inherit the workspace path as
// before. A CWD with no command becomes a bare `cd`. Tilde paths are expanded
// here — a quoted `cd '~/x'` would NOT expand in the shell.
func cwdCommand(cwd, command string) string {
	if cwd == "" {
		return command
	}
	cd := "cd " + shellQuote(expandHome(cwd))
	if command == "" {
		return cd
	}
	return cd + " && " + command
}

// RestoreResult reports what happened during restore.
type RestoreResult struct {
	LayoutName       string
	WorkspacesTotal  int
	WorkspacesOK     int
	WorkspacesClosed int
	Errors           []string
	DryRun           bool
	Commands         []string // populated in dry-run mode

	// Warnings are things the user should know that did not stop anything,
	// such as groups restored as loose workspaces on a backend without them.
	Warnings []string
}

// Restore loads a layout and recreates it in cmux.
// When workspaceFilter is non-empty, only the workspace matching that title is restored.
// When skipMatching is true, workspaces whose title already exists are left untouched.
// When skipMatching is false (and mode is Replace), matching workspaces are also closed
// and recreated from the layout — useful when the saved layout has commands (e.g. AI
// resume) that the live tab no longer runs.
//
// Sidebar groups come back on backends that have them (client.GroupManager).
// A workspace "already exists" only when both its title and its group match,
// because members can repeat titles across groups. An anchor is matched by
// its effective title (model.AnchorTitle), on the layout side and the live
// side alike, so a live "Group 5" anchor stands for the layout's anchor of
// that group. When the caller's window already has a group with the same
// name, restored members join it instead of making a second one; that covers
// add mode, skipMatching and a single-workspace filter (the second positional
// argument of `crex restore`). A filtered member whose group is not open
// creates the group with itself as anchor.
// Backends without groups restore every workspace loose and add one warning
// to RestoreResult.Warnings, never an error.
func (r *Restorer) Restore(name string, dryRun bool, mode RestoreMode, workspaceFilter string, skipMatching bool) (*RestoreResult, error) {
	layout, err := r.Store.Load(name)
	if err != nil {
		return nil, fmt.Errorf("load layout: %w", err)
	}

	// The TUI and Alfred pick a workspace by the title stored in the file,
	// which for a v1.28.0 anchor is still "Group 2", so the filter below also
	// accepts these titles after the anchors are renamed.
	storedTitles := make([]string, len(layout.Workspaces))
	for index, ws := range layout.Workspaces {
		storedTitles[index] = strings.ToLower(ws.Title)
	}

	// Layouts saved by v1.28.0 stored an anchor under cmux's "Group N"
	// placeholder. Naming it after its group here means the anchor is created,
	// matched, filtered and reported under that name from now on.
	layout.NameAnchorsAfterGroups()

	if workspaceFilter != "" {
		// Try exact match first (case-insensitive).
		var exactMatch *model.Workspace
		var substringMatches []model.Workspace
		filterLower := strings.ToLower(workspaceFilter)

		for i, ws := range layout.Workspaces {
			titleLower := strings.ToLower(ws.Title)
			if titleLower == filterLower || storedTitles[i] == filterLower {
				exactMatch = &layout.Workspaces[i]
				break
			}
			if strings.Contains(titleLower, filterLower) {
				substringMatches = append(substringMatches, ws)
			}
		}

		switch {
		case exactMatch != nil:
			layout.Workspaces = []model.Workspace{*exactMatch}
		case len(substringMatches) == 1:
			layout.Workspaces = substringMatches
		case len(substringMatches) == 0:
			return nil, fmt.Errorf("workspace %q not found in layout %q", workspaceFilter, name)
		default:
			titles := make([]string, len(substringMatches))
			for i, ws := range substringMatches {
				titles[i] = fmt.Sprintf("%q", ws.Title)
			}
			return nil, fmt.Errorf("%q matches multiple workspaces in layout %q: %s",
				workspaceFilter, name, strings.Join(titles, ", "))
		}
	}

	return r.RestoreLayout(layout, dryRun, mode, skipMatching)
}

// RestoreLayout recreates a layout that is already in memory, as Restore does
// with one it loads by name. It changes the layout on the way: commands are
// repaired, and workspaces lose their group where the backend has none.
func (r *Restorer) RestoreLayout(layout *model.Layout, dryRun bool, mode RestoreMode, skipMatching bool) (*RestoreResult, error) {
	// Layouts written by older versions can carry a command that was cut
	// mid-argument; typed back it breaks the pane instead of restoring it
	// (GitHub #8). Repair those before anything is recreated.
	sanitizeLayoutCommands(layout)

	if !dryRun && !r.SkipPing {
		if err := r.Client.Ping(); err != nil {
			return nil, fmt.Errorf("backend not reachable: %w", err)
		}
	}

	result := &RestoreResult{
		LayoutName:      layout.Name,
		WorkspacesTotal: len(layout.Workspaces),
		DryRun:          dryRun,
	}

	// Groups are worked out before anything is compared or closed: this
	// lists the live groups and clears the Group of every workspace that
	// will be restored loose, so from here on ws.Group is the real target.
	groups := r.newGroupRestorer(layout, dryRun, result)

	// Build set of layout workspaces for sync comparison. Titles alone are
	// not unique once groups exist (two groups may each hold an "api"), so
	// the key carries the group name too.
	layoutKeys := make(map[restoreKey]bool, len(layout.Workspaces))
	for _, ws := range layout.Workspaces {
		layoutKeys[restoreKey{group: ws.Group, title: ws.Title}] = true
	}

	// Snapshot existing workspace state. Live workspaces are counted per key,
	// not just marked: two members of one group can share a title, and one of
	// them open must not make both look already open.
	var callerRef string
	existingCounts := make(map[restoreKey]int)
	if !dryRun {
		if tree, err := r.Client.Tree(); err == nil && tree.Caller != nil {
			callerRef = tree.Caller.WorkspaceRef
		}
		if existing, err := r.Client.ListWorkspaces(); err == nil {
			for _, ws := range existing {
				key := groups.liveKey(ws)
				existingCounts[key]++

				if mode == RestoreModeReplace && ws.Ref != callerRef {
					// Decide whether to close this workspace:
					// - Not in layout → always close (stale)
					// - In layout + skipMatching → keep (sync)
					// - In layout + !skipMatching → close (fresh recreate)
					shouldClose := !layoutKeys[key] || !skipMatching
					if shouldClose {
						_ = r.Client.UnpinWorkspace(ws.Ref)
						if err := r.Client.CloseWorkspace(ws.Ref); err != nil {
							result.Errors = append(result.Errors, fmt.Sprintf("close %s (%s): %v", ws.Ref, ws.Title, err))
						} else {
							result.WorkspacesClosed++
							groups.forgetClosed(ws.Ref)
						}
						time.Sleep(DelayAfterClose)
					}
				}
			}
			if result.WorkspacesClosed > 0 {
				time.Sleep(DelayAfterCloseAll)
			}
		}
	} else if mode == RestoreModeReplace {
		result.Commands = append(result.Commands, "# Close workspaces not in layout (sync)")
	}

	// Sort workspaces by index.
	workspaces := make([]model.Workspace, len(layout.Workspaces))
	copy(workspaces, layout.Workspaces)
	sort.Slice(workspaces, func(i, j int) bool {
		return workspaces[i].Index < workspaces[j].Index
	})

	// Pre-create any browser profiles the layout references (GitHub #9).
	// cmux >0.64.20 rejects pane creation with an unknown --profile selector,
	// so a layout restored on a fresh machine needs its (empty) profile
	// buckets to exist first. Failures are warnings: panes still restore,
	// on the default profile at worst.
	if !dryRun {
		if en, ok := r.Client.(client.BrowserProfileEnsurer); ok {
			for _, slug := range layoutBrowserProfiles(workspaces) {
				if err := en.EnsureBrowserProfile(slug); err != nil {
					result.Errors = append(result.Errors, fmt.Sprintf("ensure browser profile %q: %v", slug, err))
				}
			}
		}
	}

	// Create workspaces. Skip existing ones only when skipMatching is true.
	for _, ws := range workspaces {
		// The group this workspace goes into, when it already exists: one
		// created earlier in this restore or one already open in the window.
		// Asking for it also marks a live group as joined.
		groupRef := groups.refFor(ws, result)

		// Each skip uses up one live workspace of the key, so a layout with
		// more same-title members than are open still creates the rest.
		key := restoreKey{group: ws.Group, title: ws.Title}
		if !dryRun && skipMatching && existingCounts[key] > 0 {
			existingCounts[key]--

			r.reportWorkspace(layout, ws, errAlreadyOpen, true)
			continue
		}

		ref, err := r.restoreWorkspaceInGroup(ws, groupRef, dryRun, result)
		if err == nil && groupRef == "" {
			groups.anchorCreated(ws, ref, result)
		}
		if err != nil {
			result.Errors = append(result.Errors, fmt.Sprintf("workspace %q: %v", ws.Title, err))
			if !dryRun {
				r.reportWorkspace(layout, ws, err, false)
			}
			continue
		}
		result.WorkspacesOK++
		if !dryRun {
			r.reportWorkspace(layout, ws, nil, false)
		}
	}

	// Collapse, color, icon and pin only once every member exists: creating
	// members inside a folded group is not something to rely on.
	groups.applyState(result)

	// Return focus to the caller's workspace.
	if callerRef != "" && !dryRun {
		if err := r.Client.SelectWorkspace(callerRef); err != nil {
			result.Errors = append(result.Errors, fmt.Sprintf("select caller workspace: %v", err))
		}
	} else if dryRun {
		result.Commands = append(result.Commands, r.Client.DryRunFormatter().FmtSelectWorkspace("<caller>"))
	}

	return result, nil
}

// errAlreadyOpen is the reason reported for a workspace that is skipped
// because the window already has it.
var errAlreadyOpen = errors.New("already open, skipped")

// reportWorkspace tells the caller about one handled workspace: through
// OnWorkspace with its group when the caller listens there, or through
// OnProgress as before otherwise.
func (r *Restorer) reportWorkspace(layout *model.Layout, ws model.Workspace, err error, skipped bool) {
	if r.OnWorkspace != nil {
		r.OnWorkspace(WorkspaceProgress{
			Workspace: ws,
			Group:     layout.GroupNamed(ws.Group),
			Err:       err,
			Skipped:   skipped,
		})
		return
	}

	if r.OnProgress != nil {
		r.OnProgress(ws.Title, len(ws.Panes), err)
	}
}

// layoutBrowserProfiles returns the distinct browser profile slugs referenced
// by the given workspaces, sorted for deterministic ensure order.
func layoutBrowserProfiles(workspaces []model.Workspace) []string {
	seen := make(map[string]bool)
	for _, ws := range workspaces {
		for _, p := range ws.Panes {
			if p.Type == "browser" && p.Profile != "" {
				seen[p.Profile] = true
			}
			for _, s := range p.Surfaces {
				if s.Type == "browser" && s.Profile != "" {
					seen[s.Profile] = true
				}
			}
		}
	}
	out := make([]string, 0, len(seen))
	for slug := range seen {
		out = append(out, slug)
	}
	sort.Strings(out)
	return out
}

// restoreKey identifies a workspace in the sync comparison of Restore: its
// title inside its group, where group "" holds the loose workspaces.
type restoreKey struct {
	group string
	title string
}

// groupRestorer recreates the cmux sidebar groups of a layout while Restore
// recreates its workspaces. cmux cannot create a group around an existing
// workspace without adding a brand-new anchor of its own (verified live), so
// the first member restored is made the anchor by hand and every later member
// is created straight inside. When groups are off it only clears ws.Group, so
// the rest of Restore sees loose workspaces exactly as before groups existed.
type groupRestorer struct {
	backend client.Backend
	layout  *model.Layout
	dryRun  bool

	// manager is the backend's group API on a real run with groups on; nil
	// otherwise.
	manager client.GroupManager

	// formatter prints the group commands of a dry run; nil otherwise.
	formatter client.GroupDryRunFormatter

	// live holds the caller window's groups by name, kept current while
	// replace mode closes workspaces (closing every member removes a group).
	live map[string]*client.WorkspaceGroup

	// liveGroupNames maps each live workspace ref to its group's name.
	liveGroupNames map[string]string

	// liveAnchors marks the live workspaces that head a group, which are the
	// only ones whose "Group N" title stands for the group name.
	liveAnchors map[string]bool

	// liveTitles holds the title of each live workspace liveKey has seen, so
	// joining a group can tell whether its anchor still has the placeholder.
	liveTitles map[string]string

	// refs maps each group this restore created or joined to its ref, which
	// later members pass as NewWorkspaceOpts.Group.
	refs map[string]string

	// current is the state each group in refs had when restore took it, so
	// applyState only sends what changes. A group created here starts blank.
	current map[string]client.WorkspaceGroup

	// failed marks groups whose creation failed; their other members are
	// restored loose instead of failing once each.
	failed map[string]bool
}

// groupStep is one state command applyState issues for a group.
type groupStep struct {
	action    string
	groupName string
	groupRef  string
	value     string
}

// newGroupRestorer decides whether this restore can recreate groups and
// prepares the layout for it. A layout whose restored workspaces name no
// group gets no group work at all, not even a listing, so it runs exactly as
// it did before groups existed. Otherwise a real run needs a GroupManager and
// a dry run a GroupDryRunFormatter; without one, every workspace is restored
// loose with a single warning. Workspaces naming a group the layout does not
// define are restored loose with a warning each.
func (r *Restorer) newGroupRestorer(layout *model.Layout, dryRun bool, result *RestoreResult) *groupRestorer {
	groups := &groupRestorer{
		backend:        r.Client,
		layout:         layout,
		dryRun:         dryRun,
		live:           make(map[string]*client.WorkspaceGroup),
		liveGroupNames: make(map[string]string),
		liveAnchors:    make(map[string]bool),
		liveTitles:     make(map[string]string),
		refs:           make(map[string]string),
		current:        make(map[string]client.WorkspaceGroup),
		failed:         make(map[string]bool),
	}

	groupCount := countWorkspaceGroups(layout.Workspaces)
	if groupCount == 0 {
		return groups
	}

	if dryRun {
		formatter, formatsGroups := r.Client.DryRunFormatter().(client.GroupDryRunFormatter)
		if !formatsGroups {
			result.Commands = append(result.Commands, "# workspace groups skipped: this backend has none")
			groups.restoreLoose(looseGroupsWarning("this backend has no workspace groups", groupCount), result)
			return groups
		}
		groups.formatter = formatter
	} else {
		manager, hasGroups := r.Client.(client.GroupManager)
		if !hasGroups {
			groups.restoreLoose(looseGroupsWarning("this backend has no workspace groups", groupCount), result)
			return groups
		}

		// Groups are per window, and "" asks for the caller's window, which
		// is where the restored workspaces appear.
		liveGroups, err := manager.ListGroups("")
		if err != nil {
			groups.restoreLoose(looseGroupsWarning(fmt.Sprintf("list workspace groups: %v", err), groupCount), result)
			return groups
		}
		groups.manager = manager
		groups.rememberLive(liveGroups)
	}

	groups.dropUnknownGroups(result)
	return groups
}

// countWorkspaceGroups returns how many distinct groups the workspaces name.
func countWorkspaceGroups(workspaces []model.Workspace) int {
	names := make(map[string]bool)
	for _, ws := range workspaces {
		if ws.Group != "" {
			names[ws.Group] = true
		}
	}
	return len(names)
}

// looseGroupsWarning words the single warning for a restore that could not
// recreate groups, with the reason first.
func looseGroupsWarning(reason string, groupCount int) string {
	noun := "groups"
	if groupCount == 1 {
		noun = "group"
	}
	return fmt.Sprintf("%s; %d %s restored as loose workspaces", reason, groupCount, noun)
}

// restoreLoose turns group restore off: every workspace is restored loose
// and the reason is reported once.
func (g *groupRestorer) restoreLoose(warning string, result *RestoreResult) {
	for index := range g.layout.Workspaces {
		g.layout.Workspaces[index].Group = ""
	}
	result.Warnings = append(result.Warnings, warning)
}

// dropUnknownGroups restores loose the workspaces whose group the layout does
// not define, since there is no name or state to create it from. That only
// happens with a hand-edited layout.
func (g *groupRestorer) dropUnknownGroups(result *RestoreResult) {
	for index := range g.layout.Workspaces {
		ws := &g.layout.Workspaces[index]
		if ws.Group == "" || g.layout.GroupNamed(ws.Group) != nil {
			continue
		}
		result.Warnings = append(result.Warnings,
			fmt.Sprintf("workspace %q names group %q, which the layout does not define; restored loose", ws.Title, ws.Group))
		ws.Group = ""
	}
}

// rememberLive indexes the caller window's groups by name and by member. When
// two live groups share a name, the first one in the sidebar is the one
// restored members join.
func (g *groupRestorer) rememberLive(liveGroups []client.WorkspaceGroup) {
	for index := range liveGroups {
		group := &liveGroups[index]
		if _, seen := g.live[group.Name]; !seen {
			g.live[group.Name] = group
		}
		for _, member := range group.MemberRefs {
			g.liveGroupNames[member] = group.Name
		}
		if group.AnchorRef != "" {
			g.liveAnchors[group.AnchorRef] = true
		}
	}
}

// liveKey is the restoreKey of a live workspace: its group, or "" when loose
// (always "" with groups off), and its title. A live anchor still titled
// "Group N" counts under its group's name, the title the layout gives it;
// otherwise add mode would not see it and would create a second anchor. It
// also remembers the title for nameLiveAnchor.
func (g *groupRestorer) liveKey(ws client.WorkspaceInfo) restoreKey {
	g.liveTitles[ws.Ref] = ws.Title

	groupName := g.liveGroupNames[ws.Ref]
	title := ws.Title
	if g.liveAnchors[ws.Ref] {
		title = model.AnchorTitle(ws.Title, groupName)
	}

	return restoreKey{group: groupName, title: title}
}

// forgetClosed keeps the live groups in step with a workspace replace mode
// just closed. cmux removes a group when its last member closes, and joining
// that dead ref later would fail every member.
func (g *groupRestorer) forgetClosed(workspaceRef string) {
	name := g.liveGroupNames[workspaceRef]
	delete(g.liveGroupNames, workspaceRef)

	group := g.live[name]
	if group == nil {
		return
	}

	group.MemberRefs = slices.DeleteFunc(group.MemberRefs, func(member string) bool {
		return member == workspaceRef
	})
	if len(group.MemberRefs) == 0 {
		delete(g.live, name)
		return
	}

	// cmux hands the group to the next member when its anchor closes, and
	// nameLiveAnchor must look at that one, not at a workspace that is gone.
	if group.AnchorRef == workspaceRef {
		group.AnchorRef = group.MemberRefs[0]
		g.liveAnchors[group.AnchorRef] = true
	}
}

// refFor returns the ref of the group the workspace should be created in, or
// "" when it is loose or its group does not exist yet (then this workspace
// will create it). A live group with the same name is joined here, which also
// signs it up for applyState and names its anchor after it.
func (g *groupRestorer) refFor(ws model.Workspace, result *RestoreResult) string {
	if ws.Group == "" || g.failed[ws.Group] {
		return ""
	}
	if groupRef, taken := g.refs[ws.Group]; taken {
		return groupRef
	}

	live := g.live[ws.Group]
	if live == nil {
		return ""
	}
	g.refs[ws.Group] = live.Ref
	g.current[ws.Group] = *live
	g.nameLiveAnchor(live, result)

	return live.Ref
}

// nameLiveAnchor renames the anchor of a live group being joined to the
// group name while it still has cmux's "Group N" placeholder, so the group
// reads the same as one restore creates. An anchor the user named keeps its
// title, and one whose title was never listed is left alone rather than
// renamed blind.
func (g *groupRestorer) nameLiveAnchor(live *client.WorkspaceGroup, result *RestoreResult) {
	title, listed := g.liveTitles[live.AnchorRef]
	if !listed {
		return
	}

	if model.AnchorTitle(title, live.Name) == title {
		return
	}

	if err := g.backend.RenameWorkspace(live.AnchorRef, live.Name); err != nil {
		result.Errors = append(result.Errors, fmt.Sprintf("group %q: rename anchor %s: %v", live.Name, live.AnchorRef, err))
		return
	}
	g.liveTitles[live.AnchorRef] = live.Name
}

// anchorCreated makes a freshly restored workspace the anchor of its new
// group. Older cmux releases add an anchor of their own on create, so the
// group is handed to ours with set-anchor and the extra one is closed;
// closing it leaves the group intact. Newer releases anchor the group on
// our workspace from the start, and then there is nothing to close.
func (g *groupRestorer) anchorCreated(ws model.Workspace, workspaceRef string, result *RestoreResult) {
	if ws.Group == "" || g.failed[ws.Group] {
		return
	}
	if _, taken := g.refs[ws.Group]; taken {
		return
	}

	if g.dryRun {
		groupRef := g.dryRunGroupRef(ws.Group)
		result.Commands = append(result.Commands,
			g.formatter.FmtCreateGroup(ws.Group, workspaceRef),
			g.formatter.FmtSetGroupAnchor(groupRef, workspaceRef),
			"# close the extra anchor workspace cmux adds to a new group")
		g.refs[ws.Group] = groupRef
		g.current[ws.Group] = client.WorkspaceGroup{Ref: groupRef, Name: ws.Group}
		return
	}

	created, err := g.manager.CreateGroup(ws.Group, []string{workspaceRef})
	if err != nil {
		result.Errors = append(result.Errors, fmt.Sprintf("group %q: create: %v", ws.Group, err))
		g.failed[ws.Group] = true
		return
	}
	g.refs[ws.Group] = created.Ref
	g.current[ws.Group] = created

	if err := g.manager.SetGroupAnchor(created.Ref, workspaceRef); err != nil {
		result.Errors = append(result.Errors, fmt.Sprintf("group %q: set anchor: %v", ws.Group, err))
	}

	// Close the extra anchor even when set-anchor failed: cmux promotes the
	// next member, which is ours, so the group still ends up anchored on it.
	if created.AnchorRef == "" || created.AnchorRef == workspaceRef {
		return
	}
	if err := g.backend.CloseWorkspace(created.AnchorRef); err != nil {
		result.Errors = append(result.Errors, fmt.Sprintf("group %q: close extra anchor %s: %v", ws.Group, created.AnchorRef, err))
	}
	time.Sleep(DelayAfterClose)
}

// dryRunGroupRef is the placeholder ref a dry run prints for a group, built
// from its position in the layout like "workspace:new_N" for workspaces.
func (g *groupRestorer) dryRunGroupRef(name string) string {
	position := slices.IndexFunc(g.layout.Groups, func(group model.Group) bool {
		return group.Name == name
	})
	return fmt.Sprintf("workspace_group:new_%d", position)
}

// applyState makes every group this restore created or joined match the
// layout: collapsed or expanded, pinned or unpinned, color and icon. Only
// what differs from the group's current state is sent, because pinning twice
// would move the group again. A group created here starts expanded and
// unpinned, so only a joined live group can need expand or unpin. Pins go
// last and in reverse layout order, because each pin moves its group to the
// top of the sidebar; the first group pinned ends up lowest.
func (g *groupRestorer) applyState(result *RestoreResult) {
	var steps []groupStep
	var pins []groupStep

	for _, want := range g.layout.Groups {
		groupRef, taken := g.refs[want.Name]
		if !taken {
			continue
		}
		have := g.current[want.Name]

		if want.Collapsed && !have.Collapsed {
			steps = append(steps, groupStep{action: "collapse", groupName: want.Name, groupRef: groupRef})
		}
		if !want.Collapsed && have.Collapsed {
			steps = append(steps, groupStep{action: "expand", groupName: want.Name, groupRef: groupRef})
		}
		if !want.Pinned && have.Pinned {
			steps = append(steps, groupStep{action: "unpin", groupName: want.Name, groupRef: groupRef})
		}
		if want.Color != "" && want.Color != have.Color {
			steps = append(steps, groupStep{action: "set color", groupName: want.Name, groupRef: groupRef, value: want.Color})
		}
		if want.Icon != "" && want.Icon != have.Icon {
			steps = append(steps, groupStep{action: "set icon", groupName: want.Name, groupRef: groupRef, value: want.Icon})
		}
		if want.Pinned && !have.Pinned {
			pins = append(pins, groupStep{action: "pin", groupName: want.Name, groupRef: groupRef})
		}
	}

	slices.Reverse(pins)
	steps = append(steps, pins...)

	if len(steps) > 0 && g.dryRun {
		result.Commands = append(result.Commands, "", "# Workspace groups")
	}
	for _, step := range steps {
		g.run(step, result)
	}
}

// run issues one state command, or prints it in a dry run. A failure is an
// error of that group only; the workspaces are already restored.
func (g *groupRestorer) run(step groupStep, result *RestoreResult) {
	if g.dryRun {
		var command string
		switch step.action {
		case "collapse":
			command = g.formatter.FmtCollapseGroup(step.groupRef)
		case "expand":
			command = g.formatter.FmtExpandGroup(step.groupRef)
		case "unpin":
			command = g.formatter.FmtUnpinGroup(step.groupRef)
		case "set color":
			command = g.formatter.FmtSetGroupColor(step.groupRef, step.value)
		case "set icon":
			command = g.formatter.FmtSetGroupIcon(step.groupRef, step.value)
		case "pin":
			command = g.formatter.FmtPinGroup(step.groupRef)
		}
		result.Commands = append(result.Commands, command)
		return
	}

	var err error
	switch step.action {
	case "collapse":
		err = g.manager.CollapseGroup(step.groupRef)
	case "expand":
		err = g.manager.ExpandGroup(step.groupRef)
	case "unpin":
		err = g.manager.UnpinGroup(step.groupRef)
	case "set color":
		err = g.manager.SetGroupColor(step.groupRef, step.value)
	case "set icon":
		err = g.manager.SetGroupIcon(step.groupRef, step.value)
	case "pin":
		err = g.manager.PinGroup(step.groupRef)
	}
	if err != nil {
		result.Errors = append(result.Errors, fmt.Sprintf("group %q: %s: %v", step.groupName, step.action, err))
	}
}

// restoreWorkspace creates one loose workspace with its panes, commands,
// title and pin. Ensure and the tests use it; Restore goes through
// restoreWorkspaceInGroup to place members in their sidebar group.
func (r *Restorer) restoreWorkspace(ws model.Workspace, dryRun bool, result *RestoreResult) (string, error) {
	return r.restoreWorkspaceInGroup(ws, "", dryRun, result)
}

// restoreWorkspaceInGroup is restoreWorkspace with a target group. A
// non-empty groupRef creates the workspace straight inside that group, at its
// end, on both creation paths; creating the group is the caller's business.
func (r *Restorer) restoreWorkspaceInGroup(ws model.Workspace, groupRef string, dryRun bool, result *RestoreResult) (string, error) {
	if dryRun {
		return r.dryRunWorkspace(ws, groupRef, result)
	}

	createOpts := client.NewWorkspaceOpts{CWD: expandHome(ws.CWD), Group: groupRef}

	// 1. Create workspace — atomically with the full split tree when the
	// backend supports it (cmux `--layout`): per-surface cwds, names, urls,
	// and focus land natively, with exact ratios and no typed `cd` per pane.
	if lc, ok := r.Client.(client.LayoutWorkspaceCreator); ok {
		if layoutJSON, visualIdx, buildable := buildCmuxLayout(ws); buildable {
			lref, lerr := lc.NewWorkspaceLayout(createOpts, layoutJSON)
			if lerr == nil {
				time.Sleep(DelayAfterCreate)
				if err := r.Client.SelectWorkspace(lref); err != nil {
					result.Errors = append(result.Errors, fmt.Sprintf("select workspace: %v", err))
				}
				time.Sleep(DelayAfterSelect)
				r.typeCommands(ws, lref, visualIdx, result)
				// Same tail as the sequential path: deferred rename (the
				// shell prompt overwrites early titles) and pinning. Focus
				// is already native via the layout's focus flag.
				time.Sleep(DelayBeforeRename)
				if err := r.Client.RenameWorkspace(lref, ws.Title); err != nil {
					result.Errors = append(result.Errors, fmt.Sprintf("rename %q: %v", ws.Title, err))
				}
				if ws.Pinned {
					if err := r.Client.PinWorkspace(lref); err != nil {
						result.Errors = append(result.Errors, fmt.Sprintf("pin %q: %v", ws.Title, err))
					}
				}
				return lref, nil
			}
			// Layout creation failed (older cmux without --layout, or an
			// unrepresentable edge) — fall through to the sequential path.
		}
	}

	ref, err := r.Client.NewWorkspace(createOpts)
	if err != nil {
		return "", fmt.Errorf("new-workspace: %w", err)
	}

	// Small delay after creation.
	time.Sleep(DelayAfterCreate)

	// 2. Select workspace to ensure splits target the correct one.
	// Rename is deferred to after all workspaces are created (shell prompt overwrites title).
	if err := r.Client.SelectWorkspace(ref); err != nil {
		result.Errors = append(result.Errors, fmt.Sprintf("select workspace: %v", err))
	}
	time.Sleep(DelayAfterSelect)

	// 3. Create additional panes (splits) and send commands.
	// Resolve which earlier pane each split targets so splits can be
	// addressed at an EXPLICIT surface ref: splitting "the focused pane"
	// found via live indexes drifts on Ghostty, which re-indexes terminals
	// when splits are inserted (panes then land in the wrong corner).
	splitTargets, _, targetsResolved := resolveSplitTargets(ws)
	paneRefs := make([]string, len(ws.Panes))
	if fr, ok := r.Client.(client.FirstSurfaceResolver); ok {
		paneRefs[0] = fr.FirstSurfaceRef(ref)
	}
	lastPane := len(ws.Panes) - 1
	for i, pane := range ws.Panes {
		if i == 0 {
			// First pane is the default one created with the workspace.
			// Its readiness is asked for its own surface when the backend can
			// name it: the workspace-level check calls the shell ready as
			// soon as the sidebar shows a cwd, which cmux does before the
			// shell exists, and a command typed then is lost.
			if pane.Type == "browser" && pane.URL != "" {
				// The workspace always starts with a terminal pane;
				// open the URL via the shell as a fallback.
				if err := waitForShellReady(r.Client, ref, paneRefs[0]); err != nil {
					result.Errors = append(result.Errors, fmt.Sprintf("  pane %d shell not ready: %v", i, err))
				} else if err := r.Client.Send(ref, "", noHistoryCmd(fmt.Sprintf("open %q", pane.URL))); err != nil {
					result.Errors = append(result.Errors, fmt.Sprintf("  pane %d open url: %v", i, err))
				}
			} else {
				// The first pane already starts at the workspace CWD, so it
				// only needs a cd when its own cwd differs (GitHub #8).
				cd := pane.CWD
				if cd != "" && expandHome(cd) == expandHome(ws.CWD) {
					cd = ""
				}
				if pane.Command != "" || cd != "" {
					if err := waitForShellReady(r.Client, ref, paneRefs[0]); err != nil {
						result.Errors = append(result.Errors, fmt.Sprintf("  pane %d shell not ready: %v", i, err))
					} else if err := r.Client.Send(ref, "", noHistoryCmd(cwdCommand(cd, r.applyAutoAccept(pane.Command)))); err != nil {
						result.Errors = append(result.Errors, fmt.Sprintf("  pane %d send command: %v", i, err))
					}
				}
			}
			// Name the first surface if the Blueprint labeled it (#7).
			r.applyName(ref, "", pane.Name)
			// Create extra surfaces (tabs) in this pane.
			if len(pane.Surfaces) > 0 {
				r.restoreSurfaces(pane, "pane:0", ref, result, 0, paneRefs[0])
			}
			// If more panes follow, let the command settle before creating splits.
			if i < lastPane {
				time.Sleep(DelayAfterSplit)
			}
			continue
		}

		// Explicit split target by creation-order ref when resolvable.
		splitRef := ""
		if targetsResolved && splitTargets[i] >= 0 && pane.Type != "browser" {
			splitRef = paneRefs[splitTargets[i]]
		}

		// Focus a specific pane before splitting — fallback for backends
		// that can't resolve refs, and for browser panes (NewPane splits
		// whatever is focused).
		if splitRef == "" && pane.FocusTarget >= 0 {
			targetRef := fmt.Sprintf("pane:%d", pane.FocusTarget)
			if err := r.Client.FocusPane(targetRef, ref); err != nil {
				result.Errors = append(result.Errors, fmt.Sprintf("  pane %d focus target: %v", i, err))
			}
			time.Sleep(DelayAfterSelect)
		}

		direction := pane.Split
		if direction == "" {
			direction = "right"
		}

		if pane.Type == "browser" {
			// Browser panes use NewPane instead of NewSplit.
			bref, err := r.Client.NewPane(client.NewPaneOpts{
				Type:         "browser",
				Direction:    direction,
				WorkspaceRef: ref,
				URL:          pane.URL,
				Profile:      pane.Profile,
			})
			if err != nil {
				result.Errors = append(result.Errors, fmt.Sprintf("  pane %d new-pane browser: %v", i, err))
				continue
			}
			paneRefs[i] = bref
			// NewPane (browser) may not transfer focus like NewSplit.
			// Focus the new pane so subsequent splits target it, not pane 0.
			// Uses pane:N format (workspace-local index) — CLIClient converts
			// to plain index for cmux, Ghostty handles it natively.
			if i < lastPane {
				paneRef := fmt.Sprintf("pane:%d", i)
				if err := r.Client.FocusPane(paneRef, ref); err != nil {
					result.Errors = append(result.Errors, fmt.Sprintf("  pane %d focus after browser: %v", i, err))
				}
				time.Sleep(DelayAfterSelect)
			}
			// Apply saved split ratio if available.
			if needsResize(pane.SplitRatio) {
				resizeAfterSplit(r, "", ref, direction, pane.SplitRatio)
			}
			// Browser panes don't have a shell — skip command sending.
		} else {
			surfaceRef, err := r.Client.NewSplit(direction, ref, splitRef)
			if err != nil {
				result.Errors = append(result.Errors, fmt.Sprintf("  pane %d split: %v", i, err))
				continue
			}
			paneRefs[i] = surfaceRef

			// Name the split's surface if the Blueprint labeled it (#7).
			r.applyName(ref, surfaceRef, pane.Name)

			// Apply saved split ratio if available.
			if needsResize(pane.SplitRatio) {
				resizeAfterSplit(r, surfaceRef, ref, direction, pane.SplitRatio)
			}

			// Splits do NOT inherit the workspace cwd — they spawn wherever
			// the backend decides. A split without its own cwd (layouts saved
			// before per-pane cwds were always recorded) gets the workspace
			// cwd instead of no cd at all (GitHub #8, 2026-07-11 audit).
			cd := pane.CWD
			if cd == "" {
				cd = ws.CWD
			}
			if pane.Command != "" || cd != "" {
				// Wait for the shell in the new pane to become interactive before sending.
				if err := waitForShellReady(r.Client, ref, surfaceRef); err != nil {
					result.Errors = append(result.Errors, fmt.Sprintf("  pane %d shell not ready: %v", i, err))
				} else if err := r.Client.Send(ref, surfaceRef, noHistoryCmd(cwdCommand(cd, r.applyAutoAccept(pane.Command)))); err != nil {
					result.Errors = append(result.Errors, fmt.Sprintf("  pane %d send command: %v", i, err))
				} else {
					r.verifyCWD(ref, surfaceRef, cd)
				}
			}
			// Create extra surfaces (tabs) in this pane.
			if len(pane.Surfaces) > 0 {
				paneRef := paneRefForSurface(r.Client, surfaceRef, ref)
				if paneRef != "" {
					r.restoreSurfaces(pane, paneRef, ref, result, i, surfaceRef)
				}
			}
		}
		// Let the command settle before creating the next split.
		// Without this, NewSplit can shift focus before the enter key
		// from the previous Send is fully processed.
		if i < lastPane {
			time.Sleep(DelayAfterSplit)
		}
	}

	// 4. Focus the right pane.
	for _, pane := range ws.Panes {
		if pane.Focus && pane.Index > 0 {
			paneRef := fmt.Sprintf("pane:%d", pane.Index)
			_ = r.Client.FocusPane(paneRef, ref)
			break
		}
	}

	// 5. Wait for shell to settle, then rename.
	// Shell prompt sets terminal title on startup; renaming too early gets overwritten.
	time.Sleep(DelayBeforeRename)
	if err := r.Client.RenameWorkspace(ref, ws.Title); err != nil {
		result.Errors = append(result.Errors, fmt.Sprintf("rename %q: %v", ws.Title, err))
	}

	// 6. Pin if requested.
	if ws.Pinned {
		if err := r.Client.PinWorkspace(ref); err != nil {
			result.Errors = append(result.Errors, fmt.Sprintf("pin %q: %v", ws.Title, err))
		}
	}

	return ref, nil
}

// needsResize returns true if a split ratio requires a resize after creation.
// Splits default to 50/50; ratios within ±2% of 0.5 are treated as equal.
func needsResize(ratio float64) bool {
	return ratio > 0 && (ratio < 0.48 || ratio > 0.52)
}

// resizeAfterSplit adjusts a newly created pane to match the saved split ratio.
// cmux resize-pane -D/-U/-L/-R grows the TARGET pane in that direction.
// To shrink the new pane (ratio < 0.5), we grow its SIBLING in the split direction.
// paneRef targets the sibling (pane 0 for the first split); pass "0" for the
// first split or the actual ref of the pane that was split.
func resizeAfterSplit(r *Restorer, paneRef, workspaceRef, direction string, ratio float64) {
	resizer, ok := r.Client.(client.PaneResizer)
	if !ok {
		return
	}

	// Delta: positive means new pane should be larger than 50%.
	delta := ratio - 0.5

	// Estimate cells from approximate workspace dimensions.
	const cellW, cellH = 9.0, 20.0

	var resizeDir string
	var amount int
	var targetPane string

	switch direction {
	case "right", "left":
		amount = int(1000 * absf(delta) / cellW)
		if delta < 0 {
			// New pane should be smaller → grow the sibling (pane 0) in split direction.
			targetPane = "pane:0"
			if direction == "right" {
				resizeDir = "R"
			} else {
				resizeDir = "L"
			}
		} else {
			// New pane should be bigger → grow it.
			targetPane = paneRef
			if direction == "right" {
				resizeDir = "R"
			} else {
				resizeDir = "L"
			}
		}
	case "down", "up":
		amount = int(800 * absf(delta) / cellH)
		if delta < 0 {
			// New pane should be smaller → grow the sibling (pane 0).
			targetPane = "pane:0"
			if direction == "down" {
				resizeDir = "D"
			} else {
				resizeDir = "U"
			}
		} else {
			// New pane should be bigger → grow it.
			targetPane = paneRef
			if direction == "down" {
				resizeDir = "D"
			} else {
				resizeDir = "U"
			}
		}
	}

	if amount == 0 {
		return
	}

	_ = resizer.ResizePane(client.ResizePaneOpts{
		PaneRef:      targetPane,
		WorkspaceRef: workspaceRef,
		Direction:    resizeDir,
		Amount:       amount,
	})
}

func absf(f float64) float64 {
	if f < 0 {
		return -f
	}
	return f
}

// dryRunHeading is the comment above a workspace's dry-run commands. An
// anchor named after its group is marked as the anchor, so the heading does
// not read like an ordinary workspace that happens to share the group name.
func dryRunHeading(ws model.Workspace) string {
	if ws.GroupAnchor && ws.Group != "" && ws.EffectiveTitle() == ws.Group {
		return ws.Group + " (anchor)"
	}

	return ws.Title
}

// dryRunWorkspace prints the commands restoreWorkspace would run. A member
// created inside an existing group prints the grouped new-workspace instead
// of the plain one, when the formatter knows how to.
func (r *Restorer) dryRunWorkspace(ws model.Workspace, groupRef string, result *RestoreResult) (string, error) {
	ref := fmt.Sprintf("workspace:new_%d", ws.Index)
	f := r.Client.DryRunFormatter()

	result.Commands = append(result.Commands, "")
	result.Commands = append(result.Commands, "# "+dryRunHeading(ws))

	groupFormatter, formatsGroups := f.(client.GroupDryRunFormatter)
	if groupRef != "" && formatsGroups {
		result.Commands = append(result.Commands, groupFormatter.FmtNewWorkspaceInGroup(ws.CWD, groupRef))
	} else {
		result.Commands = append(result.Commands, f.FmtNewWorkspace(ws.CWD))
	}
	result.Commands = append(result.Commands, f.FmtRenameWorkspace(ref, ws.Title))

	for i, pane := range ws.Panes {
		if i == 0 {
			if pane.Type == "browser" && pane.URL != "" {
				result.Commands = append(result.Commands, f.FmtSend(ref, fmt.Sprintf("open %q", pane.URL)))
			} else if pane.Command != "" || pane.CWD != "" {
				result.Commands = append(result.Commands, f.FmtSend(ref, cwdCommand(pane.CWD, r.applyAutoAccept(pane.Command))))
			}
			for _, surf := range pane.Surfaces {
				result.Commands = append(result.Commands, f.FmtNewSurface(fmt.Sprintf("pane:%d", i), ref))
				if surf.Command != "" || surf.CWD != "" {
					result.Commands = append(result.Commands, f.FmtSend(ref, cwdCommand(surf.CWD, r.applyAutoAccept(surf.Command))))
				}
			}
			continue
		}
		if pane.FocusTarget >= 0 {
			result.Commands = append(result.Commands,
				f.FmtFocusPane(fmt.Sprintf("pane:%d", pane.FocusTarget), ref))
		}
		direction := pane.Split
		if direction == "" {
			direction = "right"
		}
		if pane.Type == "browser" {
			result.Commands = append(result.Commands, f.FmtNewPane(pane.Type, direction, ref, pane.URL, pane.Profile))
		} else {
			result.Commands = append(result.Commands, f.FmtNewSplit(direction, ref))
			if pane.Command != "" || pane.CWD != "" {
				result.Commands = append(result.Commands, f.FmtSend(ref, cwdCommand(pane.CWD, r.applyAutoAccept(pane.Command))))
			}
			for _, surf := range pane.Surfaces {
				result.Commands = append(result.Commands, f.FmtNewSurface(fmt.Sprintf("pane:%d", i), ref))
				if surf.Command != "" || surf.CWD != "" {
					result.Commands = append(result.Commands, f.FmtSend(ref, cwdCommand(surf.CWD, r.applyAutoAccept(surf.Command))))
				}
			}
		}
	}

	return ref, nil
}
