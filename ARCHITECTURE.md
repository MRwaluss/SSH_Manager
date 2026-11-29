# Architecture

## Technology choices

**Go, standard library only.** The project has no third-party modules. Bubble
Tea and Lip Gloss were the preferred stack. They were replaced for these
reasons:

1. *Embedded terminals.* Bubble Tea has no terminal emulator. Its renderer
   turns the whole view into one string every frame and diffs lines. For four
   live terminals (htop refreshing, `cat` of a large file) that means
   rebuilding and re-parsing large ANSI strings at the frame rate. This
   project instead uses a cell-based canvas with a differential renderer,
   which redraws only the cells that changed.
2. *Input routing.* Raw key bytes must reach remote programs unchanged
   (Ctrl+Space, Alt combinations, F-keys, SGR mouse reports, bracketed
   paste). Bubble Tea's key model normalizes input before the application
   sees it, which makes exact pass-through difficult.
3. *Build environment.* The environment used to build the project had no
   access to the Go module proxy. A dependency-free design builds offline
   into one static binary.

**Native OpenSSH instead of a Go SSH library.** Each session runs the
system `ssh` client on its own PTY. That gives:

- `known_hosts` and host key checking exactly as in a normal terminal. The
  application never alters `StrictHostKeyChecking`.
- `~/.ssh/config`, ProxyJump, agents, FIDO keys and certificates.
- No reimplementation of security-critical code.

**SCP** uses the native `scp` (`-s`, SFTP protocol, when OpenSSH ≥ 8.7). It
reuses the authenticated **ControlMaster** socket of the target session, so
uploads need no second login.

## Process model

```
┌─────────────────────────── ssh-manager (one process) ────────────────────────────┐
│                                                                                  │
│  stdin reader ──► raw bytes ──┐                                                  │
│                               ▼                                                  │
│                      ┌──────────────────┐   draw (≤60 fps)   ┌────────────────┐  │
│  SIGWINCH ─────────► │  event loop      │ ─────────────────► │ canvas + diff  │──┼─► stdout
│                      │  (all UI state)  │                    │ renderer (tui) │  │
│  conn events ──────► │                  │                    └────────────────┘  │
│  askpass prompts ──► │                  │                                        │
│  transfer updates ─► └──────────────────┘                                        │
│         ▲                                                                        │
│  ┌──────┴───────┐   per tab: PTY reader ─► vt.Terminal (locked)                  │
│  │ askpass      │            PTY writer ◄─ keys / mouse / responses              │
│  │ broker (unix │            waiter     ─► status events                         │
│  │ socket)      │◄── `ssh-manager` re-executed by ssh as SSH_ASKPASS / LocalCommand
│  └──────────────┘                                                                │
└──────────────────────────────────────────────────────────────────────────────────┘
          │ PTY                         │ PTY (progress meter)
       ssh -t … host               scp -s … (ControlPath of the session)
```

- **One goroutine owns all UI state** (the event loop in `internal/app`).
  Background goroutines (PTY readers and writers, process waiters, the askpass
  server, SCP transfers) only send events or write into a `vt.Terminal`,
  which has its own mutex.
- **Rendering is decoupled from output.** PTY readers feed the emulator at
  full speed and only "poke" the loop. The loop redraws at most every 16 ms
  and only what changed, so a fast-scrolling session cannot starve the UI or
  the other sessions.
- **Writes to a session never block the UI.** Each connection has a writer
  goroutine with a buffered queue.

### Authentication prompts (askpass broker)

`ssh` and `scp` are started with `SSH_ASKPASS=<ssh-manager>`,
`SSH_ASKPASS_REQUIRE=force`, a private Unix socket path and a random
per-process token. When OpenSSH needs a password or passphrase, or a
confirmation of an unknown host key, it runs `ssh-manager`. That process
connects to the socket and the prompt reaches the event loop:

1. For password and passphrase prompts, the first prompt is answered from the
   keyring or the in-memory cache, if a secret is stored.
2. Otherwise, or after a rejected answer, a modal dialog asks the user. For
   unknown host keys, "Reject" is the default button.
