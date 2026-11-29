package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ssh-manager/ssh-manager/internal/config"
	"github.com/ssh-manager/ssh-manager/internal/credentials"
	"github.com/ssh-manager/ssh-manager/internal/input"
	"github.com/ssh-manager/ssh-manager/internal/layout"
	"github.com/ssh-manager/ssh-manager/internal/session"
	"github.com/ssh-manager/ssh-manager/internal/sshconn"
	"github.com/ssh-manager/ssh-manager/internal/tui"
)

// fakeSSH emulates the OpenSSH client for application tests. Behaviour
// depends on the host name:
//
//	pw.test       asks for a password via SSH_ASKPASS (expects "pw123")
//	hostkey.test  asks to confirm an unknown host key
//	other         logs in immediately
//
// After "login" it runs LocalCommand (like OpenSSH) and an interactive sh.
const fakeSSH = `#!/bin/sh
if [ "$1" = "-V" ]; then echo "OpenSSH_9.6p1 fake" >&2; exit 0; fi
for a in "$@"; do
  case "$a" in LocalCommand=*) lc="${a#LocalCommand=}";; esac
  host="$a"
done
case "$host" in
  pw.test)
    pw=$("$SSH_ASKPASS" "tester@pw.test's password: ") || exit 255
    [ "$pw" = "pw123" ] || { echo "Permission denied"; exit 255; }
    ;;
  hostkey.test)
    ans=$(SSH_ASKPASS_PROMPT=confirm "$SSH_ASKPASS" "The authenticity of host 'hostkey.test' can't be established.
ED25519 key fingerprint is SHA256:abc.
Are you sure you want to continue connecting (yes/no/[fingerprint])? ")
    [ "$ans" = "yes" ] || { echo "Host key verification failed."; exit 255; }
    ;;
esac
[ -n "$lc" ] && sh -c "$lc"
unset SSH_ASKPASS SSH_ASKPASS_REQUIRE
PS1='$ ' exec sh -i
`

