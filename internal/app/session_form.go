package app

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/ssh-manager/ssh-manager/internal/credentials"
	"github.com/ssh-manager/ssh-manager/internal/filebrowser"
	"github.com/ssh-manager/ssh-manager/internal/input"
	"github.com/ssh-manager/ssh-manager/internal/session"
	"github.com/ssh-manager/ssh-manager/internal/tabs"
	"github.com/ssh-manager/ssh-manager/internal/tui"
)

func pendingFor(k credentials.Kind, secret string, persist bool) []tabs.PendingSecret {
	return []tabs.PendingSecret{{Kind: string(k), Secret: secret, Persist: persist}}
}

func (a *App) selectedSession() *session.Session {
	all := a.store.All()
	if a.sidebarSel >= 0 && a.sidebarSel < len(all) {
		return all[a.sidebarSel]
	}
	return nil
}

func (a *App) duplicateSelected() {
	s := a.selectedSession()
	if s == nil {
		return
	}
	if _, err := a.store.Duplicate(s.ID); err != nil {
		a.notify("Duplicate failed: "+err.Error(), msgError)
		return
	}
	a.moveSidebar(1)
	a.notify("Session duplicated (passwords are not copied)", msgInfo)
}

func (a *App) deleteSelected() {
	s := a.selectedSession()
	if s == nil {
		return
	}
	a.confirm("Delete session", fmt.Sprintf("Delete saved session %q? Stored credentials are removed from the keyring. Open tabs stay connected.", s.Name), func() {
		if err := a.store.Delete(s.ID); err != nil {
			a.notify("Delete failed: "+err.Error(), msgError)
			return
		}
		id := s.ID
		go func() {
			if err := a.creds.DeleteAll(id); err != nil {
				a.post(evNotice{text: "Keyring: " + err.Error(), kind: msgWarn})
			}
		}()
		a.notify("Session deleted", msgInfo)
	})
}

// sessionForm is the New / Edit session modal.
type sessionForm struct {
	editing  *session.Session
	name     *textField
	host     *textField
	port     *textField
	user     *textField
	auth     *choiceField
	secret   *textField
	remember *checkField
	keyPath  *textField
	form     form
	errText  string
	info     string
	hadStore bool
}

func (a *App) openSessionForm(edit *session.Session) {
	f := &sessionForm{editing: edit}
	s := session.Session{Port: 22, Auth: session.AuthPassword}
	if edit != nil {
		s = *edit
	}
	f.name = newText("Session name", s.Name)
	f.host = newText("Hostname / IP address", s.Host)
	f.port = newText("SSH port", strconv.Itoa(s.Port))
	f.port.filter = func(r rune) bool { return r >= '0' && r <= '9' }
	f.port.maxLen = 5
	f.user = newText("Username", s.User)
	var opts []string
	idx := 0
	for i, m := range session.AuthMethods {
		opts = append(opts, m.Label())
		if m == s.Auth {
			idx = i
		}
	}
	f.auth = &choiceField{lbl: "Authentication method", options: opts, index: idx}
	usesSecret := func() bool {
		m := session.AuthMethods[f.auth.index]
		return m == session.AuthPassword || m == session.AuthKeyPassphrase
	}
	usesKey := func() bool {
		m := session.AuthMethods[f.auth.index]
		return m == session.AuthKey || m == session.AuthKeyPassphrase
	}
	f.secret = newText("Password", "")
	f.secret.mask = true
	f.secret.disabled = func() bool { return !usesSecret() }
	f.remember = &checkField{lbl: "Remember password", checked: s.RememberPassword}
	f.remember.disabled = func() bool { return !usesSecret() }
	f.keyPath = newText("SSH private key path", s.KeyPath)
	f.keyPath.disabled = func() bool { return !usesKey() }
	if s.KeyPath == "" {
		f.keyPath.placeholder = "~/.ssh/id_ed25519"
	}
	f.auth.onChange = func() {
		if session.AuthMethods[f.auth.index] == session.AuthKeyPassphrase {
			f.secret.lbl = "Key passphrase"
			f.remember.lbl = "Remember passphrase"
		} else {
			f.secret.lbl = "Password"
			f.remember.lbl = "Remember password"
		}
	}
	f.auth.onChange()
	if edit != nil && edit.RememberPassword {
		f.hadStore = true
		f.secret.placeholder = "(stored in keyring — leave empty to keep)"
	}
	if err := a.creds.Available(); err != nil {
		f.info = "System keyring unavailable — passwords will not be saved to disk"
	}
	f.form = form{
		fields: []field{f.name, f.host, f.port, f.user, f.auth, f.secret, f.remember, f.keyPath},
		labelW: 24,
		cancel: func() { a.closeModal(f) },
	}
	f.form.buttons = []button{
		{label: "Browse SSH key", disabled: func() bool { return !usesKey() }, action: func() { a.openKeyPicker(f) }},
		{label: "Save", action: func() { a.saveSessionForm(f, false) }},
		{label: "Save & Connect", action: func() { a.saveSessionForm(f, true) }},
		{label: "Cancel", action: func() { a.closeModal(f) }},
	}
	a.pushModal(f)
}

