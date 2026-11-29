package app

import (
	"strings"
	"unicode"

	"github.com/ssh-manager/ssh-manager/internal/cell"
	"github.com/ssh-manager/ssh-manager/internal/input"
	"github.com/ssh-manager/ssh-manager/internal/tui"
)

// field is a form control occupying one row.
type field interface {
	label() string
	enabled() bool
	draw(c *tui.Canvas, r tui.Rect, focused bool)
	key(k input.KeyEvent) bool // returns true if handled
	click(relX int)
	paste(text string)
}

// ---- text input ----

type textField struct {
	lbl         string
	value       []rune
	cursor      int
	offset      int
	mask        bool
	placeholder string
	disabled    func() bool
	maxLen      int
	filter      func(rune) bool
}

func newText(label, value string) *textField {
	r := []rune(value)
	return &textField{lbl: label, value: r, cursor: len(r), maxLen: 1024}
}

func (f *textField) label() string { return f.lbl }
func (f *textField) enabled() bool { return f.disabled == nil || !f.disabled() }
func (f *textField) Value() string { return string(f.value) }
func (f *textField) Set(s string) {
	f.value = []rune(s)
	f.cursor = len(f.value)
	f.offset = 0
}

func (f *textField) draw(c *tui.Canvas, r tui.Rect, focused bool) {
	style := sField
	if !f.enabled() {
		style = sFieldDis
	} else if focused {
		style = sFieldFoc
	}
	c.Fill(r, ' ', style)
	if len(f.value) == 0 && !focused && f.placeholder != "" {
		ps := style
		ps.Fg = colFaint
		c.Text(r.X+1, r.Y, f.placeholder, ps, r.W-2)
		return
	}
	shown := f.value
	if f.mask {
		shown = []rune(strings.Repeat("•", len(f.value)))
	}
	w := r.W - 2
	if w < 1 {
		return
	}
	if f.cursor < f.offset {
		f.offset = f.cursor
	}
	for cell.StringWidth(string(shown[f.offset:f.cursor])) >= w {
		f.offset++
	}
	x := r.X + 1
	for i := f.offset; i < len(shown); i++ {
		rw := cell.RuneWidth(shown[i])
		if x+rw > r.X+1+w {
			break
		}
		cs := style
		if focused && i == f.cursor {
			cs.Attr |= cell.Reverse
		}
		c.Put(x, r.Y, shown[i], cs)
		x += rw
	}
	if focused && f.cursor == len(shown) && x < r.X+r.W {
		cs := style
		cs.Attr |= cell.Reverse
		c.Put(x, r.Y, ' ', cs)
	}
}

func (f *textField) insert(rs []rune) {
	for _, r := range rs {
		if unicode.IsControl(r) {
			continue
		}
		if f.filter != nil && !f.filter(r) {
			continue
		}
		if len(f.value) >= f.maxLen {
			return
		}
		f.value = append(f.value[:f.cursor], append([]rune{r}, f.value[f.cursor:]...)...)
		f.cursor++
	}
}

func (f *textField) key(k input.KeyEvent) bool {
	if !f.enabled() {
		return false
	}
	switch {
	case k.Code == input.KeyRune && k.Mod&(input.ModCtrl|input.ModAlt) == 0:
		f.insert([]rune{k.Rune})
	case k.Code == input.KeyBackspace || (k.Code == input.KeyRune && k.Mod == input.ModCtrl && k.Rune == 'h'):
		if f.cursor > 0 {
			f.value = append(f.value[:f.cursor-1], f.value[f.cursor:]...)
			f.cursor--
		}
	case k.Code == input.KeyDelete:
		if f.cursor < len(f.value) {
			f.value = append(f.value[:f.cursor], f.value[f.cursor+1:]...)
		}
	case k.Code == input.KeyLeft:
		if f.cursor > 0 {
			f.cursor--
		}
	case k.Code == input.KeyRight:
		if f.cursor < len(f.value) {
			f.cursor++
		}
	case k.Code == input.KeyHome || (k.Code == input.KeyRune && k.Mod == input.ModCtrl && k.Rune == 'a'):
		f.cursor = 0
	case k.Code == input.KeyEnd || (k.Code == input.KeyRune && k.Mod == input.ModCtrl && k.Rune == 'e'):
		f.cursor = len(f.value)
	case k.Code == input.KeyRune && k.Mod == input.ModCtrl && k.Rune == 'u':
		f.value = f.value[f.cursor:]
		f.cursor = 0
	case k.Code == input.KeyRune && k.Mod == input.ModCtrl && k.Rune == 'k':
		f.value = f.value[:f.cursor]
	default:
		return false
	}
	return true
}

func (f *textField) click(relX int) {
	pos := f.offset + relX - 1
	if pos < 0 {
		pos = 0
	}
	if pos > len(f.value) {
		pos = len(f.value)
	}
	f.cursor = pos
}

func (f *textField) paste(text string) {
	if !f.enabled() {
		return
	}
	text = strings.ReplaceAll(text, "\r", "")
	text = strings.ReplaceAll(text, "\n", "")
	f.insert([]rune(text))
}

