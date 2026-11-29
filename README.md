# SSH Manager

A terminal (TUI) SSH session manager for Linux, a keyboard and mouse driven
counterpart of MobaXterm in the style of htop, btop and lazydocker.

```
 SSH MANAGER                                     + New   Split screen   Upload   Transfers   Help
╭─ SESSIONS ───── + ╮ ● Production [1]  ×   ● Web Server [2]  ×   ● Database [3]  ×
│ ● Production      │╭ 1 ● Production — root@10.0.0.5 ──────╮╭ 2 ● Web Server — admin@web ─────────╮
│ ● Web Server      ││  0[||||||        12.4%]  Tasks: 91    ││$ systemctl status nginx             │
│ ● Database        ││  Mem[||||||||  1.2G/3.8G]             ││● nginx.service                      │
│ ● Backup          ││  PID USER  CPU% COMMAND               ││   Active: active (running)          │
│                   │╰───────────────────────────────────────╯╰─────────────────────────────────────╯
│                   │╭ 3 ● Database — root@db ───────────────────────────────────────────────────────╮
│ Right click for…  ││$ df -h                                                                      │
╰───────────────────╯╰─────────────────────────────────────────────────────────────────────────────╯
 TERMINAL  Ctrl+Space Command mode  N New  S Split  U Upload  ? Help                     3 connected
```

## Features

- **Saved sessions** with a colored state indicator (green connected, yellow
  connecting, red error, grey disconnected), a right-click context menu (New,
  Connect, Disconnect, Edit, Duplicate, Delete) and double-click to connect.
- **Authentication**: password, private key, SSH agent and passphrase
  protected keys. Passwords/passphrases go to the **system keyring** (Secret
  Service / libsecret). If no keyring is available you are told so and nothing
  is written to disk.
- **Host key verification** is never disabled: OpenSSH's `known_hosts`
  checking is used and unknown keys are confirmed in a dialog.
- **Tabs** for every open session, unlimited in number, switchable with mouse
  and keyboard, scrollable when they do not fit.
- **Duplicate session**: right-click a tab or a terminal pane and choose
  *Duplicate session* (or press Shift+T in command mode) to open another,
  independent connection to the same server in a new tab. A password typed
  for the original connection is reused, so no second prompt appears.
- **Split screen** with 1, 2 (side by side or stacked), 3 or 4 (2x2)
  terminals, resizable with the mouse or keyboard, maximize/restore, remove
  pane, all without restarting sessions.
- **Full terminal emulation** (xterm-256color): ANSI/VT sequences, 256 colors
  and true color, UTF-8 and wide characters, alternate screen, scrollback,
  bracketed paste, mouse reporting to remote programs. htop, btop, vim, nano,
  tmux, less, mc and top work as expected.
- **SCP uploads** of files and whole directories from a local file browser,
  with progress bar, percentage, bytes, speed, status and cancel. Uploads run
  in the background and reuse the authenticated connection of the session.
- **Copy & paste**: drag to select (copied via OSC 52 and xclip/wl-copy),
  middle click or `p` to paste, native terminal paste (bracketed).
- **Configurable key bindings**, XDG configuration, layout remembered between
  runs.

## Requirements

- Linux (also WSL), a terminal with mouse support (Windows Terminal, GNOME
  Terminal, Konsole, kitty, Alacritty, WezTerm, tmux…)
- OpenSSH client 8.4 or newer (`ssh`, `scp`)
- Optional: `libsecret-tools` (`secret-tool`) plus a Secret Service provider
  such as gnome-keyring or KeePassXC to remember passwords

## Installation

### Download a release

