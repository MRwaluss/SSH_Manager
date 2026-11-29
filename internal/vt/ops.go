package vt

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/ssh-manager/ssh-manager/internal/cell"
)

var decGraphics = map[rune]rune{
	'_': 0x00A0, '`': '◆', 'a': '▒', 'b': '␉', 'c': '␌', 'd': '␍', 'e': '␊',
	'f': '°', 'g': '±', 'h': '␤', 'i': '␋', 'j': '┘', 'k': '┐', 'l': '┌',
	'm': '└', 'n': '┼', 'o': '⎺', 'p': '⎻', 'q': '─', 'r': '⎼', 's': '⎽',
	't': '├', 'u': '┤', 'v': '┴', 'w': '┬', 'x': '│', 'y': '≤', 'z': '≥',
	'{': 'π', '|': '≠', '}': '£', '~': '·',
}

func (t *Terminal) lineAt(y int) *line { return t.buf.lines[y] }

// eraseStyle is the style used for erased cells (background color erase).
func (t *Terminal) eraseStyle() cell.Style { return cell.Style{Bg: t.cur.style.Bg} }

func (t *Terminal) put(r rune) {
	if t.cur.charsets[t.cur.gl] == '0' && r >= 0x5f && r <= 0x7e {
		if m, ok := decGraphics[r]; ok {
			r = m
		}
	}
	w := cell.RuneWidth(r)
	if w == 0 {
		if r < 0x20 {
			return
		}
		// Combining character: attach to the previous cell.
		x, y := t.cur.x, t.cur.y
		if !t.cur.wrapNext {
			x--
		}
		if x < 0 {
			return
		}
		l := t.lineAt(y)
		if l.cells[x].Width == 0 && x > 0 {
			x--
		}
		if len(l.cells[x].Comb) < 32 {
			l.cells[x].Comb += string(r)
		}
		return
	}
	if t.cur.wrapNext {
		if t.autowrap {
			t.lineAt(t.cur.y).wrapped = true
			t.cur.x = 0
			t.index()
		}
		t.cur.wrapNext = false
	}
	if w == 2 && t.cur.x == t.cols-1 {
		if t.autowrap && t.cols > 1 {
			l := t.lineAt(t.cur.y)
			t.clearWideAt(l, t.cur.x)
			l.cells[t.cur.x] = cell.Blank(t.eraseStyle())
			l.wrapped = true
			t.cur.x = 0
			t.index()
		} else {
			w = 1
			r = ' '
		}
	}
	l := t.lineAt(t.cur.y)
	if t.insertMode {
		t.insertBlanks(w)
	}
	t.clearWideAt(l, t.cur.x)
	if w == 2 && t.cur.x+1 < t.cols {
		t.clearWideAt(l, t.cur.x+1)
	}
	l.cells[t.cur.x] = cell.Cell{Rune: r, Width: int8(w), Style: t.cur.style}
	if w == 2 && t.cur.x+1 < t.cols {
		l.cells[t.cur.x+1] = cell.Cell{Rune: 0, Width: 0, Style: t.cur.style}
	}
	t.lastRune = r
	t.lastWidth = w
	t.cur.x += w
	if t.cur.x >= t.cols {
		t.cur.x = t.cols - 1
		if t.autowrap {
			t.cur.wrapNext = true
		}
	}
}

// clearWideAt makes sure that overwriting position x does not leave half of
// a wide character behind.
func (t *Terminal) clearWideAt(l *line, x int) {
	if x < 0 || x >= len(l.cells) {
		return
	}
	c := l.cells[x]
	if c.Width == 0 && x > 0 {
		l.cells[x-1] = cell.Blank(l.cells[x-1].Style)
		l.cells[x] = cell.Blank(c.Style)
	} else if c.Width == 2 && x+1 < len(l.cells) {
		l.cells[x+1] = cell.Blank(l.cells[x+1].Style)
	}
}

