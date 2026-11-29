package app

import (
	"fmt"

	"github.com/ssh-manager/ssh-manager/internal/input"
	"github.com/ssh-manager/ssh-manager/internal/layout"
	"github.com/ssh-manager/ssh-manager/internal/tui"
)

// splitDialog lets the user choose a layout and assign open sessions to
// panes. Applying it never restarts sessions.
type splitDialog struct {
	kind    *choiceField
	panes   []*choiceField
	tabIDs  []string // option i (i>0) of pane choices maps to tabIDs[i-1]
	form    form
	preview tui.Rect
	errText string
}

func (a *App) openSplitDialog() {
	d := &splitDialog{}
	var kinds []string
	kidx := 0
	cur := a.lay.Kind
	if cur == layout.Single && layout.Kind(a.state.Layout.Kind).Valid() && a.state.Layout.Kind != string(layout.Single) {
		cur = layout.Kind(a.state.Layout.Kind) // last used layout
	} else if cur == layout.Single && a.tabs.Len() > 1 {
		cur = layout.SideBySide
	}
	for i, k := range layout.Kinds {
		kinds = append(kinds, k.Label())
		if k == cur {
			kidx = i
		}
	}
	d.kind = &choiceField{lbl: "Layout", options: kinds, index: kidx}
	opts := []string{"(empty)"}
	for _, t := range a.tabs.All() {
		opts = append(opts, fmt.Sprintf("%s (%s)", t.Session.Name, t.Session.Endpoint()))
		d.tabIDs = append(d.tabIDs, t.ID)
	}
	// Initial assignment: current panes, then the saved layout's sessions,
	// then remaining tabs in order.
	assigned := map[string]bool{}
	initial := make([]string, 4)
	for i, id := range a.lay.Panes {
		if i < 4 && id != "" {
			initial[i] = id
			assigned[id] = true
		}
	}
	if a.lay.Kind == layout.Single {
		for i, sid := range a.state.Layout.Sessions {
			if i >= 4 || initial[i] != "" {
				continue
			}
			for _, t := range a.tabs.All() {
				if t.Session.ID == sid && !assigned[t.ID] {
					initial[i] = t.ID
					assigned[t.ID] = true
					break
				}
			}
		}
	}
	for i := range initial {
		if initial[i] != "" {
			continue
		}
		for _, t := range a.tabs.All() {
			if !assigned[t.ID] {
				initial[i] = t.ID
				assigned[t.ID] = true
				break
			}
		}
	}
	for i := 0; i < 4; i++ {
		idx := 0
		for j, id := range d.tabIDs {
			if id == initial[i] {
				idx = j + 1
			}
		}
		d.panes = append(d.panes, &choiceField{lbl: fmt.Sprintf("Pane %d", i+1), options: opts, index: idx})
	}
	for i := range d.panes {
		i := i
		d.panes[i].disabled = func() bool { return i >= layout.Kinds[d.kind.index].Count() }
	}
	d.form = form{labelW: 12, cancel: func() { a.closeModal(d) }}
	d.form.fields = []field{d.kind}
	for _, p := range d.panes {
		d.form.fields = append(d.form.fields, p)
	}
	d.form.buttons = []button{
		{label: "Apply", action: func() { a.applySplit(d) }},
		{label: "Cancel", action: func() { a.closeModal(d) }},
	}
	a.pushModal(d)
}

func (a *App) applySplit(d *splitDialog) {
	k := layout.Kinds[d.kind.index]
	var panes []string
	seen := map[string]bool{}
	for i := 0; i < k.Count(); i++ {
		id := ""
		if ix := d.panes[i].index; ix > 0 && ix-1 < len(d.tabIDs) {
			id = d.tabIDs[ix-1]
		}
		if id != "" && seen[id] {
			d.errText = "A session can be shown in only one pane"
			return
		}
		seen[id] = true
		panes = append(panes, id)
	}
	if a.lay.Kind != k {
		a.lay.RatioX, a.lay.RatioY = 0.5, 0.5
	}
	a.lay.Set(k, panes)
	// Focus the first non-empty pane.
	for i, id := range a.lay.Panes {
		if id != "" {
			a.lay.Active = i
			break
		}
	}
	a.syncActiveTab()
	a.closeModal(d)
	a.saveState()
	if a.activeTab() != nil {
		a.cmdMode = false
	}
}

func (d *splitDialog) draw(a *App, c *tui.Canvas) {
	_, in := modalFrame(c, 84, 14, "Split screen")
	formW := in.W - 22
	d.form.draw(c, tui.Rect{X: in.X, Y: in.Y + 1, W: formW, H: in.H - 1})
	// Preview of the selected layout.
	pv := tui.Rect{X: in.X + formW + 2, Y: in.Y + 1, W: 20, H: 8}
	m := layout.New()
	k := layout.Kinds[d.kind.index]
	ids := make([]string, k.Count())
	m.Set(k, ids)
	for i, r := range m.Rects(pv) {
		c.Box(r, tuiBorder(), st(colGreen, colPanel))
		label := fmt.Sprintf("%d", i+1)
		c.Text(r.X+r.W/2, r.Y+r.H/2, label, bold(st(colText, colPanel)), 1)
	}
	msg := "Sessions keep running when the layout changes."
	s := sModalDim
	if d.errText != "" {
		msg, s = d.errText, sError
	}
	c.Text(in.X, in.Y+in.H-2, truncateStr(msg, in.W), s, in.W)
	if a.tabs.Len() == 0 {
		c.Text(in.X, in.Y+in.H-3, "No open sessions yet: connect to sessions first.", sWarn, in.W)
	}
}

func tuiBorder() tui.Border { return tui.BorderSingle }

func (d *splitDialog) key(a *App, k input.KeyEvent) {
	d.errText = ""
	d.form.key(k)
}

func (d *splitDialog) mouse(a *App, m input.MouseEvent) { d.form.mouse(m) }
func (d *splitDialog) paste(*App, string)               {}
