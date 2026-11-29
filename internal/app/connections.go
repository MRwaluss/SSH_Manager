package app

import (
	"errors"
	"fmt"
	"path/filepath"
	"strconv"

	"github.com/ssh-manager/ssh-manager/internal/credentials"
	"github.com/ssh-manager/ssh-manager/internal/session"
	"github.com/ssh-manager/ssh-manager/internal/sshconn"
	"github.com/ssh-manager/ssh-manager/internal/tabs"
	"github.com/ssh-manager/ssh-manager/internal/vt"
)

// ---- sshconn.Events (called from background goroutines) ----

// StatusChanged implements sshconn.Events.
func (a *App) StatusChanged(c *sshconn.Conn, st sshconn.Status, msg string) {
	a.post(evStatus{tabID: c.ID, st: st, msg: msg})
}

// Output implements sshconn.Events.
func (a *App) Output(c *sshconn.Conn) { a.poke() }

// Prompt implements sshconn.Events: answers from stored secrets when
// possible, otherwise asks the user through a modal dialog.
func (a *App) Prompt(c *sshconn.Conn, kind sshconn.PromptKind, prompt string) (string, bool) {
	return a.answerPrompt(c.ID, c.Session, kind, prompt, "connection")
}

func credKind(k sshconn.PromptKind) (credentials.Kind, bool) {
	switch k {
	case sshconn.PromptPassword:
		return credentials.Password, true
	case sshconn.PromptPassphrase:
		return credentials.Passphrase, true
	}
	return "", false
}

func (a *App) answerPrompt(key string, s session.Session, kind sshconn.PromptKind, prompt, origin string) (string, bool) {
	retry := false
	if ck, ok := credKind(kind); ok {
		a.promptMu.Lock()
		m := a.autoAnswered[key]
		if m == nil {
			m = map[sshconn.PromptKind]int{}
			a.autoAnswered[key] = m
		}
		n := m[kind]
		m[kind]++
		a.promptMu.Unlock()
		if n == 0 {
			if secret, ok := a.creds.Lookup(s.ID, ck); ok {
				return secret, true
			}
		} else {
			retry = true
		}
	}
	reply := make(chan promptReply, 1)
	a.post(evPrompt{tabID: key, session: s, kind: kind, prompt: prompt, retry: retry, reply: reply, origin: origin})
	r := <-reply
	return r.answer, r.ok
}

func (a *App) resetPromptCounts(key string) {
	a.promptMu.Lock()
	delete(a.autoAnswered, key)
	a.promptMu.Unlock()
}

// transferPrompts answers prompts of scp processes.
type transferPrompts struct {
	a   *App
	key string
	s   session.Session
}

func (t transferPrompts) Ask(kind sshconn.PromptKind, prompt string) (string, bool) {
	return t.a.answerPrompt(t.key, t.s, kind, prompt, "transfer")
}

func (t transferPrompts) Event(string) {}

// ---- loop-side handling ----

func (a *App) onStatus(e evStatus) {
	t := a.tabs.ByID(e.tabID)
	if t == nil {
		return
	}
	a.logger.Printf("tab %s (%s): %s %s", t.ID, t.Session.Name, e.st, e.msg)
	if cur, _ := t.Conn.Status(); cur != e.st {
		return // stale event from a previous connection attempt
	}
	if e.st == sshconn.StatusDisconnected || e.st == sshconn.StatusError {
		a.cancelPrompts(t.ID)
	}
	switch e.st {
	case sshconn.StatusConnected:
		a.flushPendingSecrets(t)
		a.resetPromptCounts(t.ID)
	case sshconn.StatusError:
		t.PendingSecrets = nil
		a.notify(fmt.Sprintf("%s: %s", t.Session.Name, e.msg), msgError)
	case sshconn.StatusDisconnected:
		t.PendingSecrets = nil
	}
}