func (t *Terminal) execute(b byte) {
	switch b {
	case 0x07:
		t.bells++
	case 0x08:
		if t.cur.wrapNext {
			t.cur.wrapNext = false
		} else if t.cur.x > 0 {
			t.cur.x--
		}
	case 0x09:
		t.tabForward(1)
	case 0x0a, 0x0b, 0x0c:
		t.index()
		if t.lnm {
			t.cur.x = 0
		}
	case 0x0d:
		t.cur.x = 0
		t.cur.wrapNext = false
	case 0x0e:
		t.cur.gl = 1
	case 0x0f:
		t.cur.gl = 0
	}
}

func (t *Terminal) tabForward(n int) {
	if n > t.cols {
		n = t.cols
	}
	for ; n > 0; n-- {
		x := t.cur.x + 1
		for x < t.cols-1 && !t.tabs[x] {
			x++
		}
		if x >= t.cols {
			x = t.cols - 1
		}
		t.cur.x = x
	}
	t.cur.wrapNext = false
}

func (t *Terminal) tabBackward(n int) {
	if n > t.cols {
		n = t.cols
	}
	for ; n > 0; n-- {
		x := t.cur.x - 1
		for x > 0 && !t.tabs[x] {
			x--
		}
		if x < 0 {
			x = 0
		}
		t.cur.x = x
	}
	t.cur.wrapNext = false
}

// index moves the cursor down one line, scrolling the region if needed.
func (t *Terminal) index() {
	t.cur.wrapNext = false
	if t.cur.y == t.bot {
		t.scrollUp(1)
	} else if t.cur.y < t.rows-1 {
		t.cur.y++
	}
}

func (t *Terminal) reverseIndex() {
	t.cur.wrapNext = false
	if t.cur.y == t.top {
		t.scrollDown(1)
	} else if t.cur.y > 0 {
		t.cur.y--
	}
}

func (t *Terminal) scrollUp(n int) {
	region := t.bot - t.top + 1
	if n > region {
		n = region
	}
	if n <= 0 {
		return
	}
	ls := t.buf.lines
	toScrollback := !t.altActive && t.top == 0
	for i := 0; i < n; i++ {
		old := ls[t.top]
		if toScrollback {
			t.pushScrollback(old)
		}
		copy(ls[t.top:t.bot], ls[t.top+1:t.bot+1])
		ls[t.bot] = newLine(t.cols, t.eraseStyle())
	}
}

func (t *Terminal) scrollDown(n int) {
	region := t.bot - t.top + 1
	if n > region {
		n = region
	}
	if n <= 0 {
		return
	}
	ls := t.buf.lines
	for i := 0; i < n; i++ {
		copy(ls[t.top+1:t.bot+1], ls[t.top:t.bot])
		ls[t.top] = newLine(t.cols, t.eraseStyle())
	}
}

func (t *Terminal) setCursor(x, y int) {
	if t.cur.origin {
		y += t.top
		if y > t.bot {
			y = t.bot
		}
	}
	if x < 0 {
		x = 0
	}
	if x >= t.cols {
		x = t.cols - 1
	}
	if y < 0 {
		y = 0
	}
	if y >= t.rows {
		y = t.rows - 1
	}
	t.cur.x, t.cur.y = x, y
	t.cur.wrapNext = false
}

func (t *Terminal) eraseCells(l *line, from, to int) {
	if from < 0 {
		from = 0
	}
	if to > t.cols {
		to = t.cols
	}
	b := cell.Blank(t.eraseStyle())
	if from > 0 && from < t.cols && l.cells[from].Width == 0 {
		l.cells[from-1] = b
	}
	if to < t.cols && to > 0 && l.cells[to].Width == 0 {
		l.cells[to] = b
	}
	for x := from; x < to; x++ {
		l.cells[x] = b
	}
}

func (t *Terminal) insertBlanks(n int) {
	l := t.lineAt(t.cur.y)
	x := t.cur.x
	if n > t.cols-x {
		n = t.cols - x
	}
	if n <= 0 {
		return
	}
	copy(l.cells[x+n:], l.cells[x:t.cols-n])
	b := cell.Blank(t.eraseStyle())
	for i := x; i < x+n; i++ {
		l.cells[i] = b
	}
	if l.cells[t.cols-1].Width == 2 {
		l.cells[t.cols-1] = b
	}
}