// ---- checkbox ----

type checkField struct {
	lbl      string
	checked  bool
	disabled func() bool
}

func (f *checkField) label() string { return f.lbl }
func (f *checkField) enabled() bool { return f.disabled == nil || !f.disabled() }

func (f *checkField) draw(c *tui.Canvas, r tui.Rect, focused bool) {
	style := sModal
	if !f.enabled() {
		style = sFieldDis
	} else if focused {
		style = sFieldFoc
	}
	mark := "[ ]"
	if f.checked {
		mark = "[x]"
	}
	c.Fill(tui.Rect{X: r.X, Y: r.Y, W: 5, H: 1}, ' ', style)
	c.Text(r.X+1, r.Y, mark, style, 3)
}

func (f *checkField) key(k input.KeyEvent) bool {
	if !f.enabled() {
		return false
	}
	if (k.Code == input.KeyRune && k.Rune == ' ' && k.Mod == 0) || k.Code == input.KeyEnter {
		f.checked = !f.checked
		return true
	}
	return false
}

func (f *checkField) click(int) {
	if f.enabled() {
		f.checked = !f.checked
	}
}

func (f *checkField) paste(string) {}

// ---- choice (cycling select) ----

type choiceField struct {
	lbl      string
	options  []string
	index    int
	disabled func() bool
	onChange func()
}

func (f *choiceField) label() string { return f.lbl }
func (f *choiceField) enabled() bool {
	return (f.disabled == nil || !f.disabled()) && len(f.options) > 0
}

func (f *choiceField) draw(c *tui.Canvas, r tui.Rect, focused bool) {
	style := sField
	if !f.enabled() {
		style = sFieldDis
	} else if focused {
		style = sFieldFoc
	}
	c.Fill(r, ' ', style)
	val := ""
	if f.index >= 0 && f.index < len(f.options) {
		val = f.options[f.index]
	}
	c.Text(r.X+1, r.Y, "◂ ", style, 2)
	c.Text(r.X+3, r.Y, cell.Truncate(val, r.W-6), style, r.W-6)
	c.Text(r.X+r.W-2, r.Y, "▸", style, 1)
}

func (f *choiceField) step(d int) {
	if len(f.options) == 0 {
		return
	}
	f.index = (f.index + d + len(f.options)) % len(f.options)
	if f.onChange != nil {
		f.onChange()
	}
}

func (f *choiceField) key(k input.KeyEvent) bool {
	if !f.enabled() {
		return false
	}
	switch {
	case k.Code == input.KeyLeft:
		f.step(-1)
	case k.Code == input.KeyRight || (k.Code == input.KeyRune && k.Rune == ' ' && k.Mod == 0):
		f.step(1)
	default:
		return false
	}
	return true
}

func (f *choiceField) click(relX int) {
	if !f.enabled() {
		return
	}
	if relX <= 2 {
		f.step(-1)
	} else {
		f.step(1)
	}
}

func (f *choiceField) paste(string) {}

// ---- buttons ----

type button struct {
	label    string
	action   func()
	disabled func() bool
}

func (b button) enabled() bool { return b.disabled == nil || !b.disabled() }

func buttonWidth(b button) int { return cell.StringWidth(b.label) + 4 }

// drawButtons draws buttons right-aligned in r and returns their rects.
func drawButtons(c *tui.Canvas, r tui.Rect, bs []button, focus int) []tui.Rect {
	total := 0
	for _, b := range bs {
		total += buttonWidth(b) + 1
	}
	x := r.X + r.W - total
	if x < r.X {
		x = r.X
	}
	rects := make([]tui.Rect, len(bs))
	for i, b := range bs {
		w := buttonWidth(b)
		style := sButton
		if !b.enabled() {
			style = sFieldDis
		} else if i == focus {
			style = sButtonFoc
		}
		rc := tui.Rect{X: x, Y: r.Y, W: w, H: 1}
		c.Fill(rc, ' ', style)
		c.Text(x+2, r.Y, b.label, style, w-2)
		rects[i] = rc
		x += w + 1
	}
	return rects
}

// ---- form ----

// form arranges labelled fields and a row of buttons. Focus indexes run
// over fields first, then buttons.
type form struct {
	fields     []field
	buttons    []button
	focus      int
	labelW     int
	fieldRects []tui.Rect
	btnRects   []tui.Rect
	cancel     func()
}

func (f *form) count() int { return len(f.fields) + len(f.buttons) }

func (f *form) focusable(i int) bool {
	if i < len(f.fields) {
		return f.fields[i].enabled()
	}
	return f.buttons[i-len(f.fields)].enabled()
}

func (f *form) moveFocus(d int) {
	n := f.count()
	for i := 0; i < n; i++ {
		f.focus = (f.focus + d + n) % n
		if f.focusable(f.focus) {
			return
		}
	}
}

func (f *form) fixFocus() {
	if f.focus >= f.count() {
		f.focus = 0
	}
	if !f.focusable(f.focus) {
		f.moveFocus(1)
	}
}

