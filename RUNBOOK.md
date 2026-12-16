# crex Runbook -- Manual Integration Tests

> **Atuin Desktop compatible** -- Open this file in [Atuin Desktop](https://atuin.sh/)
> to run code blocks step-by-step with the play button,
> or use it as a manual reference.

Test every command end-to-end against a running terminal backend (cmux or Ghostty). The commands are identical for both backends -- only the underlying driver differs.

## Version Compatibility

| cmux version | Status   | Notes                                                                                            |
|--------------|----------|--------------------------------------------------------------------------------------------------|
| 0.62.1       | Verified | Fixture `testdata/responses/sidebar-state-api.txt` matches live output shape.                    |
| 0.63.2       | Verified | Full test suite passes (8 packages, all areas green). Upgraded 2026-04-18.                       |
| 0.64.17      | Verified | `runtime_surface_ready` now flips at render, not shell-ready — crex additionally gates on the terminal's `tty` (2026-07-11). Legacy CLI forms print alias notices on stderr; crex separates streams and sets `CMUX_QUIET=1`. |

When bumping the local cmux install, run these spot checks:

```sh
# Confirm socket and parseable output shape
cmux ping
cmux sidebar-state --workspace workspace:1

# End-to-end save/restore against the new binary
crex save compat-check
crex restore compat-check --dry-run
```

Upstream 0.63.2 notes worth watching when you next upgrade:
- `tmux-compat split-window surface resolution` -- affects `NewSplit` ref detection (internal/client/cli.go).
- `session restore suppression on relaunch` -- parallel to our restore; verify `crex restore` after a fresh cmux relaunch is deterministic.
- `CLI commands briefly stealing focus` -- validate multi-workspace `save` still produces stable `focused_cwd`.
- `editable workspace descriptions` -- crex now captures this via `workspace.description` in the saved TOML (see `model.Workspace`).

## Prerequisites

```sh
# Build and install
make build && make install
```

```sh
# Create test directories
mkdir -p /tmp/crex-test/{alpha,beta,dev,monitor,disabled,one,two,three,four}
```

```sh
# Verify cmux is running
cmux ping
```

---

## Fixture Files

Three Workspace Blueprints in `testdata/workspaces/`:

| File | Projects | Templates | Tests |
|------|----------|-----------|-------|
| `minimal.md` | 2 single-pane | single | Basic import, pin |
| `splits.md` | 2 enabled + 1 disabled | dev, monitor | Splits, disabled skip |
| `full.md` | 3 enabled + 1 disabled | dev (3 panes), go, single | Multi-split, numbering |

---

## Test 0: `make audit` — live dual-backend gate (run FIRST)

One command runs lint, the unit suite, and the live E2E matrix against the real cmux **and** Ghostty apps (demo quad, aside save/re-save/restore with pixel-exact geometry, per-tab/per-split cwd round-trips via lsof, dead-`CMUX_*`-env detection). It builds crex from the working tree, adds `crex-audit-*` workspaces/tabs while it works, and cleans them up.

```sh
make audit            # both backends — fails if either is missing
make audit-cmux       # cmux matrix only
make audit-ghostty    # Ghostty matrix only
```

No release ships without `make audit` green. The manual tests below remain for the flows the harness doesn't cover (TUI visuals, templates, Alfred).

**TUI restore dialog (asserting E2E):** the browse→dialog→restore flow is driven by `scripts/tui-dialog-e2e.js`, which checks the workspace/tab is actually created in the backend — not just that the dialog renders. Run it per backend:

```sh
CREX_BACKEND=cmux ttyd -W -p 7683 ./bin/crex --layouts-dir <dir-with-one-layout> tui &
OUTDIR=/tmp/crex-tui node scripts/tui-dialog-e2e.js   # exit 0 = workspace created
```

## Test 1: import-from-md (minimal)

```sh
# Dry-run first
crex import-from-md --config /dev/null --workspace-file testdata/workspaces/minimal.md --dry-run

# Expected: CREATE 2 workspaces (test-alpha pinned, test-beta unpinned)
```

```sh
# Real import
crex import-from-md

# Verify
cmux list-workspaces
# Expected: test-alpha and test-beta appear with correct titles
```

**Check:**
- [ ] 2 workspaces created
- [ ] Titles show icons: `test-alpha`, `test-beta`
- [ ] test-alpha is pinned
- [ ] test-beta is NOT pinned
- [ ] CWDs are `/tmp/crex-test/alpha` and `/tmp/crex-test/beta`

**Cleanup:**
```sh
# Close test workspaces (note the refs from list-workspaces)
cmux close-workspace --workspace workspace:XX
cmux close-workspace --workspace workspace:YY
```

---

## Test 2: import-from-md with splits

```sh
crex import-from-md --config /dev/null --workspace-file testdata/workspaces/splits.md --dry-run

# Expected: CREATE 2 workspaces (test-disabled is [ ] so skipped)
#   test-dev: 2 panes (main + split right)
#   test-monitor: 2 panes (main + split right)
```

```sh
crex import-from-md
cmux list-workspaces
```

**Check:**
- [ ] 2 workspaces created (NOT 3 -- disabled is skipped)
- [ ] test-dev has 2 panes with split
- [ ] test-monitor has 2 panes with split
- [ ] Commands were sent (`echo "hello from split"`, etc.)

**Cleanup:** close test workspaces.

---

## Test 3: import-from-md with full (multi-split + numbering)

```sh
crex import-from-md --config /dev/null --workspace-file testdata/workspaces/full.md --dry-run
```

**Check:**
- [ ] 3 workspaces created (project-four disabled)
- [ ] project-one: 3 panes (main + right + down)
- [ ] project-two: 2 panes (main + right)
- [ ] project-three: 1 pane
- [ ] Titles include numbers: `1 project-one`, etc.

---

## Test 4: save

```sh
# First create some workspaces via import
crex import-from-md --config /dev/null --workspace-file testdata/workspaces/splits.md
```

```sh
# Save current layout
crex save runbook-test
```

```sh
# Verify
crex list
# Expected: runbook-test appears with workspace count and timestamp
```

**Check:**
- [ ] Layout saved without errors
- [ ] `crex list` shows it
- [ ] File exists in layouts dir

---

## Test 5: show

```sh
crex show runbook-test
# Expected: formatted display of workspaces, panes, CWDs
```

```sh
crex show runbook-test --raw
# Expected: raw TOML content
```

**Check:**
- [ ] Shows workspace names, CWDs, pane counts
- [ ] `--raw` shows valid TOML

---

## Test 6: edit

```sh
EDITOR=cat crex edit runbook-test
# Expected: prints TOML content (cat acts as editor)
```

**Check:**
- [ ] Opens the TOML file with $EDITOR

---

## Test 7: restore

```sh
# Dry-run first
crex restore runbook-test --dry-run
# Expected: lists cmux commands to recreate layout
```

```sh
# Close all test workspaces, then restore
crex restore runbook-test
cmux list-workspaces
# Expected: workspaces recreated with correct titles, splits, pins
```

**Check:**
- [ ] Dry-run shows expected commands
- [ ] Real restore creates correct workspaces
- [ ] Titles match
- [ ] Splits match
- [ ] Pinned state preserved

---

## Test 8: export-to-md

```sh
# With workspaces running, export to a temp file
crex export-to-md --workspace-file /tmp/crex-test/exported.md

cat /tmp/crex-test/exported.md
# Expected: valid Workspace Blueprint with current cmux state
```

**Check:**
- [ ] Workspace Blueprint created
- [ ] Workspaces section lists current workspaces
- [ ] Paths are correct

---

## Test 9: delete

```sh
crex list
```

```sh
crex delete runbook-test -f
```

```sh
crex list
# Expected: runbook-test no longer appears
```

**Check:**
- [ ] Layout removed from list
- [ ] File deleted from disk

---

## Test 10: workspace management

```sh
WF=/tmp/crex-test/workspace-test.md

# Start fresh
echo '## Projects
**Icon | Name | Template | Pin | Path**

## Templates

### single
- [x] main (focused)' > $WF

# Add workspaces
crex workspace add "web" ~/projects/web -i "W" -t dev --workspace-file $WF
crex workspace add "api" ~/projects/api -i "A" -t go --workspace-file $WF
crex workspace add "docs" ~/docs -i "D" -t single --disabled --workspace-file $WF
```

```sh
WF=/tmp/crex-test/workspace-test.md

# List enabled
crex workspace list --workspace-file $WF
# Expected: web, api (enabled)
```

```sh
WF=/tmp/crex-test/workspace-test.md

# List all
crex workspace list --all --workspace-file $WF
# Expected: web, api, docs (docs disabled)
```

```sh
WF=/tmp/crex-test/workspace-test.md

# Toggle
crex workspace toggle "docs" --workspace-file $WF
crex workspace list --workspace-file $WF
# Expected: web, api, docs (all enabled)
```

```sh
WF=/tmp/crex-test/workspace-test.md

# Remove
crex workspace remove "api" --workspace-file $WF
crex workspace list --all --workspace-file $WF
# Expected: web, docs
```

**Check:**
- [ ] `workspace add` creates entries in MD file
- [ ] `workspace list` shows only enabled
- [ ] `workspace list --all` shows all
- [ ] `workspace toggle` flips enabled state
- [ ] `workspace remove` deletes entry

---

## Test 11: watch

```sh
crex watch runbook-watch --interval 10s &
WATCH_PID=$!

# Wait 15 seconds
sleep 15

# Check autosave
crex list
# Expected: runbook-watch appears

kill $WATCH_PID
```

**Check:**
- [ ] Autosave file created
- [ ] Content-hash deduplication (no duplicate if layout unchanged)
- [ ] Closing two workspaces at once and waiting for the next save leaves a file in `layouts/history/runbook-watch/`
- [ ] `crex rescue runbook-watch` offers exactly those two, and restores them after `y`

---

## Test 12: version

```sh
crex version
# Expected: ASCII banner with version, commit, and build date
```

---

## Test 13: import idempotency

```sh
# Import once
crex import-from-md
```

```sh
# Import again -- should skip existing
crex import-from-md
# Expected: all SKIP (already exists)
```

**Check:**
- [ ] Second import shows SKIP for all workspaces
- [ ] No duplicates created

---

## Test 14: TUI E2E Visual Tests (post-release)

Run the full 27-case TUI visual regression suite after every release to catch rendering bugs that unit tests miss.

The runner builds crex, drives 27 test cases via Playwright, and captures a screenshot per step for review. See `docs/tui-testing.md` for the full test matrix.

**Runner:**
```sh
mkdir -p /tmp/crex-e2e
go build -o /tmp/crex-e2e/crex-test ./cmd/crex
ttyd -W -p 7682 /tmp/crex-e2e/crex-test tui &
sleep 2
node scripts/e2e-tui-runner.js
# Screenshots in /tmp/crex-e2e/screenshots/, report in /tmp/crex-e2e/report.json
pkill -f 'ttyd.*7682'
```

**Check:**
- [ ] All 27 screenshots show correct TUI output
- [ ] No rendering corruption, garbled text, or missing content
- [ ] Column alignment correct in help, templates, tab completion
- [ ] Prompt recovery after every command (except exit)
- [ ] Error messages in red, commands in green

---

## Test 15: workspace groups (cmux only)

Use a new cmux window for this test, never the window you work in. Group commands and `crex save` act on the window of the shell that runs them, so run every step below from a shell inside the test window.

```sh
# In a new cmux window, build two groups in the sidebar (or with
# cmux workspace-group create). Give one group a split member, and set
# collapsed, color and icon on one and pinned on the other.
cmux --json workspace-group list > /tmp/crex-test/groups-before.json

crex save runbook-groups
crex show runbook-groups
# Expected: workspaces listed under their group, anchor first and marked
# "anchor", the pinned group with 📌, the collapsed one with "▸ collapsed"
```

```sh
# Dry-run from a shell in a second new cmux window
crex restore runbook-groups --dry-run
# Expected: cmux workspace-group create / set-anchor commands and
# new-workspace ... --group ... --group-placement end for the members
```

```sh
# Real restore, from the same second window
crex restore runbook-groups --mode replace
cmux --json workspace-group list > /tmp/crex-test/groups-after.json
diff <(jq '[.groups[] | {name, is_collapsed, is_pinned, custom_color, icon_symbol}]' /tmp/crex-test/groups-before.json) \
     <(jq '[.groups[] | {name, is_collapsed, is_pinned, custom_color, icon_symbol}]' /tmp/crex-test/groups-after.json)
# Expected: no diff. Refs change between windows, so compare anchor and
# member titles by eye in the sidebar or with cmux list-workspaces.
```

**Check:**
- [ ] Same group names, in the same order
- [ ] Same anchor workspace for each group
- [ ] Same members in each group, in the same order
- [ ] Collapsed, pinned, color and icon match
- [ ] No stray "Group N" workspace outside the groups

The automated version of this test is `TestCmux_GroupsSurviveSaveAndRestore` in `test/live/groups_test.go` (added in commit a86b9be). It runs as part of `make audit-cmux`, compares `cmux --json workspace-group list` before and after with member titles instead of refs, and closes its windows when it ends.

---

## Cleanup

```sh
rm -rf /tmp/crex-test
crex delete runbook-test 2>/dev/null
crex delete runbook-watch 2>/dev/null
crex delete runbook-groups 2>/dev/null
```

Close the two cmux windows used in Test 15 by hand.
