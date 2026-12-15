package orchestrate

import (
	"time"

	"github.com/drolosoft/cmux-resurrect/internal/client"
)

var (
	// ShellReadyTimeout is the maximum time to wait for a shell to become interactive
	// on the heuristic (workspace-level CWD) path.
	ShellReadyTimeout = 10 * time.Second

	// SurfaceReadyTimeout is the maximum time to wait for per-surface readiness on
	// backends that report it reliably (cmux via debug.terminals). Slow shell
	// startups (mail check, plugin managers) routinely exceed 10s; typing into a
	// shell before its prompt is up loses the input, so waiting longer is strictly
	// better than sending blind.
	SurfaceReadyTimeout = 30 * time.Second

	// SurfaceTTYGrace is how long a surface that cmux has already drawn may go
	// without reporting its tty before it counts as ready anyway. The tty
	// follows the draw by about a second (1.0 to 1.2s measured on cmux 0.65.2),
	// but some setups never report it for a plain shell, and every surface
	// then waited the whole SurfaceReadyTimeout (GitHub #13). Five seconds
	// leaves a slow machine room and still ends that wait early.
	SurfaceTTYGrace = 5 * time.Second

	// ShellReadyPoll is the interval between readiness checks (phase 1: CWD detection).
	ShellReadyPoll = 150 * time.Millisecond

	// CWDResendGrace is how long verifyCWD lets a sent `cd` take effect (and
	// its cwd report refresh) before re-sending it. Ghostty's cwd report can
	// lag the prompt by noticeably more than one poll interval — re-sending on
	// the first stale reading typed a visible duplicate `cd` in every pane.
	CWDResendGrace = 1500 * time.Millisecond

	// StableCheckInterval is the poll rate during the stability phase.
	StableCheckInterval = 200 * time.Millisecond

	// StableRequiredCount is the number of consecutive identical reads to declare stable.
	StableRequiredCount = 3

	// StableMaxWait is the maximum time to spend in the stability phase.
	StableMaxWait = 3 * time.Second
)

// ttyGrace follows one surface across polls and ends the wait for its tty
// after SurfaceTTYGrace. The zero value is ready to use.
type ttyGrace struct {
	// pendingSince is when the surface was first seen drawn without its tty.
	// It is zero while the surface is not in that state.
	pendingSince time.Time
}

// ready reports whether the surface can be typed into at the given moment:
// either the backend says so, or the surface has been drawn for
// SurfaceTTYGrace and the tty it was waiting for never came. A nil state (the
// surface is not listed yet) is not ready and leaves the count as it was.
func (g *ttyGrace) ready(state *client.SurfaceState, now time.Time) bool {
	if state == nil {
		return false
	}

	if state.Ready {
		return true
	}

	// Not drawn yet: there is no shell to type into, so no grace period runs.
	if !state.TTYPending {
		g.pendingSince = time.Time{}
		return false
	}

	if g.pendingSince.IsZero() {
		g.pendingSince = now
	}

	return now.Sub(g.pendingSince) >= SurfaceTTYGrace
}

// waitForShellReady polls the backend until the shell in the target pane
// has initialized and stabilized.
//
// Phase 1: Poll SidebarState until CWD is non-empty (shell process exists).
// Phase 2: Poll until N consecutive reads return the same CWD (shell stable).
//
// This approach sends NO text to the terminal — no probe commands, no
// temp files, no shell history pollution, no visible artifacts.
func waitForShellReady(c client.Backend, workspaceRef, surfaceRef string) error {
	deadline := time.Now().Add(ShellReadyTimeout)

	// Preferred path: deterministic per-surface readiness. The workspace-level
	// heuristic below can't see a brand-new split's shell (sidebar-state is
	// workspace-scoped and reflects pane 0), so it returns "ready" too early and
	// the follow-up cd/command is typed into a PTY that isn't draining input yet
	// (GitHub #8). When the backend can report the specific surface's readiness
	// (cmux via debug.terminals), gate on that instead.
	if ss, ok := c.(client.SurfaceStater); ok && surfaceRef != "" {
		deadline = time.Now().Add(SurfaceReadyTimeout)

		// A drawn surface gets a short grace period to report its tty, so a
		// cmux that never reports it does not cost the whole timeout.
		var grace ttyGrace
		for time.Now().Before(deadline) {
			if st, err := ss.SurfaceState(workspaceRef, surfaceRef); err == nil && grace.ready(st, time.Now()) {
				return nil
			}
			time.Sleep(ShellReadyPoll)
		}
		// Timed out waiting for the surface; fall through is pointless (the
		// heuristic watches the wrong surface). Best-effort return — the
		// caller's cwd verify/retry is the real safety net.
		return nil
	}

	// Fallback (Ghostty, or no surface ref): workspace-level CWD heuristic.
	// Phase 1: Wait for CWD to appear.
	var lastCWD string
	for time.Now().Before(deadline) {
		sidebar, err := c.SidebarState(workspaceRef)
		if err == nil && sidebar != nil && sidebar.CWD != "" {
			lastCWD = sidebar.CWD
			break
		}
		time.Sleep(ShellReadyPoll)
	}

	if lastCWD == "" {
		// CWD never appeared. On backends whose CWD reporting can be
		// permanently unavailable (Ghostty when the shell doesn't emit
		// OSC 7), that is not evidence the shell isn't ready — after the
		// full timeout it almost certainly is. Return best-effort so the
		// caller still sends its cd/command instead of skipping it.
		return nil
	}

	// Phase 2: Wait for stability — N consecutive identical reads.
	stableDeadline := time.Now().Add(StableMaxWait)
	consecutiveStable := 1

	for time.Now().Before(stableDeadline) && time.Now().Before(deadline) {
		time.Sleep(StableCheckInterval)

		sidebar, err := c.SidebarState(workspaceRef)
		if err != nil || sidebar == nil {
			consecutiveStable = 0
			continue
		}

		if sidebar.CWD == lastCWD {
			consecutiveStable++
		} else {
			lastCWD = sidebar.CWD
			consecutiveStable = 1
		}

		if consecutiveStable >= StableRequiredCount {
			return nil
		}
	}

	// Stability phase timed out — shell is ready (CWD appeared) but may
	// still be changing. This is acceptable; we don't error on instability.
	return nil
}

// noHistoryCmd prefixes a command with a space so shells with
// HIST_IGNORE_SPACE (zsh default, bash with HISTCONTROL=ignorespace)
// don't record it in history. The trailing \\n triggers Enter.
func noHistoryCmd(cmd string) string {
	return " " + cmd + "\\n"
}
