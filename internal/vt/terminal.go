// Package vt implements the terminal emulator: an xterm-compatible
// (xterm-256color) parser and screen model with true color, UTF-8, wide
// characters, scroll regions, alternate screen buffer, scrollback, mouse
// reporting modes and bracketed paste.
//
// A Terminal is safe for concurrent use: the PTY reader goroutine calls
// Write while the renderer reads the screen under Lock/Unlock.
package vt

import (
	"strings"
	"sync"

	"github.com/ssh-manager/ssh-manager/internal/cell"
)

// MouseMode is the mouse tracking mode requested by the application.
type MouseMode int

// Mouse tracking modes.
const (
	MouseNone   MouseMode = iota
	MouseX10              // 9: button press only
	MouseNormal           // 1000: press and release
	MouseButton           // 1002: press, release and drag
	MouseAny              // 1003: all motion
)

// MouseEncoding is the coordinate encoding for mouse reports.
type MouseEncoding int

// Mouse encodings.
const (
	MouseEncDefault MouseEncoding = iota
	MouseEncUTF8                  // 1005
	MouseEncSGR                   // 1006
	MouseEncURXVT                 // 1015
)

type line struct {
	cells   []cell.Cell
	wrapped bool // the line continues on the next line (soft wrap)
}

func newLine(cols int, s cell.Style) *line {
	l := &line{cells: make([]cell.Cell, cols)}
	b := cell.Blank(s)
	for i := range l.cells {
		l.cells[i] = b
	}
	return l
}

type cursor struct {
	x, y     int
	style    cell.Style
	wrapNext bool
	origin   bool
	charsets [4]byte // designated character sets G0..G3 ('B' ASCII, '0' DEC graphics)
	gl       int     // charset invoked into GL (0 = G0, 1 = G1)
}

type buffer struct {
	lines    []*line
	saved    cursor
	hasSaved bool
}

// Terminal is a virtual terminal screen.
type Terminal struct {
	mu sync.Mutex

	rows, cols int
	primary    buffer
	alt        buffer
	buf        *buffer
	altActive  bool

	scrollback    []*line
	maxScrollback int
	dropped       int // lines discarded from the front of scrollback, for stable absolute indexes
	viewOffset    int // how many lines the view is scrolled back

	cur       cursor
	top, bot  int // scroll region (inclusive)
	tabs      []bool
	lastRune  rune
	lastWidth int

	// modes
	insertMode     bool
	autowrap       bool
	cursorKeysApp  bool
	keypadApp      bool
	cursorVisible  bool
	reverseVideo   bool
	bracketedPaste bool
	focusEvents    bool
	mouseMode      MouseMode
	mouseEnc       MouseEncoding
	cursorShape    int
	lnm            bool

	title string
	bells int

	// parser
	p parser

	// respond is called (with the terminal lock held) to send replies to the
	// application, e.g. cursor position reports.
	respond func([]byte)

	generation uint64 // incremented on every change
}

// New creates a terminal of the given size with a scrollback buffer of
// maxScrollback lines.
func New(rows, cols, maxScrollback int, respond func([]byte)) *Terminal {
	if rows < 1 {
		rows = 1
	}
	if cols < 1 {
		cols = 1
	}
	t := &Terminal{rows: rows, cols: cols, maxScrollback: maxScrollback, respond: respond}
	t.reset()
	return t
}

func (t *Terminal) reset() {
	t.primary = buffer{lines: t.blankLines(t.rows, cell.Style{})}
	t.alt = buffer{lines: t.blankLines(t.rows, cell.Style{})}
	t.buf = &t.primary
	t.altActive = false
	t.cur = cursor{charsets: [4]byte{'B', 'B', 'B', 'B'}}
	t.top, t.bot = 0, t.rows-1
	t.resetTabs()
	t.insertMode = false
	t.autowrap = true
	t.cursorKeysApp = false
	t.keypadApp = false
	t.cursorVisible = true
	t.reverseVideo = false
	t.bracketedPaste = false
	t.focusEvents = false
	t.mouseMode = MouseNone
	t.mouseEnc = MouseEncDefault
	t.cursorShape = 0
	t.lnm = false
	t.viewOffset = 0
	t.p = parser{}
	t.generation++
}

