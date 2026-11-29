package app

import (
	"fmt"
	"strings"

	"github.com/ssh-manager/ssh-manager/internal/cell"
	"github.com/ssh-manager/ssh-manager/internal/scp"
	"github.com/ssh-manager/ssh-manager/internal/sshconn"
	"github.com/ssh-manager/ssh-manager/internal/tabs"
	"github.com/ssh-manager/ssh-manager/internal/tui"
)

type hit struct {
	r      tui.Rect
	action string
}

type tabHit struct {
	index int
	r     tui.Rect
	close tui.Rect
}

// geometry records where things were drawn, for mouse hit testing.
type geometry struct {
	headerBtns  []hit
	statusBtns  []hit
	sidebar     tui.Rect
	sidebarList tui.Rect
	sidebarPlus tui.Rect
	sidebarEdge int // x of the draggable sidebar border (-1 if hidden)
	tabBar      tui.Rect
	tabItems    []tabHit
	tabLeft     tui.Rect
	tabRight    tui.Rect
	work        tui.Rect
	panes       []tui.Rect
	inners      []tui.Rect
	transfers   tui.Rect
}

const minW, minH = 50, 12

func (a *App) sidebarWidth() int {
	if !a.cfg.SidebarVisible {
		return 0
	}
	w := a.cfg.SidebarWidth
	if w > a.W/2 {
		w = a.W / 2
	}
	if w < 12 {
		w = 12
	}
	return w
}

func (a *App) workspaceRect() tui.Rect {
	x := a.sidebarWidth()
	return tui.Rect{X: x, Y: 2, W: a.W - x, H: a.H - 3}
}

func statusColor(st sshconn.Status) cell.Color {
	switch st {
	case sshconn.StatusConnected:
		return colGreen
	case sshconn.StatusConnecting:
		return colYellow
	case sshconn.StatusError:
		return colRed
	}
	return colFaint
}

func keyLabel(spec string) string {
	if r := []rune(spec); len(r) == 1 {
		switch {
		case r[0] >= 'a' && r[0] <= 'z':
			return strings.ToUpper(spec)
		case r[0] >= 'A' && r[0] <= 'Z':
			return "Shift+" + spec
		}
		return spec
	}
	parts := strings.Split(spec, "+")
	for i, p := range parts {
		if len(p) > 1 {
			parts[i] = strings.ToUpper(p[:1]) + p[1:]
		}
	}
	return strings.Join(parts, "+")
}

func (a *App) draw() {
	c := a.canvas
	c.ResetClip()
	c.Clear(sBase)
	a.geo = geometry{sidebarEdge: -1}
	if a.W < minW || a.H < minH {
		msg := fmt.Sprintf("Terminal too small (%dx%d, need %dx%d)", a.W, a.H, minW, minH)
		c.Text(0, 0, msg, sBase, a.W)
		a.host.Render(c, tui.Cursor{})
		return
	}
	a.drawHeader(c)
	a.drawSidebar(c)
	a.drawTabBar(c)
	cur := a.drawPanes(c)
	a.drawStatusBar(c)
	for _, m := range a.modals {
		c.ResetClip()
		m.draw(a, c)
	}
	c.ResetClip()
	if len(a.modals) > 0 {
		cur = tui.Cursor{}
	}
	a.updateHostMouseMode()
	a.host.Render(c, cur)
}

// updateHostMouseMode enables all-motion reporting on the host terminal only
// while the focused remote application asked for it (mode 1003).
func (a *App) updateHostMouseMode() {
	want := false
	if t := a.activeTab(); t != nil && !a.cmdMode && len(a.modals) == 0 {
		want = t.Term.InputModes().Mouse == 4 // vt.MouseAny
	}
	if want != a.hostMouseAny {
		a.hostMouseAny = want
		if want {
			a.host.WriteRaw([]byte("\x1b[?1003h"))
		} else {
			a.host.WriteRaw([]byte("\x1b[?1003l"))
		}
	}
}

