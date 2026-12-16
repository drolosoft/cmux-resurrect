[Home](../README.md) > Auto-Save

# 🍎 Auto-Save with launchd

The `watch` command runs as a macOS service, auto-saving when your terminal multiplexer is active.

> **Note:** The launchd service below uses the cmux socket for activation. Ghostty users can run `crex watch` directly from their shell or `.zprofile`.

## Install the Service

```sh
make install-service    # → ~/Library/LaunchAgents/com.crex.watch.plist
make uninstall-service  # remove it
```

## How It Works

- ⏱️ Runs `crex watch autosave --interval 5m`
- 🔌 Only starts when `/tmp/cmux.sock` exists (cmux backend; see note above for Ghostty)
- 📄 Logs to `/tmp/crex-watch.log`
- 🛡️ Throttles restarts to every 30s
- 🔗 Content-hash deduplication — no duplicate files when layout hasn't changed

## Daemon Mode (v1.5.0+)

The watch command now supports a built-in daemon mode — no launchd plist needed.

```sh
crex watch --daemon             # start background auto-persistence
crex watch --status             # check if the daemon is running
crex watch --stop               # stop the daemon
```

### Default save name

When you run `crex watch` without a name, it saves under **`autosave`**. To recover:

```sh
crex restore autosave           # after a reboot: bring back the last autosave
crex rescue                     # after a crash: bring back only what disappeared
```

To auto-save under a specific name instead:

```sh
crex watch my-project --daemon  # saves as "my-project" instead of "autosave"
```

How it works:
- PID file at `~/.config/crex/crex.pid`
- Logs to `~/.config/crex/watch.log` (1 MB rotation, one `.old` backup)
- Content-hash deduplication (same as foreground mode) — identical layouts are never saved twice
- cmux workspace groups are saved too, and a change only in groups (a rename, a fold, a workspace moved to another group) bumps the revision
- Set `CREX_NO_WATCH=1` to prevent auto-start from shell hooks

## History

The autosave holds the session as it is now. When a crash closes half of it, the next save holds the other half. For that reason `crex watch` keeps the version it is about to replace, the one it finds when it starts included, in a folder next to the layouts:

```
~/.config/crex/layouts/history/autosave/20261114T092502.118Z.toml
```

- One folder per layout name, one file per version, named after the time it was saved (UTC)
- A version is kept only when the new one would lose or change something: a workspace, a pane, a folder, a command, a group. Selecting another workspace, resizing a split or a title that changes by itself add nothing
- Versions are kept for 7 days, and the newest 20 of each layout stay whatever their age. Change the days with [`history_days`](configuration.md#autosave-history); `0` turns the history off
- `crex rename` moves the history to the new name. `crex delete` leaves it there until it expires
- `crex list` does not show these files. Each one is a normal layout: copy it to the layouts folder under another name to restore it whole

## Rescue

When a crash, an update or a wrong click closes several workspaces at once:

```sh
crex rescue                     # list what is missing, ask, restore it
crex rescue --dry-run           # list it and print the commands, change nothing
crex rescue --yes               # do not ask
crex rescue my-project          # look in the history of another autosave
```

```
🛟 3 workspaces disappeared at once
   Last saved together Nov 14 09:25 (2h ago)

   mail  ~/mail
   Work
     api  ~/git/api  (2 panes)
     web  ~/git/web

Restore them? What is open now stays open. [y/N]
```

How it decides:

- It goes back through the saved versions and stops at the latest one where two or more workspaces were last seen together. Workspaces you closed one at a time, in different saves, are not offered
- Everything open now is left out, in any window. A workspace counts as open when it has the same id, or the same title and folder, so one you already opened again by hand is not duplicated
- Nothing is closed. The missing workspaces come back with their groups, panes, folders and commands, AI sessions included
- crex cannot tell a crash from closing a whole window or group on purpose. That is why it shows the list and asks

It works on cmux and on Ghostty, where it restores tabs. It needs `crex watch` to have been running before the crash. Versions saved before v1.30.0 have no workspace ids, and are compared by title and folder.

### Shell Hook (auto-start on login)

Generate a shell snippet that starts the daemon automatically:

```sh
crex watch --shell-hook                 # preview the snippet
crex watch --shell-hook >> ~/.zshrc     # install for zsh
crex watch --shell-hook >> ~/.bashrc    # install for bash
```

Fish users: `crex watch --shell-hook | source` or add to `config.fish`.

The hook is idempotent — it checks the PID file before starting a new daemon.

## Troubleshooting

Check if the service is running:
```sh
launchctl list | grep crex
```

View logs:
```sh
tail -f /tmp/crex-watch.log
```

Check daemon status:
```sh
crex watch --status
```

View daemon logs:
```sh
tail -f ~/.config/crex/watch.log
```

Kill a stale daemon:
```sh
crex watch --stop
# If PID file is stale, remove it:
rm ~/.config/crex/crex.pid
```

---

See also: [Configuration](configuration.md) | [Commands](commands.md)