func (t *Terminal) blankLines(n int, s cell.Style) []*line {
	ls := make([]*line, n)
	for i := range ls {
		ls[i] = newLine(t.cols, s)
	}
	return ls
}

func (t *Terminal) resetTabs() {
	t.tabs = make([]bool, t.cols)
	for i := 8; i < t.cols; i += 8 {
		t.tabs[i] = true
	}
}

// Lock locks the terminal for reading the screen.
func (t *Terminal) Lock() { t.mu.Lock() }

// Unlock unlocks the terminal.
func (t *Terminal) Unlock() { t.mu.Unlock() }

// Size returns the terminal size.
func (t *Terminal) Size() (rows, cols int) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.rows, t.cols
}

// Generation returns a counter that changes whenever the screen changes.
func (t *Terminal) Generation() uint64 {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.generation
}

// Write feeds output from the application into the terminal.
func (t *Terminal) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.parse(p)
	t.generation++
	return len(p), nil
}

// Resize changes the terminal size, preserving as much content as possible.
func (t *Terminal) Resize(rows, cols int) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if rows < 1 {
		rows = 1
	}
	if cols < 1 {
		cols = 1
	}
	if rows == t.rows && cols == t.cols {
		return
	}
	// Columns.
	if cols != t.cols {
		fix := func(ls []*line) {
			for _, l := range ls {
				l.cells = resizeCells(l.cells, cols)
			}
		}
		fix(t.primary.lines)
		fix(t.alt.lines)
		fix(t.scrollback)
		t.cols = cols
		t.resetTabs()
	}
	// Rows.
	if rows != t.rows {
		t.primary.lines, t.cur.y = t.resizeRows(&t.primary, rows, !t.altActive, true)
		altY := 0
		t.alt.lines, altY = t.resizeRows(&t.alt, rows, t.altActive, false)
		if t.altActive {
			t.cur.y = altY
		}
		t.rows = rows
	}
	t.top, t.bot = 0, t.rows-1
	if t.cur.x >= t.cols {
		t.cur.x = t.cols - 1
	}
	if t.cur.y >= t.rows {
		t.cur.y = t.rows - 1
	}
	if t.cur.y < 0 {
		t.cur.y = 0
	}
	t.cur.wrapNext = false
	t.clampSaved(&t.primary)
	t.clampSaved(&t.alt)
	if t.viewOffset > len(t.scrollback) {
		t.viewOffset = len(t.scrollback)
	}
	t.generation++
}

func (t *Terminal) clampSaved(b *buffer) {
	if b.saved.x >= t.cols {
		b.saved.x = t.cols - 1
	}
	if b.saved.y >= t.rows {
		b.saved.y = t.rows - 1
	}
}

// resizeRows resizes the line slice of b. isActive tells whether b holds the
// cursor; usesScrollback whether lines pushed off the top go to scrollback.
func (t *Terminal) resizeRows(b *buffer, rows int, isActive, usesScrollback bool) ([]*line, int) {
	ls := b.lines
	cy := t.cur.y
	if !isActive {
		cy = b.saved.y
	}
	old := len(ls)
	if rows < old {
		remove := old - rows
		// First drop blank lines below the cursor.
		for remove > 0 && len(ls)-1 > cy && lineBlank(ls[len(ls)-1]) {
			ls = ls[:len(ls)-1]
			remove--
		}
		if remove > 0 {
			if usesScrollback {
				for _, l := range ls[:remove] {
					t.pushScrollback(l)
				}
			}
			ls = ls[remove:]
			cy -= remove
		}
		// If we removed more blank lines than needed, ls may now be shorter.
		for len(ls) < rows {
			ls = append(ls, newLine(t.cols, cell.Style{}))
		}
		ls = ls[:rows]
	} else if rows > old {
		add := rows - old
		if usesScrollback && isActive {
			// Pull lines back from scrollback so the content stays anchored at
			// the bottom like xterm does.
			pull := add
			if pull > len(t.scrollback) {
				pull = len(t.scrollback)
			}
			if pull > 0 {
				back := t.scrollback[len(t.scrollback)-pull:]
				t.scrollback = t.scrollback[:len(t.scrollback)-pull]
				nl := make([]*line, 0, rows)
				nl = append(nl, back...)
				nl = append(nl, ls...)
				ls = nl
				cy += pull
				add -= pull
			}
		}
		for i := 0; i < add; i++ {
			ls = append(ls, newLine(t.cols, cell.Style{}))
		}
	}
	if cy < 0 {
		cy = 0
	}
	if cy >= rows {
		cy = rows - 1
	}
	if !isActive {
		b.saved.y = cy
		return ls, t.cur.y
	}
	return ls, cy
}

