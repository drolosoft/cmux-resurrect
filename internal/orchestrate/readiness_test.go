package orchestrate

import (
	"sync"
	"testing"
	"time"

	"github.com/drolosoft/cmux-resurrect/internal/client"
	"github.com/drolosoft/cmux-resurrect/internal/model"
)

// readinessMockClient returns configurable CWD values on successive calls.
type readinessMockClient struct {
	mu       sync.Mutex
	calls    int
	cwdSeq   []string // CWD to return on each SidebarState call
	fallback string
}

func (m *readinessMockClient) SidebarState(ref string) (*client.SidebarState, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.calls++
	idx := m.calls - 1
	if idx < len(m.cwdSeq) {
		cwd := m.cwdSeq[idx]
		if cwd == "" {
			return nil, nil
		}
		return &client.SidebarState{CWD: cwd}, nil
	}
	return &client.SidebarState{CWD: m.fallback}, nil
}

// Implement remaining Backend interface methods as no-ops:
func (m *readinessMockClient) Ping() error                                     { return nil }
func (m *readinessMockClient) Tree() (*client.TreeResponse, error)             { return nil, nil }
func (m *readinessMockClient) ListWorkspaces() ([]client.WorkspaceInfo, error) { return nil, nil }
func (m *readinessMockClient) NewWorkspace(opts client.NewWorkspaceOpts) (string, error) {
	return "", nil
}
func (m *readinessMockClient) RenameWorkspace(ref, title string) error           { return nil }
func (m *readinessMockClient) SelectWorkspace(ref string) error                  { return nil }
func (m *readinessMockClient) NewSplit(dir, ref, surfRef string) (string, error) { return "", nil }
func (m *readinessMockClient) NewPane(opts client.NewPaneOpts) (string, error)   { return "", nil }
func (m *readinessMockClient) NewSurface(paneRef, workspaceRef string) (string, error) {
	return "surface:mock", nil
}
func (m *readinessMockClient) FocusPane(pane, ws string) error         { return nil }
func (m *readinessMockClient) Send(ws, surf, text string) error        { return nil }
func (m *readinessMockClient) PinWorkspace(ref string) error           { return nil }
func (m *readinessMockClient) UnpinWorkspace(ref string) error         { return nil }
func (m *readinessMockClient) CloseWorkspace(ref string) error         { return nil }
func (m *readinessMockClient) DryRunFormatter() client.DryRunFormatter { return client.CmuxDryRun{} }

func TestWaitForShellReady_StabilizesQuickly(t *testing.T) {
	mc := &readinessMockClient{cwdSeq: []string{"/tmp"}, fallback: "/tmp"}
	start := time.Now()
	err := waitForShellReady(mc, "workspace:1", "")
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if elapsed > 2*time.Second {
		t.Errorf("took %v, expected under 2s for immediately stable shell", elapsed)
	}
}

