// Package tui is the TUI renderer: an off-screen canvas of styled cells,
// drawing primitives (text, boxes, fills) and a differential renderer that
// writes only changed cells to the host terminal.
package tui

import (
	"github.com/ssh-manager/ssh-manager/internal/cell"
)

// Rect is a rectangle in screen cells.
type Rect struct{ X, Y, W, H int }

// Contains reports whether (x, y) lies inside r.
func (r Rect) Contains(x, y int) bool {
	return x >= r.X && y >= r.Y && x < r.X+r.W && y < r.Y+r.H
}

// Inset returns r shrunk by n cells on every side.
func (r Rect) Inset(n int) Rect {
	r.X += n
	r.Y += n
	r.W -= 2 * n
	r.H -= 2 * n
	if r.W < 0 {
		r.W = 0
	}
	if r.H < 0 {
		r.H = 0
	}
	return r
}

// Canvas is an off-screen grid of cells.
type Canvas struct {
	W, H  int
	Cells []cell.Cell
	clip  Rect
}

// NewCanvas creates a blank canvas.
func NewCanvas(w, h int) *Canvas {
	c := &Canvas{W: w, H: h, Cells: make([]cell.Cell, w*h)}
	c.clip = Rect{0, 0, w, h}
	c.Clear(cell.Style{})
	return c
}

// Clear fills the canvas with blanks of style s.
func (c *Canvas) Clear(s cell.Style) {
	b := cell.Blank(s)
	for i := range c.Cells {
		c.Cells[i] = b
	}
}

// SetClip restricts drawing to r (intersected with the canvas).
func (c *Canvas) SetClip(r Rect) { c.clip = r }

// ResetClip removes the clipping rectangle.
func (c *Canvas) ResetClip() { c.clip = Rect{0, 0, c.W, c.H} }

func (c *Canvas) inside(x, y int) bool {
	return x >= 0 && y >= 0 && x < c.W && y < c.H && c.clip.Contains(x, y)
}

// At returns the cell at (x, y).
func (c *Canvas) At(x, y int) cell.Cell {
	if x < 0 || y < 0 || x >= c.W || y >= c.H {
		return cell.Cell{}
	}
	return c.Cells[y*c.W+x]
}

// SetCell stores a cell, keeping wide characters consistent.
func (c *Canvas) SetCell(x, y int, cl cell.Cell) {
	if !c.inside(x, y) {
		return
	}
	i := y*c.W + x
	// Overwriting half of a wide char: blank the other half.
	if old := c.Cells[i]; old.Width == 0 && x > 0 && cl.Width != 0 {
		c.Cells[i-1] = cell.Blank(c.Cells[i-1].Style)
	} else if old.Width == 2 && x+1 < c.W && cl.Width != 2 {
		c.Cells[i+1] = cell.Blank(c.Cells[i+1].Style)
	}
	if cl.Width == 2 && !c.inside(x+1, y) {
		cl = cell.Blank(cl.Style)
	}
	c.Cells[i] = cl
	if cl.Width == 2 {
		n := c.Cells[i+1]
		if n.Width == 2 && x+2 < c.W {
			c.Cells[i+2] = cell.Blank(c.Cells[i+2].Style)
		}
		c.Cells[i+1] = cell.Cell{Width: 0, Style: cl.Style}
	}
}

// Put draws a single rune.
func (c *Canvas) Put(x, y int, r rune, s cell.Style) int {
	w := cell.RuneWidth(r)
	if w == 0 {
		return 0
	}
	c.SetCell(x, y, cell.Cell{Rune: r, Width: int8(w), Style: s})
	return w
}

// Text draws s starting at (x, y), using at most maxW columns (maxW < 0
// means unlimited). It returns the number of columns used.
func (c *Canvas) Text(x, y int, s string, st cell.Style, maxW int) int {
	used := 0
	for _, r := range s {
		w := cell.RuneWidth(r)
		if w == 0 {
			continue
		}
		if maxW >= 0 && used+w > maxW {
			break
		}
		c.SetCell(x+used, y, cell.Cell{Rune: r, Width: int8(w), Style: st})
		used += w
	}
	return used
}

// Fill fills a rectangle with r.
func (c *Canvas) Fill(rc Rect, r rune, s cell.Style) {
	for y := rc.Y; y < rc.Y+rc.H; y++ {
		for x := rc.X; x < rc.X+rc.W; x++ {
			c.SetCell(x, y, cell.Cell{Rune: r, Width: 1, Style: s})
		}
	}
}

// Border characters.
type Border struct {
	TL, TR, BL, BR, H, V rune
}

// Border styles.
var (
	BorderRounded = Border{'╭', '╮', '╰', '╯', '─', '│'}
	BorderSingle  = Border{'┌', '┐', '└', '┘', '─', '│'}
	BorderThick   = Border{'┏', '┓', '┗', '┛', '━', '┃'}
	BorderDouble  = Border{'╔', '╗', '╚', '╝', '═', '║'}
)

// Box draws a border around rc.
func (c *Canvas) Box(rc Rect, b Border, s cell.Style) {
	if rc.W < 2 || rc.H < 2 {
		return
	}
	x2, y2 := rc.X+rc.W-1, rc.Y+rc.H-1
	c.Put(rc.X, rc.Y, b.TL, s)
	c.Put(x2, rc.Y, b.TR, s)
	c.Put(rc.X, y2, b.BL, s)
	c.Put(x2, y2, b.BR, s)
	for x := rc.X + 1; x < x2; x++ {
		c.Put(x, rc.Y, b.H, s)
		c.Put(x, y2, b.H, s)
	}
	for y := rc.Y + 1; y < y2; y++ {
		c.Put(rc.X, y, b.V, s)
		c.Put(x2, y, b.V, s)
	}
}