func shortErr(err error) string {
	s := err.Error()
	s = strings.TrimPrefix(s, credentials.ErrUnavailable.Error()+": ")
	return s
}

func expandHome(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") {
		if h, err := os.UserHomeDir(); err == nil {
			return filepath.Join(h, p[1:])
		}
	}
	return p
}

func (a *App) saveSessionForm(f *sessionForm, connect bool) {
	port, err := strconv.Atoi(f.port.Value())
	if err != nil {
		port = 0
	}
	s := session.Session{
		Name:             strings.TrimSpace(f.name.Value()),
		Host:             strings.TrimSpace(f.host.Value()),
		Port:             port,
		User:             strings.TrimSpace(f.user.Value()),
		Auth:             session.AuthMethods[f.auth.index],
		KeyPath:          expandHome(strings.TrimSpace(f.keyPath.Value())),
		RememberPassword: f.remember.checked,
	}
	if s.Auth == session.AuthPassword || s.Auth == session.AuthAgent {
		s.KeyPath = ""
	}
	usesSecret := s.Auth == session.AuthPassword || s.Auth == session.AuthKeyPassphrase
	if !usesSecret {
		s.RememberPassword = false
	}
	if f.editing != nil {
		s.ID = f.editing.ID
	} else {
		s.ID = session.NewID()
	}
	if err := s.Validate(); err != nil {
		f.errText = err.Error()
		return
	}
	if s.KeyPath != "" {
		if st, err := os.Stat(s.KeyPath); err != nil || st.IsDir() {
			f.errText = "private key file not found: " + s.KeyPath
			return
		}
	}
	secret := f.secret.Value()
	kind := credentials.Password
	if s.Auth == session.AuthKeyPassphrase {
		kind = credentials.Passphrase
	}
	if s.RememberPassword && secret != "" {
		if err := a.creds.Available(); err != nil {
			// Never fall back to insecure storage.
			s.RememberPassword = false
			a.message("Secure storage unavailable",
				"The system keyring (Secret Service) is not available, so the "+string(kind)+" was not saved. "+
					"It is kept in memory until SSH Manager exits.\n\n"+shortErr(err), true)
		}
	}
	if err := a.store.Put(&s); err != nil {
		f.errText = "saving failed: " + err.Error()
		return
	}
	// Secrets.
	id := s.ID
	switch {
	case !usesSecret || (!s.RememberPassword && f.hadStore):
		go a.creds.DeleteAll(id)
	}
	if usesSecret && secret != "" {
		if s.RememberPassword {
			// Remove a secret of the other kind if the method changed.
			other := credentials.Passphrase
			if kind == credentials.Passphrase {
				other = credentials.Password
			}
			go a.creds.Delete(id, other)
			a.storeSecretAsync(s, kind, secret)
		} else {
			a.creds.Remember(id, kind, secret)
		}
	}
	a.closeModal(f)
	for i, x := range a.store.All() {
		if x.ID == id {
			a.sidebarSel = i
		}
	}
	// Keep open tabs of this session in sync for future reconnects.
	for _, t := range a.tabs.All() {
		if t.Session.ID == id {
			t.Session = s
			if !t.Conn.Running() {
				t.Conn.Session = s
			}
		}
	}
	if connect {
		a.connectSession(&s)
	} else {
		a.notify("Session saved", msgInfo)
	}
}

