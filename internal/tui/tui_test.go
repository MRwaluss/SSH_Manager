package tui

import (
	"os"
	"strings"
	"testing"

	"github.com/ssh-manager/ssh-manager/internal/cell"
)

func TestCanvasWideChars(t *testing.T) {
	c := NewCanvas(6, 1)
	c.Text(0, 0, "a漢b", cell.Style{}, -1)
	if c.At(1, 0).Rune != '漢' || c.At(1, 0).Width != 2 || c.At(2, 0).Width != 0 || c.At(3, 0).Rune != 'b' {
		t.Fatalf("cells %+v", c.Cells)
	}
	// Overwriting the second half of a wide char blanks the first half.
	c.Put(2, 0, 'x', cell.Style{})
	if c.At(1, 0).Rune != ' ' || c.At(2, 0).Rune != 'x' {
		t.Fatalf("after overwrite %+v", c.Cells[:4])
	}
	// A wide char that does not fit at the edge becomes a blank.
	c.Put(5, 0, '漢', cell.Style{})
	if c.At(5, 0).Width != 1 {
		t.Fatal("wide char at edge")
	}
}

func TestClip(t *testing.T) {
	c := NewCanvas(10, 3)
	c.SetClip(Rect{X: 2, Y: 1, W: 3, H: 1})
	c.Fill(Rect{X: 0, Y: 0, W: 10, H: 3}, '#', cell.Style{})
	n := 0
	for _, cl := range c.Cells {
		if cl.Rune == '#' {
			n++
		}
	}
	if n != 3 {
		t.Fatalf("clip filled %d cells", n)
	}
}

func TestRendererDiff(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	h := &Host{out: w, TrueColor: true, forceFull: true}
	c := NewCanvas(10, 2)
	c.Text(0, 0, "hello", cell.Style{Fg: cell.RGB(1, 2, 3)}, -1)
	h.Render(c, Cursor{})
	c2 := NewCanvas(10, 2)
	copy(c2.Cells, c.Cells)
	c2.Text(0, 1, "x", cell.Style{Fg: cell.Indexed(196)}, -1)
	h.Render(c2, Cursor{X: 1, Y: 1, Visible: true, Shape: 6})
	w.Close()
	buf := make([]byte, 4096)
	n, _ := r.Read(buf)
	out := string(buf[:n])
	first, second, _ := strings.Cut(out, "\x1b[0m\x1b[?25l")
	_ = first
	if !strings.Contains(out, "38;2;1;2;3") || !strings.Contains(out, "hello") {
		t.Fatalf("first frame %q", out)
	}
	// The second frame must only redraw row 2.
	if strings.Count(out, "hello") != 1 {
		t.Fatalf("unchanged text redrawn: %q", second)
	}
	if !strings.Contains(out, "38;5;196") || !strings.Contains(out, "\x1b[2;1H") {
		t.Fatalf("second frame %q", out)
	}
	if !strings.Contains(out, "\x1b[6 q") || !strings.HasSuffix(out, "\x1b[2;2H\x1b[?25h") {
		t.Fatalf("cursor %q", out)
	}
}

func TestRGBTo256(t *testing.T) {
	cases := map[[3]uint8]uint8{{0, 0, 0}: 16, {255, 255, 255}: 231, {255, 0, 0}: 196, {128, 128, 128}: 244}
	for in, want := range cases {
		if got := RGBTo256(in[0], in[1], in[2]); got != want {
			t.Errorf("%v: got %d want %d", in, got, want)
		}
	}
}