func lineBlank(l *line) bool {
	for _, c := range l.cells {
		if (c.Rune != ' ' && c.Rune != 0) || !c.Style.Bg.IsDefault() {
			return false
		}
	}
	return true
}

func resizeCells(cs []cell.Cell, cols int) []cell.Cell {
	if len(cs) >= cols {
		cs = cs[:cols]
		// Do not leave half of a wide character at the edge.
		if cols > 0 && cs[cols-1].Width == 2 {
			cs[cols-1] = cell.Blank(cs[cols-1].Style)
		}
		return cs
	}
	n := make([]cell.Cell, cols)
	copy(n, cs)
	for i := len(cs); i < cols; i++ {
		n[i] = cell.Blank(cell.Style{})
	}
	return n
}

func (t *Terminal) pushScrollback(l *line) {
	if t.maxScrollback <= 0 {
		t.dropped++
		return
	}
	t.scrollback = append(t.scrollback, l)
	if t.viewOffset > 0 {
		t.viewOffset++
	}
	if len(t.scrollback) > t.maxScrollback+t.maxScrollback/4+16 {
		drop := len(t.scrollback) - t.maxScrollback
		n := make([]*line, t.maxScrollback, t.maxScrollback+t.maxScrollback/4+32)
		copy(n, t.scrollback[drop:])
		t.scrollback = n
		t.dropped += drop
	}
	if t.viewOffset > len(t.scrollback) {
		t.viewOffset = len(t.scrollback)
	}
}

// ---- Accessors used by the renderer and the application (call with Lock held) ----

// Rows returns the number of rows (lock must be held).
func (t *Terminal) Rows() int { return t.rows }

// Cols returns the number of columns (lock must be held).
func (t *Terminal) Cols() int { return t.cols }

// VisibleLine returns the cells of display row y, taking the scrollback view
// offset into account. The returned slice must not be modified.
func (t *Terminal) VisibleLine(y int) []cell.Cell {
	if t.viewOffset > 0 && !t.altActive {
		idx := len(t.scrollback) - t.viewOffset + y
		if idx < len(t.scrollback) {
			return t.scrollback[idx].cells
		}
		y = idx - len(t.scrollback)
	}
	if y < 0 || y >= t.rows {
		return nil
	}
	return t.buf.lines[y].cells
}

// Cursor returns the cursor position and whether it should be shown.
func (t *Terminal) Cursor() (x, y int, visible bool) {
	vis := t.cursorVisible && (t.viewOffset == 0 || t.altActive)
	return t.cur.x, t.cur.y, vis
}

// CursorShape returns the DECSCUSR cursor style (0 = default).
func (t *Terminal) CursorShape() int { return t.cursorShape }

// ReverseVideo reports whether DECSCNM (reverse video) is set.
func (t *Terminal) ReverseVideo() bool { return t.reverseVideo }

// Title returns the window title set by the application.
func (t *Terminal) Title() string { return t.title }

// AltScreen reports whether the alternate screen buffer is active.
func (t *Terminal) AltScreen() bool { return t.altActive }

// ViewOffset returns how many lines the view is scrolled back.
func (t *Terminal) ViewOffset() int { return t.viewOffset }

// ScrollbackLen returns the number of lines in the scrollback buffer.
func (t *Terminal) ScrollbackLen() int { return len(t.scrollback) }

// TakeBells returns and resets the number of bells received.
func (t *Terminal) TakeBells() int {
	n := t.bells
	t.bells = 0
	return n
}

// ---- Input mode queries (take the lock themselves) ----

// Modes is a snapshot of input-related modes.
type Modes struct {
	CursorKeysApp  bool
	KeypadApp      bool
	BracketedPaste bool
	Mouse          MouseMode
	MouseEnc       MouseEncoding
	AltScreen      bool
	FocusEvents    bool
}

