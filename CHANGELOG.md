# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

---

## [v1.30.0] — 2026-12-16

### Added
- **`crex rescue` brings back what a crash closed (#12)**: it looks through the versions `crex watch` saved for the last time two or more workspaces disappeared at once, lists the ones still missing with their group and folder, and asks before restoring them. Nothing that is open is closed or duplicated, in any window. `--dry-run` prints the commands instead, `--yes` skips the question, and a name looks in another autosave. It is also in the TUI as `rescue`, and works on cmux and Ghostty
- **`crex watch` keeps a history (#12)**: before, two changes after a crash were enough to lose the good autosave, because only one earlier version was kept. Each version that the next save would lose now goes to `layouts/history/<name>/<time>.toml`. Changes that lose nothing (another workspace selected, a split resized, a title that changes by itself) add no file. Versions stay 7 days, and the newest 20 of each layout stay whatever their age. The new setting `history_days` changes the days, and `0` turns the history off

### Changed
- **`crex watch` stores the id of each workspace** (`id = "..."` in the autosave), so a workspace that was renamed is not taken for a lost one. `crex save` does not write ids, and its files are the same as before

### Removed
- **The `max_autosaves` setting**: it was documented as reserved and never did anything. A config file that has it loads as before and the line is ignored. `crex setup` now writes `history_days = 7` in new config files

### Compatibility
- **No breaking changes.** Commands, flags and saved layouts work as before. An older crex reads the new autosaves and skips the ids
- **New files on disk:** `crex watch` creates `history/` inside the layouts folder, about 7 KB per version for a session of 23 workspaces. `crex list` does not show it. `crex rename` moves the history of a layout, and `crex delete` leaves it to expire
- **Restart the daemon after updating** (`crex watch --stop`, then `crex watch --daemon`): the one already running is the old version and keeps no history
- **Verified on cmux 0.65.2 (build 111) and Ghostty** with live tests that save, close several workspaces at once, save more changes until the old autosave is out of reach, and rescue. On cmux the daemon was also checked across a restart of the app

## [v1.29.2] — 2026-12-15

### Fixed
- **Restore no longer waits 30 seconds per surface when cmux never reports a tty (#13)** — with one terminal reporting a tty anywhere in cmux, crex waited for every new surface to report its own before typing its command. On setups where cmux never reports it for a plain shell, each surface used up the whole 30-second timeout: about 94 seconds for a layout with three. A surface that cmux has already drawn now gets 5 seconds to report its tty, and then its command is typed. A `cd` that got lost is also sent again into such a surface; before, it never was. `crex import-from-md` and `crex template use` wait the same way and get the same fix

### Compatibility
- **No breaking changes.** No command, flag or config key changed, and the layout format is the same
- **Visible difference:** where cmux never reports the tty, restoring a pane, an extra tab and a right split went from about 92 seconds to about 18. Where the tty does arrive (about a second after the surface is drawn), restore takes the same time as before
- **Verified on cmux 0.65.2 (build 111)** with `crex restore --mode add`, with the tty of the new surfaces hidden and with cmux as it is, and with the live matrix on cmux and Ghostty

## [v1.29.1] — 2026-11-12

The first published build of the v1.29 changes. v1.29.0 was tagged, but its release build stopped at two tests that failed on Linux, so it has no binaries.

### Fixed
- **Working directories of AI processes on Linux** — crex read each process's directory from `lsof -Fn`, which prints the file descriptor names on macOS but leaves them out on Linux, so no directory was found there and no session could be matched to a pane. The descriptor field is now asked for by name

## [v1.29.0] — 2026-11-12

### Added
- **A support page for every AI tool** — [`docs/ai-tools.md`](docs/ai-tools.md) lists the 24 tools with the command that starts each one, the command that resumes it, its auto-accept flag, the version it was tested against and how far (level A, B or C). A test fails when the page and the registry disagree, and `scripts/check-ai-tools.sh` checks the tools installed on a machine: it runs each one's `--help` and reports any flag crex types that is no longer listed
- **Every layout keeps its previous version** — before a save replaces `<name>.toml` with different content, the old file is copied to `<name>.toml.prev` (one level, mode 0600), and `crex delete` moves the file there instead of removing it; `crex rename` moves the copy along. A save that changes nothing (an identical autosave included) leaves the copy alone, so a second identical save never pushes the good version out. `crex list` never shows these copies. To undo: `cp <name>.toml.prev <name>.toml`
- **Nine more AI tools** — crex now detects and resumes Qwen Code (`qwen --resume <id>`), Goose (`goose session --resume --session-id <id>`), Crush (`crush --session <id>`), Kiro CLI (`kiro-cli chat --resume-id <id>`), Antigravity CLI (`agy --conversation <id>`), Cline CLI (`cline --id <id>`), Mistral Vibe (`vibe --resume <id>`), oh-my-pi (`omp --resume <id>`) and Kimi Code (`kimi --session <id>`). Each resumes the newest session it left in the pane's directory and starts fresh when there is none. `auto_accept` knows their flags, except for Goose and Cline, which approve tool calls by default
- **The eight tools that were only recognised now resume** — when the tool left a session in the pane's directory, restore opens it: Cursor CLI with `agent --resume <chat id>`, Pi with `pi --session <id>`, Rovo Dev with `acli rovodev run --restore <id>`, and Hermes Agent, CodeBuddy Code, Factory Droid and Qoder CLI with `--resume <id>`. Aider has no sessions, so it gets `aider --restore-chat-history` when the repository has a non-empty `.aider.chat.history.md` (or the file `AIDER_CHAT_HISTORY_FILE` names). With no session for the directory, each tool starts fresh with its bare command, as before

### Changed
- **Auto-accept flags now do what they say** — with `auto_accept`, restore adds the flag each agent documents today for skipping its permission prompts. codex gets `--dangerously-bypass-approvals-and-sandbox` instead of `--full-auto`, which never skipped approvals and which Codex 0.128 rejects, so codex panes did not start at all. gemini gets `--approval-mode=yolo` instead of `--sandbox`, which only ran tools in a sandbox. qoder gets `--yolo` instead of `--permission-mode auto`, which still stopped some commands
- **More agents get the right flag** — opencode gets `--auto` (its documented name for the old `--yolo`) and aider `--yes-always`. cursor gets `--force` and rovo `--yolo`; before, they had none. pi gets no flag: Pi does not ask before running tools, and `--approve` was about trusting a project. The full table is in [Auto-Accept for AI Agents](docs/configuration.md#auto-accept-for-ai-agents)
- **Hermes gets `--yolo` only on a fresh start** — Hermes keeps the approval mode a session was created with and exits when a resume asks for another, so restore leaves the flag out of `hermes --resume <id>`

### Fixed
- **The first pane's command is no longer typed too early on cmux** — restore waited for the first pane of a new workspace with a workspace-level check that calls the shell ready as soon as the sidebar shows a directory. cmux shows it before the shell exists, so the command (an agent's resume, for example) was sometimes typed into nothing and the pane came back as a plain shell while restore still reported OK. The first pane now waits for its own terminal, as splits and tabs already did
- **Replacing a workspace that has a running process** — current cmux refuses to close such a workspace unless the close is forced, so `crex restore --mode replace` could leave the old workspace open next to the new one. crex only closes a workspace you asked it to replace, and it now answers that refusal by closing with `--force`
- **A pane keeps the session that runs on its own terminal** — an idle Claude Code titles the terminal with just the conversation's title, which names no tool, so in a workspace of two or more panes save never tried Claude there and the pane came back as a bare `claude`. On cmux, which reports each pane's terminal, save now first gives every pane the session whose process runs on that terminal, whatever the title says. When several sessions share one terminal (a tool started from inside another tool's shell), the conversation title, then the command in the foreground, then the tool the title names decide; if none of them picks one, the terminal does not choose
- **No pane gets a session that runs in no terminal** — an AI session started outside any terminal (by a desktop app, or a daemon) can never be what a pane shows, yet on Ghostty a shell titled "claude notes" took such a Claude session by its title alone. Save now gives no pane a session whose processes have no terminal, on any backend, as long as the scan saw a terminal for at least one session
- **`CREX_DEBUG` shows the sessions the save used** — the debug dump ran a detection of its own, so it could list sessions that the save itself never saw, or miss ones it did. It now prints the very sessions the save matched, with their terminals, in directory order
- **One AI process closing no longer hides all the others** — save reads every AI process's directory in one `lsof` call, and lsof exits with an error when one of them has ended since the scan, even though it still lists the rest. crex threw the whole answer away, so a save on a busy machine could now and then record no AI session at all. The directories lsof did list are now kept
- **Titles that the tools really set** — Factory Droid titles the terminal `⛬ Droid`, never "Factory", so its pattern now is `⛬ `; the old "factory" matched any title naming a file such as `factory.go`. Gemini CLI's working title `⏲  Working… (<dir>)` is recognised next to its ready and action-required ones
- **Grok started as `agent` is Grok, not Cursor** — Grok's installer also links `~/.grok/bin/agent` to its binary, the name Cursor's CLI uses, and typed as `agent` neither ps column says which one runs. crex now asks ps for the file the process executes (only for such a process) and gives it to Grok when that file is Grok's; Cursor's `agent`, whose path goes through `cursor-agent`, keeps being Cursor, and any other program called `agent` stays unknown
- **Hermes Agent is recognised as install.sh installs it** — its launcher runs Hermes as its own `python3 -c '<program>'` and `--tui` adds a Node child, and no argument of either is called `hermes`, so a Hermes pane was never seen. crex now knows both by what their command lines run (`hermes_cli.main`, `hermes-agent/ui-tui/`)
- **Tool daemons are not taken for sessions** — the Hermes gateway (`… gateway run`) and Cline's hub daemon (`.cline --cline-hub-daemon`) run detached from any terminal and outlive the pane that started them; crex counted them as sessions in their directory. A process whose command line marks it as a tool's background service is now skipped
- **Aider is recognised on Homebrew and python.org Python** — those builds run scripts as `…/Python.app/Contents/MacOS/Python`, and crex only knew `python` and `python3`, so an Aider pane was never seen. Interpreters are now matched by family whatever their case or version (`Python`, `python3.12`, `python3.14`, `ruby3.3`)
- **Factory Droid gets a flag the interactive CLI knows** — `--skip-permissions-unsafe` exists only on `droid exec`; the interactive `droid` ignores options it does not know, so restored Droid panes still asked before every tool call. With `auto_accept`, restore now types `droid --auto high`, Droid's highest autonomy level for interactive sessions
- **Kiro panes start again with auto-accept** — restore typed `kiro-cli --trust-all-tools chat …`, which Kiro rejects with "unexpected argument", so the pane never started. The flag now goes after `chat`: `kiro-cli chat --trust-all-tools --resume-id <id>`, and `kiro-cli chat --trust-all-tools` when there is no session
- **Save no longer takes AI sessions from other windows** — a pane whose title named a tool could get any live session of that tool, and a plain shell could get one just for sitting in the same folder, so a restore opened a second copy of a conversation still running in another window. On cmux a pane now gets only a session whose process runs on its own terminal. Ghostty reports no terminals, so there a pane matched only by title or only by folder gets no session whose folder is open in another window. A shell whose title is its directory (a path with "claude" in it, for example) no longer counts as an AI pane, and `/tmp/x` matches a session recorded under `/private/tmp/x`
- **Gemini CLI sessions are found in the current folder layout** — the detector looked for `.json` files under the SHA-256 of the directory, so it found none. It now takes the project folder from `~/.gemini/projects.json`, reads the `.jsonl` session files, and resumes with the full session UUID (the short id in the file name is one `--resume` rejects). Sessions of older releases are still read, empty and subagent sessions are skipped, and `GEMINI_CLI_HOME` is honoured
- **Grok Build sessions are resumed** — Grok Build never writes `grok.db`, so every pane got `grok --continue`. crex now reads its `active_sessions.json` and `sessions` folder and resumes with `grok --resume <id>`. The community grok-cli database is still read and resumed with `grok --session <id>`; when both have a session for the directory, the newer one wins. `GROK_HOME` is honoured
- **Codex never resumes a session from another directory** — crex reads the newest unarchived thread of the directory from `state_5.sqlite` in `CODEX_HOME`. Without that database it scans every rollout file, with no 30-day cut, and the old `.json` rollouts count only when their directory matches
- **OpenCode resumes only top-level sessions** — a subagent's child session or an archived one is no longer picked. The database is found the way OpenCode finds it: `OPENCODE_DB`, then `XDG_DATA_HOME`, then `~/.local/share/opencode`
- **Copilot CLI resumes by session id** — `copilot --continue` opens the latest session of the directory or, when there is none, the latest of any directory, so a restore could open another project's conversation. crex now reads the session folders under `COPILOT_HOME` (default `~/.copilot`) and saves `copilot --resume <id>`. A directory with no Copilot session gets no resume command
- **A title that matches several tools goes to the tool that has a session there** — title patterns overlap ("amp" is inside "example", and Claude Code and CodeBuddy both use "✳ "), and save stopped at the first match in no fixed order, so a pane could lose its resume command on some saves. Every tool the title names is now tried, the longest matching pattern first, and the first one with a session for the pane takes it
- **Two panes of the same tool in different directories both keep their command** — save handed out sessions by command alone, so when two panes in two folders had the same command (a bare `aider`, for example) only one kept it. A session is now its command in its directory
- **Cursor, Factory and Rovo Dev are started with their real command** — a restored pane typed the name crex gives the tool, so Cursor came back as `cursor` (which opens the editor), Factory as `factory` and Rovo Dev as `rovo`, none of them a command that starts the agent. Restore now types `agent`, `droid` and `acli rovodev run`. Detection also looks for the binaries these tools really run as: `agent` and `cursor-agent` (only inside Cursor's install folder, since `agent` alone is a common name), `droid`, `atlassian_cli_rovodev` or `acli rovodev`, `codebuddy` and `cbc`, `qoder` and `qodercli`. A pane saved with the old name gets the right command on the next save if the tool is running there
- **Pi no longer claims other panes** — Pi was recognised by "Pi" anywhere in the terminal title, which also matched "api", "pipeline" and "copilot". It is now recognised by the "π - " title Pi sets

### Compatibility
- **Behaviour change for saved layouts:** the next save writes a new command for some AI panes. Copilot panes change from `copilot --continue` to `copilot --resume <id>`, and Grok Build panes from `grok --continue` to `grok --resume <id>` when the session can be read. Panes of Cursor, Aider, Pi, Rovo Dev, Hermes, CodeBuddy, Factory and Qoder that were started empty now come back with their conversation when one exists for the directory. A layout saved by an earlier version keeps its old commands until it is saved again
- **Behaviour change for auto-accept users:** codex and gemini panes now really start without permission prompts, and qoder skips every prompt instead of letting its classifier stop some commands. Remove a tool from `auto_accept` (or replace `"all"` with a list) to keep its prompts
- **OpenCode before `--auto`:** older OpenCode releases such as 1.14.48 have neither `--auto` nor `--yolo` and refuse to start with an unknown flag. That was already true with `--yolo`; leave `opencode` out of `auto_accept` on those versions
- **No layout or config change:** tool names in saved layouts and in `auto_accept` are the same, so existing files load as before

## [v1.28.1] — 2026-10-19

### Fixed
- **Save no longer drops a workspace that shares a title with another one** — two shells open in the same folder have the same title, and save kept only one of them, so that tab never came back on restore. Only a stale entry with no terminal behind it is dropped now, and only when a live workspace with the same group and title exists. Restore with `--mode add` also creates every same-title member the window is missing, and each one keeps its own saved commands
- **Ghostty tabs that share a title are all saved** — Ghostty reports no terminal device, so every tab looked like a stale entry and only the first tab of each title was kept: two shells in the same folder came back as one (#11, reported by @amenophis in #10). Stale entries are only dropped where the backend reports ttys, which is cmux
- **crex never saves its own command** — the pane you typed `crex save` in was stored with `command = 'crex save …'`, so a restore typed it again and overwrote the layout halfway through. Save skips crex, and restore ignores any `crex …` command left in an older layout
- **Group anchors are named after their group** — the workspace that heads a group kept the "Group 7" title cmux gives it, so save and restore listed "Group 2", "Group 1"… and never a group name. Save and restore now print each group as a header with its badges and its members under it, and the anchor shows as "(anchor)". Restore titles the anchor with the group name, renames a live anchor still called "Group N" when it joins that group, and expands or unpins a joined group when the layout says so. Save stores such an anchor under the group name; a title you chose yourself is kept. `crex show`, `crex now` and the TUI print anchors the same way
- **Claude Code sessions in a custom config directory** — Claude Code sessions started with a custom `CLAUDE_CONFIG_DIR` are detected and resumed with the same config dir; two Claude sessions in one folder each keep their own conversation; project paths with dots are found (#10, thanks @amenophis)

### Compatibility
- **No breaking changes.** No command, flag or config key changed, and the layout format is the same: layouts saved by v1.28.0 load and restore as before, and v1.28.0 reads layouts saved by this version
- **Visible differences, all additive:** save and restore list workspaces under a header per group, with the anchor shown as "(anchor)" (restore notices such as auto-accept now print as `INFO` lines instead of `OK … (0 panes)`); an anchor still titled "Group N" is saved under its group's name, so the first save of a v1.28.0 layout bumps its revision once; `--mode add` renames a live "Group N" anchor to its group's name and creates every same-title workspace the window is missing; restore never types a `crex …` command left in an older layout; picking a v1.28.0 anchor by its stored "Group 2" title (as the TUI and Alfred do) still works
- **Verified on cmux 0.64.22 and Ghostty:** the live matrix, plus new live tests for group names, same-title members, a save typed from a crex pane, a v1.28.0 layout with a "Group 2" anchor, and Ghostty tabs that share a title

---

## [v1.28.0] — 2026-10-14

### Added
- **cmux workspace groups are saved and restored** — a layout now keeps each sidebar group: its name, its members in sidebar order, the workspace that acts as the group header (the anchor), and whether it is collapsed or pinned, with its colour and icon. Before, the groups were lost on restore: every terminal came back flat in the sidebar, the group names were gone, and the old anchors showed up as stray workspaces called "Group 7". Restore now rebuilds each group around its saved anchor, creates the other members directly inside it, and applies the collapsed, pinned, colour and icon state at the end. With `--mode add`, a single-workspace restore (`crex restore <layout> <workspace>`) or skipped workspaces, a group that already exists in the window is reused instead of created twice. In the layout file each group is a `[[group]]` table, and a workspace points to it with `group` and `group_anchor` (see [Workspace Groups](README.md#workspace-groups)). Layouts saved without groups restore as before, and older crex versions ignore the new fields. Ghostty has no groups: the workspaces come back loose, with one warning instead of an error

### Fixed
- **A change only in groups now bumps the layout revision** — a save where only the groups changed (a group renamed, collapsed, recoloured, or a workspace moved to another group) now writes a new revision instead of being treated as unchanged
- **Save no longer drops a workspace whose title repeats in another group** — duplicate detection compared titles only, so two workspaces called `api` in two different groups were treated as one and the second was lost. The key is now the group plus the title
- **Restore no longer confuses two groups' anchors when matching workspaces** — the skip check and the cleanup of `--mode replace` matched by title alone, so when two groups held a workspace with the same title (their headers, for example), one could be skipped or closed in place of the other. Both now match by group and title

### Compatibility
- **No breaking changes.** The layout format only gains optional keys (`[[group]]`, `group`, `group_anchor`): layouts saved by earlier versions load and restore exactly as before, and earlier versions read new layouts and simply ignore the groups. No command, flag or config key changed
- **Visible differences, all additive:** `crex show`, `crex now` and the TUI list workspaces under their group when a layout or window has groups (unchanged otherwise); `crex list --json` gains `groups` and `memberships` only for layouts that have groups; restore with `--mode add` joins a group of the same name already open in the window instead of creating a second one; save keeps two workspaces with the same title when they live in different groups, where before the second was dropped
- **Verified on cmux 0.64.22**, on both creation paths crex uses (`new-workspace --layout` and the sequential path). A new live test builds two groups in a fresh window, saves it, restores it into another window and requires cmux to report the same groups; it fails on v1.27.2 and passes here

---

## [v1.27.2] — 2026-08-15

### Fixed
- **Restored browser panes now actually open on their saved profile** — verified for the first time against a cmux that applies profiles (0.64.22): `new-pane --profile` honors the profile, but `workspace create --layout` silently ignores a surface's `profile` key and opens the pane on the last-used profile. crex's cmux restore takes the atomic `--layout` path whenever it can, so every profile-bearing layout landed all its panes on one profile — while the dry-run, which prints the sequential commands, advertised the right ones. Workspaces carrying a browser profile now take the sequential path, where the profile is applied per pane. A live test restores three panes on three profiles (one auto-created) and proves the assignment through per-profile storage isolation; it fails without this fix and passes with it

---

## [v1.27.1] — 2026-08-15

### Fixed
- **Saving from a background window no longer loses per-tab folders or browser profiles** — v1.27.0 taught `crex save` to capture the window the command was typed in, but the per-surface enrichments (each tab's persisted folder, each browser pane's profile) still joined against the focused window's tree. With several cmux windows open, a save made from a background one captured the right workspaces while silently dropping exactly the data GitHub #8 and #9 shipped: unopened tabs collapsed back onto the first tab's path and profile assignments vanished. Both lookups now read every window; a live test builds three tabs in three folders, focuses a different window, and requires the folders to survive
- **`crex now` shows the window you ran it in** — with several windows open it listed the frontmost window's workspaces instead of yours. It now follows the same rule as save (the caller's window, with the same fallbacks), so what `now` prints is what `save` would capture

### Changed
- **`scripts/validate-demo.sh` repaired** — six assertions had drifted across releases (renamed commands, sync-based restore wording, help length) and three script bugs leaked pinned demo workspaces between runs; now passes 56/56 twice in a row leaving nothing behind

---

## [v1.27.0] — 2026-08-13

### Added
- **AI sessions resume per TAB, not just per pane (GitHub #8)** — a workspace with several tabs, each a different git worktree running its own Claude Code (or Codex/OpenCode/…) session, now restores every tab on its own conversation. Detection was pane-only: only the first tab of each pane received a resume command and the rest came back as bare shells. Each tab is now matched on its own working directory first (so one tab per branch resolves to that branch's session) and falls back to the workspace directory; a session is still claimed exactly once, so tabs can't steal each other's conversations. Stale resume commands on tabs are also cleared before re-detection, which previously let an old session id survive every re-save
- **Browser profiles saved and restored (GitHub #9)** — each cmux browser pane's profile is now captured into the layout as `profile = "<name>"` and reapplied on restore. Only the profile *name* is stored — never cookies, logins, or any credential data; those stay in cmux's own per-profile storage, so restored panes come back signed in exactly as the local profile is. Restore pre-creates missing profiles as empty buckets (so shared layouts don't fail on a fresh machine) and passes the profile through `new-pane --profile` (see v1.27.2: the atomic layout path drops it, so profile-bearing layouts restore sequentially). cmux applies the assignment from v0.64.21 (browser profile targeting in CLI pane creation); on older cmux the pane opens on the default profile and the saved field is preserved across re-saves either way. Ghostty: not applicable (no browser panes). The live audit gained a capture-pipeline test, a restore/ensure round-trip test, and a Ghostty harmlessness test

### Fixed
- **`crex save` captures the window you ran it in, not whichever is frontmost** — with several cmux windows open, a save made from a background window stored the *focused* window's workspaces: a completely different session from the one under the cursor, silently. cmux scopes `tree --json` to the focused window, so the caller's own window wasn't even in the data crex was reading. Save and export now request every window and select the one holding the caller — the backend's current/active flags and the first window remain as fallbacks, and a backend that can't list all windows keeps working on the scoped tree. Workspace-ref lookups were widened the same way, since a ref can belong to an unfocused window. A live test drives a real save from inside a second window while another has focus
- **Ghostty no longer drops a pane's tabs on the floor** — restoring a cmux layout on Ghostty silently discarded every sub-tab inside a pane: the shell, its folder and its AI session vanished from the restored workspace with nothing but a warning. Ghostty has no sub-tabs, but it does have splits, so each tab now comes back as a split beside its pane, keeping its own folder and command. The arrangement differs from the original — it can't not — but the work is all there. A backend that supports neither tabs nor splits still degrades to the old warning
- **Commands run from Ghostty act on Ghostty, even with a pinned default** — `crex restore` typed in a Ghostty window went to cmux whenever the config default was set to cmux. The "current session wins over the default" rule existed only for cmux, so the default hijacked the terminal the user was actually sitting in. It is now symmetric: the terminal crex was invoked from decides, and the configured default applies only where there is no session to infer (Alfred, cron, a plain SSH shell). A pinned default is a tie-breaker, never an override of the window you are in. `CREX_BACKEND` still wins over everything. Detection can't rely on `TERM_PROGRAM` alone, since cmux is built on Ghostty and reports `TERM_PROGRAM=ghostty` for its own shells too — the `CMUX_*` session variables disambiguate
- **A command never jumps to another terminal when yours is unreachable** — cmux can be wide open while its control socket refuses connections (Socket Control Mode disabled or password protected). Detection then reported Ghostty, so a `crex restore` typed in a cmux tab rebuilt the workspaces in Ghostty instead: the user's own session was ignored in favour of whatever else was running. The terminal you invoked crex from now keeps the command as long as its app is running, failing with "backend not reachable" rather than acting on the wrong app. The deliberate escape hatch is unchanged: a Ghostty shell holding leftover `CMUX_*` variables from a cmux that has since been *closed* still falls through to the live Ghostty
- **Restoring a pane no longer breaks on a wrapper command (GitHub #8)** — a captured command was cut off at 80 characters and saved with a trailing `...`, which is not a command at all: replaying it errored out (cmux launches Claude through a wrapper carrying a JSON `--settings` blob, and the remains failed to parse) and, worse, a cut-off path could act on the wrong target. Capture now keeps a command only when it is complete and safe to re-type, otherwise just the tool name — which AI detection then upgrades to a proper resume command. Long commands are no longer truncated at all: they're kept whole up to a much larger bound, and reduced to the tool name beyond it. Restore also repairs layouts already saved with a cut-off command, so existing layouts stop failing without needing a re-save
- **A tab's command now actually runs on restore (GitHub #8)** — commands destined for a pane's extra tabs were accepted by cmux and then silently discarded: it spawns a tab's shell only when the tab is first displayed, and input to a tab with no shell goes nowhere. Restore now selects each tab before typing into it, waits for that tab's own shell, and leaves the pane back on its first tab. Without this the per-tab session resume above would have saved commands that never executed — a live test drives a real three-tab restore and requires all three commands to have run
- **Tabs you haven't opened yet keep their own folder (GitHub #8)** — cmux spawns a tab's shell only when the tab is first displayed, and until then it reports the *workspace* directory for that tab. crex trusted that value, so saving a session before clicking through its tabs collapsed every unopened tab onto the first tab's path — the exact symptom reported after v1.26.1. Capture now prefers a live shell only when that shell is actually ready and otherwise reads the directory cmux persists per tab, which survives the lazy spawn. A running shell still wins (it knows where the user cd'd), and if the persisted state can't be read the previous behavior is used as a last resort — a save is never blocked by it. New live regression guards cover the full tab round trip and the persisted-directory source

---

## [v1.26.1] — 2026-07-12

### Added
- **Default backend setting** — `crex settings backend set <auto|cmux|ghostty>` pins which backend crex uses when auto-detection is ambiguous (cmux AND Ghostty both running). Precedence: `CREX_BACKEND` env → config default → auto-detect. Running crex from *inside a live cmux session* always targets cmux, so the default only affects external launchers (Alfred) and plain shells. Available in the CLI and the TUI (`settings backend`); documented for the Alfred workflow

### Fixed
- **Ghostty: a restore never opens extra windows** — tab creation (and every tab-scoped operation) was addressed at the "front window", whose resolution shifts with focus and Spaces; a multi-workspace restore could open one WINDOW per workspace (field report: three workspaces came back as three windows). The client now anchors the whole run to a single window id — resolved once, created if none exists — and the live matrix asserts the window count never changes across a restore
- **Ghostty: splits are placed by terminal id, not focus** — the sequential restore focused a pane by live index and split "whatever is focused"; Ghostty re-indexes terminals as splits are inserted, so a pane could land in the wrong corner (field report: quad came back with the top row swapped). Each split now targets the resolved pane's own id — placement no longer depends on focus state or index stability, and a placement-order assertion joined the live audit matrix
- **Ghostty: no more duplicate `cd`** — the cd verifier re-sent the `cd` on its first poll if the pane's reported directory was still stale; Ghostty's cwd report lags the prompt, so every split showed the cd twice. The verifier now gives the original cd a grace period (and paces genuine retries) instead of re-typing on the first stale reading
- Browser-pane readiness and pane focusing on Ghostty accept id-based refs (previously id refs were silently ignored there)
- **Ghostty cold start: no leftover default tab** — when crex creates the anchor window itself, its default/session-restored tabs are now counted and purged after the workspace tab is added (previously a `~` tab leaked alongside the restored one). crex still leaves pre-existing tabs untouched under `--mode add`

### Changed
- **Alfred docs hardened from field debugging** — cmux socket discovery via the canonical `last-socket-path` (stale `.sock` files caused broken-pipe), launch the configured backend app when it isn't running, and a troubleshooting note that cmux ≥0.64 applies Socket Control Mode at server startup (restart cmux after changing it). Added `scripts/tui-dialog-e2e.js`, an asserting end-to-end check of the TUI browse→restore dialog against a live backend

---

## [v1.26.0] — 2026-07-11

### Added
- **`make audit` — live dual-backend E2E gate.** A new harness under `test/live/` (build tag `live`) builds crex from the working tree and drives the real cmux and Ghostty apps through the full matrix: demo-quad restore with exact per-pane folder assertions, hand-built aside → save → re-save → restore with pixel-exact geometry comparison, the original issue-#8 tabs/splits round-trips verified via `lsof` ground truth, and the leaked-dead-`CMUX_*`-env detection edge. `make audit` chains lint + unit suite + the live matrix and fails if either backend is missing (`make audit-cmux` / `make audit-ghostty` for one side)

### Fixed
- **Per-pane cwd lost when it matched the workspace cwd** — save elided a pane's working directory whenever it equaled the workspace-level cwd (which follows the *focused* pane), so a save → restore round trip dropped that pane's folder: only the first pane inherits the workspace cwd; splits got no `cd` at all. Save now always records per-pane cwds, the atomic cmux layout embeds an explicit cwd in every terminal leaf, and the sequential path falls back to the workspace cwd for splits saved by older versions — existing layouts heal on their next restore
- **cmux 0.64 compatibility** — cmux 0.64 flips `runtime_surface_ready` at first *render* (before the shell accepts input) and lazily spawns background surfaces, which made restore type `cd`s and commands into shells that silently dropped them. crex now also requires the terminal's `tty` (newly reported by 0.64) before typing; on 0.63 and older, the ready flag alone keeps its proven meaning. Additionally, cmux 0.64 prints alias notices on stderr for legacy command forms — crex now keeps stdout and stderr separate (no more parser corruption) and sets `CMUX_QUIET=1`
- **A failed pre-operation snapshot no longer misroutes into live panes** — workspace/split/pane creation identifies the new ref by diffing against a snapshot; when the snapshot itself failed (e.g. a transient timeout), the diff could return a *pre-existing* pane and restore would type `cd`s and commands into it. Creation now aborts on a failed snapshot
- **Commands are never typed into an unresolved pane** — if the post-create tree lookup fails, restore used to fall back to the *focused* surface, typing every pane's command into the same shell (e.g. one AI session's resume command into another's prompt). It now skips the send and reports the error
- **AI session resume attached to the wrong pane after geometry reorder** — pane titles were looked up by array position, but geometry-aware save reorders panes into creation order; a session's resume command could land on a different split. Lookups now use the pane's stable index
- **TUI `restore <layout> <workspace>` restores just that workspace** — the TUI accepted (and tab-completed) the single-workspace form but silently ignored it and restored the whole layout; CLI/TUI parity restored
- **Auto-accept now applies on every restore surface** — restores started from the TUI, `crex pop`, and TUI Blueprint imports ignored the configured AI auto-accept list; only the CLI `restore` honored it
- **`crex blueprint add` bootstraps a missing Blueprint file** — on a fresh machine it failed with "no such file" instead of creating the file with default templates
- **Blueprint entries without an icon no longer vanish** — an empty icon field made the parser drop the whole line on the next read; a default 📁 is written instead
- **`crex update` exits non-zero on failure** — previously it printed the error and exited 0, so scripted `crex update && …` chains carried on
- **Layout names with control characters are rejected** — a newline in a name produced a file that saved fine but could never be loaded or listed
- **`crex pop <layout> <workspace>` shows skipped workspaces as SKIP** — the single-workspace path printed them as FAIL

### Changed
- Docs refreshed against v1.26.0 behavior: SECURITY.md (update's network access, stored fields, 0600 layout files), ARCHITECTURE.md known limitations (per-pane cwd and exact cmux geometry have long shipped), command reference (pop/now/rename/settings/update rows, `restore [name] [workspace]`), root `--help` lists `skill`
- **Note for layouts saved before v1.26.0**: re-save each layout once (`crex save <name>`) to record per-pane cwds explicitly; until then, restore fills the gap with the workspace cwd

---

## [v1.25.0] — 2026-07-10

### Added
- **Bundled demo layout** — `crex setup` now installs a portable example layout named `demo`: a 🏠 home tab plus a 📁 files workspace with a 2x2 grid of standard folders (`~/Documents`, `~/Downloads`, `~`, `~/Desktop`) — all home-relative paths, no commands. Try it with `crex restore demo --mode add`; setup never overwrites an existing copy
- **`~` expansion in layout paths** — `cwd` fields in layout TOMLs now expand a leading `~`/`~/` at restore time (workspace, pane, and sub-tab level), making hand-written layouts portable across machines
- **Atomic workspace creation on cmux** — restore now builds each multi-pane workspace in a single `workspace create --layout` call: the exact split tree (directions and ratios), per-pane and per-tab working directories, names, browser URLs, and focus all land natively. No `cd` is ever typed into a pane (clean scrollback, zero readiness races), and a multi-workspace restore completes in ~2s instead of ~30s. Commands (AI session resumes) are still typed after creation so the shell persists when they exit. Older cmux versions and Ghostty fall back to the sequential path automatically

### Fixed
- **Backend detection verifies cmux is actually alive** — Ghostty sessions launched from within cmux inherit `CMUX_*` env vars; when cmux was closed, crex picked the dead socket and every command failed with "backend not reachable / broken pipe". Detection now pings cmux first and falls back to a running Ghostty (#8 follow-up, reported in the field)
- **`crex restore` fails fast when the backend is unreachable** — previously it asked replace-vs-add (and skip-vs-fresh) interactively and only then discovered the backend was dead, wasting your answers
- **Ghostty: per-pane `cd`s no longer land in the wrong pane** — Ghostty re-indexes terminals when splits are inserted, so index-addressed sends could hit an existing pane (one pane got two `cd`s, another got none). New splits are now identified and addressed by their unique terminal id
- **Ghostty: real shell-readiness and `cd` verification** — Ghostty now implements per-surface state (OSC 7 working directory with a stat-validated title fallback), so restore waits for each split's shell to actually be interactive and verifies/retries its `cd`, instead of typing blind after a timeout
- **Per-pane `cd` no longer typed into a shell that isn't ready** — slow shell startups (mail check, plugin managers) can take well over 10s to reach a prompt; restore used to give up waiting, type the `cd` blind, and the input was flushed at shell init — leaving the pane in the wrong directory with visible `cd` junk in the scrollback. On backends with reliable per-surface readiness (cmux), restore now waits up to 30s for the shell to be truly interactive and never types before that; the verify window starts counting only once the shell is ready

---

## [v1.24.0] — 2026-07-10

### Added
- **`crex skill` — agent skill for AI coding assistants.** `crex skill install` installs a skill that teaches Claude Code (or Codex-compatible agents with `--codex`) how to drive crex: non-interactive restore scripting (`--mode`, `--dry-run`), the snapshot-before-risk pattern, AI-session resume semantics, and programmatic layout queries — including the traps agents hit without it (interactive-prompt hangs, absolute paths in TOML, substring-matching false positives). `crex skill show` prints it; also available inside the TUI (`skill install`). Re-run install after upgrading crex to refresh it

---

## [v1.23.0] — 2026-07-10

### Added
- **Per-pane working directories on Ghostty** — save now captures each split's working directory on Ghostty too. Primary source is the `working directory` AppleScript property (fed by OSC 7 shell integration); when a shell doesn't emit OSC 7, crex falls back to the terminal title (e.g. `user@host: ~/path`), accepting it only if it names a real directory. Applies to both the per-tab CWD and each split within a tab (#8)

### Fixed
- **Per-pane `cd` no longer skipped on Ghostty** — when the shell-readiness probe can't confirm readiness (no OSC 7), restore now sends the pane's `cd` after the timeout instead of skipping it. On shells where CWD reporting simply never fills, the old behavior silently left every split in the wrong directory
- **AI session titles on Ghostty** — the tree now reports each terminal's real title (previously the title field carried the working directory), so title-confirmed AI session detection works on Ghostty

### Changed
- **features.yaml** updated to the current support matrix: per-pane CWD supported on both backends; split arrangement exact on cmux, right-chain fallback on Ghostty (no pixel-frame API until libghostty)

---

## [v1.22.2] — 2026-07-08

### Fixed
- **Re-saving over an existing layout name now reproduces the same layout** — saving on top of a previously saved name could scramble panes: a stale split direction from the old file was reapplied over the live one, and pane data was merged by array position even though save reorders panes into creation order. The merge now matches panes by their stable cmux index and never overrides a split direction that live geometry resolved. Re-saving an unchanged layout is idempotent (#8)

---

## [v1.22.1] — 2026-07-08

### Fixed
- **Aside layouts no longer restore mirrored** — a workspace with one full-height pane beside a split column (e.g. a sidebar on the left, two stacked panes on the right) came back mirrored: the full-height pane jumped to the other side. cmux keeps keyboard focus on the pane it just split (not the new one), and `new-split` acts on the focused pane, so every split during restore now carries an explicit focus target instead of relying on cmux's implicit focus. Directories were already correct; now the arrangement is too (#8)

---

## [v1.22.0] — 2026-07-08

### Added
- **`crex --version` flag** — the conventional flag now prints a grep-friendly one-liner (version, commit, build date). `crex -v`, Go-style `crex -version`, and the existing `crex version` (full banner) all work too

---

## [v1.21.1] — 2026-07-08

### Fixed
- **Restored layouts keep their exact shape** — `crex save` now writes panes in a valid creation order derived from the split tree. cmux numbers panes by visual position (left-to-right, top-to-bottom), and replaying that order could rebuild a different arrangement — e.g. a "left column split in two + full-height right pane" layout came back as a split top row + full-width bottom strip, with every pane's directory in the wrong place (#8)
- **Per-pane working directories survive `save` on current cmux** — recent cmux builds no longer report a `tty` for surfaces in `tree --json`, which silently disabled per-pane CWD capture: restored layouts kept their folders, but re-saving lost them again. Save now falls back to cmux's live surface state (`debug.terminals`) — the same source restore already uses for readiness gating (#8)

### Changed
- Internal lint cleanup (unchecked error returns in tests, if-else chains rewritten as switches) — no behavior change

---

## [v1.21.0] — 2026-06-23

### Added
- **AI session detection via alias, wrapper, or interpreter** — `crex save` now detects AI CLIs launched through a shell alias/function, a wrapper script, or an interpreter (e.g. `node …/claude/cli.js`, where the process name is "node"), not just the bare binary name (#6)
- **Optional tab/pane names in Blueprints** — label any pane or sub-tab with a quoted name after the descriptor (`split right "Diff"`); the label shows as the surface title. Optional and fully backward-compatible — existing Blueprints are unchanged (#7)
- **Per-pane working directory** — save captures each pane's own working directory and restore recreates each pane in its own folder, instead of collapsing every pane to a single path per workspace (#8)
- **`crex now`** — print the live workspace/pane tree (CLI equivalent of the TUI `now`)
- **`crex settings restore-mode get|set|list`** — manage the default restore mode from the CLI; it's persisted to the config and honored by `crex restore`

### Changed
- **`list` and `show` write their data to stdout** (previously stderr), so `crex list | grep` and `crex show x > file` work; progress and status stay on stderr. ANSI styling is disabled automatically when output isn't a terminal or `NO_COLOR` is set
- **`pop` and `update`** are now listed in the root `--help`
- Command-bearing files (Blueprint, config, pid, watch log) are written with `0600` permissions

### Fixed
- **Reliable cmux multi-pane restore** — fixed `focus-pane` rejecting workspace-local `pane:N` refs ("Missing or invalid pane_id") on multi-pane layouts, and made the per-pane `cd` reliable by gating on real per-surface shell readiness (`debug.terminals`) and verifying/retrying the `cd` (previously ~1-in-3 restores lost a pane's directory)
- **`crex setup` honors `CREX_BACKEND`** — the env override was previously ignored during the first-run save
- **Hardened restore** — split direction is validated against an allowlist (blocks AppleScript injection via a crafted layout), unchecked errors fixed, dead code removed

### Note
- In Ghostty, tab/pane names apply to the tab (= workspace) only — Ghostty has no sub-tabs and its splits carry no individual title, so per-surface names render on cmux. The name is always preserved in the Blueprint, keeping layouts portable

---

## [v1.20.0] — 2026-06-09

### Added
- **Multi-surface panes** — save, restore, and import additional tabs (surfaces) within a pane using the `tab N:` Blueprint syntax

### Fixed
- **Ghostty fresh launch** — correct handling when Ghostty is running with no windows / all windows closed; close the restored default tab on a clean launch

### Changed
- **README** redesigned as a visual front page; Alfred guide documents cmux automation mode + Ghostty

---

## [v1.19.2] — 2026-06-06

### Added
- **`pop` in TUI shell** — typing `pop` inside `crex tui` shows usage guidance with examples
- **Workspace focus after pop** — selecting a workspace or template via `crex pop` now focuses the restored workspace automatically

### Fixed
- **Substring search** — "ola" now correctly finds "somosunaola" (exact substring matches always accepted alongside fuzzy)
- **Scattered match rejection** — fuzzy search rejects false positives where matched characters are too spread out
- **Search title cleanup** — shows only `🔍 filter` during search, `🐦‍🔥 crex` when idle (no clutter)
- **Workspace source tags** — `‹layout›` shown right after workspace name so source is always visible

---

## [v1.19.0] — 2026-06-05

### Added
- **Workspace-level search in crex pop** — individual workspaces are now searchable. Typing "drolosoft brain" shows the actual workspace directly, with a WORKSPACES section in results. Selecting one restores that single workspace from its layout. Workspaces are hidden in the default view (no clutter) and appear only when search matches

### Fixed
- **ZWJ emoji sanitization** — `sanitizeEmoji()` replaces complex ZWJ sequences where lipgloss and uniseg disagree on width, preventing line overflow in the picker

---

## [v1.18.0] — 2026-06-05

### Added
- **`crex pop` — instant workspace switcher** — centered floating picker with fuzzy search (sahilm/fuzzy), two-level drill-in (Tab/→ into layout workspaces), number keys 1-9, and fzf-style match highlighting. Works on both cmux and Ghostty
- **Shell hook for Ctrl+G** — `crex setup` offers to install a shell keybinding (zsh/bash/fish) that opens `crex pop` instantly from any terminal. Configurable key, idempotent install/uninstall
- **Direct launch shortcuts** — `crex pop morning` (restore layout), `crex pop ide .` (apply template), `crex pop --last` (most recent layout)
- **Fuzzy search dependency** — `github.com/sahilm/fuzzy` for fzf-style matching with scored results and match position highlighting

### Fixed
- **ZWJ emoji rendering** — complex emoji sequences (🕵🏼‍♀️, 🐦‍🔥, 🧞‍♂️) caused line wrapping due to lipgloss width miscounting. Added `sanitizeEmoji()` using grapheme cluster analysis (`rivo/uniseg`) to detect and replace problematic sequences
- **Accurate terminal width** — `termWidth()` helper uses `uniseg.StringWidth(ansi.Strip(s))` for grapheme-cluster-aware width measurement, replacing lipgloss.Width() where accuracy matters

---

## [v1.17.0] — 2026-05-28

### Added
- **IDE template redesign** — shelf layout with `nvim .` (70% top, focused), `lazygit` (bottom-left), terminal (bottom-right). Uses the new `split_ratio` feature for the 70/30 split
- **Split ratio in templates** — templates support `split down 30%:` syntax for non-equal splits. Applied via `cmux resize-pane` during template execution
- **Browser type in split panes** — templates support `split right browser:` syntax for browser pane creation

### Fixed
- **Template split targeting** — cmux `new-split` does not transfer focus to new panes. Templates now explicitly focus each new pane and track actual pane refs (from the tree) to handle cmux's position-based reindexing. Fixes shelf, quad, aside, and dashboard layouts
- **Template command deferral** — interactive commands (`nvim`, `lazygit`) are deferred until after all splits and resizes are applied. Prevents focus interference during pane creation

### Changed
- **README** — documented Ghostty split sizing limitation (always equal splits; `split_ratio` is cmux-only)

---

## [v1.16.0] — 2026-05-27

### Added
- **Geometry-aware save** — `crex save` now calls `cmux rpc pane.list` to read pane pixel positions and reconstructs the binary split tree (BSP) to infer correct split directions and ratios. An aside layout (left + stacked right) now saves as `split = "down"` instead of the old default `split = "right"`
- **Split ratio preservation** — saved layouts capture the split proportion (e.g. 70/30) and restore applies it via `cmux resize-pane`. Ratios near 50/50 are omitted to keep TOMLs clean
- **Optional `PaneGeometryProvider` interface** — backends that expose pane pixel geometry get automatic split inference; backends without it (Ghostty) fall back to the existing default behavior. Zero changes to the `Backend` interface

### Fixed
- **Browser pane command leak** — `mergeUserEdits` no longer copies stale terminal commands onto browser panes when pane types change between saves
- **Browser pane focus during restore** — after creating a browser pane, the restore now correctly focuses it so subsequent splits target the right region. Fixed for both cmux (index-based) and Ghostty (pane:N format)
- **AI tool binary names** — corrected process names for CodeBuddy (`codebuddy-cli`), Factory (`factory-droid`), and Qoder (`qodercli`)

### Changed
- **README rewrite** — scannable intro, product-first messaging, Ghostty badge

---

## [v1.15.0] — 2026-05-27

### Added
- **AI tool expansion to 15 tools** — full session resume for Claude Code, OpenCode, Codex, Amp, Gemini CLI, Copilot, and Grok Build. Process-aware detection for Cursor, Aider, Pi, Rovo Dev, Hermes Agent, CodeBuddy, Factory, and Qoder
- **Gemini CLI detection** — discovers sessions via SHA-256 project hash in `~/.gemini/tmp/`, resumes with `gemini --resume <id>`
- **Copilot detection** — matches workspace CWD against `~/.copilot/session-state/*/workspace.yaml`, resumes with `copilot --continue`
- **Grok Build detection** — queries `~/.grok/grok.db` (SQLite) for session by CWD, resumes with `grok --continue`
- **Fire phoenix icon** — new logo for README and Drolosoft website

### Changed
- **Repositioned as workspace management tool** — README updated to celebrate cmux's native session restore and clarify crex's role: named layout library, templates, Blueprints, and multi-backend support on top of cmux and Ghostty
- **New comparison section** — side-by-side table showing what cmux restores natively vs what crex adds

### Fixed
- **`crex update` rate limits** — added `User-Agent` header and `GITHUB_TOKEN`/`GH_TOKEN` support for authenticated GitHub API requests (5,000 req/hr vs 60 unauthenticated)

---

## [v1.14.0] — 2026-05-22

### Added
- **Revision-tracked snapshots** — layouts now carry a monotonic `revision` counter that increments on each content change. The watch daemon uses revision comparison instead of SHA-256 hashing for cheaper, more informative change detection. Log output includes the revision number
- **Stability-based shell readiness** — `waitForShellReady` now uses two-phase detection: CWD polling (phase 1) followed by state-diff stability polling (phase 2). Declares ready after 3 consecutive identical reads instead of a fixed 1-second sleep. Configurable via `stable_duration` in config.toml
- **EnsureWorkspace API** — new `EnsureWorkspace()` function with four policies: `CreateOnly`, `CreateOrReuse`, `ReuseOnly`, `ForceRecreate`. Encapsulates workspace detection + creation into a single call for both CLI restore and TUI
- **`crex update` command** — self-update via CLI (`crex update`) or TUI (`update`). Auto-detects install method (Homebrew, `go install`, manual) and runs the appropriate upgrade. Checks GitHub API for latest release before updating
- **Amp thread resume detection** — `save` now captures running [Amp](https://ampcode.com) sessions and emits `amp threads continue T-<id>` on restore. Each amp process keeps its per-thread log file open, which we read via the lsof pass that already runs for CWD detection — so detection is per-pid precise (two amp instances in the same CWD each resolve to their own thread) and adds zero extra subprocesses (contributed by [@Flo4604](https://github.com/Flo4604))
- **Playwright terminal locators** — new `scripts/e2e-helpers.js` module with `getByText()`, `waitForText()`, `waitForStable()`, `expectVisible()`, and `sendCommand()` for E2E tests
- **Feature inventory** — machine-readable `features.yaml` documenting 20 features across cmux and Ghostty backends
- **Golden phoenix icon** — new logo for README and Drolosoft website

---

## [v1.13.1] — 2026-05-14

### Fixed
- **Daemon fork-detach** — `crex watch --daemon` now re-execs as a child process with `setsid`, creating a new session with no controlling terminal (`PPID=1`, `TTY=??`). Previously it ran in the parent shell's foreground process group, blocking new shell tabs until interrupted with Ctrl+C ([#4](https://github.com/drolosoft/cmux-resurrect/issues/4), reported by [@sebafudi](https://github.com/sebafudi))
- **Shell hook backgrounding** — `crex watch --shell-hook` now emits `nohup ... &!` (zsh), `nohup ... & disown` (bash), and `nohup ... &` (fish) for defense in depth. Users who already added the hook should regenerate it with `crex watch --shell-hook`

---

## [v1.13.0] — 2026-05-14

### Added
- **Smart restore pre-detection** — compares existing tabs against the layout before showing prompts. Fresh terminals auto-restore with zero questions. Layouts that already match print "nothing to do." Prompts only appear when the choice leads to different outcomes
- **Skip/Fresh prompt** — when matching tabs exist, asks whether to leave them as-is or close and recreate from the layout (useful when saved commands like AI resume need to be re-sent)
- **Single-keypress CLI prompts** — raw terminal mode reads one key instantly without requiring Enter. Invalid keys are silently ignored; only Escape/q cancels

### Changed
- **Restore prompt flow** — reduced from always-2-questions to 0, 1, or 2 depending on tab state. Most common case (fresh terminal or matching tabs only) needs at most one prompt
- **`DetectRestoreState` function** — new detection engine computes matching/extras/missing tab counts and returns a `RestoreHint` that drives both CLI and TUI prompt logic

### Fixed
- **Raw mode newline alignment** — terminal state is now restored before printing newlines, preventing "Cancelled" from appearing at the wrong column
- **Invalid key cancellation** — pressing random keys at restore prompts no longer cancels the operation; only Escape, q, or Ctrl-C exits

---

## [v1.12.0] — 2026-05-14

### Added
- **Sync-based restore** — restore now intelligently syncs your session instead of blindly destroying and recreating tabs. Matching tabs (by title) are kept untouched in both replace and add modes — no more killing running Claude sessions or dev servers just to reopen them
- **Restore-mode prompt in TUI** — the interactive shell now shows a Replace/Add picker when running `restore <name>` without a pre-configured mode, matching the CLI picker behavior
- **Restore-mode prompt in CLI** — `crex restore <name>` now prompts for Replace/Add instead of silently defaulting to replace. Use `--mode replace` or `--mode add` to skip the prompt in scripts
- **UnpinWorkspace** — new backend method to unpin workspaces before closing, preventing "pinned can't close" errors during replace mode

### Changed
- **Replace mode** — now only closes workspaces NOT in the layout (instead of closing everything). Workspaces matching the layout are preserved. Pinned workspaces are automatically unpinned before closing
- **Add mode** — same skip-matching behavior, but extra workspaces are left alone (not closed)
- **Restore output labels** — CLI now shows "Syncing (replace)" / "Syncing (add)" to reflect the new non-destructive behavior

### Fixed
- **TUI confirmation false success** — `updateConfirm` no longer shows "Done" when the confirmation action wrote an error (e.g. failed delete). The error message is now shown alone without a misleading success indicator

---

## [v1.9.0] — 2026-05-06

### Added
- **AI session auto-detection** — `crex save` now detects running Claude Code, OpenCode, and Codex sessions and auto-populates resume commands in the layout. On restore, each AI session resumes exactly where it left off — zero configuration needed.
- **Dual-signal matching** — detection confirms both process CWD (via `ps`/`lsof`) and terminal surface title before assigning a resume command, eliminating false positives from shared directories
- **Any-pane detection** — AI sessions are detected regardless of pane position (main pane, split right, split down, etc.)

### Changed
- **Shell readiness** — replaced file-sentinel probes with silent CWD polling via the backend API; no `touch` commands, no temp files, no shell history pollution
- **Ghostty Send** — combined `input text` and `send key` into a single atomic AppleScript call, preventing commands from being lost when splits steal focus

### Fixed
- **Session IDs validated** — resume commands only include IDs matching `[a-zA-Z0-9_-]`, preventing malformed commands from corrupted session files
- **Codex session format** — supports both legacy (rollout JSON) and current (dated JSONL) Codex session storage, bounded to 30 days for performance

### Limitations
- AI sessions in split panes are detected only when the pane shares the workspace's working directory. If a split pane has `cd`'d to a different directory, detection cannot match it (per-pane CWD is not captured). For reliable detection, use one project directory per workspace.

---

## [v1.8.0] — 2026-05-06

### Added
- **Rename command** — rename saved layouts from CLI (`crex rename old new`) and TUI (`rename` with tab completion)
- **Shell readiness detection** — replaced fixed-delay timing with file-sentinel polling before sending pane commands; guarantees the shell is interactive regardless of startup time (.zshrc, oh-my-zsh, starship, nvm, etc.)

### Fixed
- **Pane commands lost during shell init** — commands sent to newly created panes could be swallowed if the shell was still sourcing its profile; the new readiness probe retries automatically until the shell responds

---

## [v1.7.0] — 2026-05-02

### Added
- **Restore workspace picker** — two-level layout → workspace selection with →/Tab to drill in, ←/Esc/Backspace to go back
- **Single-workspace restore** — select a specific workspace from a layout to restore just that one
- **`restore_mode` setting** — configure default restore behavior (`ask`, `replace`, `add`) via config or TUI (`settings restore-mode set/get/list`)
- **Digit jump** — press 1-9 in any browse list to jump to that item
- **Combined alt-screen picker** — layout selection and replace/add mode prompt in one clean full-screen program

### Changed
- **CLI restore picker** — replaced huh Select with BrowseModel for identical behavior in CLI and TUI
- **Mode prompt** — replaced raw stdin prompt with Bubble Tea model for proper Esc/arrow key handling

---

## [v1.6.2] — 2026-04-29

### Fixed
- **Restore pane focus** — saved layouts left `FocusTarget` at Go's zero value, causing `cmux focus-pane --pane pane:0` errors during restore of multi-pane workspaces

---

## [v1.6.1] — 2026-04-20

### Fixed
- **Pointer receiver consistency** — converted all `ShellModel` methods from value to pointer receivers, eliminating a latent split-brain bug where shared `*strings.Builder` state could diverge across Bubble Tea copies
- **Help text alignment** — ANSI escape codes no longer break column padding; padding is now computed from unstyled text width
- **Editor launch with spaces** — `$EDITOR` values containing arguments (e.g. `code --wait`) are now split correctly; `$VISUAL` is checked before falling back to `vi`
- **staticcheck QF1012** — replaced `WriteString(Sprintf(...))` with `fmt.Fprintf` in banner settings output

### Changed
- **Completion caching** — `store.List()` filesystem I/O is now cached with a 2-second TTL, keeping per-keystroke completions off disk; explicit `Invalidate()` after all mutation operations (save, delete, bp add/remove/toggle, import, export, template customize)
- **Completion sort order** — commands sorted alphabetically within category groups (Live, Layouts, Templates, Blueprint, Settings, Shell); `exit`/`quit` anchored at the end
- **Dead code removed** — `batchNonNil`, `layoutNames`, `templateNames`, `blueprintNames` helpers deleted

### Added
- Tests for `parseCommand` with `settings banner` subcommands, `padIcon` emoji width, and `resolveNameOrNumber` lookup

---

## [v1.6.0] — 2026-04-20

### Added
- Level-aware tab completion engine in the interactive shell — 3-level depth with icons, descriptions, and argument auto-completion
- Tab/Shift-Tab/Up/Down cycling through completion options; Escape navigates back through levels
- `settings` command group in the TUI — banner configuration moved under `settings > banner > set/get/list`
- Random phoenix-themed farewell messages on exit (15 variants)
- Command header shown in dim after dispatch so you always know what ran
- Usage errors keep the command in the prompt for easy retry
- Confirmation dialogs for destructive operations (`delete`, `bp remove`)
- Prompt always visible at top during browse and confirm modes

### Changed
- Banner commands reorganized from top-level `banner` to `settings banner` inside the TUI (CLI `crex banner` unchanged)
- Bare group commands (`bp`, `settings`) now show subcommands on Enter instead of "Unknown command"
- Shell prompt styled as green `crex` + orange `→`

### Fixed
- Stale completion lists no longer persist after typing or navigating away
- Tab cycling state preserved correctly when using Escape to navigate back

---

## [v1.5.1] — 2026-04-19

### Added
- Quick-start demo GIF showing setup, save, and list in a single flow

### Changed
- CLI output now adds trailing newline spacing for better readability in all contexts
- Shell alias generation updated to reflect the `crex` command name consistently

### Fixed
- Banner was invisible on dark terminal backgrounds — switched to an always-visible color
- Added missing vertical spacing around the banner in several output paths

---

## [v1.5.0] — 2026-04-18

### Added
- Interactive shell mode (`crex shell`) — a persistent REPL with history, prompt, and command dispatch
- `crex tui` — full Bubble Tea launcher with fuzzy filtering, arrow navigation, and action menu
- `crex setup` wizard — detects your terminal backend and writes a config file automatically
- `watch` daemon mode with `--daemon`, `--stop`, and `--status` flags; PID file and log rotation included
- Shell hook generation for zsh, bash, and fish via `crex watch --shell-hook`
- `blueprint` command (replaces `workspace`) with `bp` shorthand alias
- Backend-adaptive labels via `unitName()` — output reads naturally for both cmux and Ghostty users
- Browse model with arrow navigation, live filtering, and cursor highlight inside the shell

### Changed
- `workspace` subcommand renamed to `blueprint`; the old name is no longer supported
- All user-facing output now routes through `unitName()` for consistent backend-aware wording
- Replaced the previous TUI with the new two-level shell/browse architecture
- Bubbletea and Bubbles promoted to direct dependencies (were previously indirect)

### Fixed
- Setup config writer now calls `MkdirAll` before writing to avoid permission errors on fresh installs
- Shell output uses `tea.Println` to prevent inline rendering corruption in Bubble Tea context
- All `golangci-lint` warnings resolved so CI stays green

---

## [v1.4.0] — 2026-04-18

### Added
- Workspace `Description` field — persisted to the Blueprint file and merged on save without overwriting manual edits
- Adaptive theme system with configurable banner styles (light/dark/auto)
- Template shortcut flags for faster one-liner workspace creation from the CLI

### Changed
- `crex template show` output polished — cleaner layout, consistent spacing
- Gallery screenshots added to project docs

---

## [v1.3.0] — 2026-04-17

### Added
- Ghostty backend — save, restore, templates, Workspace Blueprints, watch, and dry-run all work on Ghostty via AppleScript
- Auto-detection of the active terminal; no flags or config changes required
- Backend-aware `--dry-run` — shows actual cmux CLI commands or Ghostty AppleScript depending on your terminal
- 13-method `Backend` interface providing a clean abstraction layer for current and future terminals
- Conditional branding: Ghostty users see just `crex`; cmux users see `crex (cmux-resurrect)`

### Changed
- All core operations delegated through the Backend interface, removing direct cmux assumptions from orchestration logic

---

## [v1.2.0] — 2026-04-17

### Added
- Built-in template gallery with 16 embedded workspace layouts (dev, web, data, quad, and more)
- `crex template list` — browse available templates with category, icon, and description
- `crex template show <name>` — display an ASCII diagram of any template layout
- `crex template use <name>` — one-shot workspace creation from a gallery template
- `crex template customize <name>` — copy a gallery template into your Blueprint for local editing
- `FocusTarget` support in the orchestrator for complex layouts (e.g. quad) that need a specific pane focused on launch
- Tag-based completion and styled help output for the template command group

### Changed
- `DefaultTemplates` simplified to `dev` + `single`; the full gallery is now resolved from the embedded package
- `ws add` completion and help updated to reference the template gallery

### Fixed
- `parseTemplatePaneLine` now initializes `FocusTarget` to `-1` to avoid false-zero confusion

---

## [v1.1.1] — 2026-04-15

### Changed
- README: added Blueprint Markdown format snippet showing the actual file structure
- README: added save-my-day screenshot to the Save & Restore section
- README: updated star counts for cmux (14K+) and tmux-resurrect (12.7K) references
- README: one-liner Homebrew install block added; "Try it" order corrected (save before restore)
- README: added macOS-only platform note and data file location
- README: removed unverifiable marketing claim

---

## [v1.1.0] — 2026-04-14

### Added
- Shell completion for bash, zsh, fish, and PowerShell via `crex completion <shell>`

---

## [v1.0.5] — 2026-04-11

### Added
- Buy Me a Coffee support link and GitHub funding config
- Project logo (phoenix) in the README header
- Import success screenshot in the README

### Changed
- Example layout renamed from `work`/`demo` to `my-day` across all docs, help text, and demo recordings
- YouTube demo URL updated to match the new `my-day` layout recording
- CI: switched to golangci-lint v2 built from source for Go 1.26 compatibility

---

## [v1.0.4] — 2026-04-02

### Fixed
- Help text clarified the relationship between `crex` and `cmux-resurrect`, including the `go install` symlink step

---

## [v1.0.3] — 2026-04-02

### Changed
- Help text updated to note that both `crex` and `cmux-resurrect` are valid command names after installation

---

## [v1.0.2] — 2026-04-02

### Changed
- Both `crex` and `cmux-resurrect` binary names are now installed in all installation methods (Homebrew, `go install`)
- README installation instructions unified around the `crex` binary name

---

## [v1.0.1] — 2026-04-02

### Changed
- Moved entrypoint to `cmd/crex` so the binary installs as `crex` consistently across all package managers

---

## [v1.0.0] — 2026-04-02

Initial public release.

### Added
- `crex save <name>` — snapshot all open cmux windows and panes into a named Blueprint file
- `crex restore <name>` — recreate a saved workspace from a Blueprint, including split layout and pane focus
- `crex import-from-md` — create a live workspace directly from a Blueprint Markdown file
- `crex watch` — background file-watcher that auto-imports on Blueprint changes
- `crex ls` — list saved workspaces with metadata
- `crex delete <name>` — remove a saved workspace
- `--dry-run` flag — preview the exact commands that would run without making any changes
- `--workspace-file` global flag — point crex at a custom Blueprint location
- ASCII banner and styled help output
- Interactive restore picker for selecting among saved workspaces
- Workspace Blueprint format (Markdown-based, human-readable and hand-editable)
- Homebrew tap (`drolosoft/tap/cmux-resurrect`) and GoReleaser release workflow
- Cross-platform compilation targets (macOS arm64/amd64, Linux arm64/amd64)
- Shell completion scaffolding

### Fixed
- Restore now targets split surfaces explicitly and preserves the caller's active workspace
- Sync reliability improved: workspace refs, deferred rename, and pin support all stabilized
- Double-`v` in the version string output corrected

---

[v1.6.1]: https://github.com/drolosoft/cmux-resurrect/releases/tag/v1.6.1
[v1.6.0]: https://github.com/drolosoft/cmux-resurrect/releases/tag/v1.6.0
[v1.5.1]: https://github.com/drolosoft/cmux-resurrect/releases/tag/v1.5.1
[v1.5.0]: https://github.com/drolosoft/cmux-resurrect/releases/tag/v1.5.0
[v1.4.0]: https://github.com/drolosoft/cmux-resurrect/releases/tag/v1.4.0
[v1.9.0]: https://github.com/drolosoft/cmux-resurrect/releases/tag/v1.9.0
[v1.8.0]: https://github.com/drolosoft/cmux-resurrect/releases/tag/v1.8.0
[v1.7.0]: https://github.com/drolosoft/cmux-resurrect/releases/tag/v1.7.0
[v1.6.2]: https://github.com/drolosoft/cmux-resurrect/releases/tag/v1.6.2
[v1.3.0]: https://github.com/drolosoft/cmux-resurrect/releases/tag/v1.3.0
[v1.2.0]: https://github.com/drolosoft/cmux-resurrect/releases/tag/v1.2.0
[v1.1.1]: https://github.com/drolosoft/cmux-resurrect/releases/tag/v1.1.1
[v1.1.0]: https://github.com/drolosoft/cmux-resurrect/releases/tag/v1.1.0
[v1.0.5]: https://github.com/drolosoft/cmux-resurrect/releases/tag/v1.0.5
[v1.0.4]: https://github.com/drolosoft/cmux-resurrect/releases/tag/v1.0.4
[v1.0.3]: https://github.com/drolosoft/cmux-resurrect/releases/tag/v1.0.3
[v1.0.2]: https://github.com/drolosoft/cmux-resurrect/releases/tag/v1.0.2
[v1.0.1]: https://github.com/drolosoft/cmux-resurrect/releases/tag/v1.0.1
[v1.0.0]: https://github.com/drolosoft/cmux-resurrect/releases/tag/v1.0.0
[v1.12.0]: https://github.com/drolosoft/cmux-resurrect/releases/tag/v1.12.0
[v1.13.0]: https://github.com/drolosoft/cmux-resurrect/releases/tag/v1.13.0
[v1.13.1]: https://github.com/drolosoft/cmux-resurrect/releases/tag/v1.13.1
[v1.14.0]: https://github.com/drolosoft/cmux-resurrect/releases/tag/v1.14.0
[v1.15.0]: https://github.com/drolosoft/cmux-resurrect/releases/tag/v1.15.0
[v1.16.0]: https://github.com/drolosoft/cmux-resurrect/releases/tag/v1.16.0
[v1.17.0]: https://github.com/drolosoft/cmux-resurrect/releases/tag/v1.17.0
[v1.18.0]: https://github.com/drolosoft/cmux-resurrect/releases/tag/v1.18.0
[v1.19.0]: https://github.com/drolosoft/cmux-resurrect/releases/tag/v1.19.0
[v1.19.2]: https://github.com/drolosoft/cmux-resurrect/releases/tag/v1.19.2
[v1.20.0]: https://github.com/drolosoft/cmux-resurrect/releases/tag/v1.20.0
[v1.21.0]: https://github.com/drolosoft/cmux-resurrect/releases/tag/v1.21.0
[v1.21.1]: https://github.com/drolosoft/cmux-resurrect/releases/tag/v1.21.1
[v1.22.0]: https://github.com/drolosoft/cmux-resurrect/releases/tag/v1.22.0
[v1.22.1]: https://github.com/drolosoft/cmux-resurrect/releases/tag/v1.22.1
[v1.22.2]: https://github.com/drolosoft/cmux-resurrect/releases/tag/v1.22.2
[v1.23.0]: https://github.com/drolosoft/cmux-resurrect/releases/tag/v1.23.0
[v1.24.0]: https://github.com/drolosoft/cmux-resurrect/releases/tag/v1.24.0
[v1.30.0]: https://github.com/drolosoft/cmux-resurrect/releases/tag/v1.30.0
[v1.29.2]: https://github.com/drolosoft/cmux-resurrect/releases/tag/v1.29.2
[v1.29.1]: https://github.com/drolosoft/cmux-resurrect/releases/tag/v1.29.1
[v1.29.0]: https://github.com/drolosoft/cmux-resurrect/tree/v1.29.0
[v1.28.1]: https://github.com/drolosoft/cmux-resurrect/releases/tag/v1.28.1
[v1.28.0]: https://github.com/drolosoft/cmux-resurrect/releases/tag/v1.28.0
[v1.27.2]: https://github.com/drolosoft/cmux-resurrect/releases/tag/v1.27.2
[v1.27.1]: https://github.com/drolosoft/cmux-resurrect/releases/tag/v1.27.1
[v1.27.0]: https://github.com/drolosoft/cmux-resurrect/releases/tag/v1.27.0
[v1.26.1]: https://github.com/drolosoft/cmux-resurrect/releases/tag/v1.26.1
[v1.26.0]: https://github.com/drolosoft/cmux-resurrect/releases/tag/v1.26.0
[v1.25.0]: https://github.com/drolosoft/cmux-resurrect/releases/tag/v1.25.0
