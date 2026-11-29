// Package layout is the split layout manager: it assigns open tabs to up to
// four panes, computes pane rectangles for the supported layouts, handles
// pane focus movement, resizing, maximization and pane removal. Layout
// changes never touch the sessions themselves.
package layout

import (
	"github.com/ssh-manager/ssh-manager/internal/tui"
)

// Kind is a layout type.
type Kind string

// Supported layouts.
const (
	Single     Kind = "single"
	SideBySide Kind = "side_by_side"
	Stacked    Kind = "stacked"
	Three      Kind = "three"
	Grid       Kind = "grid"
)

// Kinds lists layouts in display order.
var Kinds = []Kind{Single, SideBySide, Stacked, Three, Grid}

// Label returns a human readable name.
func (k Kind) Label() string {
	switch k {
	case Single:
		return "Single terminal"
	case SideBySide:
		return "Two side by side"
	case Stacked:
		return "Two stacked"
	case Three:
		return "Three (1 + 2)"
	case Grid:
		return "Four (2x2 grid)"
	}
	return string(k)
}

// Count returns the number of panes of a layout.
func (k Kind) Count() int {
	switch k {
	case SideBySide, Stacked:
		return 2
	case Three:
		return 3
	case Grid:
		return 4
	}
	return 1
}

// Valid reports whether k is a known layout.
func (k Kind) Valid() bool {
	for _, x := range Kinds {
		if x == k {
			return true
		}
	}
	return false
}

// Manager holds the current layout.
type Manager struct {
	Kind      Kind
	Panes     []string // tab ID per pane ("" = empty pane)
	Active    int
	RatioX    float64 // position of the vertical divider (0..1)
	RatioY    float64 // position of the horizontal divider (0..1)
	Maximized bool
}

// New returns a single-pane layout.
func New() *Manager {
	return &Manager{Kind: Single, Panes: []string{""}, RatioX: 0.5, RatioY: 0.5}
}

// Set replaces the layout and pane assignments. Duplicate tab IDs are
// cleared so that a session is shown in at most one pane.
func (m *Manager) Set(k Kind, panes []string) {
	if !k.Valid() {
		k = Single
	}
	n := k.Count()
	p := make([]string, n)
	seen := map[string]bool{}
	for i := 0; i < n && i < len(panes); i++ {
		if panes[i] != "" && !seen[panes[i]] {
			p[i] = panes[i]
			seen[panes[i]] = true
		}
	}
	m.Kind, m.Panes = k, p
	if m.Active >= n {
		m.Active = 0
	}
	m.Maximized = false
}

// ActiveTab returns the tab ID shown in the active pane.
func (m *Manager) ActiveTab() string {
	if m.Active < 0 || m.Active >= len(m.Panes) {
		return ""
	}
	return m.Panes[m.Active]
}

// PaneOf returns the pane showing tab id, or -1.
func (m *Manager) PaneOf(id string) int {
	for i, p := range m.Panes {
		if p == id && id != "" {
			return i
		}
	}
	return -1
}

// Show makes tab id visible: if it is already in a pane, that pane becomes
// active; otherwise it replaces the content of the active pane.
func (m *Manager) Show(id string) {
	if i := m.PaneOf(id); i >= 0 {
		m.Active = i
		return
	}
	if m.Active < 0 || m.Active >= len(m.Panes) {
		m.Active = 0
	}
	m.Panes[m.Active] = id
}

// RemoveTab clears every pane showing id and fills it with replacement
// (which may be "" and must not already be visible).
func (m *Manager) RemoveTab(id, replacement string) {
	if replacement != "" && m.PaneOf(replacement) >= 0 {
		replacement = ""
	}
	for i, p := range m.Panes {
		if p == id {
			m.Panes[i] = replacement
			replacement = ""
		}
	}
}

// RemovePane removes pane i from the layout, falling back to a layout with
// one pane fewer. The session shown in it keeps running.
func (m *Manager) RemovePane(i int) {
	if i < 0 || i >= len(m.Panes) || len(m.Panes) == 1 {
		if len(m.Panes) == 1 {
			m.Panes[0] = ""
		}
		return
	}
	rest := append(append([]string{}, m.Panes[:i]...), m.Panes[i+1:]...)
	var k Kind
	switch len(rest) {
	case 3:
		k = Three
	case 2:
		if m.Kind == Stacked || (m.Kind == Three && i == 0) {
			k = Stacked
		} else {
			k = SideBySide
		}
	default:
		k = Single
	}
	active := m.Active
	if active > i {
		active--
	}
	if active >= len(rest) {
		active = len(rest) - 1
	}
	m.Set(k, rest)
	m.Active = active
}

// ToggleMaximize maximizes or restores the active pane.
func (m *Manager) ToggleMaximize() {
	if len(m.Panes) > 1 {
		m.Maximized = !m.Maximized
	} else {
		m.Maximized = false
	}
}

const minRatio, maxRatio = 0.15, 0.85

func clampRatio(r float64) float64 {
	if r < minRatio {
		return minRatio
	}
	if r > maxRatio {
		return maxRatio
	}
	return r
}

// AdjustX moves the vertical divider.
func (m *Manager) AdjustX(d float64) { m.RatioX = clampRatio(m.RatioX + d) }

// AdjustY moves the horizontal divider.
func (m *Manager) AdjustY(d float64) { m.RatioY = clampRatio(m.RatioY + d) }

// HasX reports whether the layout has a vertical divider.
func (m *Manager) HasX() bool { return m.Kind == SideBySide || m.Kind == Three || m.Kind == Grid }

