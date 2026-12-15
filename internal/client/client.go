package client

import "fmt"

// Backend abstracts interaction with a terminal multiplexer/emulator.
// Implementations exist for cmux (CLIClient) and Ghostty (planned).
type Backend interface {
	// Ping checks if the backend is running and reachable.
	Ping() error

	// Tree returns the full workspace/pane hierarchy.
	Tree() (*TreeResponse, error)

	// SidebarState returns metadata (CWD, git info) for a workspace.
	SidebarState(workspaceRef string) (*SidebarState, error)

	// ListWorkspaces returns all workspaces with their refs and titles.
	ListWorkspaces() ([]WorkspaceInfo, error)

	// NewWorkspace creates a new workspace, returning its ref.
	NewWorkspace(opts NewWorkspaceOpts) (string, error)

	// RenameWorkspace renames a workspace.
	RenameWorkspace(ref, title string) error

	// SelectWorkspace makes a workspace the active/visible one.
	SelectWorkspace(ref string) error

	// NewSplit creates a new split pane in a workspace, returning the new surface ref.
	// If surfaceRef is non-empty, the split targets that specific surface instead of
	// the currently focused one.
	NewSplit(direction, workspaceRef, surfaceRef string) (string, error)

	// NewPane creates a new pane in a workspace, supporting type (terminal/browser) and URL.
	// Returns the new surface ref.
	NewPane(opts NewPaneOpts) (string, error)

	// NewSurface creates an additional surface (tab) in an existing pane.
	// Returns the new surface ref. cmux-only; Ghostty returns ErrNotSupported.
	NewSurface(paneRef, workspaceRef string) (string, error)

	// FocusPane focuses a specific pane in a workspace.
	FocusPane(paneRef, workspaceRef string) error

	// Send sends text to a surface in a workspace.
	Send(workspaceRef, surfaceRef, text string) error

	// PinWorkspace pins a workspace in the sidebar.
	PinWorkspace(ref string) error

	// UnpinWorkspace unpins a workspace in the sidebar.
	UnpinWorkspace(ref string) error

	// CloseWorkspace closes a workspace.
	CloseWorkspace(ref string) error

	// DryRunFormatter returns a formatter for generating dry-run command output.
	DryRunFormatter() DryRunFormatter
}

// ErrNotSupported is returned by backends that don't support an optional operation.
var ErrNotSupported = fmt.Errorf("operation not supported by this backend")

// validateSplitDirection enforces a strict allowlist on split directions before
// they reach a shell/AppleScript boundary. An empty direction defaults to "right".
// This prevents injection via attacker-controlled `split` values in saved layouts
// (the Ghostty backend interpolates the direction directly into an AppleScript
// statement). Returns the normalized direction or an error for anything else.
func validateSplitDirection(direction string) (string, error) {
	if direction == "" {
		return "right", nil
	}
	switch direction {
	case "right", "left", "up", "down":
		return direction, nil
	default:
		return "", fmt.Errorf("invalid split direction %q (allowed: right, left, up, down)", direction)
	}
}

// PaneGeometryProvider is optionally implemented by backends that expose
// pane pixel geometry. Used during save to infer split directions and ratios.
// Backends that don't support this are detected via type assertion; save
// falls back to default split directions.
type PaneGeometryProvider interface {
	PaneList(workspaceRef string) (*PaneListResponse, error)
}

// PaneResizer is optionally implemented by backends that support
// programmatic pane resizing. Used during restore to apply saved split ratios.
type PaneResizer interface {
	ResizePane(opts ResizePaneOpts) error
}

// SurfaceRenamer is optionally implemented by backends that can set the title of
// an individual surface/tab (not just the workspace). Used to apply optional
// per-pane names from a Blueprint (GitHub #7). Backends that don't implement it
// are detected via type assertion and the name is silently skipped.
type SurfaceRenamer interface {
	RenameSurface(workspaceRef, surfaceRef, title string) error
}

