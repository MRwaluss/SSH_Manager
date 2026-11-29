package app

import (
	"github.com/ssh-manager/ssh-manager/internal/config"
	"github.com/ssh-manager/ssh-manager/internal/input"
	"github.com/ssh-manager/ssh-manager/internal/layout"
	"github.com/ssh-manager/ssh-manager/internal/vt"
)

func (a *App) handleKey(k input.KeyEvent) {
	if m := a.topModal(); m != nil {
		m.key(a, k)
		return
	}
	name := k.String()
	if a.cmdMode {
		if name == a.km.Prefix {
			// Prefix twice sends the prefix key itself to the terminal.
			if t := a.activeTab(); t != nil {
				t.Conn.Write(k.Raw)
				a.cmdMode = false
			}
			return
		}
		a.commandKey(k, name)
		return
	}
	if name == a.km.Prefix {
		a.cmdMode = true
		return
	}
	t := a.activeTab()
	if t == nil {
		// Nothing to type into: treat the key as a command.
		a.cmdMode = true
		a.commandKey(k, name)
		return
	}
	a.sel = selection{}
	t.Term.ResetView()
	t.Conn.Write(encodeKey(t.Term.InputModes(), k))
}

// encodeKey converts a key event into the bytes expected by the remote
// application, honoring application cursor key mode.
func encodeKey(m vt.Modes, k input.KeyEvent) []byte {
	if k.Mod == 0 {
		switch k.Code {
		case input.KeyUp:
			return vt.EncodeCursorKey(m, vt.KeyUp, 1)
		case input.KeyDown:
			return vt.EncodeCursorKey(m, vt.KeyDown, 1)
		case input.KeyLeft:
			return vt.EncodeCursorKey(m, vt.KeyLeft, 1)
		case input.KeyRight:
			return vt.EncodeCursorKey(m, vt.KeyRight, 1)
		case input.KeyHome:
			return vt.EncodeCursorKey(m, vt.KeyHome, 1)
		case input.KeyEnd:
			return vt.EncodeCursorKey(m, vt.KeyEnd, 1)
		case input.KeyEnter:
			return []byte{'\r'}
		}
	}
	return k.Raw
}

func (a *App) commandKey(k input.KeyEvent, name string) {
	// Digits jump to tabs.
	if k.Code == input.KeyRune && k.Mod == 0 && k.Rune >= '1' && k.Rune <= '9' {
		a.selectTab(int(k.Rune - '1'))
		return
	}
	act := a.km.Action(name)
	if act == "" {
		if k.Code == input.KeyRune || k.Code == input.KeyEnter {
			a.notify("Unknown command key "+keyLabel(name)+" — press "+keyLabel(a.cfg.KeyFor(config.ActHelp))+" for help, Esc to return to the terminal", msgWarn)
		}
		return
	}
	a.doAction(act)
}

