package app

import (
	"time"

	"github.com/ssh-manager/ssh-manager/internal/config"
	"github.com/ssh-manager/ssh-manager/internal/input"
	"github.com/ssh-manager/ssh-manager/internal/layout"
	"github.com/ssh-manager/ssh-manager/internal/tabs"
	"github.com/ssh-manager/ssh-manager/internal/vt"
)

type dragKind int

const (
	dragNone dragKind = iota
	dragSidebar
	dragDivider
	dragSelect
	dragRemote // mouse button held inside a remote application
)

type dragState struct {
	kind    dragKind
	divider layout.Divider
	tabID   string
}

type clickTracker struct {
	at     time.Time
	x, y   int
	button input.MouseButton
}

// double registers a press and reports whether it completes a double click.
func (c *clickTracker) double(m input.MouseEvent) bool {
	now := time.Now()
	d := now.Sub(c.at) < 400*time.Millisecond && c.x == m.X && c.y == m.Y && c.button == m.Button
	if d {
		c.at = time.Time{}
	} else {
		c.at, c.x, c.y, c.button = now, m.X, m.Y, m.Button
	}
	return d
}

func (a *App) handleMouse(m input.MouseEvent) {
	if md := a.topModal(); md != nil {
		md.mouse(a, m)
		return
	}
	// Continue an ongoing drag.
	if a.drag.kind != dragNone {
		a.continueDrag(m)
		return
	}
	if m.Action == input.MouseMotion {
		a.mouseInPane(m) // motion events for remote apps (1003)
		return
	}
	if m.Action == input.MouseRelease {
		a.mouseInPane(m)
		return
	}
	// Header buttons and status bar shortcuts.
	for _, h := range append(append([]hit{}, a.geo.headerBtns...), a.geo.statusBtns...) {
		if h.r.Contains(m.X, m.Y) && m.Button == input.ButtonLeft {
			a.doAction(h.action)
			return
		}
	}
	if a.geo.transfers.Contains(m.X, m.Y) && m.Button == input.ButtonLeft {
		a.openTransfers()
		return
	}
	// Sidebar border drag.
	if a.geo.sidebarEdge >= 0 && m.X == a.geo.sidebarEdge && m.Y > a.geo.sidebar.Y && m.Y < a.geo.sidebar.Y+a.geo.sidebar.H-1 && m.Button == input.ButtonLeft {
		a.drag = dragState{kind: dragSidebar}
		return
	}
	if a.geo.sidebar.W > 0 && a.geo.sidebar.Contains(m.X, m.Y) {
		a.mouseSidebar(m)
		return
	}
	if a.geo.tabBar.Contains(m.X, m.Y) {
		a.mouseTabBar(m)
		return
	}
	if a.geo.work.Contains(m.X, m.Y) {
		if d := a.lay.DividerAt(a.geo.work, m.X, m.Y); d != layout.NoDivider && m.Button == input.ButtonLeft && a.tabs.Len() > 0 {
			// Only borders between panes, not inside a terminal.
			inInner := false
			for _, r := range a.geo.inners {
				if r.Contains(m.X, m.Y) {
					inInner = true
				}
			}
			if !inInner {
				a.drag = dragState{kind: dragDivider, divider: d}
				return
			}
		}
		a.mouseInPane(m)
	}
}

func (a *App) continueDrag(m input.MouseEvent) {
	switch a.drag.kind {
	case dragSidebar:
		if m.Action == input.MouseRelease {
			a.drag = dragState{}
			a.saveConfig()
			return
		}
		a.setSidebarWidth(m.X + 1)
	case dragDivider:
		if m.Action == input.MouseRelease {
			a.drag = dragState{}
			a.saveState()
			return
		}
		r := layout.RatioFor(a.geo.work, a.drag.divider, m.X, m.Y)
		if a.drag.divider == layout.DividerX {
			a.lay.RatioX = r
		} else {
			a.lay.RatioY = r
		}
	case dragSelect:
		t := a.tabs.ByID(a.drag.tabID)
		pane := a.lay.PaneOf(a.drag.tabID)
		if t == nil || pane < 0 || pane >= len(a.geo.inners) {
			a.drag = dragState{}
			return
		}
		inner := a.geo.inners[pane]
		x, y := clamp(m.X-inner.X, 0, inner.W-1), m.Y-inner.Y
		if y < 0 {
			t.Term.ScrollView(1)
			y = 0
		} else if y >= inner.H {
			t.Term.ScrollView(-1)
			y = inner.H - 1
		}
		a.sel.bLine, a.sel.bX = t.Term.AbsLine(y), x
		if m.Action == input.MouseRelease {
			a.drag = dragState{}
			a.sel.dragging = false
			if !a.sel.empty() {
				a.copySelection()
			} else {
				a.sel = selection{}
			}
		}
	case dragRemote:
		a.mouseInPane(m)
		if m.Action == input.MouseRelease {
			a.drag = dragState{}
		}
	}
}