func (a *App) flushPendingSecrets(t *tabs.Tab) {
	for _, p := range t.PendingSecrets {
		kind := credentials.Kind(p.Kind)
		if p.Persist {
			a.storeSecretAsync(t.Session, kind, p.Secret)
		} else {
			a.creds.Remember(t.Session.ID, kind, p.Secret)
		}
	}
	t.PendingSecrets = nil
}

// storeSecretAsync saves a secret to the keyring without blocking the UI
// (the keyring may show an unlock dialog).
func (a *App) storeSecretAsync(s session.Session, kind credentials.Kind, secret string) {
	label := fmt.Sprintf("ssh-manager: %s (%s) %s", s.Name, s.Endpoint(), kind)
	go func() {
		err := a.creds.Store(s.ID, label, kind, secret)
		switch {
		case err == nil:
			a.post(evNotice{text: fmt.Sprintf("%s saved in the system keyring", kind), kind: msgInfo})
		case errors.Is(err, credentials.ErrUnavailable):
			a.post(evNotice{text: err.Error() + " — the " + string(kind) + " was NOT saved and is kept in memory for this run only", kind: msgWarn})
		default:
			a.post(evNotice{text: "Keyring error: " + err.Error(), kind: msgError})
		}
	}()
}

// openTab creates a new tab for s and starts connecting.
func (a *App) openTab(s *session.Session) *tabs.Tab {
	a.nextTabID++
	id := "t" + strconv.Itoa(a.nextTabID)
	rows, cols := a.newTermSize()
	t := &tabs.Tab{ID: id, Session: *s}
	t.Term = vt.New(rows, cols, a.cfg.ScrollbackLines, func(b []byte) {
		if t.Conn != nil {
			t.Conn.Write(b)
		}
	})
	t.Conn = sshconn.NewConn(id, *s, t.Term, a, a.broker, a.opts.Exe, sshconn.Options{
		ControlPath: filepath.Join(a.opts.Paths.RuntimeDir, "cm-"+id),
		ServerAlive: a.cfg.ServerAlive,
		Hint:        fmt.Sprintf("press %s then %s to reconnect", keyLabel(a.cfg.Keys["prefix"]), keyLabel(a.cfg.KeyFor("reconnect"))),
	})
	a.tabs.Add(t)
	a.lay.Show(id)
	a.startConn(t)
	a.cmdMode = false
	return t
}

func (a *App) startConn(t *tabs.Tab) {
	a.resetPromptCounts(t.ID)
	t.PendingSecrets = nil
	rows, cols := t.Term.Size()
	fmt.Fprintf(t.Term, "\x1b[0m\x1b[90mConnecting to %s port %d…\x1b[0m\r\n", t.Session.Endpoint(), t.Session.Port)
	if err := t.Conn.Start(rows, cols); err != nil {
		a.notify("Cannot start ssh: "+err.Error(), msgError)
	}
}

// connectSession opens a session: a disconnected tab of the same session is
// reused, otherwise a new tab is created.
func (a *App) connectSession(s *session.Session) {
	for i, t := range a.tabs.All() {
		if t.Session.ID == s.ID && !t.Conn.Running() {
			t.Session = *s
			t.Conn.Session = *s
			a.tabs.SetActive(i)
			a.lay.Show(t.ID)
			a.startConn(t)
			a.cmdMode = false
			return
		}
	}
	a.openTab(s)
}

func (a *App) disconnectTab(t *tabs.Tab) {
	if t != nil && t.Conn.Running() {
		t.Conn.Stop()
	}
}

func (a *App) reconnectTab(t *tabs.Tab) {
	if t == nil {
		return
	}
	if s, ok := a.store.Get(t.Session.ID); ok {
		t.Session = *s
		t.Conn.Session = *s
	}
	if t.Conn.Running() {
		a.confirm("Reconnect", fmt.Sprintf("%s is connected. Drop the connection and reconnect?", t.Session.Name), func() {
			t.Conn.Stop()
			t.Conn.WaitStopped(3e9)
			a.startConn(t)
		})
		return
	}
	a.startConn(t)
}