// InputModes returns the current input-related modes.
func (t *Terminal) InputModes() Modes {
	t.mu.Lock()
	defer t.mu.Unlock()
	return Modes{
		CursorKeysApp:  t.cursorKeysApp,
		KeypadApp:      t.keypadApp,
		BracketedPaste: t.bracketedPaste,
		Mouse:          t.mouseMode,
		MouseEnc:       t.mouseEnc,
		AltScreen:      t.altActive,
		FocusEvents:    t.focusEvents,
	}
}

// ScrollView scrolls the view by delta lines (positive = back in history).
func (t *Terminal) ScrollView(delta int) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.altActive {
		return
	}
	t.viewOffset += delta
	if t.viewOffset < 0 {
		t.viewOffset = 0
	}
	if t.viewOffset > len(t.scrollback) {
		t.viewOffset = len(t.scrollback)
	}
	t.generation++
}

// ResetView returns the view to the live screen.
func (t *Terminal) ResetView() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.viewOffset != 0 {
		t.viewOffset = 0
		t.generation++
	}
}

// AbsLine converts a display row to an absolute line number that stays
// stable while new output scrolls the screen.
func (t *Terminal) AbsLine(y int) int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.absLine(y)
}

// AbsOf is like AbsLine but must be called with the lock held.
func (t *Terminal) AbsOf(y int) int { return t.absLine(y) }

func (t *Terminal) absLine(y int) int {
	if t.altActive {
		return -1000000 + y
	}
	return t.dropped + len(t.scrollback) - t.viewOffset + y
}

// DisplayRow converts an absolute line number back to a display row; the
// result may be outside 0..rows-1.
func (t *Terminal) DisplayRow(abs int) int {
	if t.altActive {
		return abs + 1000000
	}
	return abs - (t.dropped + len(t.scrollback) - t.viewOffset)
}

func (t *Terminal) lineAbs(abs int) *line {
	if t.altActive {
		y := abs + 1000000
		if y < 0 || y >= t.rows {
			return nil
		}
		return t.buf.lines[y]
	}
	i := abs - t.dropped
	if i < 0 {
		return nil
	}
	if i < len(t.scrollback) {
		return t.scrollback[i]
	}
	i -= len(t.scrollback)
	if i < t.rows {
		return t.primary.lines[i]
	}
	return nil
}

// Text returns the text between two absolute positions (inclusive), joining
// soft-wrapped lines and trimming trailing blanks.
func (t *Terminal) Text(absStart, xStart, absEnd, xEnd int) string {
	t.mu.Lock()
	defer t.mu.Unlock()
	if absStart > absEnd || (absStart == absEnd && xStart > xEnd) {
		absStart, absEnd = absEnd, absStart
		xStart, xEnd = xEnd, xStart
	}
	var sb strings.Builder
	for a := absStart; a <= absEnd; a++ {
		l := t.lineAbs(a)
		if l == nil {
			continue
		}
		from, to := 0, len(l.cells)-1
		if a == absStart {
			from = xStart
		}
		if a == absEnd {
			to = xEnd
		}
		if from < 0 {
			from = 0
		}
		if to >= len(l.cells) {
			to = len(l.cells) - 1
		}
		var ls strings.Builder
		for x := from; x <= to; x++ {
			ls.WriteString(l.cells[x].String())
		}
		s := ls.String()
		if !(l.wrapped && a != absEnd) {
			s = strings.TrimRight(s, " ")
		}
		sb.WriteString(s)
		if a != absEnd && !l.wrapped {
			sb.WriteByte('\n')
		}
	}
	return sb.String()
}

// ScreenText returns the visible screen as plain text (used by tests).
func (t *Terminal) ScreenText() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	var sb strings.Builder
	for y := 0; y < t.rows; y++ {
		var ls strings.Builder
		for _, c := range t.VisibleLine(y) {
			ls.WriteString(c.String())
		}
		sb.WriteString(strings.TrimRight(ls.String(), " "))
		if y != t.rows-1 {
			sb.WriteByte('\n')
		}
	}
	return strings.TrimRight(sb.String(), "\n")
}

// CellAt returns the cell at the given screen position (used by tests).
func (t *Terminal) CellAt(x, y int) cell.Cell {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.buf.lines[y].cells[x]
}
