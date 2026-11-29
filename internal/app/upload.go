package app

import (
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/ssh-manager/ssh-manager/internal/cell"
	"github.com/ssh-manager/ssh-manager/internal/filebrowser"
	"github.com/ssh-manager/ssh-manager/internal/input"
	"github.com/ssh-manager/ssh-manager/internal/scp"
	"github.com/ssh-manager/ssh-manager/internal/tabs"
	"github.com/ssh-manager/ssh-manager/internal/tui"
)

func truncateStr(s string, w int) string { return cell.Truncate(s, w) }

func tildify(p string) string {
	if h, err := os.UserHomeDir(); err == nil && h != "/" && (p == h || strings.HasPrefix(p, h+"/")) {
		return "~" + p[len(h):]
	}
	return p
}

// drawFileList renders a browser listing in r.
func drawFileList(c *tui.Canvas, b *filebrowser.Browser, r tui.Rect, focused, checkboxes bool) {
	c.Fill(r, ' ', st(colText, colBg))
	b.Scroll(r.H)
	for i := 0; i < r.H && b.Offset+i < len(b.Entries); i++ {
		idx := b.Offset + i
		e := b.Entries[idx]
		y := r.Y + i
		s := st(colText, colBg)
		if e.IsDir {
			s = st(colBlue, colBg)
		}
		if idx == b.Cursor {
			if focused {
				s = sMenuSel
			} else {
				s = st(s.Fg, colFieldFoc)
			}
			c.Fill(tui.Rect{X: r.X, Y: y, W: r.W, H: 1}, ' ', s)
		}
		x := r.X + 1
		if checkboxes {
			mark := "[ ] "
			if e.Parent {
				mark = "    "
			} else if b.Selected[e.Path] {
				mark = "[x] "
			}
			x += c.Text(x, y, mark, s, 4)
		}
		name := e.Name
		if e.IsDir && !e.Parent {
			name += "/"
		}
		if e.IsLink {
			name += " →"
		}
		size := ""
		if !e.IsDir {
			size = scp.FormatBytes(e.Size)
		}
		sw := cell.StringWidth(size)
		c.Text(x, y, cell.Truncate(name, r.W-(x-r.X)-sw-2), s, r.W-(x-r.X)-sw-2)
		if size != "" {
			c.Text(r.X+r.W-sw-1, y, size, s, sw)
		}
	}
	if len(b.Entries) > r.H {
		pos := 0
		if len(b.Entries) > 1 {
			pos = b.Cursor * (r.H - 1) / (len(b.Entries) - 1)
		}
		c.Text(r.X+r.W-1, r.Y+pos, "▐", st(colFaint, colBg), 1)
	}
}

// handleFileListMouse handles clicks and wheel on a file list. activate is
// called on double click of a file. It returns true if the event was used.
func handleFileListMouse(a *App, b *filebrowser.Browser, r tui.Rect, m input.MouseEvent, activate func()) bool {
	if !r.Contains(m.X, m.Y) {
		return false
	}
	switch m.Button {
	case input.WheelUp:
		b.Move(-3)
		return true
	case input.WheelDown:
		b.Move(3)
		return true
	}
	if m.Action != input.MousePress || m.Button != input.ButtonLeft {
		return true
	}
	idx := b.Offset + m.Y - r.Y
	if idx >= len(b.Entries) {
		return true
	}
	b.Cursor = idx
	dbl := a.click.double(m)
	e := b.Entries[idx]
	if dbl {
		if e.IsDir {
			b.Enter()
		} else if activate != nil {
			activate()
		}
	}
	return true
}

// ---- upload dialog ----

type uploadDialog struct {
	b        *filebrowser.Browser
	remote   *textField
	target   *choiceField
	tabIDs   []string
	form     form
	listRect tui.Rect
	focusLst bool
	rect     tui.Rect
	errText  string
}

