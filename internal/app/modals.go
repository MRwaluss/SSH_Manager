package app

import (
	"fmt"
	"sort"
	"strings"

	"github.com/ssh-manager/ssh-manager/internal/cell"
	"github.com/ssh-manager/ssh-manager/internal/config"
	"github.com/ssh-manager/ssh-manager/internal/input"
	"github.com/ssh-manager/ssh-manager/internal/sshconn"
	"github.com/ssh-manager/ssh-manager/internal/tui"
)

// ---- context menu ----

type menuItem struct {
	label   string
	enabled bool
	action  func()
}

type menu struct {
	x, y  int
	items []menuItem
	sel   int
	rect  tui.Rect
}

func newMenu(x, y int, items []menuItem) *menu {
	m := &menu{x: x, y: y, items: items}
	m.sel = -1
	m.step(1)
	return m
}

func (m *menu) step(d int) {
	n := len(m.items)
	for i := 0; i < n; i++ {
		m.sel = (m.sel + d + n) % n
		if m.items[m.sel].enabled {
			return
		}
	}
}

func (m *menu) draw(a *App, c *tui.Canvas) {
	w := 0
	for _, it := range m.items {
		if l := cell.StringWidth(it.label); l > w {
			w = l
		}
	}
	w += 4
	h := len(m.items) + 2
	x, y := m.x, m.y+1
	if x+w > c.W {
		x = c.W - w
	}
	if y+h > c.H {
		y = m.y - h
		if y < 0 {
			y = c.H - h
		}
	}
	if x < 0 {
		x = 0
	}
	m.rect = tui.Rect{X: x, Y: y, W: w, H: h}
	c.Fill(m.rect, ' ', sModal)
	c.Box(m.rect, tui.BorderSingle, sModalBdr)
	for i, it := range m.items {
		s := sModal
		if !it.enabled {
			s = sFieldDis
		} else if i == m.sel {
			s = sMenuSel
		}
		r := tui.Rect{X: x + 1, Y: y + 1 + i, W: w - 2, H: 1}
		c.Fill(r, ' ', s)
		c.Text(x+2, y+1+i, it.label, s, w-4)
	}
}

func (m *menu) activate(a *App, i int) {
	if i < 0 || i >= len(m.items) || !m.items[i].enabled {
		return
	}
	a.closeModal(m)
	if m.items[i].action != nil {
		m.items[i].action()
	}
}

func (m *menu) key(a *App, k input.KeyEvent) {
	switch k.Code {
	case input.KeyEsc:
		a.closeModal(m)
	case input.KeyUp:
		m.step(-1)
	case input.KeyDown, input.KeyTab:
		m.step(1)
	case input.KeyEnter:
		m.activate(a, m.sel)
	case input.KeyRune:
		if k.Rune == 'k' {
			m.step(-1)
		} else if k.Rune == 'j' {
			m.step(1)
		}
	}
}

func (m *menu) mouse(a *App, ev input.MouseEvent) {
	inside := m.rect.Inset(1).Contains(ev.X, ev.Y)
	i := ev.Y - m.rect.Y - 1
	switch {
	case ev.Action == input.MouseMotion && inside:
		if m.items[i].enabled {
			m.sel = i
		}
	case ev.Action == input.MouseRelease && inside && ev.Button == input.ButtonLeft:
		// Releasing over an item after a right-button press-drag selects it.
	case ev.Action == input.MousePress && ev.Button == input.ButtonLeft && inside:
		m.activate(a, i)
	case ev.Action == input.MousePress && !m.rect.Contains(ev.X, ev.Y):
		a.closeModal(m)
	}
}

func (m *menu) paste(*App, string) {}

// ---- confirmation and message dialogs ----

type dialog struct {
	title   string
	text    string
	form    form
	warning bool
}

func (a *App) confirm(title, text string, yes func()) {
	d := &dialog{title: title, text: text}
	d.form.buttons = []button{
		{label: "Yes", action: func() { a.closeModal(d); yes() }},
		{label: "No", action: func() { a.closeModal(d) }},
	}
	d.form.cancel = func() { a.closeModal(d) }
	a.pushModal(d)
}

