package tui

import (
	"bytes"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/ssh-manager/ssh-manager/internal/cell"
	"github.com/ssh-manager/ssh-manager/internal/pty"
)

// Host is the real terminal the application runs in.
type Host struct {
	in, out   *os.File
	saved     *pty.State
	TrueColor bool

	prev        *Canvas
	buf         bytes.Buffer
	cursorShape int
	cursorShown bool
	forceFull   bool
}

// Cursor describes where the host cursor should be shown.
type Cursor struct {
	X, Y    int
	Visible bool
	Shape   int // DECSCUSR value, 0 = terminal default
}

// DetectTrueColor guesses whether the host terminal supports 24-bit color.
func DetectTrueColor() bool {
	ct := strings.ToLower(os.Getenv("COLORTERM"))
	if ct == "truecolor" || ct == "24bit" {
		return true
	}
	term := os.Getenv("TERM")
	if strings.Contains(term, "direct") || strings.Contains(term, "truecolor") {
		return true
	}
	// Windows Terminal (also when running WSL), WezTerm, iTerm2, kitty,
	// VS Code and Konsole support true color.
	for _, v := range []string{"WT_SESSION", "WEZTERM_EXECUTABLE", "KITTY_WINDOW_ID", "KONSOLE_VERSION", "ITERM_SESSION_ID"} {
		if os.Getenv(v) != "" {
			return true
		}
	}
	return os.Getenv("TERM_PROGRAM") == "vscode"
}

// OpenHost puts the terminal into raw mode and switches to the alternate
// screen with mouse reporting and bracketed paste enabled.
func OpenHost(trueColor bool) (*Host, error) {
	in, out := os.Stdin, os.Stdout
	if !pty.IsTerminal(in.Fd()) || !pty.IsTerminal(out.Fd()) {
		return nil, fmt.Errorf("stdin/stdout is not a terminal")
	}
	st, err := pty.MakeRaw(in.Fd())
	if err != nil {
		return nil, err
	}
	h := &Host{in: in, out: out, saved: st, TrueColor: trueColor, forceFull: true}
	// Alternate screen, hide cursor, no autowrap, SGR button-event mouse,
	// bracketed paste.
	h.out.WriteString("\x1b[?1049h\x1b[?25l\x1b[?7l\x1b[?1000h\x1b[?1002h\x1b[?1006h\x1b[?2004h\x1b[2J")
	return h, nil
}

// Close restores the terminal to its original state.
func (h *Host) Close() {
	h.out.WriteString("\x1b[0m\x1b[?2004l\x1b[?1006l\x1b[?1002l\x1b[?1000l\x1b[?7h\x1b[0 q\x1b[?25h\x1b[?1049l")
	pty.Restore(h.in.Fd(), h.saved)
}

// Size returns the terminal size in columns and rows.
func (h *Host) Size() (w, ht int) {
	rows, cols, err := pty.GetSize(h.out.Fd())
	if err != nil || rows <= 0 || cols <= 0 {
		return 80, 24
	}
	return cols, rows
}

// Input returns the input file of the host terminal.
func (h *Host) Input() *os.File { return h.in }

// Invalidate forces a full redraw on the next Render.
func (h *Host) Invalidate() { h.forceFull = true }

// WriteRaw writes raw bytes to the terminal (e.g. OSC 52 clipboard).
func (h *Host) WriteRaw(b []byte) { h.out.Write(b) }

// Render draws c on the terminal, writing only what changed since the
// previous frame.
func (h *Host) Render(c *Canvas, cur Cursor) {
	b := &h.buf
	b.Reset()
	full := h.forceFull || h.prev == nil || h.prev.W != c.W || h.prev.H != c.H
	if full {
		b.WriteString("\x1b[0m\x1b[2J")
	}
	b.WriteString("\x1b[?25l")
	var last cell.Style
	styleValid := false
	for y := 0; y < c.H; y++ {
		row := c.Cells[y*c.W : (y+1)*c.W]
		start, end := 0, c.W-1
		if !full {
			prow := h.prev.Cells[y*c.W : (y+1)*c.W]
			for start < c.W && row[start] == prow[start] && cellCombEq(row[start], prow[start]) {
				start++
			}
			if start == c.W {
				continue
			}
			for end > start && row[end] == prow[end] {
				end--
			}
		}
		if start > 0 && row[start].Width == 0 {
			start--
		}
		if end+1 < c.W && row[end].Width == 2 {
			end++
		}
		fmt.Fprintf(b, "\x1b[%d;%dH", y+1, start+1)
		for x := start; x <= end; x++ {
			cl := row[x]
			if cl.Width == 0 {
				if x > 0 && row[x-1].Width == 2 && x-1 >= start {
					continue // covered by the wide character
				}
				cl = cell.Blank(cl.Style)
			}
			if !styleValid || cl.Style != last {
				h.writeStyle(cl.Style)
				last = cl.Style
				styleValid = true
			}
			if cl.Width == 2 && x == c.W-1 {
				b.WriteByte(' ')
				continue
			}
			r := cl.Rune
			if r == 0 || r < 0x20 || r == 0x7f {
				r = ' '
			}
			b.WriteRune(r)
			if cl.Comb != "" {
				b.WriteString(cl.Comb)
			}
		}
	}
	b.WriteString("\x1b[0m")
	if cur.Visible && cur.X >= 0 && cur.Y >= 0 && cur.X < c.W && cur.Y < c.H {
		if cur.Shape != h.cursorShape {
			fmt.Fprintf(b, "\x1b[%d q", cur.Shape)
			h.cursorShape = cur.Shape
		}
		fmt.Fprintf(b, "\x1b[%d;%dH\x1b[?25h", cur.Y+1, cur.X+1)
	}
	h.out.Write(b.Bytes())
	if h.prev == nil || h.prev.W != c.W || h.prev.H != c.H {
		h.prev = NewCanvas(c.W, c.H)
	}
	copy(h.prev.Cells, c.Cells)
	h.forceFull = false
}

