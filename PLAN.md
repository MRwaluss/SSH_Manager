# Implementation plan

Each stage ended with `go vet`, the unit tests of the touched packages and,
from stage 3 on, manual or automated runs against a real `sshd`.

| # | Stage | Result | Verification |
|---|-------|--------|--------------|
| 1 | Project and architecture | Go module, package layout, Makefile, docs | `go build ./...` |
| 2 | Basic TUI | canvas, boxes, differential renderer, raw mode, alternate screen, header, sidebar, tab bar, status bar, too-small screen | `internal/tui` tests, tmux capture |
| 3 | Interactive terminal over SSH | PTY manager, xterm emulator (SGR, 256/true color, UTF-8, wide chars, scroll regions, alt screen, modes, replies), native `ssh` on a PTY | `internal/vt`, `internal/pty`, `internal/sshconn` tests, fuzzing, htop/vim/top/tmux over real sshd |
| 4 | Saved session manager | model, validation, `sessions.yaml`, status indicator | `internal/session` tests |
| 5 | Tabs | tab manager, switching, closing, reconnect, scrolling bar, state preserved | `internal/tabs`, app tests |
| 6 | Mouse and context menus | SGR mouse parsing, hit testing, sidebar/tab/pane menus, double click, routing to remote apps | `internal/input`, app tests, htop "F10 Quit" click over real sshd |
| 7 | Split screen | 1/2/2/3/4 layouts, dialog, focus, resize (keys and drag), maximize, remove pane | `internal/layout`, app tests (sessions not restarted) |
| 8 | Session forms | form widgets, new/edit, validation, key file picker | app tests |
| 9 | Secure credentials | Secret Service via `secret-tool`, memory cache, askpass broker, host key dialog | `internal/credentials` tests, app tests (nothing on disk) |
| 10 | File browser and SCP | local browser with multi-select, background uploads with progress/speed/cancel, ControlMaster reuse | `internal/filebrowser`, `internal/scp` tests, real upload of names with spaces, quotes and `$()` |
| 11 | Tests, optimization, documentation | race detector, fuzzing, end-to-end script, README/ARCHITECTURE, man page, `.deb` | `make test race fuzz integration deb` |

## Test overview

- **Unit tests** in every package. Notable ones:
  - emulator behavior;
  - YAML round trips;
  - argument building, including hostile host names and paths;
  - progress parsing;
  - layout geometry.
- **Application tests** (`internal/app`) run the real application logic
  against a fake `ssh`. They cover:
  - password prompt, wrong password and reconnect;
  - host key reject/accept;
  - forms;
  - tabs, split, maximize and pane removal, with process IDs checked so that
    no session is restarted;
  - mouse menus, selection and copy;
  - prefix/terminal key routing;
  - upload dialog defaults.
- **Fuzzing** of the terminal emulator with arbitrary remote output.
- **End-to-end tests** (`test/integration/run.sh`) against an unprivileged
  `sshd`, driving the real binary in tmux. They cover:
  - key and passphrase authentication, host key dialog;
  - htop including a mouse click, vim with UTF-8, Ctrl+C;
  - four sessions in a 2×2 split, maximize, remove pane;
  - SCP of a directory and files with special characters, checked
    byte-for-byte;
  - persistence after restart.

## Possible extensions (not implemented, by design)

Download via SCP, SFTP browser, port forwarding UI, session folders, themes,
import from `~/.ssh/config` or MobaXterm. The module boundaries above
(transfer manager, file browser, layout, key map) are where they would plug
in.