func (a *App) drawHeader(c *tui.Canvas) {
	c.Fill(tui.Rect{X: 0, Y: 0, W: a.W, H: 1}, ' ', sHeader)
	c.Text(1, 0, "SSH MANAGER", sHeaderLogo, -1)
	btns := []struct{ label, action string }{
		{"+ New", "new_session"},
		{"Split screen", "split_screen"},
		{"Upload", "scp_upload"},
		{"Transfers", "transfers"},
		{"Help", "help"},
	}
	x := a.W - 1
	for i := len(btns) - 1; i >= 0; i-- {
		w := cell.StringWidth(btns[i].label) + 2
		x -= w
		if x < 14 {
			break
		}
		r := tui.Rect{X: x, Y: 0, W: w, H: 1}
		c.Text(x+1, 0, btns[i].label, sHeaderBtn, -1)
		a.geo.headerBtns = append(a.geo.headerBtns, hit{r, btns[i].action})
		x--
	}
}

func (a *App) drawSidebar(c *tui.Canvas) {
	w := a.sidebarWidth()
	if w == 0 {
		return
	}
	r := tui.Rect{X: 0, Y: 1, W: w, H: a.H - 2}
	a.geo.sidebar = r
	a.geo.sidebarEdge = r.X + r.W - 1
	bs := sBorder
	if a.cmdMode && len(a.modals) == 0 {
		bs = st(colBlue, colBg)
	}
	c.Box(r, tui.BorderRounded, bs)
	c.Text(r.X+2, r.Y, " SESSIONS ", bold(st(colText, colBg)), r.W-6)
	a.geo.sidebarPlus = tui.Rect{X: r.X + r.W - 4, Y: r.Y, W: 3, H: 1}
	c.Text(r.X+r.W-4, r.Y, " + ", bold(st(colGreen, colBg)), 3)

	list := tui.Rect{X: r.X + 1, Y: r.Y + 1, W: r.W - 2, H: r.H - 3}
	a.geo.sidebarList = list
	sessions := a.store.All()
	if a.sidebarSel >= len(sessions) {
		a.sidebarSel = len(sessions) - 1
	}
	if a.sidebarSel < 0 {
		a.sidebarSel = 0
	}
	if a.sidebarSel < a.sidebarScroll {
		a.sidebarScroll = a.sidebarSel
	}
	if a.sidebarSel >= a.sidebarScroll+list.H {
		a.sidebarScroll = a.sidebarSel - list.H + 1
	}
	if a.sidebarScroll < 0 {
		a.sidebarScroll = 0
	}
	if len(sessions) == 0 {
		for i, l := range wrapText("No saved sessions. Click + or right-click here to add one.", list.W-2) {
			if i >= list.H {
				break
			}
			c.Text(list.X+1, list.Y+1+i, l, sDim, list.W-2)
		}
	}
	for i := a.sidebarScroll; i < len(sessions) && i-a.sidebarScroll < list.H; i++ {
		s := sessions[i]
		y := list.Y + i - a.sidebarScroll
		style := sBase
		if i == a.sidebarSel {
			style = sSelItem
			c.Fill(tui.Rect{X: list.X, Y: y, W: list.W, H: 1}, ' ', style)
		}
		dot := style
		dot.Fg = statusColor(a.sessionStatus(s.ID))
		dot.Attr = 0
		c.Text(list.X+1, y, "●", dot, 1)
		c.Text(list.X+3, y, cell.Truncate(s.Name, list.W-4), style, list.W-4)
	}
	if len(sessions) > list.H {
		c.Text(r.X+r.W-1, list.Y, "▴", sFaint, 1)
		c.Text(r.X+r.W-1, list.Y+list.H-1, "▾", sFaint, 1)
	}
	c.Text(r.X+2, r.Y+r.H-2, cell.Truncate("Right click for menu", r.W-4), sFaint, r.W-4)
}

func (a *App) tabLabel(t *tabs.Tab) string {
	l := " ● " + cell.Truncate(t.Title(), 24)
	if p := a.lay.PaneOf(t.ID); p >= 0 && len(a.lay.Panes) > 1 {
		l += fmt.Sprintf(" [%d]", p+1)
	}
	return l + "  × "
}