// doAction executes a named command.
func (a *App) doAction(act string) {
	t := a.activeTab()
	switch act {
	case "command_mode":
		a.cmdMode = true
	case config.ActTerminalMode:
		if a.tabs.Len() > 0 {
			a.cmdMode = false
		}
	case config.ActNewSession:
		a.openSessionForm(nil)
	case config.ActEdit:
		if s := a.selectedSession(); s != nil {
			a.openSessionForm(s)
		}
	case config.ActDuplicate:
		a.duplicateSelected()
	case config.ActDelete:
		a.deleteSelected()
	case config.ActConnect:
		if s := a.selectedSession(); s != nil {
			a.connectSession(s)
		} else if a.tabs.Len() > 0 {
			a.cmdMode = false
		}
	case config.ActDuplicateTab:
		a.duplicateTab(t)
	case config.ActDisconnect:
		if t != nil {
			a.disconnectTab(t)
		}
	case config.ActNextTab:
		if a.tabs.Len() > 0 {
			a.selectTab((a.tabs.ActiveIndex() + 1) % a.tabs.Len())
		}
	case config.ActPrevTab:
		if a.tabs.Len() > 0 {
			a.selectTab((a.tabs.ActiveIndex() - 1 + a.tabs.Len()) % a.tabs.Len())
		}
	case config.ActSplit:
		a.openSplitDialog()
	case config.ActPaneLeft:
		a.movePane(layout.Left)
	case config.ActPaneRight:
		a.movePane(layout.Right)
	case config.ActPaneUp:
		a.movePane(layout.Up)
	case config.ActPaneDown:
		a.movePane(layout.Down)
	case config.ActMaximize:
		a.lay.ToggleMaximize()
	case config.ActRemovePane:
		if len(a.lay.Panes) > 1 {
			a.lay.RemovePane(a.lay.Active)
			a.syncActiveTab()
			a.saveState()
		}
	case config.ActGrowWidth:
		a.adjustSplit(0.05, 0)
	case config.ActShrinkWidth:
		a.adjustSplit(-0.05, 0)
	case config.ActGrowHeight:
		a.adjustSplit(0, 0.05)
	case config.ActShrinkHeight:
		a.adjustSplit(0, -0.05)
	case config.ActUpload:
		a.openUploadDialog()
	case config.ActTransfers:
		a.openTransfers()
	case config.ActClose:
		a.closeTab(t, true)
	case config.ActSidebar:
		a.cfg.SidebarVisible = !a.cfg.SidebarVisible
		a.saveConfig()
	case config.ActSidebarWider:
		a.setSidebarWidth(a.cfg.SidebarWidth + 2)
	case config.ActSidebarNarrow:
		a.setSidebarWidth(a.cfg.SidebarWidth - 2)
	case config.ActSidebarUp:
		a.moveSidebar(-1)
	case config.ActSidebarDown:
		a.moveSidebar(1)
	case config.ActReconnect:
		a.reconnectTab(t)
	case config.ActHelp:
		a.pushModal(newHelp(a))
	case config.ActQuit:
		a.requestQuit()
	case config.ActScrollUp:
		if t != nil {
			rows, _ := t.Term.Size()
			t.Term.ScrollView(rows / 2)
		}
	case config.ActScrollDown:
		if t != nil {
			rows, _ := t.Term.Size()
			t.Term.ScrollView(-rows / 2)
		}
	case config.ActPaste:
		if t != nil && a.clip != "" {
			t.Conn.Write(vt.EncodePaste(t.Term.InputModes(), []byte(a.clip)))
		}
	case config.ActCopy:
		a.copySelection()
	case config.ActRedraw:
		a.host.Invalidate()
	}
}

func (a *App) moveSidebar(d int) {
	n := len(a.store.All())
	a.sidebarSel = clamp(a.sidebarSel+d, 0, max(0, n-1))
}

func (a *App) movePane(d layout.Direction) {
	if a.lay.Move(a.workspaceRect(), d) {
		a.syncActiveTab()
	}
}

// syncActiveTab makes the tab manager follow the active pane.
func (a *App) syncActiveTab() {
	if id := a.lay.ActiveTab(); id != "" {
		if i := a.tabs.Index(id); i >= 0 {
			a.tabs.SetActive(i)
		}
	}
	a.sel = selection{}
}

func (a *App) adjustSplit(dx, dy float64) {
	if dx != 0 && a.lay.HasX() {
		a.lay.AdjustX(dx)
	}
	if dy != 0 && a.lay.HasY() {
		a.lay.AdjustY(dy)
	}
}

func (a *App) setSidebarWidth(w int) {
	if w < 12 {
		w = 12
	}
	if w > 80 {
		w = 80
	}
	a.cfg.SidebarWidth = w
	a.cfg.SidebarVisible = true
}

func (a *App) copySelection() {
	if a.sel.empty() {
		return
	}
	t := a.tabs.ByID(a.sel.tabID)
	if t == nil {
		return
	}
	l1, x1, l2, x2 := a.sel.ordered()
	a.copyToClipboard(t.Term.Text(l1, x1, l2, x2))
}

func (a *App) handlePaste(text []byte) {
	if m := a.topModal(); m != nil {
		m.paste(a, string(text))
		return
	}
	t := a.activeTab()
	if t == nil || a.cmdMode {
		return
	}
	t.Term.ResetView()
	t.Conn.Write(vt.EncodePaste(t.Term.InputModes(), text))
}

func (a *App) requestQuit() {
	busy := a.connectedCount() > 0 || a.xfer.Active() > 0
	if !busy {
		a.quit = true
		return
	}
	a.confirm("Quit", "Quit SSH Manager? All SSH connections and running transfers will be closed.", func() { a.quit = true })
}