func (t *Terminal) deleteChars(n int) {
	l := t.lineAt(t.cur.y)
	x := t.cur.x
	if n > t.cols-x {
		n = t.cols - x
	}
	if n <= 0 {
		return
	}
	t.clearWideAt(l, x)
	copy(l.cells[x:], l.cells[x+n:])
	b := cell.Blank(t.eraseStyle())
	for i := t.cols - n; i < t.cols; i++ {
		l.cells[i] = b
	}
	if l.cells[x].Width == 0 {
		l.cells[x] = b
	}
}

func (t *Terminal) insertLines(n int) {
	if t.cur.y < t.top || t.cur.y > t.bot {
		return
	}
	oldTop := t.top
	t.top = t.cur.y
	t.scrollDown(n)
	t.top = oldTop
	t.cur.x = 0
	t.cur.wrapNext = false
}

func (t *Terminal) deleteLines(n int) {
	if t.cur.y < t.top || t.cur.y > t.bot {
		return
	}
	oldTop := t.top
	t.top = t.cur.y
	// Deleted lines never go to scrollback.
	region := t.bot - t.top + 1
	if n > region {
		n = region
	}
	ls := t.buf.lines
	for i := 0; i < n; i++ {
		copy(ls[t.top:t.bot], ls[t.top+1:t.bot+1])
		ls[t.bot] = newLine(t.cols, t.eraseStyle())
	}
	t.top = oldTop
	t.cur.x = 0
	t.cur.wrapNext = false
}

func (t *Terminal) saveCursor() {
	t.buf.saved = t.cur
	t.buf.hasSaved = true
}

func (t *Terminal) restoreCursor() {
	if !t.buf.hasSaved {
		t.cur.x, t.cur.y = 0, 0
		t.cur.style = cell.Style{}
		t.cur.origin = false
		t.cur.charsets = [4]byte{'B', 'B', 'B', 'B'}
		t.cur.gl = 0
		t.cur.wrapNext = false
		return
	}
	t.cur = t.buf.saved
	if t.cur.x >= t.cols {
		t.cur.x = t.cols - 1
	}
	if t.cur.y >= t.rows {
		t.cur.y = t.rows - 1
	}
}

func (t *Terminal) switchAlt(on, clear bool) {
	if on == t.altActive {
		if on && clear {
			t.alt.lines = t.blankLines(t.rows, cell.Style{})
		}
		return
	}
	if on {
		t.alt.lines = t.blankLines(t.rows, cell.Style{})
		t.buf = &t.alt
		t.altActive = true
		t.viewOffset = 0
	} else {
		t.buf = &t.primary
		t.altActive = false
	}
	t.top, t.bot = 0, t.rows-1
}

func (t *Terminal) escDispatch(inter []byte, b byte) {
	if len(inter) > 0 {
		switch inter[0] {
		case '(', ')', '*', '+':
			g := int(inter[0] - '(')
			if inter[0] == '*' {
				g = 2
			} else if inter[0] == '+' {
				g = 3
			}
			t.cur.charsets[g] = b
		case '#':
			if b == '8' { // DECALN
				for _, l := range t.buf.lines {
					for x := range l.cells {
						l.cells[x] = cell.Cell{Rune: 'E', Width: 1}
					}
				}
			}
		}
		return
	}
	switch b {
	case '7':
		t.saveCursor()
	case '8':
		t.restoreCursor()
	case 'D':
		t.index()
	case 'E':
		t.cur.x = 0
		t.index()
	case 'M':
		t.reverseIndex()
	case 'H':
		t.tabs[t.cur.x] = true
	case 'c':
		t.scrollback = nil
		t.reset()
	case '=':
		t.keypadApp = true
	case '>':
		t.keypadApp = false
	case 'n':
		t.cur.gl = 2
	case 'o':
		t.cur.gl = 3
	}
}

func (t *Terminal) reply(s string) {
	if t.respond != nil {
		t.respond([]byte(s))
	}
}