// HasY reports whether the layout has a horizontal divider.
func (m *Manager) HasY() bool { return m.Kind == Stacked || m.Kind == Three || m.Kind == Grid }

func split(total int, ratio float64) (int, int) {
	a := int(float64(total)*ratio + 0.5)
	if a < 1 {
		a = 1
	}
	if a > total-1 {
		a = total - 1
	}
	return a, total - a
}

// Rects returns the outer rectangle (including the border) of each pane in
// area. When maximized, only the active pane gets the full area and the
// others get empty rectangles.
func (m *Manager) Rects(area tui.Rect) []tui.Rect {
	out := make([]tui.Rect, len(m.Panes))
	if m.Maximized && len(m.Panes) > 1 {
		out[m.Active] = area
		return out
	}
	switch m.Kind {
	case Single:
		out[0] = area
	case SideBySide:
		w1, w2 := split(area.W, m.RatioX)
		out[0] = tui.Rect{X: area.X, Y: area.Y, W: w1, H: area.H}
		out[1] = tui.Rect{X: area.X + w1, Y: area.Y, W: w2, H: area.H}
	case Stacked:
		h1, h2 := split(area.H, m.RatioY)
		out[0] = tui.Rect{X: area.X, Y: area.Y, W: area.W, H: h1}
		out[1] = tui.Rect{X: area.X, Y: area.Y + h1, W: area.W, H: h2}
	case Three:
		w1, w2 := split(area.W, m.RatioX)
		h1, h2 := split(area.H, m.RatioY)
		out[0] = tui.Rect{X: area.X, Y: area.Y, W: w1, H: area.H}
		out[1] = tui.Rect{X: area.X + w1, Y: area.Y, W: w2, H: h1}
		out[2] = tui.Rect{X: area.X + w1, Y: area.Y + h1, W: w2, H: h2}
	case Grid:
		w1, w2 := split(area.W, m.RatioX)
		h1, h2 := split(area.H, m.RatioY)
		out[0] = tui.Rect{X: area.X, Y: area.Y, W: w1, H: h1}
		out[1] = tui.Rect{X: area.X + w1, Y: area.Y, W: w2, H: h1}
		out[2] = tui.Rect{X: area.X, Y: area.Y + h1, W: w1, H: h2}
		out[3] = tui.Rect{X: area.X + w1, Y: area.Y + h1, W: w2, H: h2}
	}
	return out
}

// Divider identifies a pane border that can be dragged.
type Divider int

// Dividers.
const (
	NoDivider Divider = iota
	DividerX
	DividerY
)

// DividerAt reports which divider (if any) lies at screen position (x, y):
// the border columns/rows where two panes meet.
func (m *Manager) DividerAt(area tui.Rect, x, y int) Divider {
	if m.Maximized || !area.Contains(x, y) {
		return NoDivider
	}
	rs := m.Rects(area)
	if m.HasX() {
		w1, _ := split(area.W, m.RatioX)
		bx := area.X + w1
		if x == bx || x == bx-1 {
			return DividerX
		}
	}
	if m.HasY() {
		h1, _ := split(area.H, m.RatioY)
		by := area.Y + h1
		if y == by || y == by-1 {
			if m.Kind == Three && x < rs[1].X {
				return NoDivider
			}
			return DividerY
		}
	}
	return NoDivider
}

// RatioFor converts a drag position into a divider ratio.
func RatioFor(area tui.Rect, d Divider, x, y int) float64 {
	if d == DividerX {
		return clampRatio(float64(x-area.X) / float64(area.W))
	}
	return clampRatio(float64(y-area.Y) / float64(area.H))
}

// PaneAt returns the pane containing (x, y) or -1.
func (m *Manager) PaneAt(area tui.Rect, x, y int) int {
	for i, r := range m.Rects(area) {
		if r.W > 0 && r.Contains(x, y) {
			return i
		}
	}
	return -1
}

// Direction for focus movement.
type Direction int

// Directions.
const (
	Left Direction = iota
	Right
	Up
	Down
)

// Move changes the active pane to the nearest neighbour in direction d.
// It returns false if there is none.
func (m *Manager) Move(area tui.Rect, d Direction) bool {
	if m.Maximized || len(m.Panes) < 2 {
		return false
	}
	rs := m.Rects(area)
	cur := rs[m.Active]
	cx, cy := cur.X+cur.W/2, cur.Y+cur.H/2
	best, bestDist := -1, 1<<30
	for i, r := range rs {
		if i == m.Active {
			continue
		}
		ok := false
		switch d {
		case Left:
			ok = r.X+r.W <= cur.X && overlaps(r.Y, r.H, cur.Y, cur.H)
		case Right:
			ok = r.X >= cur.X+cur.W && overlaps(r.Y, r.H, cur.Y, cur.H)
		case Up:
			ok = r.Y+r.H <= cur.Y && overlaps(r.X, r.W, cur.X, cur.W)
		case Down:
			ok = r.Y >= cur.Y+cur.H && overlaps(r.X, r.W, cur.X, cur.W)
		}
		if !ok {
			continue
		}
		rx, ry := r.X+r.W/2, r.Y+r.H/2
		dist := abs(rx-cx) + abs(ry-cy)
		if dist < bestDist {
			best, bestDist = i, dist
		}
	}
	if best < 0 {
		return false
	}
	m.Active = best
	return true
}

func overlaps(a, al, b, bl int) bool { return a < b+bl && b < a+al }

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}