func (f *sessionForm) draw(a *App, c *tui.Canvas) {
	title := "New SSH session"
	if f.editing != nil {
		title = "Edit session"
	}
	h := len(f.form.fields) + 7
	_, in := modalFrame(c, 74, h, title)
	f.form.draw(c, tui.Rect{X: in.X, Y: in.Y + 1, W: in.W, H: in.H - 1})
	y := in.Y + 1 + len(f.form.fields)
	if f.errText != "" {
		c.Text(in.X, y+1, "✖ "+f.errText, sError, in.W)
	} else if f.info != "" {
		c.Text(in.X, y+1, "! "+f.info, sWarn, in.W)
	} else {
		c.Text(in.X, y+1, "Tab/↑↓ move · ←→ change option · Esc cancel", sModalDim, in.W)
	}
}

func (f *sessionForm) key(a *App, k input.KeyEvent) {
	f.errText = ""
	f.form.key(k)
}

func (f *sessionForm) mouse(a *App, m input.MouseEvent) { f.form.mouse(m) }
func (f *sessionForm) paste(a *App, s string)           { f.form.paste(s) }

// ---- key file picker ----

type filePicker struct {
	title    string
	b        *filebrowser.Browser
	listRect tui.Rect
	form     form
	onPick   func(path string)
	rect     tui.Rect
}

func (a *App) openKeyPicker(f *sessionForm) {
	dir := filepath.Dir(expandHome(f.keyPath.Value()))
	if f.keyPath.Value() == "" {
		dir = expandHome("~/.ssh")
	}
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		dir = expandHome("~")
	}
	p := &filePicker{title: "Select SSH private key", b: filebrowser.New(dir, false, false)}
	p.b.ShowHidden = true
	p.b.Reload()
	p.onPick = func(path string) { f.keyPath.Set(path) }
	pick := func() {
		e, ok := p.b.Current()
		if !ok {
			return
		}
		if e.IsDir {
			p.b.Enter()
			return
		}
		a.closeModal(p)
		p.onPick(e.Path)
	}
	p.form.buttons = []button{
		{label: "Select", action: pick},
		{label: "Cancel", action: func() { a.closeModal(p) }},
	}
	p.form.cancel = func() { a.closeModal(p) }
	a.pushModal(p)
}

func (p *filePicker) draw(a *App, c *tui.Canvas) {
	outer, in := modalFrame(c, 72, c.H-4, p.title)
	p.rect = outer
	c.Text(in.X, in.Y, tildify(p.b.Dir), sModalTitle, in.W)
	p.listRect = tui.Rect{X: in.X, Y: in.Y + 1, W: in.W, H: in.H - 4}
	drawFileList(c, p.b, p.listRect, true, false)
	if p.b.Err != nil {
		c.Text(in.X, in.Y+in.H-3, truncateStr(p.b.Err.Error(), in.W), sError, in.W)
	} else {
		c.Text(in.X, in.Y+in.H-3, "Enter open/select · Backspace parent · . hidden files", sModalDim, in.W)
	}
	p.form.draw(c, tui.Rect{X: in.X, Y: in.Y + in.H - 1, W: in.W, H: 1})
}

func (p *filePicker) key(a *App, k input.KeyEvent) {
	switch {
	case k.Code == input.KeyEsc:
		a.closeModal(p)
	case k.Code == input.KeyUp:
		p.b.Move(-1)
	case k.Code == input.KeyDown:
		p.b.Move(1)
	case k.Code == input.KeyPgUp:
		p.b.Move(-10)
	case k.Code == input.KeyPgDown:
		p.b.Move(10)
	case k.Code == input.KeyBackspace || k.Code == input.KeyLeft:
		p.b.Up()
	case k.Code == input.KeyRight:
		p.b.Enter()
	case k.Code == input.KeyEnter:
		p.form.buttons[0].action()
	case k.Code == input.KeyRune && k.Rune == '.':
		p.b.ToggleHidden()
	}
}

func (p *filePicker) mouse(a *App, m input.MouseEvent) {
	if handleFileListMouse(a, p.b, p.listRect, m, func() { p.form.buttons[0].action() }) {
		return
	}
	if p.form.mouse(m) {
		return
	}
	if m.Action == input.MousePress && !p.rect.Contains(m.X, m.Y) {
		a.closeModal(p)
	}
}

func (p *filePicker) paste(*App, string) {}