func (t *Terminal) csiDispatch(raw, inter []byte, final byte) {
	cp := parseParams(raw)
	if len(inter) > 0 {
		switch {
		case inter[0] == ' ' && final == 'q': // DECSCUSR
			t.cursorShape = cp.raw(0, 0)
		case inter[0] == '!' && final == 'p': // DECSTR soft reset
			t.softReset()
		case inter[0] == '$' && final == 'p': // DECRQM
			t.reportMode(cp)
		case inter[0] == '"' && final == 'q': // DECSCA - ignore
		}
		return
	}
	switch cp.private {
	case '?':
		switch final {
		case 'h':
			t.setPrivateModes(cp, true)
		case 'l':
			t.setPrivateModes(cp, false)
		case 'J':
			t.eraseDisplay(cp.raw(0, 0))
		case 'K':
			t.eraseLine(cp.raw(0, 0))
		case 'n':
			if cp.raw(0, 0) == 6 {
				t.reply(fmt.Sprintf("\x1b[?%d;%d;1R", t.reportY()+1, t.cur.x+1))
			}
		case 'u': // kitty keyboard protocol query: report "not supported" by silence
		}
		return
	case '>':
		switch final {
		case 'c':
			t.reply("\x1b[>41;354;0c")
		case 'q': // XTVERSION
			t.reply("\x1bP>|ssh-manager\x1b\\")
		}
		return
	case '<', '=':
		return
	}
	switch final {
	case '@':
		t.insertBlanks(cp.get(0, 1))
	case 'A':
		t.cursorUp(cp.get(0, 1))
	case 'B', 'e':
		t.cursorDown(cp.get(0, 1))
	case 'C', 'a':
		t.setCursorX(t.cur.x + cp.get(0, 1))
	case 'D':
		t.setCursorX(t.cur.x - cp.get(0, 1))
	case 'E':
		t.cursorDown(cp.get(0, 1))
		t.cur.x = 0
	case 'F':
		t.cursorUp(cp.get(0, 1))
		t.cur.x = 0
	case 'G', '`':
		t.setCursorX(cp.get(0, 1) - 1)
	case 'H', 'f':
		t.setCursor(cp.get(1, 1)-1, cp.get(0, 1)-1)
	case 'I':
		t.tabForward(cp.get(0, 1))
	case 'J':
		t.eraseDisplay(cp.raw(0, 0))
	case 'K':
		t.eraseLine(cp.raw(0, 0))
	case 'L':
		t.insertLines(cp.get(0, 1))
	case 'M':
		t.deleteLines(cp.get(0, 1))
	case 'P':
		t.deleteChars(cp.get(0, 1))
	case 'S':
		t.scrollUp(cp.get(0, 1))
	case 'T':
		if cp.n() <= 1 {
			t.scrollDown(cp.get(0, 1))
		}
	case 'X':
		n := cp.get(0, 1)
		t.eraseCells(t.lineAt(t.cur.y), t.cur.x, t.cur.x+n)
		t.cur.wrapNext = false
	case 'Z':
		t.tabBackward(cp.get(0, 1))
	case 'b':
		if t.lastRune != 0 {
			n := cp.get(0, 1)
			if n > t.cols*t.rows {
				n = t.cols * t.rows
			}
			for i := 0; i < n; i++ {
				t.put(t.lastRune)
			}
		}
	case 'c':
		if cp.raw(0, 0) == 0 {
			t.reply("\x1b[?62;22c")
		}
	case 'd':
		y := cp.get(0, 1) - 1
		if t.cur.origin {
			t.setCursor(t.cur.x, y)
		} else {
			t.setCursor(t.cur.x, y)
		}
	case 'g':
		switch cp.raw(0, 0) {
		case 0:
			t.tabs[t.cur.x] = false
		case 3:
			for i := range t.tabs {
				t.tabs[i] = false
			}
		}
	case 'h':
		t.setModes(cp, true)
	case 'l':
		t.setModes(cp, false)
	case 'm':
		t.sgr(cp)
	case 'n':
		switch cp.raw(0, 0) {
		case 5:
			t.reply("\x1b[0n")
		case 6:
			t.reply(fmt.Sprintf("\x1b[%d;%dR", t.reportY()+1, t.cur.x+1))
		}
	case 'r':
		top := cp.get(0, 1) - 1
		bot := cp.get(1, t.rows) - 1
		if bot >= t.rows {
			bot = t.rows - 1
		}
		if top < bot {
			t.top, t.bot = top, bot
			t.setCursor(0, 0)
		}
	case 's':
		t.saveCursor()
	case 'u':
		t.restoreCursor()
	case 't':
		switch cp.raw(0, 0) {
		case 18:
			t.reply(fmt.Sprintf("\x1b[8;%d;%dt", t.rows, t.cols))
		case 22, 23: // title stack push/pop: ignore
		}
	}
}