func (a *App) openUploadDialog() {
	if a.tabs.Len() == 0 {
		a.notify("Open an SSH session first — uploads go to an open session", msgWarn)
		return
	}
	cwd, _ := os.Getwd()
	if h, err := os.UserHomeDir(); err == nil && (cwd == "/" || cwd == "") {
		cwd = h
	}
	d := &uploadDialog{b: filebrowser.New(cwd, true, true), focusLst: true}
	d.remote = newText("Remote destination", "~/")
	d.remote.maxLen = 4096
	active := a.activeTab()
	var opts []string
	idx := 0
	for i, t := range a.tabs.All() {
		label := fmt.Sprintf("%s (%s)", t.Session.Name, t.Session.Endpoint())
		if p := a.lay.PaneOf(t.ID); p >= 0 && len(a.lay.Panes) > 1 {
			label = fmt.Sprintf("[%d] %s", p+1, label)
		}
		opts = append(opts, label)
		d.tabIDs = append(d.tabIDs, t.ID)
		if active != nil && t.ID == active.ID {
			idx = i
		}
	}
	d.target = &choiceField{lbl: "Target session", options: opts, index: idx}
	d.form = form{fields: []field{d.remote, d.target}, labelW: 22, cancel: func() { a.closeModal(d) }}
	d.form.buttons = []button{
		{label: "Upload", action: func() { a.startUpload(d) }},
		{label: "Cancel", action: func() { a.closeModal(d) }},
	}
	a.pushModal(d)
}

func (a *App) startUpload(d *uploadDialog) {
	items := d.b.SelectedPaths()
	if len(items) == 0 {
		if e, ok := d.b.Current(); ok && !e.Parent {
			items = []string{e.Path}
		}
	}
	if len(items) == 0 {
		d.errText = "Select files or directories (Space) first"
		return
	}
	remote := strings.TrimSpace(d.remote.Value())
	if remote == "" {
		remote = "."
	}
	if strings.ContainsAny(remote, "\x00\n\r") {
		d.errText = "Invalid remote path"
		return
	}
	var t *tabs.Tab
	if d.target.index >= 0 && d.target.index < len(d.tabIDs) {
		t = a.tabs.ByID(d.tabIDs[d.target.index])
	}
	if t == nil {
		d.errText = "Target session is no longer open"
		return
	}
	cp := t.Conn.ControlPath()
	sftp := a.sshVer.AtLeast(8, 7)
	a.xfer.Start(scp.Spec{
		TabID:       t.ID,
		Session:     t.Session,
		ControlPath: cp,
		SFTP:        sftp,
		Items:       items,
		RemoteDir:   remote,
		Prompts:     transferPrompts{a: a, key: fmt.Sprintf("xfer-%d", time.Now().UnixNano()), s: t.Session},
	})
	a.closeModal(d)
	a.openTransfers()
	a.notify(fmt.Sprintf("Uploading %d item(s) to %s:%s", len(items), t.Session.Name, remote), msgInfo)
}

func (d *uploadDialog) draw(a *App, c *tui.Canvas) {
	outer, in := modalFrame(c, 90, c.H-2, "Upload files (SCP)")
	d.rect = outer
	c.Text(in.X, in.Y, "Local: ", sModalDim, 7)
	c.Text(in.X+7, in.Y, cell.Truncate(tildify(d.b.Dir), in.W-7), sModalTitle, in.W-7)
	listH := in.H - 7
	d.listRect = tui.Rect{X: in.X, Y: in.Y + 1, W: in.W, H: listH}
	drawFileList(c, d.b, d.listRect, d.focusLst, true)
	y := in.Y + 1 + listH
	n := len(d.b.Selected)
	info := fmt.Sprintf("%d selected · Space select · Enter open dir · Backspace parent · Ctrl+A all · . hidden", n)
	if d.errText != "" {
		c.Text(in.X, y, d.errText, sError, in.W)
	} else {
		c.Text(in.X, y, cell.Truncate(info, in.W), sModalDim, in.W)
	}
	if d.focusLst {
		saved := d.form.focus
		d.form.focus = len(d.form.fields) + len(d.form.buttons) + 1 // nothing focused
		d.drawForm(c, in, y)
		d.form.focus = saved
	} else {
		d.drawForm(c, in, y)
	}
}

func (d *uploadDialog) drawForm(c *tui.Canvas, in tui.Rect, y int) {
	// Draw without fixFocus so that "no focus" is preserved.
	f := &d.form
	f.fieldRects = make([]tui.Rect, len(f.fields))
	for i, fl := range f.fields {
		ls := sModal
		if i == f.focus {
			ls = bold(ls)
		}
		c.Text(in.X, y+1+i, fl.label(), ls, f.labelW-1)
		fr := tui.Rect{X: in.X + f.labelW, Y: y + 1 + i, W: in.W - f.labelW, H: 1}
		fl.draw(c, fr, i == f.focus)
		f.fieldRects[i] = fr
	}
	bf := f.focus - len(f.fields)
	f.btnRects = drawButtons(c, tui.Rect{X: in.X, Y: in.Y + in.H - 1, W: in.W, H: 1}, f.buttons, bf)
	hint := "Tab switches between the file list and the fields"
	c.Text(in.X, in.Y+in.H-1, cell.Truncate(hint, in.W-30), sModalDim, in.W-30)
}