func (a *App) drawTabBar(c *tui.Canvas) {
	x0 := a.sidebarWidth()
	bar := tui.Rect{X: x0, Y: 1, W: a.W - x0, H: 1}
	a.geo.tabBar = bar
	c.Fill(bar, ' ', sBase)
	if a.tabs.Len() == 0 {
		c.Text(bar.X+1, bar.Y, "No open sessions", sFaint, bar.W-2)
		return
	}
	activeID := a.lay.ActiveTab()
	if i := a.tabs.Index(activeID); i >= 0 && i != a.tabs.ActiveIndex() {
		a.tabs.SetActive(i)
	}
	items, left, right := a.tabs.BarLayout(bar.W, func(t *tabs.Tab) int { return cell.StringWidth(a.tabLabel(t)) + 1 })
	if left {
		a.geo.tabLeft = tui.Rect{X: bar.X, Y: bar.Y, W: 1, H: 1}
		c.Text(bar.X, bar.Y, "◀", st(colBlue, colBg), 1)
	}
	if right {
		a.geo.tabRight = tui.Rect{X: bar.X + bar.W - 1, Y: bar.Y, W: 1, H: 1}
		c.Text(bar.X+bar.W-1, bar.Y, "▶", st(colBlue, colBg), 1)
	}
	for _, it := range items {
		t := a.tabs.Get(it.Index)
		x := bar.X + it.X
		w := it.W - 1
		style := sTabNormal
		if t.ID == activeID {
			style = sTabActive
		}
		r := tui.Rect{X: x, Y: bar.Y, W: w, H: 1}
		c.Fill(r, ' ', style)
		inPane := a.lay.PaneOf(t.ID)
		dot := style
		dot.Fg = statusColor(t.Status())
		dot.Attr = 0
		used := c.Text(x, bar.Y, " ", style, w)
		used += c.Text(x+used, bar.Y, "●", dot, w-used)
		name := " " + cell.Truncate(t.Title(), 24)
		ns := style
		if t.Bell && t.ID != activeID {
			ns.Fg = colYellow
		}
		used += c.Text(x+used, bar.Y, name, ns, w-used)
		if inPane >= 0 && len(a.lay.Panes) > 1 {
			used += c.Text(x+used, bar.Y, fmt.Sprintf(" [%d]", inPane+1), st(colBlue, style.Bg), w-used)
		}
		closeX := x + w - 2
		if closeX > x+used {
			c.Text(closeX, bar.Y, "×", st(colDim, style.Bg), 1)
		}
		a.geo.tabItems = append(a.geo.tabItems, tabHit{index: it.Index, r: r, close: tui.Rect{X: closeX - 1, Y: bar.Y, W: 3, H: 1}})
	}
}