func TestMain(m *testing.M) {
	if len(os.Args) == 3 && os.Args[1] == "__notify" {
		os.Exit(sshconn.RunNotify(os.Args[2]))
	}
	if sshconn.IsAskpassInvocation() {
		os.Exit(sshconn.RunAskpass(os.Args[1:]))
	}
	dir, err := os.MkdirTemp("", "sshm-fakebin")
	if err != nil {
		panic(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "ssh"), []byte(fakeSSH), 0o755); err != nil {
		panic(err)
	}
	os.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	os.Unsetenv("DBUS_SESSION_BUS_ADDRESS") // never touch a real keyring in tests
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

// noKeyring is a credential backend that is never available.
type noKeyring struct{}

func (noKeyring) Check() error { return credentials.ErrUnavailable }
func (noKeyring) Get(string, credentials.Kind) (string, bool, error) {
	return "", false, credentials.ErrUnavailable
}
func (noKeyring) Set(string, string, credentials.Kind, string) error {
	return credentials.ErrUnavailable
}
func (noKeyring) Delete(string, credentials.Kind) error { return credentials.ErrUnavailable }

type fakeScreen struct {
	w, h   int
	last   *tui.Canvas
	cursor tui.Cursor
	raw    []byte
}

func (f *fakeScreen) Render(c *tui.Canvas, cur tui.Cursor) {
	f.last = c
	f.cursor = cur
}
func (f *fakeScreen) Invalidate()       {}
func (f *fakeScreen) WriteRaw(b []byte) { f.raw = append(f.raw, b...) }
func (f *fakeScreen) Size() (int, int)  { return f.w, f.h }

func newTestApp(t *testing.T) (*App, *fakeScreen) {
	t.Helper()
	root := t.TempDir()
	t.Setenv("HOME", root)
	paths := config.Paths{
		ConfigDir:  filepath.Join(root, "config"),
		StateDir:   filepath.Join(root, "state"),
		DataDir:    filepath.Join(root, "data"),
		RuntimeDir: filepath.Join(root, "run"),
	}
	exe, _ := os.Executable()
	a, cleanup, err := newApp(Options{Paths: paths, Exe: exe})
	if err != nil {
		t.Fatal(err)
	}
	a.creds = credentials.NewManager(noKeyring{})
	scr := &fakeScreen{w: 140, h: 40}
	a.attach(scr)
	t.Cleanup(func() {
		a.shutdown()
		cleanup()
	})
	return a, scr
}

// screenText renders the app and returns the canvas as text.
func screenText(a *App) string {
	a.draw()
	c := a.canvas
	var sb strings.Builder
	for y := 0; y < c.H; y++ {
		for x := 0; x < c.W; x++ {
			sb.WriteString(c.At(x, y).String())
		}
		sb.WriteByte('\n')
	}
	return sb.String()
}

// pump processes background events until cond is true.
func pump(t *testing.T, a *App, what string, cond func() bool) {
	t.Helper()
	deadline := time.After(10 * time.Second)
	for !cond() {
		select {
		case ev := <-a.events:
			a.handleEvent(ev)
		case <-a.wake:
		case <-time.After(20 * time.Millisecond):
		case <-deadline:
			t.Fatalf("timeout waiting for %s\n%s", what, screenText(a))
		}
	}
}

// waitShell waits until the fake remote shell shows its prompt.
func waitPrompt(t *testing.T, a *App, tabID string) {
	t.Helper()
	pump(t, a, "shell prompt", func() bool {
		tb := a.tabs.ByID(tabID)
		return strings.HasSuffix(strings.TrimRight(tb.Term.ScreenText(), " \n"), "$")
	})
}

func typeKeys(a *App, s string) {
	evs, _ := input.Parse([]byte(s), true)
	for _, e := range evs {
		switch k := e.(type) {
		case input.KeyEvent:
			a.handleKey(k)
		case input.MouseEvent:
			a.handleMouse(k)
		}
	}
}

func addSession(t *testing.T, a *App, name, host string, auth session.AuthMethod) *session.Session {
	t.Helper()
	s := &session.Session{ID: session.NewID(), Name: name, Host: host, Port: 22, User: "tester", Auth: auth}
	if err := a.store.Put(s); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestInitialScreen(t *testing.T) {
	a, _ := newTestApp(t)
	txt := screenText(a)
	for _, want := range []string{"SSH MANAGER", "SESSIONS", "Welcome to SSH Manager", "COMMAND", "Split screen", "Right click for menu"} {
		if !strings.Contains(txt, want) {
			t.Errorf("screen missing %q", want)
		}
	}
	if !a.cmdMode {
		t.Error("app must start in command mode when no session is open")
	}
}

func TestNewSessionFormSavesWithoutSecrets(t *testing.T) {
	a, _ := newTestApp(t)
	typeKeys(a, "n") // command mode: new session
	f, ok := a.topModal().(*sessionForm)
	if !ok {
		t.Fatalf("expected session form, got %T", a.topModal())
	}
	typeKeys(a, "Prod\t")
	typeKeys(a, "pw.test\t")
	typeKeys(a, "\x7f\x7f2222\t")
	typeKeys(a, "tester\t")
	// Authentication: Password (default). Password field + remember.
	typeKeys(a, "\tpw123\t ")
	if !f.remember.checked {
		t.Fatal("remember checkbox not toggled")
	}
	a.saveSessionForm(f, false)
	if a.topModal() == f {
		t.Fatalf("form still open: %s", f.errText)
	}
	all := a.store.All()
	if len(all) != 1 || all[0].Name != "Prod" || all[0].Port != 2222 || all[0].Host != "pw.test" {
		t.Fatalf("stored sessions %+v", all)
	}
	// No keyring in tests: the secret must not be persisted anywhere.
	filepath.Walk(filepath.Dir(a.opts.Paths.ConfigDir), func(p string, info os.FileInfo, err error) error {
		if err == nil && info.Mode().IsRegular() {
			data, _ := os.ReadFile(p)
			if strings.Contains(string(data), "pw123") {
				t.Errorf("password leaked into %s", p)
			}
		}
		return nil
	})
	if all[0].RememberPassword {
		t.Error("remember flag must be cleared when the keyring is unavailable")
	}
	if _, ok := a.topModal().(*dialog); !ok {
		t.Error("user must be told that the password was not saved")
	}
}

func TestPasswordPromptAndConnect(t *testing.T) {
	a, scr := newTestApp(t)
	s := addSession(t, a, "PW", "pw.test", session.AuthPassword)
	a.connectSession(s)
	pump(t, a, "password prompt", func() bool {
		_, ok := a.topModal().(*promptDialog)
		return ok
	})
	if txt := screenText(a); !strings.Contains(txt, "Password required") {
		t.Fatalf("prompt not shown:\n%s", txt)
	}
	typeKeys(a, "pw123\r")
	tab := a.activeTab()
	pump(t, a, "connected", func() bool { return tab.Status() == sshconn.StatusConnected })
	if a.cmdMode {
		t.Fatal("should be in terminal mode after connecting")
	}
	waitPrompt(t, a, tab.ID)
	typeKeys(a, "echo hello-$((40+2))\r")
	pump(t, a, "remote output", func() bool { return strings.Contains(screenText(a), "hello-42") })
	if !scr.cursor.Visible {
		t.Error("cursor should be visible in terminal mode")
	}
	// The password typed by the user is remembered in memory for reconnects.
	if v, ok := a.creds.Lookup(s.ID, "password"); !ok || v != "pw123" {
		t.Errorf("password not cached in memory: %q %v", v, ok)
	}
	// Reconnect uses the cached password without asking.
	a.disconnectTab(tab)
	pump(t, a, "disconnected", func() bool { return tab.Status() == sshconn.StatusDisconnected })
	a.reconnectTab(tab)
	pump(t, a, "reconnected", func() bool { return tab.Status() == sshconn.StatusConnected })
	if _, ok := a.topModal().(*promptDialog); ok {
		t.Error("reconnect should not prompt again")
	}
}

func TestWrongPasswordShowsError(t *testing.T) {
	a, _ := newTestApp(t)
	s := addSession(t, a, "PW", "pw.test", session.AuthPassword)
	a.connectSession(s)
	pump(t, a, "prompt", func() bool { _, ok := a.topModal().(*promptDialog); return ok })
	typeKeys(a, "wrong\r")
	tab := a.activeTab()
	pump(t, a, "error", func() bool { return tab.Status() == sshconn.StatusError })
	if !strings.Contains(screenText(a), "connection failed") {
		t.Error("error not shown")
	}
	if _, ok := a.creds.Lookup(s.ID, "password"); ok {
		t.Error("a rejected password must not be remembered")
	}
}

func TestHostKeyRejectedByDefault(t *testing.T) {
	a, _ := newTestApp(t)
	s := addSession(t, a, "HK", "hostkey.test", session.AuthAgent)
	a.connectSession(s)
	pump(t, a, "host key prompt", func() bool { _, ok := a.topModal().(*promptDialog); return ok })
	txt := screenText(a)
	if !strings.Contains(txt, "Unknown host key") || !strings.Contains(txt, "SHA256:abc") {
		t.Fatalf("host key dialog:\n%s", txt)
	}
	typeKeys(a, "\r") // default button is Reject
	tab := a.activeTab()
	pump(t, a, "rejected", func() bool { return tab.Status() == sshconn.StatusError })

	// Accepting connects.
	a.reconnectTab(tab)
	pump(t, a, "host key prompt 2", func() bool { _, ok := a.topModal().(*promptDialog); return ok })
	typeKeys(a, "\x1b[D\r") // move to "Accept and connect"
	pump(t, a, "accepted", func() bool { return tab.Status() == sshconn.StatusConnected })
}

func TestTabsSplitAndPaneOperationsKeepSessions(t *testing.T) {
	a, _ := newTestApp(t)
	var sessions []*session.Session
	for _, n := range []string{"A", "B", "C", "D", "E"} {
		sessions = append(sessions, addSession(t, a, n, n+".host", session.AuthAgent))
	}
	for _, s := range sessions {
		a.connectSession(s)
	}
	pump(t, a, "all connected", func() bool { return a.connectedCount() == 5 })
	pids := map[string]int{}
	for _, tb := range a.tabs.All() {
		waitPrompt(t, a, tb.ID)
		typeKeysTo(a, tb.ID, "echo marker-"+tb.Session.Name+"\r")
		pids[tb.ID] = connPID(tb.Conn)
	}
	// Split into a 2x2 grid through the dialog.
	a.cmdMode = true
	typeKeys(a, "s")
	d, ok := a.topModal().(*splitDialog)
	if !ok {
		t.Fatalf("split dialog not open: %T", a.topModal())
	}
	for layout.Kinds[d.kind.index] != layout.Grid {
		d.kind.step(1)
	}
	a.applySplit(d)
	if a.lay.Kind != layout.Grid || len(a.lay.Panes) != 4 {
		t.Fatalf("layout %s %v", a.lay.Kind, a.lay.Panes)
	}
	txt := screenText(a)
	if strings.Count(txt, "╭ 1 ●")+strings.Count(txt, "╭ 2 ●")+strings.Count(txt, "╭ 3 ●")+strings.Count(txt, "╭ 4 ●") != 4 {
		t.Fatalf("expected four numbered panes:\n%s", txt)
	}
	// Each pane terminal is resized to its pane.
	for i, id := range a.lay.Panes {
		tb := a.tabs.ByID(id)
		rows, cols := tb.Term.Size()
		in := a.geo.inners[i]
		if rows != in.H || cols != in.W {
			t.Errorf("pane %d: terminal %dx%d, pane %dx%d", i, cols, rows, in.W, in.H)
		}
	}
	// Focus movement, maximize, resize, remove pane.
	a.cmdMode = true
	a.lay.Active = 0
	typeKeys(a, "\x1b[C") // right
	if a.lay.Active != 1 {
		t.Errorf("active pane %d", a.lay.Active)
	}
	typeKeys(a, "m")
	if !a.lay.Maximized {
		t.Error("maximize")
	}
	typeKeys(a, "m")
	typeKeys(a, "LL")
	if a.lay.RatioX <= 0.5 {
		t.Error("resize")
	}
	typeKeys(a, "X")
	if len(a.lay.Panes) != 3 {
		t.Errorf("remove pane: %v", a.lay.Panes)
	}
	// Tab switching (5 tabs > 4 panes): the hidden tab replaces the active pane.
	typeKeys(a, "5")
	if a.activeTab() != a.tabs.Get(4) {
		t.Error("tab 5 not shown")
	}
	pump(t, a, "redraw", func() bool { return true })
	// No session was restarted by any layout change.
	for _, tb := range a.tabs.All() {
		if tb.Status() != sshconn.StatusConnected || connPID(tb.Conn) != pids[tb.ID] {
			t.Errorf("session %s restarted or disconnected", tb.Session.Name)
		}
		if !strings.Contains(tb.Term.ScreenText(), "marker-"+tb.Session.Name) {
			t.Errorf("terminal history of %s lost", tb.Session.Name)
		}
	}
	// Layout is persisted.
	a.saveState()
	st := config.LoadState(a.opts.Paths.StateFile())
	if st.Layout.Kind != string(layout.Three) || len(st.Layout.Sessions) != 3 {
		t.Errorf("state %+v", st.Layout)
	}
}

func typeKeysTo(a *App, tabID, s string) {
	tb := a.tabs.ByID(tabID)
	tb.Conn.Write([]byte(s))
}

func connPID(c *sshconn.Conn) int { return c.PID() }

func TestCloseTabAsksAndKeepsOthers(t *testing.T) {
	a, _ := newTestApp(t)
	s1 := addSession(t, a, "One", "one.host", session.AuthAgent)
	s2 := addSession(t, a, "Two", "two.host", session.AuthAgent)
	a.connectSession(s1)
	a.connectSession(s2)
	pump(t, a, "connected", func() bool { return a.connectedCount() == 2 })
	first := a.tabs.Get(0)
	a.closeTab(a.activeTab(), true)
	if _, ok := a.topModal().(*dialog); !ok {
		t.Fatal("closing a connected session must ask first")
	}
	typeKeys(a, "y")
	if a.tabs.Len() != 1 || a.tabs.Get(0) != first {
		t.Fatal("wrong tab closed")
	}
	if a.activeTab() != first {
		t.Error("remaining tab should be shown")
	}
	if first.Status() != sshconn.StatusConnected {
		t.Error("other session was affected")
	}
}

func TestPrefixKeyAndForwarding(t *testing.T) {
	a, _ := newTestApp(t)
	s := addSession(t, a, "K", "k.host", session.AuthAgent)
	a.connectSession(s)
	tab := a.activeTab()
	pump(t, a, "connected", func() bool { return tab.Status() == sshconn.StatusConnected })
	waitPrompt(t, a, tab.ID)
	// Keys that look like shortcuts go to the remote shell in terminal mode.
	typeKeys(a, "echo nsuwbr?\r")
	pump(t, a, "echo", func() bool { return strings.Contains(tab.Term.ScreenText(), "\nnsuwbr?") })
	if a.topModal() != nil || a.tabs.Len() != 1 {
		t.Fatal("terminal keys were intercepted")
	}
	// Ctrl+C reaches the remote side.
	typeKeys(a, "sleep 30\r")
	time.Sleep(200 * time.Millisecond)
	typeKeys(a, "\x03")
	waitPrompt(t, a, tab.ID)
	typeKeys(a, "echo after-int\r")
	pump(t, a, "ctrl+c", func() bool { return strings.Contains(tab.Term.ScreenText(), "\nafter-int") })
	// Prefix enters command mode, Esc leaves it.
	typeKeys(a, "\x00")
	if !a.cmdMode {
		t.Fatal("prefix did not enter command mode")
	}
	typeKeys(a, "?")
	if _, ok := a.topModal().(*helpView); !ok {
		t.Fatal("help not opened")
	}
	typeKeys(a, "\x1b")
	time.Sleep(10 * time.Millisecond)
	a.processInput(true)
	typeKeys(a, "\x1b")
	if a.cmdMode {
		t.Fatal("Esc did not return to terminal mode")
	}
}

func TestMouseSidebarAndContextMenu(t *testing.T) {
	a, _ := newTestApp(t)
	addSession(t, a, "First", "first.host", session.AuthAgent)
	addSession(t, a, "Second", "second.host", session.AuthAgent)
	screenText(a)
	list := a.geo.sidebarList
	// Right click on the second session opens the context menu.
	typeKeys(a, sgr(2, list.X+2, list.Y+1, true)+sgr(2, list.X+2, list.Y+1, false))
	m, ok := a.topModal().(*menu)
	if !ok {
		t.Fatalf("menu not open: %T", a.topModal())
	}
	txt := screenText(a)
	for _, item := range []string{"New SSH session", "Connect", "Disconnect", "Edit session", "Duplicate session", "Delete session"} {
		if !strings.Contains(txt, item) {
			t.Errorf("menu lacks %q", item)
		}
	}
	if a.sidebarSel != 1 {
		t.Errorf("right click should select the session, sel=%d", a.sidebarSel)
	}
	// Disconnect is disabled for a session that is not connected.
	if m.items[2].enabled {
		t.Error("Disconnect should be disabled")
	}
	typeKeys(a, "\x1b[B\r") // Connect
	pump(t, a, "connected", func() bool { return a.connectedCount() == 1 })
	if a.activeTab().Session.Name != "Second" {
		t.Errorf("connected %s", a.activeTab().Session.Name)
	}
	// Double click on the first session opens a second tab.
	click := sgr(0, list.X+2, list.Y, true) + sgr(0, list.X+2, list.Y, false)
	typeKeys(a, click+click)
	pump(t, a, "two connected", func() bool { return a.connectedCount() == 2 })
	// Right click on empty sidebar space: only "New SSH session" enabled.
	typeKeys(a, sgr(2, list.X+2, list.Y+5, true))
	m = a.topModal().(*menu)
	if !m.items[0].enabled || m.items[1].enabled {
		t.Error("empty-space menu state")
	}
	typeKeys(a, "\x1b")
	a.processInput(true)
}

func TestTabBarMouse(t *testing.T) {
	a, _ := newTestApp(t)
	for _, n := range []string{"T1", "T2", "T3"} {
		a.connectSession(addSession(t, a, n, n+".h", session.AuthAgent))
	}
	pump(t, a, "connected", func() bool { return a.connectedCount() == 3 })
	screenText(a)
	first := a.geo.tabItems[0]
	typeKeys(a, sgr(0, first.r.X+2, first.r.Y, true))
	if a.activeTab() != a.tabs.Get(0) {
		t.Fatal("click on tab did not switch")
	}
	screenText(a)
	second := a.geo.tabItems[1]
	typeKeys(a, sgr(0, second.close.X+1, second.close.Y, true))
	if _, ok := a.topModal().(*dialog); !ok {
		t.Fatal("close button should ask for confirmation")
	}
	typeKeys(a, "y")
	if a.tabs.Len() != 2 {
		t.Fatalf("tabs %d", a.tabs.Len())
	}
}

func TestSelectionCopy(t *testing.T) {
	a, scr := newTestApp(t)
	a.connectSession(addSession(t, a, "Sel", "sel.host", session.AuthAgent))
	tab := a.activeTab()
	pump(t, a, "connected", func() bool { return tab.Status() == sshconn.StatusConnected })
	waitPrompt(t, a, tab.ID)
	typeKeys(a, "printf 'copy-me-please\\n'\r")
	pump(t, a, "output", func() bool { return strings.Contains(tab.Term.ScreenText(), "\ncopy-me-please") })
	screenText(a)
	inner := a.geo.inners[0]
	lines := strings.Split(tab.Term.ScreenText(), "\n")
	row := -1
	for i, l := range lines {
		if l == "copy-me-please" {
			row = i
		}
	}
	if row < 0 {
		t.Fatal("line not found")
	}
	y := inner.Y + row
	typeKeys(a, sgr(0, inner.X, y, true)+sgrMotion(0, inner.X+6, y)+sgr(0, inner.X+6, y, false))
	if a.clip != "copy-me" {
		t.Fatalf("clipboard %q", a.clip)
	}
	if !strings.Contains(string(scr.raw), "\x1b]52;c;") {
		t.Error("OSC 52 not sent")
	}
}

func TestUploadDialogDefaultsToActivePane(t *testing.T) {
	a, _ := newTestApp(t)
	for _, n := range []string{"U1", "U2"} {
		a.connectSession(addSession(t, a, n, n+".h", session.AuthAgent))
	}
	pump(t, a, "connected", func() bool { return a.connectedCount() == 2 })
	a.lay.Set(layout.SideBySide, []string{a.tabs.Get(0).ID, a.tabs.Get(1).ID})
	a.lay.Active = 0
	a.syncActiveTab()
	a.cmdMode = true
	typeKeys(a, "u")
	d, ok := a.topModal().(*uploadDialog)
	if !ok {
		t.Fatalf("upload dialog not open: %T", a.topModal())
	}
	if d.tabIDs[d.target.index] != a.tabs.Get(0).ID {
		t.Error("default target must be the active pane's session")
	}
	txt := screenText(a)
	for _, want := range []string{"Upload files (SCP)", "Remote destination", "Target session", "Upload", "Cancel"} {
		if !strings.Contains(txt, want) {
			t.Errorf("upload dialog missing %q", want)
		}
	}
}

func TestTooSmallTerminal(t *testing.T) {
	a, scr := newTestApp(t)
	scr.w, scr.h = 30, 8
	a.attach(scr)
	if !strings.Contains(screenText(a), "too small") {
		t.Error("expected a too-small message")
	}
}

func sgr(button, x, y int, press bool) string {
	f := 'M'
	if !press {
		f = 'm'
	}
	return "\x1b[<" + itoa(button) + ";" + itoa(x+1) + ";" + itoa(y+1) + string(f)
}

func sgrMotion(button, x, y int) string {
	return "\x1b[<" + itoa(button+32) + ";" + itoa(x+1) + ";" + itoa(y+1) + "M"
}

func TestHelpers(t *testing.T) {
	if keyLabel("ctrl+space") != "Ctrl+Space" || keyLabel("n") != "N" || keyLabel("H") != "Shift+H" || keyLabel("?") != "?" {
		t.Error("keyLabel")
	}
	got := wrapText("a bb ccc dddddddddd", 4)
	want := []string{"a bb", "ccc", "dddd", "dddd", "dd"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("wrapText %q", got)
	}
	s := selection{active: true, aLine: 5, aX: 10, bLine: 3, bX: 2}
	if !s.contains(4, 0) || !s.contains(3, 2) || s.contains(3, 1) || !s.contains(5, 10) || s.contains(5, 11) {
		t.Error("selection contains")
	}
}

func TestDuplicateSessionFromTabMenu(t *testing.T) {
	a, _ := newTestApp(t)
	s := addSession(t, a, "PW", "pw.test", session.AuthPassword)
	a.connectSession(s)
	pump(t, a, "prompt", func() bool { _, ok := a.topModal().(*promptDialog); return ok })
	typeKeys(a, "pw123\r")
	orig := a.activeTab()
	pump(t, a, "connected", func() bool { return orig.Status() == sshconn.StatusConnected })
	waitPrompt(t, a, orig.ID)
	typeKeys(a, "echo original-tab\r")
	pump(t, a, "output", func() bool { return strings.Contains(orig.Term.ScreenText(), "\noriginal-tab") })

	// Right-click the tab and choose "Duplicate session".
	screenText(a)
	tb := a.geo.tabItems[0]
	typeKeys(a, sgr(2, tb.r.X+2, tb.r.Y, true))
	m, ok := a.topModal().(*menu)
	if !ok {
		t.Fatalf("tab menu not open: %T", a.topModal())
	}
	idx := -1
	for i, it := range m.items {
		if it.label == "Duplicate session" {
			idx = i
		}
	}
	if idx < 0 || !m.items[idx].enabled {
		t.Fatal("Duplicate session missing from the tab menu")
	}
	m.activate(a, idx)
	if a.tabs.Len() != 2 {
		t.Fatalf("tabs: %d", a.tabs.Len())
	}
	dup := a.activeTab()
	if dup == orig || dup.Session.ID != orig.Session.ID {
		t.Fatal("duplicate must be a new tab of the same saved session")
	}
	// The password entered for the first tab is reused: no new prompt.
	pump(t, a, "duplicate connected", func() bool { return dup.Status() == sshconn.StatusConnected })
	if _, ok := a.topModal().(*promptDialog); ok {
		t.Error("duplicate asked for the password again")
	}
	if connPID(dup.Conn) == connPID(orig.Conn) {
		t.Error("duplicate must use its own connection")
	}
	if strings.Contains(dup.Term.ScreenText(), "original-tab") {
		t.Error("duplicate shares the terminal of the original")
	}
	if orig.Status() != sshconn.StatusConnected {
		t.Error("original session affected")
	}
}

func TestDuplicateSessionFromPaneMenuFillsEmptyPane(t *testing.T) {
	a, _ := newTestApp(t)
	a.connectSession(addSession(t, a, "A", "a.host", session.AuthAgent))
	orig := a.activeTab()
	pump(t, a, "connected", func() bool { return orig.Status() == sshconn.StatusConnected })
	a.lay.Set(layout.SideBySide, []string{orig.ID, ""})
	a.lay.Active = 0
	screenText(a)
	in := a.geo.inners[0]
	typeKeys(a, sgr(2, in.X+3, in.Y+3, true))
	m, ok := a.topModal().(*menu)
	if !ok {
		t.Fatalf("pane menu not open: %T", a.topModal())
	}
	for i, it := range m.items {
		if it.label == "Duplicate session" {
			m.activate(a, i)
		}
	}
	if a.tabs.Len() != 2 {
		t.Fatalf("tabs %d", a.tabs.Len())
	}
	dup := a.tabs.Get(1)
	if a.lay.Panes[0] != orig.ID || a.lay.Panes[1] != dup.ID || a.lay.Active != 1 {
		t.Fatalf("panes %v active %d", a.lay.Panes, a.lay.Active)
	}
	// Keyboard shortcut in command mode duplicates the active session too.
	pump(t, a, "dup connected", func() bool { return dup.Status() == sshconn.StatusConnected })
	a.cmdMode = true
	typeKeys(a, "T")
	if a.tabs.Len() != 3 {
		t.Fatalf("shortcut: tabs %d", a.tabs.Len())
	}
}