// GroupManager is optionally implemented by backends with sidebar workspace
// groups (cmux ≥0.64). Save and restore detect it via type assertion; Ghostty
// has no groups, so its workspaces are saved and restored loose.
type GroupManager interface {
	// ListGroups returns the groups of one window; windowRef "" means the
	// caller's window, because cmux scopes groups per window.
	ListGroups(windowRef string) ([]WorkspaceGroup, error)

	// CreateGroup runs `workspace-group create --name N --from a,b`. cmux
	// ALWAYS creates a brand-new anchor workspace for the group (verified
	// live), even when fromRefs is not empty; the returned group reports that
	// new workspace in AnchorRef.
	CreateGroup(name string, fromRefs []string) (WorkspaceGroup, error)

	// SetGroupAnchor makes workspaceRef the group's anchor and moves it to
	// the top of the group.
	SetGroupAnchor(groupRef, workspaceRef string) error

	// AddToGroup moves an existing workspace into the group, at its end.
	AddToGroup(groupRef, workspaceRef string) error

	// RenameGroup changes the group name; the anchor keeps its own title.
	RenameGroup(groupRef, name string) error

	// CollapseGroup folds the group in the sidebar.
	CollapseGroup(groupRef string) error

	// PinGroup pins the group, which moves the whole group to the top of the
	// sidebar. The pinned flag of its workspaces does not change.
	PinGroup(groupRef string) error

	// ExpandGroup unfolds a collapsed group in the sidebar.
	ExpandGroup(groupRef string) error

	// UnpinGroup unpins the group, letting it leave the top of the sidebar.
	UnpinGroup(groupRef string) error

	// SetGroupColor sets the group color from a "#RRGGBB" value.
	SetGroupColor(groupRef, hex string) error

	// SetGroupIcon sets the group icon from an SF Symbol name.
	SetGroupIcon(groupRef, symbol string) error
}

// SurfaceState is the live state of a single surface.
type SurfaceState struct {
	Ref   string // surface ref, e.g. "surface:9"
	CWD   string // live working directory of the surface's shell
	Ready bool   // true once the surface's shell is interactive

	// TTYPending is true when cmux has drawn the surface and reports ttys for
	// other terminals, but not for this one yet. Ready stays false meanwhile.
	// On most machines the tty comes about a second later, on some it never
	// does (GitHub #13), so the caller decides how long it is worth waiting.
	TTYPending bool
}

// LayoutWorkspaceCreator is optionally implemented by backends that can
// create a whole workspace atomically from a split-tree layout JSON (cmux's
// `workspace create --layout`). Atomic creation carries per-surface cwd,
// name, url, and focus — no typed `cd` per pane, no readiness races, exact
// split ratios. Backends without it (Ghostty) use the sequential path.
type LayoutWorkspaceCreator interface {
	NewWorkspaceLayout(opts NewWorkspaceOpts, layoutJSON string) (string, error)
}

// FirstSurfaceResolver is optionally implemented by backends that can resolve
// the ref of a workspace's initial surface right after creation. Restore uses
// it to address later splits at an EXPLICIT target ref instead of relying on
// focus + live indexes, which drift on Ghostty (terminals re-index when splits
// are inserted). Returns "" when the ref can't be resolved.
type FirstSurfaceResolver interface {
	FirstSurfaceRef(workspaceRef string) string
}

// MultiWindowTreeProvider is optionally implemented by backends whose normal
// Tree() is scoped to one window. cmux's `tree --json` returns the FOCUSED
// window, not the caller's — so `crex save` run in a background window used to
// store the frontmost window's workspaces, a different session from the one the
// user was looking at. Save and export use this to see every window and then
// pick the caller's; every other call keeps the cheaper scoped tree.
type MultiWindowTreeProvider interface {
	TreeAllWindows() (*TreeResponse, error)
}

// SurfaceFocuser is optionally implemented by backends that can select an
// individual surface (tab) within a pane. Restore needs it because cmux spawns
// a tab's shell only when that tab is first RENDERED: text sent to a tab
// nobody has looked at is accepted and then silently discarded, so a tab's
// command has to be preceded by focusing it (GitHub #8). Backends without
// sub-tabs don't implement it and are detected via type assertion.
type SurfaceFocuser interface {
	FocusSurface(workspaceRef, surfaceRef string) error
}

// SurfaceStater is optionally implemented by backends that can report live
// per-surface state. Used during restore to gate on the real readiness/cwd of
// the specific pane being created (not a workspace-level heuristic), which makes
// per-pane CWD restore reliable (GitHub #8). cmux implements it via
// `cmux rpc debug.terminals`; backends that don't are detected via type
// assertion and restore falls back to the heuristic readiness path.
type SurfaceStater interface {
	// SurfaceState reports a surface's live state. workspaceRef scopes the
	// lookup on backends whose surface refs are workspace-local (Ghostty
	// "terminal:N of tab:M"); cmux refs are global and may ignore it.
	SurfaceState(workspaceRef, surfaceRef string) (*SurfaceState, error)
}