func (t *Terminal) reportY() int {
	if t.cur.origin {
		return t.cur.y - t.top
	}
	return t.cur.y
}

func (t *Terminal) setCursorX(x int) {
	if x < 0 {
		x = 0
	}
	if x >= t.cols {
		x = t.cols - 1
	}
	t.cur.x = x
	t.cur.wrapNext = false
}

func (t *Terminal) cursorUp(n int) {
	min := 0
	if t.cur.y >= t.top {
		min = t.top
	}
	y := t.cur.y - n
	if y < min {
		y = min
	}
	t.cur.y = y
	t.cur.wrapNext = false
}

func (t *Terminal) cursorDown(n int) {
	max := t.rows - 1
	if t.cur.y <= t.bot {
		max = t.bot
	}
	y := t.cur.y + n
	if y > max {
		y = max
	}
	t.cur.y = y
	t.cur.wrapNext = false
}

func (t *Terminal) eraseDisplay(mode int) {
	switch mode {
	case 0:
		t.eraseCells(t.lineAt(t.cur.y), t.cur.x, t.cols)
		t.lineAt(t.cur.y).wrapped = false
		for y := t.cur.y + 1; y < t.rows; y++ {
			t.buf.lines[y] = newLine(t.cols, t.eraseStyle())
		}
	case 1:
		for y := 0; y < t.cur.y; y++ {
			t.buf.lines[y] = newLine(t.cols, t.eraseStyle())
		}
		t.eraseCells(t.lineAt(t.cur.y), 0, t.cur.x+1)
	case 2:
		for y := 0; y < t.rows; y++ {
			t.buf.lines[y] = newLine(t.cols, t.eraseStyle())
		}
	case 3:
		if !t.altActive {
			t.dropped += len(t.scrollback)
			t.scrollback = nil
			t.viewOffset = 0
		}
	}
	t.cur.wrapNext = false
}

func (t *Terminal) eraseLine(mode int) {
	l := t.lineAt(t.cur.y)
	switch mode {
	case 0:
		t.eraseCells(l, t.cur.x, t.cols)
		l.wrapped = false
	case 1:
		t.eraseCells(l, 0, t.cur.x+1)
	case 2:
		t.eraseCells(l, 0, t.cols)
		l.wrapped = false
	}
	t.cur.wrapNext = false
}

func (t *Terminal) softReset() {
	t.cursorVisible = true
	t.insertMode = false
	t.cur.origin = false
	t.autowrap = true
	t.cursorKeysApp = false
	t.keypadApp = false
	t.top, t.bot = 0, t.rows-1
	t.cur.style = cell.Style{}
	t.cur.charsets = [4]byte{'B', 'B', 'B', 'B'}
	t.cur.gl = 0
	t.buf.hasSaved = false
}

func (t *Terminal) setModes(cp csiParams, on bool) {
	for i := 0; i < cp.n(); i++ {
		switch cp.raw(i, 0) {
		case 4:
			t.insertMode = on
		case 20:
			t.lnm = on
		}
	}
}

