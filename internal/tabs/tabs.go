// Package tabs is the tab manager: the ordered list of open SSH sessions
// (each with its own terminal emulator and connection), the active tab and
// the horizontal scrolling of the tab bar.
package tabs

import (
	"github.com/ssh-manager/ssh-manager/internal/session"
	"github.com/ssh-manager/ssh-manager/internal/sshconn"
	"github.com/ssh-manager/ssh-manager/internal/vt"
)

// Tab is one open session.
type Tab struct {
	ID      string
	Session session.Session
	Term    *vt.Terminal
	Conn    *sshconn.Conn
	Bell    bool // a bell rang while the tab was not visible

	// Secrets typed by the user that should be saved to the keyring once
	// authentication succeeds.
	PendingSecrets []PendingSecret
	// Number of prompts answered automatically from stored secrets, per
	// prompt kind (to detect a wrong stored secret).
	AutoAnswered map[sshconn.PromptKind]int
}

// PendingSecret is a secret waiting for a successful login.
type PendingSecret struct {
	Kind    string
	Secret  string
	Persist bool // save to the keyring (otherwise keep in memory for this run)
}

// Status returns the connection status of the tab.
func (t *Tab) Status() sshconn.Status {
	if t.Conn == nil {
		return sshconn.StatusDisconnected
	}
	st, _ := t.Conn.Status()
	return st
}

// Title returns the label shown on the tab.
func (t *Tab) Title() string { return t.Session.Name }

// Manager holds open tabs.
type Manager struct {
	tabs   []*Tab
	active int
	scroll int // index of the first tab shown in the tab bar
}

// Len returns the number of tabs.
func (m *Manager) Len() int { return len(m.tabs) }

// All returns the tabs in order.
func (m *Manager) All() []*Tab { return m.tabs }

// Get returns tab i or nil.
func (m *Manager) Get(i int) *Tab {
	if i < 0 || i >= len(m.tabs) {
		return nil
	}
	return m.tabs[i]
}

// ByID returns the tab with the given ID.
func (m *Manager) ByID(id string) *Tab {
	for _, t := range m.tabs {
		if t.ID == id {
			return t
		}
	}
	return nil
}

// Index returns the position of a tab ID or -1.
func (m *Manager) Index(id string) int {
	for i, t := range m.tabs {
		if t.ID == id {
			return i
		}
	}
	return -1
}

// Add appends a tab and makes it active.
func (m *Manager) Add(t *Tab) {
	m.tabs = append(m.tabs, t)
	m.active = len(m.tabs) - 1
}

// Remove deletes a tab; the active tab moves to a neighbour.
func (m *Manager) Remove(id string) {
	i := m.Index(id)
	if i < 0 {
		return
	}
	m.tabs = append(m.tabs[:i], m.tabs[i+1:]...)
	if m.active > i || m.active >= len(m.tabs) {
		m.active--
	}
	if m.active < 0 {
		m.active = 0
	}
	if m.scroll >= len(m.tabs) {
		m.scroll = len(m.tabs) - 1
	}
	if m.scroll < 0 {
		m.scroll = 0
	}
}

// Active returns the active tab or nil.
func (m *Manager) Active() *Tab { return m.Get(m.active) }

// ActiveIndex returns the active tab index.
func (m *Manager) ActiveIndex() int { return m.active }

// SetActive selects tab i.
func (m *Manager) SetActive(i int) {
	if i >= 0 && i < len(m.tabs) {
		m.active = i
		m.tabs[i].Bell = false
	}
}

// Next selects the next tab (wrapping).
func (m *Manager) Next() {
	if len(m.tabs) > 0 {
		m.SetActive((m.active + 1) % len(m.tabs))
	}
}

// Prev selects the previous tab (wrapping).
func (m *Manager) Prev() {
	if len(m.tabs) > 0 {
		m.SetActive((m.active - 1 + len(m.tabs)) % len(m.tabs))
	}
}

// Scroll scrolls the tab bar by delta tabs.
func (m *Manager) Scroll(delta int) {
	m.scroll += delta
	if m.scroll > len(m.tabs)-1 {
		m.scroll = len(m.tabs) - 1
	}
	if m.scroll < 0 {
		m.scroll = 0
	}
}

// Item is the placement of a tab label in the tab bar.
type Item struct {
	Index int
	X, W  int
}

// BarLayout computes which tabs are visible in a bar of the given width.
// labelW returns the width of each tab label. When tabs overflow, one
// column on each side is reserved for scroll arrows; hasLeft/hasRight tell
// whether the arrows are active. The active tab is scrolled into view.
func (m *Manager) BarLayout(width int, labelW func(*Tab) int) (items []Item, hasLeft, hasRight bool) {
	if len(m.tabs) == 0 || width <= 0 {
		return nil, false, false
	}
	total := 0
	for _, t := range m.tabs {
		total += labelW(t)
	}
	if total <= width {
		m.scroll = 0
		x := 0
		for i, t := range m.tabs {
			w := labelW(t)
			items = append(items, Item{Index: i, X: x, W: w})
			x += w
		}
		return items, false, false
	}
	avail := width - 2
	if avail < 1 {
		return nil, true, true
	}
	fits := func(start, upto int) bool {
		w := 0
		for i := start; i <= upto; i++ {
			w += labelW(m.tabs[i])
		}
		return w <= avail
	}
	if m.active < m.scroll {
		m.scroll = m.active
	}
	for m.scroll < m.active && !fits(m.scroll, m.active) {
		m.scroll++
	}
	x := 1
	for i := m.scroll; i < len(m.tabs); i++ {
		w := labelW(m.tabs[i])
		if x+w > 1+avail {
			if i == m.scroll {
				w = avail // a single label wider than the bar: truncate
			} else {
				hasRight = true
				break
			}
		}
		items = append(items, Item{Index: i, X: x, W: w})
		x += w
	}
	return items, m.scroll > 0, hasRight
}