// closeTab closes a tab (asking first if it is connected).
func (a *App) closeTab(t *tabs.Tab, askFirst bool) {
	if t == nil {
		return
	}
	doClose := func() {
		t.Conn.Stop()
		idx := a.tabs.Index(t.ID)
		a.tabs.Remove(t.ID)
		// Fill the pane with a tab that is not visible yet, if any.
		repl := ""
		for _, o := range a.tabs.All() {
			if a.lay.PaneOf(o.ID) < 0 {
				repl = o.ID
				break
			}
		}
		a.lay.RemoveTab(t.ID, repl)
		if a.tabs.Len() == 0 {
			a.lay.Set(a.lay.Kind, nil)
			a.cmdMode = true
		} else if idx >= 0 {
			if act := a.lay.ActiveTab(); act != "" {
				a.tabs.SetActive(a.tabs.Index(act))
			}
		}
		a.resetPromptCounts(t.ID)
		a.cancelPrompts(t.ID)
		a.sel = selection{}
	}
	if askFirst && t.Status() != sshconn.StatusDisconnected && t.Status() != sshconn.StatusError {
		a.confirm("Close session", fmt.Sprintf("Close %s? The SSH connection will be terminated.", t.Session.Name), doClose)
		return
	}
	doClose()
}

// activeTab returns the tab of the active pane.
func (a *App) activeTab() *tabs.Tab {
	if id := a.lay.ActiveTab(); id != "" {
		return a.tabs.ByID(id)
	}
	return nil
}

// selectTab shows tab i in the layout and makes it active.
func (a *App) selectTab(i int) {
	t := a.tabs.Get(i)
	if t == nil {
		return
	}
	a.tabs.SetActive(i)
	a.lay.Show(t.ID)
	a.lay.Maximized = a.lay.Maximized && len(a.lay.Panes) > 1
	a.sel = selection{}
}

// newTermSize returns the terminal size a new tab will get (the inner size
// of the active pane).
func (a *App) newTermSize() (int, int) {
	rects := a.lay.Rects(a.workspaceRect())
	if a.lay.Active < len(rects) {
		r := rects[a.lay.Active].Inset(1)
		if r.W > 1 && r.H > 1 {
			return r.H, r.W
		}
	}
	return 24, 80
}

// sessionStatus aggregates the status of all tabs of a saved session.
func (a *App) sessionStatus(id string) sshconn.Status {
	best := sshconn.StatusDisconnected
	rank := map[sshconn.Status]int{sshconn.StatusDisconnected: 0, sshconn.StatusError: 1, sshconn.StatusConnecting: 2, sshconn.StatusConnected: 3}
	for _, t := range a.tabs.All() {
		if t.Session.ID == id {
			if st := t.Status(); rank[st] > rank[best] {
				best = st
			}
		}
	}
	return best
}

func (a *App) connectedCount() int {
	n := 0
	for _, t := range a.tabs.All() {
		if t.Status() == sshconn.StatusConnected {
			n++
		}
	}
	return n
}

// cancelPrompts closes open authentication dialogs that belong to a tab
// whose connection is gone.
func (a *App) cancelPrompts(tabID string) {
	for _, m := range append([]modal(nil), a.modals...) {
		if p, ok := m.(*promptDialog); ok && p.ev.tabID == tabID && p.finish != nil {
			p.finish("", false)
		}
	}
}

// duplicateTab opens another, independent connection to the same server as
// tab t, in a new tab. In a split layout the new session goes into an empty
// pane when there is one, otherwise it replaces the active pane (the
// original session keeps running in its tab).
func (a *App) duplicateTab(t *tabs.Tab) {
	if t == nil {
		return
	}
	s := t.Session
	if saved, ok := a.store.Get(s.ID); ok {
		s = *saved // pick up edits made since the tab was opened
	}
	if len(a.lay.Panes) > 1 {
		for i, id := range a.lay.Panes {
			if id == "" {
				a.lay.Active = i
				break
			}
		}
	}
	nt := a.openTab(&s)
	a.notify(fmt.Sprintf("Duplicated %s in a new tab", nt.Session.Name), msgInfo)
}
