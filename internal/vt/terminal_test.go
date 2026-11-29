package vt

import (
	"strings"
	"testing"

	"github.com/ssh-manager/ssh-manager/internal/cell"
)

func newTerm(rows, cols int) (*Terminal, *[]byte) {
	var out []byte
	t := New(rows, cols, 100, func(b []byte) { out = append(out, b...) })
	return t, &out
}

func TestPrintAndWrap(t *testing.T) {
	term, _ := newTerm(3, 5)
	term.Write([]byte("hello world"))
	got := term.ScreenText()
	want := "hello\n worl\nd"
	if got != want {
		t.Fatalf("got %q want %q", got, want)
	}
}

func TestCursorMovementAndErase(t *testing.T) {
	term, _ := newTerm(3, 10)
	term.Write([]byte("abcdefghij\r\n0123456789"))
	term.Write([]byte("\x1b[1;3H\x1b[K"))
	if got := term.ScreenText(); got != "ab\n0123456789" {
		t.Fatalf("got %q", got)
	}
	term.Write([]byte("\x1b[2J\x1b[2;2HX"))
	if got := term.ScreenText(); got != "\n X" {
		t.Fatalf("got %q", got)
	}
}

func TestScrollbackAndScrollRegion(t *testing.T) {
	term, _ := newTerm(3, 10)
	for i := 0; i < 5; i++ {
		term.Write([]byte("line" + string(rune('0'+i)) + "\r\n"))
	}
	if got := term.ScreenText(); got != "line3\nline4" {
		t.Fatalf("got %q", got)
	}
	if term.ScrollbackLen() != 3 {
		t.Fatalf("scrollback %d", term.ScrollbackLen())
	}
	term.ScrollView(2)
	if got := term.ScreenText(); got != "line1\nline2\nline3" {
		t.Fatalf("scrolled view %q", got)
	}
	term.ResetView()
	// Scroll region: lines 1-2 only.
	term.Write([]byte("\x1b[2J\x1b[HA\r\nB\r\nC\x1b[2;3r\x1b[3;1H\nD"))
	if got := term.ScreenText(); got != "A\nC\nD" {
		t.Fatalf("region scroll %q", got)
	}
}

func TestAltScreen(t *testing.T) {
	term, _ := newTerm(3, 10)
	term.Write([]byte("primary"))
	term.Write([]byte("\x1b[?1049h\x1b[Halt"))
	if got := term.ScreenText(); got != "alt" {
		t.Fatalf("alt %q", got)
	}
	term.Write([]byte("\x1b[?1049l"))
	if got := term.ScreenText(); got != "primary" {
		t.Fatalf("restored %q", got)
	}
	x, y, _ := term.Cursor()
	if x != 7 || y != 0 {
		t.Fatalf("cursor %d,%d", x, y)
	}
}

func TestSGRColors(t *testing.T) {
	term, _ := newTerm(2, 10)
	term.Write([]byte("\x1b[1;31mA\x1b[38;5;200mB\x1b[38;2;1;2;3;48:2::4:5:6mC\x1b[0mD"))
	a := term.CellAt(0, 0)
	if a.Style.Fg != cell.Indexed(1) || a.Style.Attr&cell.Bold == 0 {
		t.Fatalf("A style %+v", a.Style)
	}
	if b := term.CellAt(1, 0); b.Style.Fg != cell.Indexed(200) {
		t.Fatalf("B style %+v", b.Style)
	}
	c := term.CellAt(2, 0)
	if c.Style.Fg != cell.RGB(1, 2, 3) || c.Style.Bg != cell.RGB(4, 5, 6) {
		t.Fatalf("C style %+v", c.Style)
	}
	if d := term.CellAt(3, 0); d.Style != (cell.Style{}) {
		t.Fatalf("D style %+v", d.Style)
	}
}

func TestUTF8AndWide(t *testing.T) {
	term, _ := newTerm(2, 6)
	data := []byte("zażółć")
	// Feed byte by byte to exercise split UTF-8 sequences.
	for _, b := range data {
		term.Write([]byte{b})
	}
	if got := term.ScreenText(); got != "zażółć" {
		t.Fatalf("got %q", got)
	}
	term.Write([]byte("\x1b[2J\x1b[H漢字x"))
	if c := term.CellAt(0, 0); c.Rune != '漢' || c.Width != 2 {
		t.Fatalf("wide %+v", c)
	}
	if c := term.CellAt(1, 0); c.Width != 0 {
		t.Fatalf("continuation %+v", c)
	}
	if c := term.CellAt(4, 0); c.Rune != 'x' {
		t.Fatalf("x %+v", c)
	}
	// Combining acute accent.
	term.Write([]byte("\x1b[2;1He\xcc\x81"))
	if c := term.CellAt(0, 1); c.String() != "é" {
		t.Fatalf("combining %q", c.String())
	}
}