// drawPanes draws the split layout and returns the host cursor.
func (a *App) drawPanes(c *tui.Canvas) tui.Cursor {
	work := a.workspaceRect()
	a.geo.work = work
	var cur tui.Cursor
	if a.tabs.Len() == 0 {
		lines := []string{
			"Welcome to SSH Manager",
			"",
			"Double-click a saved session to connect,",
			fmt.Sprintf("or press %s then %s to create a new one.", keyLabel(a.cfg.Keys["prefix"]), keyLabel(a.cfg.KeyFor("new_session"))),
			"",
			fmt.Sprintf("%s then %s shows all shortcuts.", keyLabel(a.cfg.Keys["prefix"]), keyLabel(a.cfg.KeyFor("help"))),
		}
		c.Box(work, tui.BorderRounded, sBorder)
		y := work.Y + (work.H-len(lines))/2
		for i, l := range lines {
			s := sDim
			if i == 0 {
				s = sTitle
			}
			x := work.X + (work.W-cell.StringWidth(l))/2
			c.Text(x, y+i, l, s, work.W-2)
		}
		return cur
	}
	rects := a.lay.Rects(work)
	a.geo.panes = rects
	a.geo.inners = make([]tui.Rect, len(rects))
	for i, r := range rects {
		if r.W < 3 || r.H < 3 {
			continue
		}
		inner := r.Inset(1)
		a.geo.inners[i] = inner
		active := i == a.lay.Active
		bstyle := sBorder
		if active {
			bstyle = sBorderAct
			if a.cmdMode {
				bstyle = st(colYellow, colBg)
			}
		}
		border := tui.BorderRounded
		c.Box(r, border, bstyle)
		t := a.tabs.ByID(a.lay.Panes[i])
		if t == nil {
			msg := "Empty pane — select a tab to show it here"
			c.Text(inner.X+max(0, (inner.W-cell.StringWidth(msg))/2), inner.Y+inner.H/2, msg, sFaint, inner.W)
			continue
		}
		// Keep the terminal size in sync with the pane.
		rows, cols := t.Term.Size()
		if rows != inner.H || cols != inner.W {
			t.Term.Resize(inner.H, inner.W)
			t.Conn.Resize(inner.H, inner.W)
		}
		if active {
			t.Bell = false
		}
		// Title.
		title := " "
		if len(a.lay.Panes) > 1 {
			title = fmt.Sprintf(" %d ", i+1)
		}
		ts := bstyle
		ts.Attr |= cell.Bold
		used := c.Text(r.X+1, r.Y, title, ts, r.W-2)
		dot := st(statusColor(t.Status()), colBg)
		used += c.Text(r.X+1+used, r.Y, "●", dot, r.W-2-used)
		name := " " + t.Session.Name + " — " + t.Session.Endpoint() + " "
		used += c.Text(r.X+1+used, r.Y, cell.Truncate(name, r.W-4-used), ts, r.W-2-used)
		cx, cy, vis, shape := a.drawTerminal(c, t, inner)
		// Right side of the title: scroll indicator / maximized marker.
		t.Term.Lock()
		off := t.Term.ViewOffset()
		t.Term.Unlock()
		var tags []string
		if off > 0 {
			tags = append(tags, fmt.Sprintf("scroll -%d", off))
		}
		if a.lay.Maximized {
			tags = append(tags, "maximized")
		}
		if len(tags) > 0 {
			tag := " " + strings.Join(tags, " · ") + " "
			tw := cell.StringWidth(tag)
			if r.W-2-used > tw+1 {
				c.Text(r.X+r.W-1-tw, r.Y, tag, st(colYellow, colBg), tw)
			}
		}
		if active && !a.cmdMode && vis {
			cur = tui.Cursor{X: inner.X + cx, Y: inner.Y + cy, Visible: true, Shape: shape}
		}
	}
	return cur
}

// drawTerminal copies the visible terminal screen into r and returns the
// cursor position.
func (a *App) drawTerminal(c *tui.Canvas, t *tabs.Tab, r tui.Rect) (int, int, bool, int) {
	term := t.Term
	term.Lock()
	defer term.Unlock()
	rev := term.ReverseVideo()
	rows := term.Rows()
	selOn := a.sel.active && a.sel.tabID == t.ID
	for y := 0; y < rows && y < r.H; y++ {
		line := term.VisibleLine(y)
		abs := term.AbsOf(y)
		for x := 0; x < len(line) && x < r.W; x++ {
			cl := line[x]
			s := cl.Style
			if s.Fg.IsDefault() {
				s.Fg = colTermFg
			}
			if s.Bg.IsDefault() {
				s.Bg = colTermBg
			}
			if rev != (s.Attr&cell.Reverse != 0) {
				s.Fg, s.Bg = s.Bg, s.Fg
			}
			s.Attr &^= cell.Reverse
			if s.Attr&cell.Hidden != 0 {
				s.Fg = s.Bg
				s.Attr &^= cell.Hidden
			}
			if selOn && a.sel.contains(abs, x) {
				s.Bg = colSelBg
				s.Fg = colWhite
			}
			cl.Style = s
			if cl.Width == 0 {
				// continuation of a wide character: SetCell of the leading
				// half already reserved it.
				if x == 0 {
					cl = cell.Blank(s)
				} else {
					continue
				}
			}
			if cl.Width == 2 && x+1 >= r.W {
				cl = cell.Blank(s)
			}
			c.SetCell(r.X+x, r.Y+y, cl)
		}
	}
	cx, cy, vis := term.Cursor()
	return cx, cy, vis, term.CursorShape()
}