func (t *Terminal) setPrivateModes(cp csiParams, on bool) {
	for i := 0; i < cp.n(); i++ {
		switch cp.raw(i, 0) {
		case 1:
			t.cursorKeysApp = on
		case 3: // DECCOLM: we do not change the column count, but clear like xterm
			t.eraseDisplay(2)
			t.setCursor(0, 0)
		case 5:
			t.reverseVideo = on
		case 6:
			t.cur.origin = on
			t.setCursor(0, 0)
		case 7:
			t.autowrap = on
			if !on {
				t.cur.wrapNext = false
			}
		case 9:
			t.setMouse(MouseX10, on)
		case 25:
			t.cursorVisible = on
		case 47:
			t.switchAlt(on, false)
		case 1047:
			if !on && t.altActive {
				t.alt.lines = t.blankLines(t.rows, cell.Style{})
			}
			t.switchAlt(on, false)
		case 1048:
			if on {
				t.saveCursor()
			} else {
				t.restoreCursor()
			}
		case 1049:
			if on {
				t.saveCursorPrimary()
				t.switchAlt(true, true)
			} else {
				t.switchAlt(false, false)
				t.restoreCursorPrimary()
			}
		case 1000:
			t.setMouse(MouseNormal, on)
		case 1002:
			t.setMouse(MouseButton, on)
		case 1003:
			t.setMouse(MouseAny, on)
		case 1004:
			t.focusEvents = on
		case 1005:
			t.setMouseEnc(MouseEncUTF8, on)
		case 1006:
			t.setMouseEnc(MouseEncSGR, on)
		case 1015:
			t.setMouseEnc(MouseEncURXVT, on)
		case 2004:
			t.bracketedPaste = on
		}
	}
}

func (t *Terminal) saveCursorPrimary() {
	t.primary.saved = t.cur
	t.primary.hasSaved = true
}

func (t *Terminal) restoreCursorPrimary() {
	if t.primary.hasSaved {
		t.cur = t.primary.saved
		if t.cur.x >= t.cols {
			t.cur.x = t.cols - 1
		}
		if t.cur.y >= t.rows {
			t.cur.y = t.rows - 1
		}
	}
}

func (t *Terminal) setMouse(m MouseMode, on bool) {
	if on {
		t.mouseMode = m
	} else if t.mouseMode == m || m != MouseX10 {
		t.mouseMode = MouseNone
	}
}

func (t *Terminal) setMouseEnc(e MouseEncoding, on bool) {
	if on {
		t.mouseEnc = e
	} else if t.mouseEnc == e {
		t.mouseEnc = MouseEncDefault
	}
}

func (t *Terminal) reportMode(cp csiParams) {
	mode := cp.raw(0, 0)
	if cp.private != '?' {
		state := 0
		switch mode {
		case 4:
			state = boolState(t.insertMode)
		case 20:
			state = boolState(t.lnm)
		}
		t.reply(fmt.Sprintf("\x1b[%d;%d$y", mode, state))
		return
	}
	state := 0
	switch mode {
	case 1:
		state = boolState(t.cursorKeysApp)
	case 5:
		state = boolState(t.reverseVideo)
	case 6:
		state = boolState(t.cur.origin)
	case 7:
		state = boolState(t.autowrap)
	case 25:
		state = boolState(t.cursorVisible)
	case 47, 1047, 1049:
		state = boolState(t.altActive)
	case 1000:
		state = boolState(t.mouseMode == MouseNormal)
	case 1002:
		state = boolState(t.mouseMode == MouseButton)
	case 1003:
		state = boolState(t.mouseMode == MouseAny)
	case 1004:
		state = boolState(t.focusEvents)
	case 1006:
		state = boolState(t.mouseEnc == MouseEncSGR)
	case 2004:
		state = boolState(t.bracketedPaste)
	}
	t.reply(fmt.Sprintf("\x1b[?%d;%d$y", mode, state))
}

func boolState(b bool) int {
	if b {
		return 1
	}
	return 2
}