func (a *App) message(title, text string, warning bool) {
	d := &dialog{title: title, text: text, warning: warning}
	d.form.buttons = []button{{label: "OK", action: func() { a.closeModal(d) }}}
	d.form.cancel = func() { a.closeModal(d) }
	a.pushModal(d)
}

func (d *dialog) draw(a *App, c *tui.Canvas) {
	w := 60
	if w > c.W-4 {
		w = c.W - 4
	}
	lines := wrapText(d.text, w-4)
	_, in := modalFrame(c, w, len(lines)+5, d.title)
	s := sModal
	if d.warning {
		s = sWarn
	}
	for i, l := range lines {
		c.Text(in.X, in.Y+1+i, l, s, in.W)
	}
	d.form.draw(c, tui.Rect{X: in.X, Y: in.Y, W: in.W, H: in.H})
}

func (d *dialog) key(a *App, k input.KeyEvent) {
	if k.Code == input.KeyRune && len(d.form.buttons) == 2 {
		switch k.Rune {
		case 'y', 'Y':
			d.form.buttons[0].action()
			return
		case 'n', 'N':
			d.form.buttons[1].action()
			return
		}
	}
	if k.Code == input.KeyLeft || k.Code == input.KeyRight {
		d.form.moveFocus(1)
		return
	}
	d.form.key(k)
}

func (d *dialog) mouse(a *App, m input.MouseEvent) { d.form.mouse(m) }
func (d *dialog) paste(*App, string)               {}

// ---- askpass prompt ----

type promptDialog struct {
	ev       evPrompt
	finish   func(answer string, ok bool)
	input    *textField
	remember *checkField
	form     form
	answered bool
}

func (a *App) openPrompt(e evPrompt) {
	// The tab may have been closed meanwhile.
	if e.origin == "connection" && a.tabs.ByID(e.tabID) == nil {
		e.reply <- promptReply{}
		return
	}
	p := &promptDialog{ev: e}
	finish := func(ans string, ok bool) {
		if p.answered {
			return
		}
		p.answered = true
		a.closeModal(p)
		e.reply <- promptReply{answer: ans, ok: ok}
	}
	p.finish = finish
	switch e.kind {
	case sshconn.PromptHostKey:
		p.form.buttons = []button{
			{label: "Accept and connect", action: func() { finish("yes", true) }},
			{label: "Reject", action: func() { finish("no", true) }},
		}
		p.form.focus = 1 // safe default
	case sshconn.PromptConfirm:
		p.form.buttons = []button{
			{label: "Yes", action: func() { finish("yes", true) }},
			{label: "No", action: func() { finish("no", true) }},
		}
	case sshconn.PromptInfo:
		p.form.buttons = []button{{label: "OK", action: func() { finish("", true) }}}
	default:
		lbl := "Answer"
		switch e.kind {
		case sshconn.PromptPassword:
			lbl = "Password"
		case sshconn.PromptPassphrase:
			lbl = "Passphrase"
		}
		p.input = newText(lbl, "")
		p.input.mask = true
		p.input.maxLen = 4096
		p.form.fields = []field{p.input}
		if _, ok := credKind(e.kind); ok && e.session.ID != "" {
			p.remember = &checkField{lbl: "Remember in keyring", checked: e.session.RememberPassword}
			p.form.fields = append(p.form.fields, p.remember)
		}
		p.form.labelW = 22
		submit := func() {
			ans := p.input.Value()
			if ck, ok := credKind(e.kind); ok && e.session.ID != "" {
				persist := p.remember != nil && p.remember.checked
				if e.origin == "connection" {
					if t := a.tabs.ByID(e.tabID); t != nil {
						t.PendingSecrets = append(t.PendingSecrets[:0], pendingFor(ck, ans, persist)...)
					}
				} else if persist {
					a.storeSecretAsync(e.session, ck, ans)
				} else {
					a.creds.Remember(e.session.ID, ck, ans)
				}
			}
			finish(ans, true)
		}
		p.form.buttons = []button{
			{label: "OK", action: submit},
			{label: "Cancel", action: func() { finish("", false) }},
		}
		// Enter in the input submits.
		p.input.filter = nil
	}
	p.form.cancel = func() { finish("", false) }
	a.pushModal(p)
}