func (d *uploadDialog) key(a *App, k input.KeyEvent) {
	d.errText = ""
	if k.Code == input.KeyEsc {
		a.closeModal(d)
		return
	}
	if d.focusLst {
		b := d.b
		switch {
		case k.Code == input.KeyTab && k.Mod&input.ModShift != 0:
			d.focusLst = false
			d.form.focus = len(d.form.fields) + len(d.form.buttons) - 1
		case k.Code == input.KeyTab:
			d.focusLst = false
			d.form.focus = 0
		case k.Code == input.KeyUp:
			b.Move(-1)
		case k.Code == input.KeyDown:
			b.Move(1)
		case k.Code == input.KeyPgUp:
			b.Move(-10)
		case k.Code == input.KeyPgDown:
			b.Move(10)
		case k.Code == input.KeyHome:
			b.Cursor = 0
		case k.Code == input.KeyEnd:
			b.Cursor = len(b.Entries) - 1
		case k.Code == input.KeyEnter || k.Code == input.KeyRight:
			if e, ok := b.Current(); ok && e.IsDir {
				b.Enter()
			} else if k.Code == input.KeyEnter {
				b.Toggle()
				b.Move(1)
			}
		case k.Code == input.KeyBackspace || k.Code == input.KeyLeft:
			b.Up()
		case k.Code == input.KeyRune && k.Rune == ' ' && k.Mod == 0:
			b.Toggle()
			b.Move(1)
		case k.Code == input.KeyRune && k.Rune == 'a' && k.Mod == input.ModCtrl:
			b.SelectAll()
		case k.Code == input.KeyRune && k.Rune == '.' && k.Mod == 0:
			b.ToggleHidden()
		}
		return
	}
	// Form focus.
	last := len(d.form.fields) + len(d.form.buttons) - 1
	if k.Code == input.KeyTab && k.Mod&input.ModShift == 0 && d.form.focus == last {
		d.focusLst = true
		return
	}
	if k.Code == input.KeyTab && k.Mod&input.ModShift != 0 && d.form.focus == 0 {
		d.focusLst = true
		return
	}
	if k.Code == input.KeyEnter && d.form.focus < len(d.form.fields) {
		a.startUpload(d)
		return
	}
	d.form.key(k)
}

func (d *uploadDialog) mouse(a *App, m input.MouseEvent) {
	if d.listRect.Contains(m.X, m.Y) {
		d.focusLst = true
		if m.Action == input.MousePress && m.Button == input.ButtonLeft {
			// Clicking the checkbox column toggles the selection.
			idx := d.b.Offset + m.Y - d.listRect.Y
			if m.X <= d.listRect.X+4 && idx < len(d.b.Entries) {
				d.b.Cursor = idx
				d.b.Toggle()
				return
			}
		}
		handleFileListMouse(a, d.b, d.listRect, m, func() { d.b.Toggle() })
		return
	}
	if m.Action == input.MousePress && m.Button == input.ButtonLeft {
		for _, r := range d.form.fieldRects {
			if r.Contains(m.X, m.Y) {
				d.focusLst = false
			}
		}
		for _, r := range d.form.btnRects {
			if r.Contains(m.X, m.Y) {
				d.focusLst = false
			}
		}
	}
	d.form.mouse(m)
}

func (d *uploadDialog) paste(a *App, s string) {
	if !d.focusLst {
		d.form.paste(s)
	}
}

// ---- transfers view ----

type transfersView struct {
	sel  int
	form form
	rect tui.Rect
	rows []tui.Rect
	ids  []int
}

func (a *App) openTransfers() {
	for _, m := range a.modals {
		if _, ok := m.(*transfersView); ok {
			return
		}
	}
	v := &transfersView{}
	v.form.buttons = []button{
		{label: "Cancel transfer", action: func() { a.cancelSelectedTransfer(v) }},
		{label: "Clear finished", action: func() { a.xfer.ClearFinished() }},
		{label: "Close", action: func() { a.closeModal(v) }},
	}
	v.form.focus = 2
	v.form.cancel = func() { a.closeModal(v) }
	a.pushModal(v)
}

func (a *App) cancelSelectedTransfer(v *transfersView) {
	if v.sel >= 0 && v.sel < len(v.ids) {
		a.xfer.Cancel(v.ids[v.sel])
	}
}