// draw renders fields starting at (r.X, r.Y), one per row, and the button
// row at the last row of r.
func (f *form) draw(c *tui.Canvas, r tui.Rect) {
	f.fixFocus()
	f.fieldRects = make([]tui.Rect, len(f.fields))
	y := r.Y
	for i, fl := range f.fields {
		ls := sModal
		if !fl.enabled() {
			ls = sFieldDis
		}
		if i == f.focus {
			ls = bold(ls)
		}
		c.Text(r.X, y, fl.label(), ls, f.labelW-1)
		fr := tui.Rect{X: r.X + f.labelW, Y: y, W: r.W - f.labelW, H: 1}
		fl.draw(c, fr, i == f.focus)
		f.fieldRects[i] = fr
		y++
	}
	bfocus := f.focus - len(f.fields)
	f.btnRects = drawButtons(c, tui.Rect{X: r.X, Y: r.Y + r.H - 1, W: r.W, H: 1}, f.buttons, bfocus)
}

func (f *form) key(k input.KeyEvent) bool {
	if f.count() == 0 {
		return false
	}
	f.fixFocus()
	switch {
	case k.Code == input.KeyTab && k.Mod&input.ModShift != 0:
		f.moveFocus(-1)
		return true
	case k.Code == input.KeyTab:
		f.moveFocus(1)
		return true
	case k.Code == input.KeyEsc:
		if f.cancel != nil {
			f.cancel()
		}
		return true
	}
	if f.focus < len(f.fields) {
		fl := f.fields[f.focus]
		if fl.key(k) {
			return true
		}
		switch k.Code {
		case input.KeyDown, input.KeyEnter:
			f.moveFocus(1)
			return true
		case input.KeyUp:
			f.moveFocus(-1)
			return true
		}
		return false
	}
	bi := f.focus - len(f.fields)
	switch k.Code {
	case input.KeyLeft:
		f.moveFocus(-1)
	case input.KeyRight:
		f.moveFocus(1)
	case input.KeyUp:
		f.moveFocus(-1)
	case input.KeyEnter:
		if f.buttons[bi].enabled() && f.buttons[bi].action != nil {
			f.buttons[bi].action()
		}
	default:
		if k.Code == input.KeyRune && k.Rune == ' ' {
			if f.buttons[bi].enabled() && f.buttons[bi].action != nil {
				f.buttons[bi].action()
			}
			return true
		}
		return false
	}
	return true
}

func (f *form) mouse(m input.MouseEvent) bool {
	if m.Action != input.MousePress || m.Button != input.ButtonLeft {
		return false
	}
	for i, r := range f.fieldRects {
		if r.Contains(m.X, m.Y) && f.fields[i].enabled() {
			f.focus = i
			f.fields[i].click(m.X - r.X)
			return true
		}
	}
	for i, r := range f.btnRects {
		if r.Contains(m.X, m.Y) && f.buttons[i].enabled() {
			f.focus = len(f.fields) + i
			if f.buttons[i].action != nil {
				f.buttons[i].action()
			}
			return true
		}
	}
	return false
}

func (f *form) paste(text string) {
	if f.focus < len(f.fields) {
		f.fields[f.focus].paste(text)
	}
}

// wrapText wraps s into lines of at most w columns.
func wrapText(s string, w int) []string {
	if w <= 0 {
		return nil
	}
	var out []string
	for _, para := range strings.Split(strings.ReplaceAll(s, "\r", ""), "\n") {
		words := strings.Fields(para)
		if len(words) == 0 {
			out = append(out, "")
			continue
		}
		line := ""
		for _, wd := range words {
			for cell.StringWidth(wd) > w {
				if line != "" {
					out = append(out, line)
					line = ""
				}
				rs := []rune(wd)
				n := 0
				cw := 0
				for n < len(rs) && cw+cell.RuneWidth(rs[n]) <= w {
					cw += cell.RuneWidth(rs[n])
					n++
				}
				out = append(out, string(rs[:n]))
				wd = string(rs[n:])
			}
			if line == "" {
				line = wd
			} else if cell.StringWidth(line)+1+cell.StringWidth(wd) <= w {
				line += " " + wd
			} else {
				out = append(out, line)
				line = wd
			}
		}
		if line != "" {
			out = append(out, line)
		}
	}
	return out
}

// modalFrame draws a centered modal box of the given size and returns the
// inner content rect.
func modalFrame(c *tui.Canvas, w, h int, title string) (outer, inner tui.Rect) {
	if w > c.W-2 {
		w = c.W - 2
	}
	if h > c.H-2 {
		h = c.H - 2
	}
	if w < 10 {
		w = 10
	}
	if h < 5 {
		h = 5
	}
	x := (c.W - w) / 2
	y := (c.H - h) / 2
	outer = tui.Rect{X: x, Y: y, W: w, H: h}
	c.Fill(outer, ' ', sModal)
	c.Box(outer, tui.BorderRounded, sModalBdr)
	if title != "" {
		t := " " + title + " "
		c.Text(x+2, y, t, sModalTitle, w-4)
	}
	inner = tui.Rect{X: x + 2, Y: y + 1, W: w - 4, H: h - 2}
	return outer, inner
}