func (a *App) drawStatusBar(c *tui.Canvas) {
	y := a.H - 1
	c.Fill(tui.Rect{X: 0, Y: y, W: a.W, H: 1}, ' ', sStatus)
	x := 0
	if a.cmdMode {
		x += c.Text(x, y, " COMMAND ", sModeCmd, -1)
	} else {
		x += c.Text(x, y, " TERMINAL ", sModeTerm, -1)
	}
	x++
	// Right side: transfers and connection count.
	right := fmt.Sprintf(" %d connected ", a.connectedCount())
	rw := cell.StringWidth(right)
	c.Text(a.W-rw, y, right, st(colGreen, colPanel), rw)
	rx := a.W - rw
	if xfers := a.xfer.List(); len(xfers) > 0 {
		active := 0
		var done, total int64
		failed := 0
		for _, i := range xfers {
			if !i.State.Finished() {
				active++
				done += i.Done
				total += i.Total
			}
			if i.State == scp.Failed {
				failed++
			}
		}
		var label string
		style := st(colBlue, colPanel)
		switch {
		case active > 0:
			pct := 0.0
			if total > 0 {
				pct = float64(done) / float64(total) * 100
			}
			label = fmt.Sprintf(" ⇪ %d upload(s) %.0f%% ", active, pct)
		case failed > 0:
			label = fmt.Sprintf(" ⇪ %d failed ", failed)
			style = st(colRed, colPanel)
		default:
			label = " ⇪ uploads done "
			style = st(colGreen, colPanel)
		}
		lw := cell.StringWidth(label)
		rx -= lw + 1
		if rx > x+10 {
			c.Text(rx, y, label, style, lw)
			a.geo.transfers = tui.Rect{X: rx, Y: y, W: lw, H: 1}
		}
	}
	avail := rx - x - 1
	if a.status.text != "" {
		s := sStatus
		switch a.status.kind {
		case msgError:
			s = sError
		case msgWarn:
			s = sWarn
		default:
			s = sOK
		}
		c.Text(x, y, cell.Truncate(a.status.text, avail), s, avail)
		return
	}
	var hints []struct{ key, label, action string }
	if a.cmdMode {
		hints = []struct{ key, label, action string }{
			{a.cfg.KeyFor("new_session"), "New", "new_session"},
			{a.cfg.KeyFor("split_screen"), "Split", "split_screen"},
			{a.cfg.KeyFor("scp_upload"), "Upload", "scp_upload"},
			{a.cfg.KeyFor("toggle_sidebar"), "Sidebar", "toggle_sidebar"},
			{a.cfg.KeyFor("close_session"), "Close", "close_session"},
			{a.cfg.KeyFor("maximize_pane"), "Max", "maximize_pane"},
			{a.cfg.KeyFor("reconnect"), "Reconnect", "reconnect"},
			{a.cfg.KeyFor("help"), "Help", "help"},
			{"Esc", "Terminal", "terminal_mode"},
		}
	} else {
		hints = []struct{ key, label, action string }{
			{keyLabel(a.cfg.Keys["prefix"]), "Command mode", "command_mode"},
			{a.cfg.KeyFor("new_session"), "New", "new_session"},
			{a.cfg.KeyFor("split_screen"), "Split", "split_screen"},
			{a.cfg.KeyFor("scp_upload"), "Upload", "scp_upload"},
			{a.cfg.KeyFor("help"), "Help", "help"},
		}
	}
	for _, h := range hints {
		k := keyLabel(h.key)
		w := cell.StringWidth(k) + 1 + cell.StringWidth(h.label) + 2
		if x+w > x+avail {
			break
		}
		start := x
		x += c.Text(x, y, k, sStatusKey, -1)
		x += c.Text(x, y, " "+h.label, sStatus, -1)
		a.geo.statusBtns = append(a.geo.statusBtns, hit{tui.Rect{X: start, Y: y, W: x - start, H: 1}, h.action})
		x += 2
		avail -= w
	}
}

func max(a, b int) int {
	if a > b {
		return a
	}
	return b
}