func TestDECGraphics(t *testing.T) {
	term, _ := newTerm(1, 5)
	term.Write([]byte("\x1b(0lqk\x1b(Bq"))
	if got := term.ScreenText(); got != "┌─┐q" {
		t.Fatalf("got %q", got)
	}
}

func TestReplies(t *testing.T) {
	term, out := newTerm(5, 10)
	term.Write([]byte("\x1b[3;4H\x1b[6n\x1b[c\x1b[18t"))
	want := "\x1b[3;4R\x1b[?62;22c\x1b[8;5;10t"
	if string(*out) != want {
		t.Fatalf("got %q want %q", *out, want)
	}
}

func TestModesAndMouseEncoding(t *testing.T) {
	term, _ := newTerm(5, 10)
	term.Write([]byte("\x1b[?1h\x1b[?1002h\x1b[?1006h\x1b[?2004h"))
	m := term.InputModes()
	if !m.CursorKeysApp || m.Mouse != MouseButton || m.MouseEnc != MouseEncSGR || !m.BracketedPaste {
		t.Fatalf("modes %+v", m)
	}
	if got := string(EncodeCursorKey(m, KeyUp, 1)); got != "\x1bOA" {
		t.Fatalf("cursor key %q", got)
	}
	if got := string(EncodeMouse(m, MouseReport{Button: 0, Action: MousePress, X: 2, Y: 3})); got != "\x1b[<0;3;4M" {
		t.Fatalf("mouse %q", got)
	}
	if got := string(EncodeMouse(m, MouseReport{Button: 0, Action: MouseRelease, X: 2, Y: 3})); got != "\x1b[<0;3;4m" {
		t.Fatalf("mouse release %q", got)
	}
	if got := EncodeMouse(m, MouseReport{Button: 3, Action: MouseMotion}); got != nil {
		t.Fatalf("motion without button should not be reported in 1002: %q", got)
	}
	if got := string(EncodePaste(m, []byte("a\nb\x1b[201~c"))); got != "\x1b[200~a\rb[201~c\x1b[201~" {
		t.Fatalf("paste %q", got)
	}
	term.Write([]byte("\x1b[?1002l\x1b[?1006l"))
	m = term.InputModes()
	if m.Mouse != MouseNone || EncodeMouse(m, MouseReport{}) != nil {
		t.Fatalf("mouse should be off")
	}
}

func TestResizeKeepsContent(t *testing.T) {
	term, _ := newTerm(4, 10)
	term.Write([]byte("a\r\nb\r\nc\r\nd"))
	term.Resize(2, 5)
	if got := term.ScreenText(); got != "c\nd" {
		t.Fatalf("shrink %q", got)
	}
	term.Resize(4, 10)
	if got := term.ScreenText(); got != "a\nb\nc\nd" {
		t.Fatalf("grow %q", got)
	}
	x, y, _ := term.Cursor()
	if x != 1 || y != 3 {
		t.Fatalf("cursor %d,%d", x, y)
	}
}

func TestTextSelectionJoinsWrappedLines(t *testing.T) {
	term, _ := newTerm(3, 5)
	term.Write([]byte("abcdefg\r\nxy"))
	a0 := term.AbsLine(0)
	got := term.Text(a0, 0, a0+2, 4)
	if got != "abcdefg\nxy" {
		t.Fatalf("got %q", got)
	}
}

func TestInsertDeleteLinesAndChars(t *testing.T) {
	term, _ := newTerm(3, 6)
	term.Write([]byte("abcdef\r\n123456\r\nXYZ"))
	term.Write([]byte("\x1b[1;2H\x1b[2P"))
	term.Write([]byte("\x1b[2;1H\x1b[L"))
	if got := term.ScreenText(); got != "adef\n\n123456" {
		t.Fatalf("got %q", got)
	}
	term.Write([]byte("\x1b[1;1H\x1b[2@"))
	if got := strings.Split(term.ScreenText(), "\n")[0]; got != "  adef" {
		t.Fatalf("ich %q", got)
	}
}

func TestOSCTitleAndGarbageResilience(t *testing.T) {
	term, _ := newTerm(2, 10)
	term.Write([]byte("\x1b]0;my title\x07ok"))
	term.Lock()
	title := term.Title()
	term.Unlock()
	if title != "my title" {
		t.Fatalf("title %q", title)
	}
	// Random garbage must not panic.
	junk := []byte("\x1b[99999999999;-1;;;Hx\x1b[?h\x1bP1;2|garbage\x1b\\\x1b]\x1b[999X\xff\xfe\x1b[0;38;2m\x1b[38;5m")
	term.Write(junk)
	for i := 0; i < 256; i++ {
		term.Write([]byte{0x1b, byte(i), '[', byte(i), byte(255 - i)})
	}
}