3. A secret typed by the user is saved (keyring if requested, otherwise
   memory) only after a successful login.

The connected state is detected by `LocalCommand` (which OpenSSH runs after
authentication) calling `ssh-manager __notify connected`. The appearance of
the control socket is used as a fallback.

## Packages

| Module (requirement) | Package | Responsibility |
|---|---|---|
| Application core | `internal/app` | event loop, actions, modals, drawing of all components |
| TUI renderer | `internal/tui` | canvas, boxes and text, differential renderer, raw mode / alternate screen of the host terminal |
| Keyboard and mouse event handler | `internal/input` | decoding of keys, SGR/X10 mouse, bracketed paste; key-binding names |
| Terminal emulator | `internal/vt` | xterm-compatible parser and screen, scrollback, modes, mouse/key/paste encoding |
| Character cells | `internal/cell` | colors, attributes, cells, Unicode width |
| PTY manager | `internal/pty` | `/dev/ptmx` allocation, process start in a new session, resize, termios |
| SSH connection manager | `internal/sshconn` | ssh/scp argument building, connection lifecycle and state, askpass broker |
| Session manager | `internal/session` | saved session model, validation, `sessions.yaml` |
| Tab manager | `internal/tabs` | open sessions, active tab, tab bar layout and scrolling |
| Split layout manager | `internal/layout` | layouts, pane rectangles, focus movement, dividers, maximize, remove pane |
| File browser | `internal/filebrowser` | local directory listing, navigation, multi-selection |
| SCP transfer manager | `internal/scp` | background uploads, progress parsing, speed, cancel |
| Configuration manager | `internal/config` | XDG paths, YAML subset, `config.yaml`, `state.yaml`, key maps, atomic writes |
| Credential storage | `internal/credentials` | Secret Service via `secret-tool`, in-memory cache |

## Keyboard and mouse routing

- **TERMINAL mode**: every key goes to the active pane's session as raw
  bytes. Exceptions:
  - the configurable prefix key (default Ctrl+Space, byte NUL);
  - cursor keys, which are re-encoded for DECCKM (application cursor mode).
- **COMMAND mode**: keys are looked up in the key map. Digits jump to tabs.
  Esc returns to TERMINAL mode.
- **Mouse**: events on UI elements (sidebar, tabs, header, status bar,
  dividers, modals) are handled by the manager. Inside a terminal pane:
  - a click on an inactive pane only focuses it;
  - if the remote program enabled mouse tracking, events are translated to
    pane coordinates and encoded in the requested format (X10, UTF-8, SGR or
    URXVT);
  - otherwise the manager handles them: text selection, scrollback, context
    menu. Shift bypasses remote tracking.
- The host terminal reports all mouse motion (mode 1003) only while the
  focused program asks for it.

## Security

- Secrets travel only through pipes, never through the command line or the
  environment:
  - askpass answers go over a 0600 Unix socket inside a 0700 runtime
    directory, guarded by a per-process token;
  - `secret-tool` receives secrets on stdin.
- No shell is ever involved in starting `ssh` or `scp`. Arguments go straight
  to `exec`, after `--`. Host and user names are validated so they cannot be
  read as options. SCP remote paths are passed verbatim in SFTP mode and
  shell-quoted only for the legacy protocol.
- Host key verification is the user's OpenSSH configuration. Unknown keys
  must be confirmed, and changed keys are rejected by OpenSSH.
- Configuration files are written atomically with mode 0600. The log never
  contains prompts' answers.
- Pasted text has ESC removed before it is wrapped in bracketed-paste
  markers, so a paste cannot inject escape sequences.
- The terminal emulator is fuzz-tested against arbitrary remote output.

## Error handling and resources

- Unexpected disconnections are detected through `ServerAliveInterval`
  (default 15 s) and the ssh exit status (255 means error). The tab keeps its
  history and can be reconnected in place.
- Closing a tab or quitting sends SIGHUP/SIGTERM to the session's process
  group and SIGKILL after 3 s. The application waits for its children and
  removes control sockets.
- Terminal state is restored on exit, on SIGTERM/SIGHUP and on panics.
