package vt

import (
	"fmt"
	"unicode/utf8"
)

// MouseAction is the kind of a mouse event sent to the application.
type MouseAction int

// Mouse actions.
const (
	MousePress MouseAction = iota
	MouseRelease
	MouseMotion
)

// MouseReport describes a mouse event in terminal coordinates (0-based).
type MouseReport struct {
	Button int // 0 left, 1 middle, 2 right, 3 none (motion), 64/65 wheel up/down
	Action MouseAction
	X, Y   int
	Shift  bool
	Alt    bool
	Ctrl   bool
}

// EncodeMouse encodes ev according to the given modes. It returns nil when
// the application did not request this kind of event.
func EncodeMouse(m Modes, ev MouseReport) []byte {
	switch m.Mouse {
	case MouseNone:
		return nil
	case MouseX10:
		if ev.Action != MousePress {
			return nil
		}
	case MouseNormal:
		if ev.Action == MouseMotion {
			return nil
		}
	case MouseButton:
		if ev.Action == MouseMotion && ev.Button == 3 {
			return nil
		}
	}
	isWheel := ev.Button >= 64
	if isWheel && ev.Action == MouseRelease {
		return nil
	}
	cb := ev.Button
	if m.Mouse != MouseX10 {
		if ev.Shift {
			cb |= 4
		}
		if ev.Alt {
			cb |= 8
		}
		if ev.Ctrl {
			cb |= 16
		}
	}
	if ev.Action == MouseMotion {
		cb |= 32
	}
	x, y := ev.X+1, ev.Y+1
	switch m.MouseEnc {
	case MouseEncSGR:
		final := 'M'
		if ev.Action == MouseRelease {
			final = 'm'
		}
		return []byte(fmt.Sprintf("\x1b[<%d;%d;%d%c", cb, x, y, final))
	case MouseEncURXVT:
		if ev.Action == MouseRelease {
			cb = 3 | (cb &^ 3)
		}
		return []byte(fmt.Sprintf("\x1b[%d;%d;%dM", cb+32, x, y))
	case MouseEncUTF8:
		if ev.Action == MouseRelease {
			cb = 3 | (cb &^ 3)
		}
		out := []byte("\x1b[M")
		out = utf8.AppendRune(out, rune(cb+32))
		out = utf8.AppendRune(out, rune(x+32))
		out = utf8.AppendRune(out, rune(y+32))
		return out
	default:
		if ev.Action == MouseRelease {
			cb = 3 | (cb &^ 3)
		}
		if x > 223 || y > 223 {
			return nil
		}
		return []byte{0x1b, '[', 'M', byte(cb + 32), byte(x + 32), byte(y + 32)}
	}
}

// Key identifies a special key for EncodeKey.
type Key int

// Special keys whose encoding depends on terminal modes.
const (
	KeyUp Key = iota
	KeyDown
	KeyRight
	KeyLeft
	KeyHome
	KeyEnd
)

// EncodeCursorKey returns the sequence for a cursor key with the given xterm
// modifier parameter (1 = none).
func EncodeCursorKey(m Modes, k Key, mod int) []byte {
	final := map[Key]byte{KeyUp: 'A', KeyDown: 'B', KeyRight: 'C', KeyLeft: 'D', KeyHome: 'H', KeyEnd: 'F'}[k]
	if mod > 1 {
		return []byte(fmt.Sprintf("\x1b[1;%d%c", mod, final))
	}
	if m.CursorKeysApp {
		return []byte{0x1b, 'O', final}
	}
	return []byte{0x1b, '[', final}
}

// EncodePaste wraps pasted text in bracketed paste markers when enabled and
// strips any embedded end marker so pasted text cannot escape the paste.
func EncodePaste(m Modes, text []byte) []byte {
	clean := make([]byte, 0, len(text)+12)
	for i := 0; i < len(text); i++ {
		if text[i] == 0x1b {
			// Drop escape characters from pasted data: they could inject
			// sequences (including a fake end-of-paste marker).
			continue
		}
		if text[i] == '\n' {
			clean = append(clean, '\r')
			if i > 0 && text[i-1] == '\r' {
				clean = clean[:len(clean)-1]
			}
			continue
		}
		clean = append(clean, text[i])
	}
	if !m.BracketedPaste {
		return clean
	}
	out := make([]byte, 0, len(clean)+12)
	out = append(out, "\x1b[200~"...)
	out = append(out, clean...)
	out = append(out, "\x1b[201~"...)
	return out
}