func (v *transfersView) draw(a *App, c *tui.Canvas) {
	list := a.xfer.List()
	h := len(list)*4 + 5
	if len(list) == 0 {
		h = 7
	}
	outer, in := modalFrame(c, 86, h, "Transfers")
	v.rect = outer
	v.rows = nil
	v.ids = nil
	if v.sel >= len(list) {
		v.sel = len(list) - 1
	}
	if v.sel < 0 {
		v.sel = 0
	}
	if len(list) == 0 {
		c.Text(in.X, in.Y+1, "No transfers.", sModalDim, in.W)
	}
	maxRows := (in.H - 2) / 4
	start := 0
	if v.sel >= maxRows {
		start = v.sel - maxRows + 1
	}
	y := in.Y
	for i := start; i < len(list) && i-start < maxRows; i++ {
		t := list[i]
		v.ids = append(v.ids, 0)
		row := tui.Rect{X: in.X, Y: y, W: in.W, H: 3}
		bg := colPanel
		if i == v.sel {
			bg = colField
			c.Fill(row, ' ', st(colText, bg))
		}
		stColor := colBlue
		switch t.State {
		case scp.Done:
			stColor = colGreen
		case scp.Failed:
			stColor = colRed
		case scp.Cancelled:
			stColor = colFaint
		}
		head := fmt.Sprintf("#%d → %s:%s (%d item(s))", t.ID, t.Target, t.RemoteDir, t.Items)
		c.Text(in.X+1, y, cell.Truncate(head, in.W-16), bold(st(colText, bg)), in.W-16)
		stLabel := strings.ToUpper(t.State.String())
		c.Text(in.X+in.W-1-cell.StringWidth(stLabel), y, stLabel, bold(st(stColor, bg)), 12)
		// Progress bar.
		pct := t.Percent()
		barW := in.W - 10
		filled := int(float64(barW) * pct / 100)
		for x := 0; x < barW; x++ {
			ch := '░'
			col := colFaint
			if x < filled {
				ch = '█'
				col = stColor
			}
			c.Put(in.X+1+x, y+1, ch, st(col, bg))
		}
		c.Text(in.X+2+barW, y+1, fmt.Sprintf("%5.1f%%", pct), st(colText, bg), 7)
		// Details.
		detail := fmt.Sprintf("%s / %s", scp.FormatBytes(t.Done), scp.FormatBytes(t.Total))
		if t.State == scp.Running {
			detail += fmt.Sprintf(" · %s/s", scp.FormatBytes(int64(t.Speed)))
			if t.Current != "" {
				detail += " · " + t.Current
			}
		}
		if t.Err != "" {
			detail += " · " + t.Err
		}
		ds := st(colDim, bg)
		if t.State == scp.Failed {
			ds = st(colRed, bg)
		}
		c.Text(in.X+1, y+2, cell.Truncate(detail, in.W-2), ds, in.W-2)
		v.rows = append(v.rows, row)
		v.ids[len(v.ids)-1] = t.ID
		y += 4
	}
	// Map selection index to visible rows.
	v.sel = clamp(v.sel, 0, max(0, len(list)-1))
	if len(list) > 0 && start > 0 {
		// ids/rows are relative to start
		ids := make([]int, start)
		v.ids = append(ids, v.ids...)
		rows := make([]tui.Rect, start)
		v.rows = append(rows, v.rows...)
	}
	cancelable := len(list) > 0 && v.sel < len(list) && !list[v.sel].State.Finished()
	v.form.buttons[0].disabled = func() bool { return !cancelable }
	v.form.draw(c, tui.Rect{X: in.X, Y: in.Y, W: in.W, H: in.H})
	c.Text(in.X, in.Y+in.H-1, "Esc closes; uploads continue", sModalDim, max(0, in.W-58))
}

func (v *transfersView) key(a *App, k input.KeyEvent) {
	switch k.Code {
	case input.KeyUp:
		v.sel--
	case input.KeyDown:
		v.sel++
	case input.KeyDelete:
		a.cancelSelectedTransfer(v)
	default:
		if k.Code == input.KeyLeft || k.Code == input.KeyRight {
			if k.Code == input.KeyLeft {
				v.form.moveFocus(-1)
			} else {
				v.form.moveFocus(1)
			}
			return
		}
		v.form.key(k)
	}
}

func (v *transfersView) mouse(a *App, m input.MouseEvent) {
	if m.Action == input.MousePress && m.Button == input.ButtonLeft {
		for i, r := range v.rows {
			if r.W > 0 && r.Contains(m.X, m.Y) {
				v.sel = i
				return
			}
		}
	}
	if v.form.mouse(m) {
		return
	}
	if m.Action == input.MousePress && !v.rect.Contains(m.X, m.Y) {
		a.closeModal(v)
	}
}

func (v *transfersView) paste(*App, string) {}