Ready-made packages for amd64 and arm64 are attached to every
[GitHub release](https://github.com/MRwaluss/SSH_Manager/releases):

```sh
# Debian / Ubuntu (also WSL)
sudo apt install ./ssh-manager_1.1.0_amd64.deb

# any other distribution
tar -xzf ssh-manager_1.1.0_linux_amd64.tar.gz
sudo install -m755 ssh-manager /usr/local/bin/
```

### Build from source

Requirements: Go 1.22 or newer, `make`, and `dpkg-deb` for the package. There
are no third-party Go modules, so the build works offline.

```sh
git clone https://github.com/MRwaluss/SSH_Manager.git
cd SSH_Manager
make build                    # -> build/ssh-manager (static binary)
make test                     # run the tests
sudo make install             # -> /usr/local/bin/ssh-manager
make deb                      # -> dist/ssh-manager_1.1.0_amd64.deb
make deb VERSION=1.1.0 GOARCH=arm64   # other version / architecture
sudo apt install ./dist/ssh-manager_1.1.0_amd64.deb
```

On Ubuntu/Debian/WSL, Go can be installed with `sudo apt install golang-go`
(check `go version` ≥ 1.22) or from https://go.dev/dl/.

### Publishing a release

Releases are built by GitHub Actions (`.github/workflows/release.yml`). Push
a version tag and the workflow tests the code, builds the `.deb` and `.tar.gz`
packages for amd64 and arm64 and attaches them to a new release:

```sh
git tag v1.1.0
git push origin v1.1.0
```

## Usage

Run `ssh-manager`. The interface has two modes:

| Mode | How | What happens to keys |
|------|-----|----------------------|
| TERMINAL | default when a session is open | every key (Ctrl+C, Ctrl+D, Ctrl+Z, F-keys, arrows…) goes to the active SSH session |
| COMMAND | press **Ctrl+Space** | single keys control the manager; **Esc** returns to TERMINAL |

Press Ctrl+Space twice to send Ctrl+Space itself to the remote program.

Default command-mode keys:

| Key | Action | Key | Action |
|-----|--------|-----|--------|
| N | new session | Tab / Shift+Tab | next / previous tab |
| Enter, C | connect selected session | 1…9 | jump to tab |
| E / D / Delete | edit / duplicate / delete session | J / K | move in session list |
| S | split screen dialog | arrows | focus pane |
| M | maximize / restore pane | Shift+H/J/K/L | resize panes |
| Shift+X | remove pane (session keeps running) | U | upload files (SCP) |
| T | transfers | W | close session |
| R | reconnect | Shift+D | disconnect |
| Shift+T | duplicate active session (new tab) | | |
| B | show / hide sidebar | < / > | sidebar width |
| PgUp / PgDn | scrollback | Y / P | copy selection / paste |
| ? or F1 | help | Q | quit |

Mouse: click to select or focus, double-click a session to connect,
right-click for context menus, drag the sidebar border or pane borders to
resize, wheel to scroll. When a remote program uses the mouse (htop, mc,
vim with `mouse=a`), clicks go to it; hold Shift or use command mode to
select text instead.

## Files

| Path | Contents |
|------|----------|
| `~/.config/ssh-manager/config.yaml` | preferences and key bindings |
| `~/.config/ssh-manager/sessions.yaml` | saved sessions (host, port, user, auth method, key path) |
| `~/.local/state/ssh-manager/state.yaml` | last used split layout |
| `~/.local/state/ssh-manager/ssh-manager.log` | log (never contains secrets) |
| `$XDG_RUNTIME_DIR/ssh-manager/` | private sockets (askpass broker, SSH control sockets) |
| `~/.local/share/ssh-manager/` | reserved for application data |

`ssh-manager --paths` prints the paths in use. Example `config.yaml`:

```yaml
ui:
  sidebar_visible: true
  sidebar_width: 26
  true_color: "auto"        # auto, true or false
terminal:
  scrollback_lines: 10000
ssh:
  server_alive_interval: 15
keys:
  prefix: "ctrl+space"      # e.g. "ctrl+a", "ctrl+]"
  help: "?,f1"              # several keys separated by commas
  split_screen: "s"
```

## Development

```sh
make test          # unit and application tests
make race          # tests with the race detector
make fuzz          # fuzz the terminal emulator
make integration   # end-to-end tests against a real sshd (needs sshd, tmux, gcc, htop, vim)
```

See [ARCHITECTURE.md](ARCHITECTURE.md) and [PLAN.md](PLAN.md).