func (p *promptDialog) title() string {
	switch p.ev.kind {
	case sshconn.PromptHostKey:
		return "Unknown host key"
	case sshconn.PromptPassword:
		return "Password required"
	case sshconn.PromptPassphrase:
		return "Key passphrase required"
	case sshconn.PromptConfirm:
		return "Confirmation"
	case sshconn.PromptInfo:
		return "SSH"
	}
	return "Authentication"
}

func (p *promptDialog) draw(a *App, c *tui.Canvas) {
	w := 76
	if w > c.W-4 {
		w = c.W - 4
	}
	head := fmt.Sprintf("%s (%s)", p.ev.session.Name, p.ev.session.Endpoint())
	if p.ev.origin == "transfer" {
		head += " — SCP upload"
	}
	text := strings.TrimSpace(p.ev.prompt)
	lines := wrapText(text, w-4)
	extra := 0
	if p.ev.retry {
		extra = 1
	}
	h := len(lines) + len(p.form.fields) + 6 + extra
	_, in := modalFrame(c, w, h, p.title())
	c.Text(in.X, in.Y, cell.Truncate(head, in.W), sModalDim, in.W)
	y := in.Y + 1
	if p.ev.retry {
		c.Text(in.X, y, "The stored or previous answer was rejected. Please try again.", sWarn, in.W)
		y++
	}
	for _, l := range lines {
		s := sModal
		if p.ev.kind == sshconn.PromptHostKey && strings.Contains(l, "SHA256:") {
			s = bold(st(colYellow, colPanel))
		}
		c.Text(in.X, y, l, s, in.W)
		y++
	}
	y++
	p.form.draw(c, tui.Rect{X: in.X, Y: y, W: in.W, H: in.Y + in.H - y})
}

func (p *promptDialog) key(a *App, k input.KeyEvent) {
	if p.input != nil && p.form.focus == 0 && k.Code == input.KeyEnter {
		p.form.buttons[0].action()
		return
	}
	if p.input == nil && (k.Code == input.KeyLeft || k.Code == input.KeyRight) {
		p.form.moveFocus(1)
		return
	}
	p.form.key(k)
}

func (p *promptDialog) mouse(a *App, m input.MouseEvent) { p.form.mouse(m) }
func (p *promptDialog) paste(a *App, s string)           { p.form.paste(s) }

// ---- help ----

type helpView struct {
	lines  []string
	offset int
	rect   tui.Rect
}