func clamp(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func (a *App) mouseSidebar(m input.MouseEvent) {
	list := a.geo.sidebarList
	if a.geo.sidebarPlus.Contains(m.X, m.Y) && m.Button == input.ButtonLeft {
		a.openSessionForm(nil)
		return
	}
	switch m.Button {
	case input.WheelUp:
		a.sidebarScroll -= 3
		if a.sidebarScroll < 0 {
			a.sidebarScroll = 0
		}
		if a.sidebarSel >= a.sidebarScroll+list.H {
			a.sidebarSel = a.sidebarScroll + list.H - 1
		}
		return
	case input.WheelDown:
		n := len(a.store.All())
		if a.sidebarScroll+list.H < n {
			a.sidebarScroll += 3
			if a.sidebarScroll+list.H > n {
				a.sidebarScroll = n - list.H
			}
		}
		if a.sidebarSel < a.sidebarScroll {
			a.sidebarSel = a.sidebarScroll
		}
		return
	}
	idx := -1
	if list.Contains(m.X, m.Y) {
		i := a.sidebarScroll + m.Y - list.Y
		if i < len(a.store.All()) {
			idx = i
		}
	}
	switch m.Button {
	case input.ButtonLeft:
		if idx >= 0 {
			a.sidebarSel = idx
			if a.click.double(m) {
				if s := a.selectedSession(); s != nil {
					a.connectSession(s)
				}
			}
		}
	case input.ButtonRight:
		if idx >= 0 {
			a.sidebarSel = idx
		}
		a.openSidebarMenu(m.X, m.Y, idx >= 0)
	}
}

func (a *App) mouseTabBar(m input.MouseEvent) {
	switch m.Button {
	case input.WheelUp:
		a.tabs.Scroll(-1)
		return
	case input.WheelDown:
		a.tabs.Scroll(1)
		return
	}
	if a.geo.tabLeft.Contains(m.X, m.Y) {
		a.tabs.Scroll(-1)
		return
	}
	if a.geo.tabRight.Contains(m.X, m.Y) {
		a.tabs.Scroll(1)
		return
	}
	for _, it := range a.geo.tabItems {
		if !it.r.Contains(m.X, m.Y) {
			continue
		}
		t := a.tabs.Get(it.index)
		switch m.Button {
		case input.ButtonLeft:
			if it.close.Contains(m.X, m.Y) {
				a.closeTab(t, true)
				return
			}
			a.selectTab(it.index)
		case input.ButtonMiddle:
			a.closeTab(t, true)
		case input.ButtonRight:
			a.selectTab(it.index)
			a.openTabMenu(t, m.X, m.Y)
		}
		return
	}
}

// mouseInPane handles events inside the workspace panes.
func (a *App) mouseInPane(m input.MouseEvent) {
	pane := -1
	for i, r := range a.geo.inners {
		if r.W > 0 && r.Contains(m.X, m.Y) {
			pane = i
		}
	}
	if a.drag.kind == dragRemote {
		// Keep sending to the app that got the press, clamped to its pane.
		if p := a.lay.PaneOf(a.drag.tabID); p >= 0 && p < len(a.geo.inners) {
			pane = p
		}
	}
	if pane < 0 || pane >= len(a.lay.Panes) {
		return
	}
	inner := a.geo.inners[pane]
	t := a.tabs.ByID(a.lay.Panes[pane])
	if m.Action == input.MousePress && m.Button <= input.ButtonRight && pane != a.lay.Active {
		// First click on an inactive pane only focuses it.
		a.lay.Active = pane
		a.syncActiveTab()
		a.cmdMode = t == nil
		return
	}
	if t == nil {
		if m.Button == input.ButtonRight && m.Action == input.MousePress {
			a.openPaneMenu(nil, m.X, m.Y)
		}
		return
	}
	x, y := clamp(m.X-inner.X, 0, inner.W-1), clamp(m.Y-inner.Y, 0, inner.H-1)
	modes := t.Term.InputModes()
	remoteMouse := modes.Mouse != vt.MouseNone && !a.cmdMode && m.Mod&input.ModShift == 0
	if remoteMouse {
		rep := vt.MouseReport{X: x, Y: y, Shift: m.Mod&input.ModShift != 0, Alt: m.Mod&input.ModAlt != 0, Ctrl: m.Mod&input.ModCtrl != 0}
		switch m.Button {
		case input.ButtonLeft:
			rep.Button = 0
		case input.ButtonMiddle:
			rep.Button = 1
		case input.ButtonRight:
			rep.Button = 2
		case input.ButtonNone:
			rep.Button = 3
		case input.WheelUp:
			rep.Button = 64
		case input.WheelDown:
			rep.Button = 65
		}
		switch m.Action {
		case input.MousePress:
			rep.Action = vt.MousePress
			if m.Button <= input.ButtonRight {
				a.drag = dragState{kind: dragRemote, tabID: t.ID}
			}
		case input.MouseRelease:
			rep.Action = vt.MouseRelease
		case input.MouseMotion:
			rep.Action = vt.MouseMotion
		}
		if b := vt.EncodeMouse(modes, rep); b != nil {
			t.Conn.Write(b)
		}
		return
	}
	if m.Action != input.MousePress {
		return
	}
	switch m.Button {
	case input.WheelUp, input.WheelDown:
		up := m.Button == input.WheelUp
		if modes.AltScreen {
			// Alternate scroll: send cursor keys to full-screen programs.
			k := vt.KeyDown
			if up {
				k = vt.KeyUp
			}
			seq := vt.EncodeCursorKey(modes, k, 1)
			for i := 0; i < 3; i++ {
				t.Conn.Write(seq)
			}
		} else if up {
			t.Term.ScrollView(3)
		} else {
			t.Term.ScrollView(-3)
		}
	case input.ButtonLeft:
		if a.cmdMode {
			a.cmdMode = false
		}
		line := t.Term.AbsLine(y)
		a.sel = selection{active: true, dragging: true, tabID: t.ID, aLine: line, aX: x, bLine: line, bX: x}
		a.drag = dragState{kind: dragSelect, tabID: t.ID}
	case input.ButtonMiddle:
		if a.clip != "" {
			t.Conn.Write(vt.EncodePaste(modes, []byte(a.clip)))
		}
	case input.ButtonRight:
		a.openPaneMenu(t, m.X, m.Y)
	}
}

// ---- context menus ----

func (a *App) openSidebarMenu(x, y int, onSession bool) {
	s := a.selectedSession()
	has := onSession && s != nil
	items := []menuItem{
		{label: "New SSH session", enabled: true, action: func() { a.openSessionForm(nil) }},
		{label: "Connect", enabled: has, action: func() { a.connectSession(s) }},
		{label: "Disconnect", enabled: has && a.sessionHasRunning(s.ID), action: func() { a.disconnectSession(s.ID) }},
		{label: "Edit session", enabled: has, action: func() { a.openSessionForm(s) }},
		{label: "Duplicate session", enabled: has, action: func() { a.duplicateSelected() }},
		{label: "Delete session", enabled: has, action: func() { a.deleteSelected() }},
	}
	a.pushModal(newMenu(x, y, items))
}

func (a *App) openTabMenu(t *tabs.Tab, x, y int) {
	if t == nil {
		return
	}
	running := t.Conn.Running()
	items := []menuItem{
		{label: "Duplicate session", enabled: true, action: func() { a.duplicateTab(t) }},
		{label: "Upload files (SCP)", enabled: true, action: func() { a.openUploadDialog() }},
		{label: "Reconnect", enabled: true, action: func() { a.reconnectTab(t) }},
		{label: "Disconnect", enabled: running, action: func() { a.disconnectTab(t) }},
		{label: "Split screen…", enabled: true, action: func() { a.openSplitDialog() }},
		{label: "Close session", enabled: true, action: func() { a.closeTab(t, true) }},
	}
	a.pushModal(newMenu(x, y, items))
}

func (a *App) openPaneMenu(t *tabs.Tab, x, y int) {
	has := t != nil
	multi := len(a.lay.Panes) > 1
	maxLabel := "Maximize pane"
	if a.lay.Maximized {
		maxLabel = "Restore layout"
	}
	items := []menuItem{
		{label: "Copy selection", enabled: has && !a.sel.empty() && a.sel.tabID == idOf(t), action: func() { a.copySelection() }},
		{label: "Paste", enabled: has && a.clip != "", action: func() {
			t.Conn.Write(vt.EncodePaste(t.Term.InputModes(), []byte(a.clip)))
		}},
		{label: "Duplicate session", enabled: has, action: func() { a.duplicateTab(t) }},
		{label: "Upload files (SCP)", enabled: has, action: func() { a.openUploadDialog() }},
		{label: "Reconnect", enabled: has, action: func() { a.reconnectTab(t) }},
		{label: "Disconnect", enabled: has && t.Conn.Running(), action: func() { a.disconnectTab(t) }},
		{label: maxLabel, enabled: multi, action: func() { a.lay.ToggleMaximize() }},
		{label: "Split screen…", enabled: true, action: func() { a.openSplitDialog() }},
		{label: "Remove pane from layout", enabled: multi, action: func() { a.doAction(config.ActRemovePane) }},
		{label: "Close session", enabled: has, action: func() { a.closeTab(t, true) }},
	}
	a.pushModal(newMenu(x, y, items))
}

func idOf(t *tabs.Tab) string {
	if t == nil {
		return ""
	}
	return t.ID
}

func (a *App) sessionHasRunning(id string) bool {
	for _, t := range a.tabs.All() {
		if t.Session.ID == id && t.Conn.Running() {
			return true
		}
	}
	return false
}

func (a *App) disconnectSession(id string) {
	for _, t := range a.tabs.All() {
		if t.Session.ID == id {
			a.disconnectTab(t)
		}
	}
}
