#!/usr/bin/env bash
# End-to-end tests of ssh-manager against a real OpenSSH server.
#
# Starts an unprivileged sshd on 127.0.0.1, runs ssh-manager inside tmux,
# drives it with keystrokes and SGR mouse events and checks the screen and
# the file system. Requires: sshd, ssh, scp, tmux, gcc, htop, vim.
#
# Usage: test/integration/run.sh [path/to/ssh-manager]
set -u
HERE=$(cd "$(dirname "$0")" && pwd)
BIN=$(readlink -f "${1:-$HERE/../../build/ssh-manager}")
PORT=${SSHM_TEST_PORT:-2299}
W=$(mktemp -d /tmp/sshm-it.XXXXXX)
USER_NAME=$(id -un)
PASS=0; FAIL=0

for tool in sshd:/usr/sbin/sshd ssh scp tmux gcc htop vim; do
  name=${tool%%:*}; path=${tool#*:}
  if ! command -v "$path" >/dev/null 2>&1; then echo "SKIP: $name not installed"; exit 0; fi
done

# OpenSSH reads ~/.ssh/known_hosts from the passwd home directory (not
# $HOME), so remove the throw-away test host key from it before and after.
forget_hostkey() { ssh-keygen -R "[127.0.0.1]:$PORT" -f "$REAL_HOME/.ssh/known_hosts" >/dev/null 2>&1; rm -f "$REAL_HOME/.ssh/known_hosts.old"; }
REAL_HOME=$(getent passwd "$(id -u)" | cut -d: -f6)

cleanup() {
  forget_hostkey
  tmux -L sshm-it kill-server 2>/dev/null
  [ -f "$W/sshd.pid" ] && kill "$(cat "$W/sshd.pid")" 2>/dev/null
  rm -rf "$W"
}
trap cleanup EXIT

ok()   { echo "  PASS: $1"; PASS=$((PASS+1)); }
bad()  { echo "  FAIL: $1"; FAIL=$((FAIL+1)); [ -n "${2:-}" ] && echo "$2" | sed 's/^/      | /' | head -45; }
check() { # check <description> <pattern> -- screen must contain pattern
  local s; s=$(screen)
  if grep -qF -- "$2" <<<"$s"; then ok "$1"; else bad "$1" "$s"; fi
}
screen() { tmux -L sshm-it capture-pane -p -t app; }
key()  { tmux -L sshm-it send-keys -t app "$@"; sleep 0.3; }
raw()  { printf "$1" > "$W/raw"; tmux -L sshm-it load-buffer "$W/raw"; tmux -L sshm-it paste-buffer -t app; sleep 0.3; }
click() { raw "\033[<0;$(($1+1));$(($2+1))M\033[<0;$(($1+1));$(($2+1))m"; }
dclick() { click "$1" "$2"; raw "\033[<0;$(($1+1));$(($2+1))M\033[<0;$(($1+1));$(($2+1))m"; }
waitfor() { # waitfor <pattern> [seconds]
  local i; for ((i=0; i<${2:-10}*10; i++)); do screen | grep -qF -- "$1" && return 0; sleep 0.1; done; return 1
}

echo "== setup ($W)"
forget_hostkey
gcc -shared -fPIC -o "$W/ptyshim.so" "$HERE/ptyshim.c" -ldl || exit 1
ssh-keygen -q -t ed25519 -N '' -f "$W/hostkey"
ssh-keygen -q -t ed25519 -N '' -f "$W/id_plain"
ssh-keygen -q -t ed25519 -N 'secret pass' -f "$W/id_pass"
cat "$W/id_plain.pub" "$W/id_pass.pub" > "$W/authorized_keys"
SFTP=$(for p in /usr/lib/openssh/sftp-server /usr/libexec/openssh/sftp-server /usr/lib/ssh/sftp-server; do [ -x $p ] && echo $p && break; done)
cat > "$W/sshd_config" <<CFG
Port $PORT
ListenAddress 127.0.0.1
HostKey $W/hostkey
PidFile $W/sshd.pid
AuthorizedKeysFile $W/authorized_keys
StrictModes no
UsePAM no
PasswordAuthentication no
KbdInteractiveAuthentication no
PrintMotd no
PrintLastLog no
AcceptEnv LANG LC_*
Subsystem sftp $SFTP
CFG
LD_PRELOAD="$W/ptyshim.so" /usr/sbin/sshd -f "$W/sshd_config" -E "$W/sshd.log" || { cat "$W/sshd.log"; exit 1; }
sleep 0.5

export HOME="$W/home"; mkdir -p "$HOME"
mkdir -p "$W/upl/sub dir" "$W/dest dir"
head -c 4000000 /dev/urandom > "$W/upl/a b.txt"
head -c 9000000 /dev/urandom > "$W/upl/c'd \$(x).bin"
echo inner > "$W/upl/sub dir/x.txt"

start_app() {
  tmux -L sshm-it kill-server 2>/dev/null
  (cd "$W/upl" && tmux -L sshm-it new-session -d -s app -x 150 -y 42 \
     "env LANG=C.UTF-8 TERM=xterm-256color $BIN 2>$W/stderr; sleep 600")
  waitfor "SSH MANAGER" 5
}

new_session() { # new_session <name> <auth: 1=private key, 3=key+passphrase> <passphrase> <key file>
  key C-Space; key n
  key "$1" Tab 127.0.0.1 Tab BSpace BSpace "$PORT" Tab "$USER_NAME" Tab
  for ((i=0; i<$2; i++)); do key Right; done
  key Tab
  # Key + passphrase: passphrase field and "remember" checkbox come first.
  if [ "$2" = 3 ]; then [ -n "$3" ] && key "$3"; key Tab Tab; fi
  key "$4" Tab Tab Tab Enter    # Browse, Save, Save & Connect
}

echo "== 1. key authentication, unknown host key, htop with mouse"
start_app
new_session "Local VM" 1 "" "$W/id_plain"
if waitfor "Unknown host key"; then ok "unknown host key is confirmed in a dialog"; else bad "host key dialog" "$(screen)"; fi
check "fingerprint is shown" "SHA256:"
key Left Enter
waitfor "1 connected" && ok "connected with private key" || bad "connect" "$(screen)"
waitfor '$' 5
key "htop" Enter
if waitfor "F10Quit"; then ok "htop runs"; else bad "htop" "$(screen)"; fi
line=$(screen | grep -n "F10Quit" | head -1 | cut -d: -f1)
col=$(screen | grep "F10Quit" | head -1 | awk '{print index($0,"F10Quit")}')
click "$col" "$((line-1))"
key "echo mouse-ok-\$((1+1))" Enter
waitfor "mouse-ok-2" 5 && ok "mouse click reached htop (F10 Quit)" || bad "htop mouse" "$(screen)"

echo "== 2. vim, UTF-8, alternate screen, Ctrl+C"
key "vim /tmp/sshm-it-vim.txt" Enter
sleep 1
key i "Zażółć gęślą jaźń 漢字" Escape
check "UTF-8 and wide characters in vim" "Zażółć gęślą jaźń 漢字"
key ":q!" Enter
sleep 0.5
check "alternate screen restored after vim" "vim /tmp/sshm-it-vim.txt"
key "sleep 100" Enter; sleep 0.3; key C-c; sleep 0.3
key "echo after-ctrl-c" Enter
waitfor "after-ctrl-c" 3 && ok "Ctrl+C interrupts the remote command" || bad "ctrl-c" "$(screen)"

echo "== 3. passphrase-protected key (prompt), tabs, split 2x2"
new_session "Pass Key" 3 "" "$W/id_pass"
if waitfor "Key passphrase required"; then ok "passphrase dialog"; else bad "passphrase dialog" "$(screen)"; fi
key "secret pass" Enter
waitfor "2 connected" && ok "connected with passphrase key" || bad "passphrase connect" "$(screen)"
key C-Space; key c; sleep 1.2
key C-Space; key c; sleep 1.2
waitfor "4 connected" && ok "four independent sessions" || bad "four sessions" "$(screen)"
key "top" Enter
key C-Space; key s; key Right Right Right; key Tab Tab Tab Tab Tab; key Enter
sleep 1
s=$(screen)
n=$(grep -oE "╭ [1-4] ●" <<<"$s" | sort -u | wc -l)
[ "$n" = 4 ] && ok "2x2 split with four terminals" || bad "split grid ($n panes)" "$s"
check "top keeps running in its pane" "load average"
key C-Space; key m; sleep 0.3
check "maximize shows a marker" "maximized"
key m; key X; sleep 0.3
n=$(screen | grep -oE "╭ [1-4] ●" | sort -u | wc -l)
[ "$n" = 3 ] && ok "remove pane keeps the layout working" || bad "remove pane" "$(screen)"
check "no session dropped by layout changes" "4 connected"
key Escape

echo "== 4. SCP upload of files and a directory with special characters"
key C-Space; key u; sleep 0.5
check "upload dialog" "Upload files (SCP)"
key C-a; key Tab; key C-u; key "$W/dest dir/"; key Enter
for i in $(seq 1 30); do screen | grep -q "DONE\|FAILED" && break; sleep 0.5; done
check "transfer finished" "DONE"
if cmp -s "$W/upl/c'd \$(x).bin" "$W/dest dir/c'd \$(x).bin" && cmp -s "$W/upl/a b.txt" "$W/dest dir/a b.txt" \
   && [ "$(cat "$W/dest dir/sub dir/x.txt" 2>/dev/null)" = inner ]; then
  ok "files arrived intact"
else
  bad "uploaded files" "$(ls -laR "$W/dest dir")"
fi
key Escape

echo "== 5. duplicate session from the tab context menu"
tabrow=$(screen | sed -n 2p)
tabx=$(awk -v l="$tabrow" 'BEGIN{print index(l,"●")}')
raw "\033[<2;$((tabx+2));2M\033[<2;$((tabx+2));2m"
check "tab menu offers Duplicate session" "Duplicate session"
key Enter
waitfor "5 connected" 10 && ok "duplicate opens an extra connection" || bad "duplicate" "$(screen)"
key C-Space; key Escape

echo "== 6. persistence"
key C-Space; key q; sleep 0.3; key y; sleep 1
start_app
check "saved sessions survive a restart" "Local VM"
check "second saved session" "Pass Key"
grep -q "secret pass" -r "$HOME/.config" "$HOME/.local" 2>/dev/null && bad "passphrase written to disk" || ok "no secret stored in config files"

echo
echo "integration: $PASS passed, $FAIL failed"
[ "$FAIL" = 0 ]