func (t *Terminal) sgr(cp csiParams) {
	if cp.n() == 0 {
		t.cur.style = cell.Style{}
		return
	}
	s := &t.cur.style
	for i := 0; i < cp.n(); i++ {
		g := cp.groups[i]
		v := g[0]
		if v < 0 {
			v = 0
		}
		switch {
		case v == 0:
			*s = cell.Style{}
		case v == 1:
			s.Attr |= cell.Bold
		case v == 2:
			s.Attr |= cell.Dim
		case v == 3:
			s.Attr |= cell.Italic
		case v == 4:
			if len(g) > 1 && g[1] == 0 {
				s.Attr &^= cell.Underline
			} else {
				s.Attr |= cell.Underline
			}
		case v == 5 || v == 6:
			s.Attr |= cell.Blink
		case v == 7:
			s.Attr |= cell.Reverse
		case v == 8:
			s.Attr |= cell.Hidden
		case v == 9:
			s.Attr |= cell.Strike
		case v == 21:
			s.Attr |= cell.Underline
		case v == 22:
			s.Attr &^= cell.Bold | cell.Dim
		case v == 23:
			s.Attr &^= cell.Italic
		case v == 24:
			s.Attr &^= cell.Underline
		case v == 25:
			s.Attr &^= cell.Blink
		case v == 27:
			s.Attr &^= cell.Reverse
		case v == 28:
			s.Attr &^= cell.Hidden
		case v == 29:
			s.Attr &^= cell.Strike
		case v >= 30 && v <= 37:
			s.Fg = cell.Indexed(uint8(v - 30))
		case v == 38, v == 48, v == 58:
			var c cell.Color
			var ok bool
			if len(g) > 1 {
				c, ok = extColorColon(g[1:])
			} else {
				var used int
				c, ok, used = extColorSemicolon(cp, i+1)
				i += used
			}
			if ok {
				if v == 38 {
					s.Fg = c
				} else if v == 48 {
					s.Bg = c
				}
			}
		case v == 39:
			s.Fg = cell.Default
		case v >= 40 && v <= 47:
			s.Bg = cell.Indexed(uint8(v - 40))
		case v == 49:
			s.Bg = cell.Default
		case v >= 90 && v <= 97:
			s.Fg = cell.Indexed(uint8(v - 90 + 8))
		case v >= 100 && v <= 107:
			s.Bg = cell.Indexed(uint8(v - 100 + 8))
		}
	}
}

func clamp8(v int) uint8 {
	if v < 0 {
		return 0
	}
	if v > 255 {
		return 255
	}
	return uint8(v)
}

// extColorColon handles 38:5:n and 38:2:[cs]:r:g:b forms.
func extColorColon(sub []int) (cell.Color, bool) {
	if len(sub) == 0 {
		return 0, false
	}
	switch sub[0] {
	case 5:
		if len(sub) >= 2 && sub[1] >= 0 {
			return cell.Indexed(clamp8(sub[1])), true
		}
	case 2:
		vals := sub[1:]
		if len(vals) >= 4 {
			vals = vals[1:] // skip color space id
		}
		if len(vals) >= 3 {
			return cell.RGB(clamp8(vals[0]), clamp8(vals[1]), clamp8(vals[2])), true
		}
	}
	return 0, false
}

// extColorSemicolon handles 38;5;n and 38;2;r;g;b forms. It returns how many
// extra parameters were consumed.
func extColorSemicolon(cp csiParams, i int) (cell.Color, bool, int) {
	if i >= cp.n() {
		return 0, false, 0
	}
	switch cp.raw(i, -1) {
	case 5:
		if i+1 < cp.n() {
			return cell.Indexed(clamp8(cp.raw(i+1, 0))), true, 2
		}
		return 0, false, 1
	case 2:
		if i+3 < cp.n() {
			return cell.RGB(clamp8(cp.raw(i+1, 0)), clamp8(cp.raw(i+2, 0)), clamp8(cp.raw(i+3, 0))), true, 4
		}
		return 0, false, cp.n() - i
	}
	return 0, false, 1
}

func (t *Terminal) oscDispatch(data []byte) {
	s := string(data)
	num, rest, _ := strings.Cut(s, ";")
	n, err := strconv.Atoi(num)
	if err != nil {
		return
	}
	switch n {
	case 0, 2:
		t.title = sanitizeTitle(rest)
	case 10, 11, 12:
		if rest == "?" {
			// Report colors matching the default dark theme.
			col := "rgb:c9c9/d1d1/d9d9"
			if n == 11 {
				col = "rgb:0d0d/1111/1717"
			}
			t.reply(fmt.Sprintf("\x1b]%d;%s\x1b\\", n, col))
		}
	}
}

func sanitizeTitle(s string) string {
	var sb strings.Builder
	for _, r := range s {
		if r >= 0x20 && r != 0x7f {
			sb.WriteRune(r)
		}
		if sb.Len() > 256 {
			break
		}
	}
	return sb.String()
}