func newHelp(a *App) *helpView {
	names := map[string]string{
		config.ActNewSession: "New SSH session", config.ActNextTab: "Next tab", config.ActPrevTab: "Previous tab",
		config.ActSplit: "Split screen", config.ActPaneLeft: "Focus pane left", config.ActPaneRight: "Focus pane right",
		config.ActPaneUp: "Focus pane up", config.ActPaneDown: "Focus pane down", config.ActMaximize: "Maximize / restore pane",
		config.ActUpload: "Upload files (SCP)", config.ActClose: "Close session", config.ActSidebar: "Show / hide sidebar",
		config.ActReconnect: "Reconnect", config.ActHelp: "Help", config.ActQuit: "Quit",
		config.ActTransfers: "Transfers", config.ActSidebarUp: "Sidebar: previous session", config.ActSidebarDown: "Sidebar: next session",
		config.ActConnect: "Connect selected session", config.ActEdit: "Edit selected session", config.ActDuplicate: "Duplicate selected session",
		config.ActDelete: "Delete selected session", config.ActDisconnect: "Disconnect active session",
		config.ActDuplicateTab: "Duplicate active session (new tab)",
		config.ActSidebarWider: "Sidebar wider", config.ActSidebarNarrow: "Sidebar narrower",
		config.ActGrowWidth: "Grow pane width", config.ActShrinkWidth: "Shrink pane width",
		config.ActGrowHeight: "Grow pane height", config.ActShrinkHeight: "Shrink pane height",
		config.ActRemovePane: "Remove pane (keeps session)", config.ActScrollUp: "Scroll back", config.ActScrollDown: "Scroll forward",
		config.ActPaste: "Paste copied text", config.ActCopy: "Copy selection", config.ActRedraw: "Redraw screen",
		config.ActTerminalMode: "Back to terminal mode",
	}
	var acts []string
	for k := range names {
		acts = append(acts, k)
	}
	sort.Slice(acts, func(i, j int) bool { return names[acts[i]] < names[acts[j]] })
	lines := []string{
		"MODES",
		"  TERMINAL  all keys go to the active SSH session (Ctrl+C, Ctrl+D, Ctrl+Z, F-keys…).",
		fmt.Sprintf("  COMMAND   press %s to control the manager; Esc returns to the terminal.", keyLabel(a.cfg.Keys["prefix"])),
		fmt.Sprintf("            Press %s twice to send it to the remote session.", keyLabel(a.cfg.Keys["prefix"])),
		"",
		"COMMAND MODE KEYS",
	}
	for _, act := range acts {
		keys := strings.Split(a.cfg.Keys[act], ",")
		for i := range keys {
			keys[i] = keyLabel(strings.TrimSpace(keys[i]))
		}
		lines = append(lines, fmt.Sprintf("  %-16s %s", strings.Join(keys, ", "), names[act]))
	}
	lines = append(lines,
		"  1 … 9            Jump to tab",
		"",
		"MOUSE",
		"  Sidebar: click to select, double-click to connect, right-click for the menu,",
		"           drag the right border to resize.",
		"  Tabs: click to switch, × or middle-click to close, right-click for the menu.",
		"  Panes: click to focus, drag borders to resize, right-click for the menu.",
		"  Terminal: drag to select and copy, middle-click pastes, wheel scrolls back.",
		"  When a remote program uses the mouse (htop, mc, vim), events go to it;",
		"  hold Shift (or use command mode) to select text instead.",
		"",
		"FILES",
		"  Config:   "+a.opts.Paths.ConfigFile(),
		"  Sessions: "+a.opts.Paths.SessionsFile(),
		"  State:    "+a.opts.Paths.StateDir,
		"  Secrets:  system keyring (Secret Service), never in files.",
	)
	return &helpView{lines: lines}
}

func (h *helpView) draw(a *App, c *tui.Canvas) {
	w := 84
	hgt := len(h.lines) + 4
	outer, in := modalFrame(c, w, hgt, "Help")
	h.rect = outer
	visible := in.H - 1
	if h.offset > len(h.lines)-visible {
		h.offset = len(h.lines) - visible
	}
	if h.offset < 0 {
		h.offset = 0
	}
	for i := 0; i < visible && h.offset+i < len(h.lines); i++ {
		l := h.lines[h.offset+i]
		s := sModal
		if l != "" && l[0] != ' ' {
			s = sModalTitle
		}
		c.Text(in.X, in.Y+i, l, s, in.W)
	}
	c.Text(in.X, in.Y+in.H-1, "↑/↓ scroll · Esc close", sModalDim, in.W)
}

func (h *helpView) key(a *App, k input.KeyEvent) {
	switch k.Code {
	case input.KeyUp:
		h.offset--
	case input.KeyDown:
		h.offset++
	case input.KeyPgUp:
		h.offset -= 10
	case input.KeyPgDown:
		h.offset += 10
	default:
		a.closeModal(h)
	}
}

func (h *helpView) mouse(a *App, m input.MouseEvent) {
	switch {
	case m.Button == input.WheelUp:
		h.offset -= 3
	case m.Button == input.WheelDown:
		h.offset += 3
	case m.Action == input.MousePress && !h.rect.Contains(m.X, m.Y):
		a.closeModal(h)
	}
}

func (h *helpView) paste(*App, string) {}
