package vt

import "testing"

// FuzzWrite checks that arbitrary output from a (possibly malicious) remote
// host never panics the emulator and keeps the cursor inside the screen.
func FuzzWrite(f *testing.F) {
	for _, s := range []string{
		"hello\r\nworld", "\x1b[2J\x1b[H", "\x1b[?1049h\x1b[10;5r\x1b[5L", "\x1b[38;2;1;2;3m漢字\x1b[0m",
		"\x1b]0;title\x07", "\x1bP+q544e\x1b\\", "\x1b[99999;99999H\x1b[99999@", "e\xcc\x81\xff",
		"\x1b(0lqqk\x1b(B", "\x1b[?1000;1006h\x1b[6n", "\t\t\b\b\x1bM\x1bD\x1bE", "\x1b[3;1r\x1b[?6h\x1b[20B",
	} {
		f.Add([]byte(s), uint8(10), uint8(20))
	}
	f.Fuzz(func(t *testing.T, data []byte, rows, cols uint8) {
		term := New(int(rows%50)+1, int(cols%120)+1, 50, func([]byte) {})
		half := len(data) / 2
		term.Write(data[:half])
		term.Resize(int(cols%40)+1, int(rows%90)+1)
		term.Write(data[half:])
		term.ScrollView(5)
		x, y, _ := term.Cursor()
		r, c := term.Size()
		if x < 0 || y < 0 || x >= c || y >= r {
			t.Fatalf("cursor %d,%d outside %dx%d", x, y, c, r)
		}
		_ = term.ScreenText()
		_ = term.Text(term.AbsLine(0), 0, term.AbsLine(r-1), c-1)
	})
}