func TestWaitForShellReady_WaitsForCWD(t *testing.T) {
	mc := &readinessMockClient{
		cwdSeq:   []string{"", "", "", "/tmp"},
		fallback: "/tmp",
	}
	err := waitForShellReady(mc, "workspace:1", "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestWaitForShellReady_ChangingCWDStillCompletes(t *testing.T) {
	mc := &readinessMockClient{
		cwdSeq:   []string{"/tmp/a", "/tmp/b", "/tmp/c", "/tmp/c"},
		fallback: "/tmp/c",
	}
	err := waitForShellReady(mc, "workspace:1", "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestWaitForShellReady_TimeoutOnNoCWD_BestEffort(t *testing.T) {
	// Backends whose CWD reporting never fills (Ghostty without OSC 7 shell
	// integration) would otherwise block every per-pane cd forever: the old
	// contract returned an error on timeout and the caller SKIPPED the cd.
	// New contract: after the full timeout the shell is almost certainly
	// interactive, so return nil (best effort) and let the cd be sent.
	mc := &readinessMockClient{cwdSeq: []string{}, fallback: ""}
	origTimeout := ShellReadyTimeout
	ShellReadyTimeout = 500 * time.Millisecond
	defer func() { ShellReadyTimeout = origTimeout }()

	start := time.Now()
	err := waitForShellReady(mc, "workspace:1", "")
	if err != nil {
		t.Fatalf("timeout must be best-effort (nil), got error: %v", err)
	}
	if elapsed := time.Since(start); elapsed < 400*time.Millisecond {
		t.Errorf("returned in %v — must still wait out the timeout before giving up", elapsed)
	}
}

// readyStateMock implements Backend + SurfaceStater with a scripted
// readiness/cwd timeline and records every Send.
type readyStateMock struct {
	readinessMockClient
	mu      sync.Mutex
	readyAt time.Time
	cwd     string // reported once a send has landed
	wantCWD string
	sends   []time.Time
	start   time.Time
}

func (m *readyStateMock) SurfaceState(_, ref string) (*client.SurfaceState, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	ready := time.Now().After(m.readyAt)
	return &client.SurfaceState{Ref: ref, CWD: m.cwd, Ready: ready}, nil
}

func (m *readyStateMock) Send(ws, surf, text string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sends = append(m.sends, time.Now())
	if time.Now().After(m.readyAt) {
		m.cwd = m.wantCWD // a send into a READY shell lands
	}
	return nil
}

func TestWaitForShellReady_WaitsPastHeuristicTimeoutForReadiness(t *testing.T) {
	// A slow shell (mail check, plugins) can take longer than the heuristic
	// timeout to become interactive. On backends with reliable per-surface
	// readiness (cmux), crex must keep waiting for Ready instead of giving
	// up at the heuristic timeout and typing into a dead shell.
	origHeur, origSurf := ShellReadyTimeout, SurfaceReadyTimeout
	ShellReadyTimeout = 100 * time.Millisecond
	SurfaceReadyTimeout = 2 * time.Second
	defer func() { ShellReadyTimeout, SurfaceReadyTimeout = origHeur, origSurf }()

	m := &readyStateMock{readyAt: time.Now().Add(400 * time.Millisecond)}
	start := time.Now()
	if err := waitForShellReady(m, "workspace:1", "surface:1"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if elapsed := time.Since(start); elapsed < 350*time.Millisecond {
		t.Errorf("returned after %v — gave up before the shell became ready (heuristic timeout leak)", elapsed)
	}
}

func TestVerifyCWD_NeverSendsIntoNotReadyShell(t *testing.T) {
	// Typing into a shell that isn't at its prompt is lost AND leaves
	// visible junk. verifyCWD must poll silently until Ready, then send.
	origVerify, origSurf, origGrace := CWDVerifyTimeout, SurfaceReadyTimeout, CWDResendGrace
	CWDVerifyTimeout = 500 * time.Millisecond
	SurfaceReadyTimeout = 2 * time.Second
	CWDResendGrace = 100 * time.Millisecond // scaled with the shrunk window
	defer func() { CWDVerifyTimeout, SurfaceReadyTimeout, CWDResendGrace = origVerify, origSurf, origGrace }()

	m := &readyStateMock{
		readyAt: time.Now().Add(300 * time.Millisecond),
		wantCWD: "/tmp/target",
		start:   time.Now(),
	}
	r := &Restorer{Client: m}
	r.verifyCWD("workspace:1", "surface:1", "/tmp/target")

	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.sends) == 0 {
		t.Fatal("verifyCWD never sent the cd")
	}
	for i, ts := range m.sends {
		if ts.Before(m.readyAt) {
			t.Errorf("send %d fired %v BEFORE the shell was ready", i, m.readyAt.Sub(ts))
		}
	}
	if m.cwd != "/tmp/target" {
		t.Errorf("cd never landed: cwd = %q", m.cwd)
	}
}

// lagStateMock simulates a shell whose FIRST cd already landed but whose cwd
// REPORT lags behind (Ghostty: the AppleScript-visible cwd/title refreshes
// noticeably after the prompt). Records re-sends.
type lagStateMock struct {
	readinessMockClient
	mu       sync.Mutex
	reportAt time.Time // when the (already-correct) cwd becomes visible
	wantCWD  string
	sends    int
}

func (m *lagStateMock) SurfaceState(_, ref string) (*client.SurfaceState, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	cwd := "/somewhere/stale"
	if time.Now().After(m.reportAt) {
		cwd = m.wantCWD
	}
	return &client.SurfaceState{Ref: ref, CWD: cwd, Ready: true}, nil
}

func (m *lagStateMock) Send(ws, surf, text string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sends++
	return nil
}

func TestVerifyCWD_NoDuplicateCdOnLaggingReport(t *testing.T) {
	// The cd landed; only the report is late. Re-sending on the first stale
	// reading typed a visible duplicate `cd` in every Ghostty pane
	// (2026-07-11, user report). verifyCWD must give the original cd a grace
	// period before concluding it was lost.
	origVerify, origSurf, origGrace := CWDVerifyTimeout, SurfaceReadyTimeout, CWDResendGrace
	CWDVerifyTimeout = 2 * time.Second
	SurfaceReadyTimeout = 3 * time.Second
	CWDResendGrace = 800 * time.Millisecond
	defer func() { CWDVerifyTimeout, SurfaceReadyTimeout, CWDResendGrace = origVerify, origSurf, origGrace }()

	m := &lagStateMock{reportAt: time.Now().Add(400 * time.Millisecond), wantCWD: "/tmp/target"}
	r := &Restorer{Client: m}
	r.verifyCWD("workspace:1", "surface:1", "/tmp/target")
	if m.sends != 0 {
		t.Errorf("verifyCWD re-sent the cd %d times while the report was merely lagging; want 0", m.sends)
	}
}

func TestVerifyCWD_ResendsArePacedByGrace(t *testing.T) {
	// When the cd genuinely never sticks, re-sends must be paced by the
	// grace interval — not fired on every 150ms poll.
	origVerify, origSurf, origGrace := CWDVerifyTimeout, SurfaceReadyTimeout, CWDResendGrace
	CWDVerifyTimeout = 1 * time.Second
	SurfaceReadyTimeout = 2 * time.Second
	CWDResendGrace = 400 * time.Millisecond
	defer func() { CWDVerifyTimeout, SurfaceReadyTimeout, CWDResendGrace = origVerify, origSurf, origGrace }()

	m := &lagStateMock{reportAt: time.Now().Add(time.Hour), wantCWD: "/tmp/never"}
	r := &Restorer{Client: m}
	r.verifyCWD("workspace:1", "surface:1", "/tmp/never")
	if m.sends == 0 || m.sends > 2 {
		t.Errorf("re-sends = %d, want 1-2 (paced by grace within the verify window)", m.sends)
	}
}

// firstPaneMock is a backend like cmux: the sidebar knows the workspace cwd
// before the first shell exists, and only the per-surface state says when
// that shell can take input. It records when each Send arrived.
type firstPaneMock struct {
	mockClient
	mu       sync.Mutex
	readyAt  time.Time
	asked    []string
	sendTime []time.Time
}

func (m *firstPaneMock) FirstSurfaceRef(string) string {
	return "surface:first"
}

func (m *firstPaneMock) SurfaceState(_, ref string) (*client.SurfaceState, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.asked = append(m.asked, ref)
	return &client.SurfaceState{Ref: ref, Ready: time.Now().After(m.readyAt)}, nil
}

func (m *firstPaneMock) Send(_, _, _ string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.sendTime = append(m.sendTime, time.Now())
	return nil
}

func TestRestore_FirstPaneWaitsForItsOwnShell(t *testing.T) {
	// The first pane used the workspace-level heuristic, which calls the
	// shell ready as soon as the sidebar shows a cwd. cmux shows it before
	// the shell exists, so the command was typed too early and lost while
	// restore still reported OK.
	originalHeuristic, originalSurface := ShellReadyTimeout, SurfaceReadyTimeout
	ShellReadyTimeout, SurfaceReadyTimeout = 100*time.Millisecond, 3*time.Second
	defer func() { ShellReadyTimeout, SurfaceReadyTimeout = originalHeuristic, originalSurface }()

	backend := &firstPaneMock{readyAt: time.Now().Add(600 * time.Millisecond)}
	restorer := &Restorer{Client: backend}
	workspace := model.Workspace{
		Title: "agent",
		CWD:   "/home/u/project",
		Panes: []model.Pane{
			{Type: "terminal", Focus: true, FocusTarget: -1, Command: "claude --resume abc"},
		},
	}

	if _, err := restorer.restoreWorkspace(workspace, false, &RestoreResult{}); err != nil {
		t.Fatalf("restoreWorkspace: %v", err)
	}

	backend.mu.Lock()
	defer backend.mu.Unlock()

	if len(backend.sendTime) == 0 {
		t.Fatal("the first pane never got its command")
	}
	for _, sent := range backend.sendTime {
		if sent.Before(backend.readyAt) {
			t.Errorf("command typed %v before the first shell was ready", backend.readyAt.Sub(sent))
		}
	}
	if len(backend.asked) == 0 || backend.asked[0] != "surface:first" {
		t.Errorf("readiness asked about %v, want the first surface", backend.asked)
	}
}

// ttylessMock is a surface that cmux has drawn but never reports a tty for,
// while other terminals have theirs (GitHub #13). Its shell is running, so a
// send lands. A surface with a zero drawnAt is drawn from the start.
type ttylessMock struct {
	readinessMockClient
	mu      sync.Mutex
	drawnAt time.Time
	cwd     string
	wantCWD string
	sends   []time.Time
}

func (m *ttylessMock) SurfaceState(_, ref string) (*client.SurfaceState, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	drawn := !time.Now().Before(m.drawnAt)
	return &client.SurfaceState{Ref: ref, CWD: m.cwd, Ready: false, TTYPending: drawn}, nil
}

func (m *ttylessMock) Send(_, _, _ string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.sends = append(m.sends, time.Now())
	m.cwd = m.wantCWD
	return nil
}

func TestWaitForShellReady_StopsWaitingForATTYThatNeverComes(t *testing.T) {
	// GitHub #13: with one tty-reporting terminal anywhere in cmux, a new
	// surface whose tty never arrived waited the whole SurfaceReadyTimeout
	// (30s each). A drawn surface only gets SurfaceTTYGrace to show its tty.
	originalSurface, originalGrace := SurfaceReadyTimeout, SurfaceTTYGrace
	SurfaceReadyTimeout, SurfaceTTYGrace = 3*time.Second, 300*time.Millisecond
	defer func() { SurfaceReadyTimeout, SurfaceTTYGrace = originalSurface, originalGrace }()

	surface := &ttylessMock{}
	started := time.Now()
	if err := waitForShellReady(surface, "workspace:1", "surface:1"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	elapsed := time.Since(started)
	if elapsed < 250*time.Millisecond {
		t.Errorf("returned after %v, before the tty had its grace period", elapsed)
	}
	if elapsed > 1500*time.Millisecond {
		t.Errorf("returned after %v, the wait for a tty that never comes must end at the grace period", elapsed)
	}
}

func TestWaitForShellReady_TTYGraceStartsWhenTheSurfaceIsDrawn(t *testing.T) {
	// The grace period is for a shell that exists. Before cmux draws the
	// surface there is no shell, and typing then loses the text, so that
	// time must not count towards the grace period.
	originalSurface, originalGrace := SurfaceReadyTimeout, SurfaceTTYGrace
	SurfaceReadyTimeout, SurfaceTTYGrace = 3*time.Second, 300*time.Millisecond
	defer func() { SurfaceReadyTimeout, SurfaceTTYGrace = originalSurface, originalGrace }()

	surface := &ttylessMock{drawnAt: time.Now().Add(500 * time.Millisecond)}
	started := time.Now()
	if err := waitForShellReady(surface, "workspace:1", "surface:1"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if elapsed := time.Since(started); elapsed < 750*time.Millisecond {
		t.Errorf("returned after %v, the grace period must start at the draw (500ms) and last 300ms", elapsed)
	}
}

func TestVerifyCWD_RetriesTheCdWhenTheTTYNeverComes(t *testing.T) {
	// Same setup as above, seen from verifyCWD: it only re-sends a lost cd
	// into a ready shell, so a surface that never looked ready kept the
	// wrong directory until the hard deadline.
	originalVerify, originalSurface := CWDVerifyTimeout, SurfaceReadyTimeout
	originalResend, originalGrace := CWDResendGrace, SurfaceTTYGrace
	CWDVerifyTimeout, SurfaceReadyTimeout = 500*time.Millisecond, 3*time.Second
	CWDResendGrace, SurfaceTTYGrace = 100*time.Millisecond, 300*time.Millisecond
	defer func() {
		CWDVerifyTimeout, SurfaceReadyTimeout = originalVerify, originalSurface
		CWDResendGrace, SurfaceTTYGrace = originalResend, originalGrace
	}()

	surface := &ttylessMock{wantCWD: "/tmp/target"}
	restorer := &Restorer{Client: surface}
	started := time.Now()
	restorer.verifyCWD("workspace:1", "surface:1", "/tmp/target")

	surface.mu.Lock()
	defer surface.mu.Unlock()

	if surface.cwd != "/tmp/target" {
		t.Fatalf("cd never landed: cwd = %q after %v", surface.cwd, time.Since(started))
	}
	if first := surface.sends[0].Sub(started); first < 250*time.Millisecond {
		t.Errorf("cd re-sent after %v, before the tty had its grace period", first)
	}
}