func cellCombEq(a, b cell.Cell) bool { return a.Comb == b.Comb }

func (h *Host) writeStyle(s cell.Style) {
	b := &h.buf
	b.WriteString("\x1b[0")
	a := s.Attr
	if a&cell.Bold != 0 {
		b.WriteString(";1")
	}
	if a&cell.Dim != 0 {
		b.WriteString(";2")
	}
	if a&cell.Italic != 0 {
		b.WriteString(";3")
	}
	if a&cell.Underline != 0 {
		b.WriteString(";4")
	}
	if a&cell.Blink != 0 {
		b.WriteString(";5")
	}
	if a&cell.Reverse != 0 {
		b.WriteString(";7")
	}
	if a&cell.Hidden != 0 {
		b.WriteString(";8")
	}
	if a&cell.Strike != 0 {
		b.WriteString(";9")
	}
	h.writeColor(s.Fg, true)
	h.writeColor(s.Bg, false)
	b.WriteByte('m')
}

func (h *Host) writeColor(c cell.Color, fg bool) {
	b := &h.buf
	switch {
	case c.IsDefault():
		return
	case c.IsIndexed():
		i := int(c.Index())
		switch {
		case i < 8 && fg:
			b.WriteString(";" + strconv.Itoa(30+i))
		case i < 8:
			b.WriteString(";" + strconv.Itoa(40+i))
		case i < 16 && fg:
			b.WriteString(";" + strconv.Itoa(90+i-8))
		case i < 16:
			b.WriteString(";" + strconv.Itoa(100+i-8))
		case fg:
			b.WriteString(";38;5;" + strconv.Itoa(i))
		default:
			b.WriteString(";48;5;" + strconv.Itoa(i))
		}
	case c.IsRGB():
		r, g, bl := c.Components()
		if !h.TrueColor {
			idx := RGBTo256(r, g, bl)
			if fg {
				b.WriteString(";38;5;" + strconv.Itoa(int(idx)))
			} else {
				b.WriteString(";48;5;" + strconv.Itoa(int(idx)))
			}
			return
		}
		if fg {
			fmt.Fprintf(b, ";38;2;%d;%d;%d", r, g, bl)
		} else {
			fmt.Fprintf(b, ";48;2;%d;%d;%d", r, g, bl)
		}
	}
}

// RGBTo256 maps a true color to the nearest xterm 256-color palette entry.
func RGBTo256(r, g, b uint8) uint8 {
	q := func(v uint8) int {
		if v < 48 {
			return 0
		}
		if v < 115 {
			return 1
		}
		return (int(v) - 35) / 40
	}
	levels := []int{0, 95, 135, 175, 215, 255}
	qr, qg, qb := q(r), q(g), q(b)
	cr, cg, cb := levels[qr], levels[qg], levels[qb]
	cubeDist := sq(int(r)-cr) + sq(int(g)-cg) + sq(int(b)-cb)
	avg := (int(r) + int(g) + int(b)) / 3
	gi := 0
	if avg > 238 {
		gi = 23
	} else if avg >= 8 {
		gi = (avg - 8) / 10
	}
	gv := 8 + gi*10
	grayDist := sq(int(r)-gv) + sq(int(g)-gv) + sq(int(b)-gv)
	if grayDist < cubeDist {
		return uint8(232 + gi)
	}
	return uint8(16 + 36*qr + 6*qg + qb)
}

func sq(v int) int { return v * v }
