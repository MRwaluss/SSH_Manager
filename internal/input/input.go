// Package input is the keyboard and mouse event handler: it decodes the
// byte stream from the host terminal (keys, xterm escape sequences, SGR
// mouse reports, bracketed paste) into events, keeping the raw bytes of
// every key so that keys can be forwarded to remote sessions unmodified.
package input

import (
	"strconv"
	"strings"
	"unicode/utf8"
)

// KeyCode identifies a non-character key.
type KeyCode int

// Key codes.
const (
	KeyRune KeyCode = iota
	KeyEnter
	KeyTab
	KeyBackspace
	KeyEsc
	KeyUp
	KeyDown
	KeyLeft
	KeyRight
	KeyHome
	KeyEnd
	KeyPgUp
	KeyPgDown
	KeyInsert
	KeyDelete
	KeyF1
	KeyF2
	KeyF3
	KeyF4
	KeyF5
	KeyF6
	KeyF7
	KeyF8
	KeyF9
	KeyF10
	KeyF11
	KeyF12
	KeyUnknown
)

var keyNames = map[KeyCode]string{
	KeyEnter: "enter", KeyTab: "tab", KeyBackspace: "backspace", KeyEsc: "esc",
	KeyUp: "up", KeyDown: "down", KeyLeft: "left", KeyRight: "right",
	KeyHome: "home", KeyEnd: "end", KeyPgUp: "pgup", KeyPgDown: "pgdown",
	KeyInsert: "insert", KeyDelete: "delete",
	KeyF1: "f1", KeyF2: "f2", KeyF3: "f3", KeyF4: "f4", KeyF5: "f5", KeyF6: "f6",
	KeyF7: "f7", KeyF8: "f8", KeyF9: "f9", KeyF10: "f10", KeyF11: "f11", KeyF12: "f12",
	KeyUnknown: "unknown",
}

// Mod is a set of key modifiers.
type Mod uint8

// Modifiers.
const (
	ModShift Mod = 1 << iota
	ModAlt
	ModCtrl
)

// Event is a decoded input event: KeyEvent, MouseEvent or PasteEvent.
type Event interface{}

// KeyEvent is a key press.
type KeyEvent struct {
	Code KeyCode
	Rune rune // for KeyRune
	Mod  Mod
	Raw  []byte // exact bytes received
}

// MouseButton identifies a mouse button.
type MouseButton int

// Mouse buttons.
const (
	ButtonLeft MouseButton = iota
	ButtonMiddle
	ButtonRight
	ButtonNone
	WheelUp
	WheelDown
)

// MouseAction is press, release or motion.
type MouseAction int

// Mouse actions.
const (
	MousePress MouseAction = iota
	MouseRelease
	MouseMotion
)

// MouseEvent is a mouse report in 0-based screen coordinates.
type MouseEvent struct {
	X, Y   int
	Button MouseButton
	Action MouseAction
	Mod    Mod
}

// PasteEvent carries bracketed-paste text.
type PasteEvent struct {
	Text []byte
}

// FocusEvent reports terminal focus changes.
type FocusEvent struct{ Focused bool }

// String returns the canonical key name used in key bindings, e.g.
// "ctrl+space", "shift+tab", "alt+x", "f5", "N".
func (k KeyEvent) String() string {
	var sb strings.Builder
	mod := k.Mod
	if k.Code == KeyRune {
		r := k.Rune
		if r == ' ' {
			writeMods(&sb, mod)
			sb.WriteString("space")
			return sb.String()
		}
		// Shift is implied by the character itself.
		writeMods(&sb, mod&^ModShift)
		sb.WriteRune(r)
		return sb.String()
	}
	writeMods(&sb, mod)
	sb.WriteString(keyNames[k.Code])
	return sb.String()
}

func writeMods(sb *strings.Builder, m Mod) {
	if m&ModCtrl != 0 {
		sb.WriteString("ctrl+")
	}
	if m&ModAlt != 0 {
		sb.WriteString("alt+")
	}
	if m&ModShift != 0 {
		sb.WriteString("shift+")
	}
}

// NormalizeKeySpec converts a user supplied key binding (e.g. "Ctrl+Space",
// "C-a", "Shift+Tab", "?") into the canonical form produced by
// KeyEvent.String. It returns "" for an invalid spec.
func NormalizeKeySpec(spec string) string {
	spec = strings.TrimSpace(spec)
	if spec == "" {
		return ""
	}
	if utf8.RuneCountInString(spec) == 1 {
		return spec
	}
	parts := strings.Split(spec, "+")
	if strings.HasSuffix(spec, "++") { // e.g. "ctrl++"
		parts = append(strings.Split(strings.TrimSuffix(spec, "++"), "+"), "+")
	}
	if len(parts) == 1 && strings.Contains(spec, "-") && len(spec) > 2 {
		parts = strings.Split(spec, "-")
	}
	var mod Mod
	name := parts[len(parts)-1]
	for _, p := range parts[:len(parts)-1] {
		switch strings.ToLower(p) {
		case "ctrl", "control", "c":
			mod |= ModCtrl
		case "alt", "meta", "m", "a":
			mod |= ModAlt
		case "shift", "s":
			mod |= ModShift
		default:
			return ""
		}
	}
	lname := strings.ToLower(name)
	aliases := map[string]string{
		"return": "enter", "escape": "esc", "pageup": "pgup", "pagedown": "pgdown",
		"pgdn": "pgdown", "del": "delete", "ins": "insert", "bs": "backspace",
		" ": "space",
	}
	if a, ok := aliases[lname]; ok {
		lname = a
	}
	isNamed := lname == "space"
	for _, n := range keyNames {
		if n == lname {
			isNamed = true
		}
	}
	var sb strings.Builder
	if isNamed {
		writeMods(&sb, mod)
		sb.WriteString(lname)
		return sb.String()
	}
	if utf8.RuneCountInString(name) != 1 {
		return ""
	}
	r, _ := utf8.DecodeRuneInString(name)
	if mod&ModCtrl != 0 {
		// Control combinations are case-insensitive on terminals.
		r = []rune(strings.ToLower(string(r)))[0]
	}
	if mod&ModShift != 0 && mod&ModCtrl == 0 {
		r = []rune(strings.ToUpper(string(r)))[0]
	}
	writeMods(&sb, mod&^ModShift)
	sb.WriteRune(r)
	return sb.String()
}

const maxPaste = 16 << 20

// Parse decodes as many complete events as possible from buf and returns
// them together with the number of bytes consumed. When final is false, an
// incomplete trailing escape sequence is left unconsumed so more data can be
// appended; when final is true a lone ESC is reported as the Escape key.
func Parse(buf []byte, final bool) ([]Event, int) {
	var evs []Event
	i := 0
	for i < len(buf) {
		ev, n := parseOne(buf[i:], final)
		if n == 0 {
			break
		}
		if ev != nil {
			evs = append(evs, ev)
		}
		i += n
	}
	return evs, i
}

func parseOne(b []byte, final bool) (Event, int) {
	c := b[0]
	switch {
	case c == 0x1b:
		if len(b) == 1 {
			if final {
				return KeyEvent{Code: KeyEsc, Raw: clone(b[:1])}, 1
			}
			return nil, 0
		}
		switch b[1] {
		case '[':
			return parseCSI(b, final)
		case 'O':
			if len(b) < 3 {
				if final {
					return KeyEvent{Code: KeyRune, Rune: 'O', Mod: ModAlt, Raw: clone(b[:2])}, 2
				}
				return nil, 0
			}
			code := KeyUnknown
			switch b[2] {
			case 'A':
				code = KeyUp
			case 'B':
				code = KeyDown
			case 'C':
				code = KeyRight
			case 'D':
				code = KeyLeft
			case 'H':
				code = KeyHome
			case 'F':
				code = KeyEnd
			case 'P':
				code = KeyF1
			case 'Q':
				code = KeyF2
			case 'R':
				code = KeyF3
			case 'S':
				code = KeyF4
			case 'M':
				code = KeyEnter
			}
			return KeyEvent{Code: code, Raw: clone(b[:3])}, 3
		case 0x1b:
			// ESC ESC: report the first as Escape.
			return KeyEvent{Code: KeyEsc, Raw: clone(b[:1])}, 1
		}
		// Alt + key.
		ev, n := parseOne(b[1:], final)
		if n == 0 {
			return nil, 0
		}
		if k, ok := ev.(KeyEvent); ok {
			k.Mod |= ModAlt
			k.Raw = clone(b[:1+n])
			return k, 1 + n
		}
		return ev, 1 + n
	case c == 0x00:
		return KeyEvent{Code: KeyRune, Rune: ' ', Mod: ModCtrl, Raw: clone(b[:1])}, 1
	case c == 0x0d || c == 0x0a:
		return KeyEvent{Code: KeyEnter, Raw: clone(b[:1])}, 1
	case c == 0x09:
		return KeyEvent{Code: KeyTab, Raw: clone(b[:1])}, 1
	case c == 0x7f || c == 0x08:
		if c == 0x08 {
			return KeyEvent{Code: KeyRune, Rune: 'h', Mod: ModCtrl, Raw: clone(b[:1])}, 1
		}
		return KeyEvent{Code: KeyBackspace, Raw: clone(b[:1])}, 1
	case c < 0x1b:
		return KeyEvent{Code: KeyRune, Rune: rune('a' + c - 1), Mod: ModCtrl, Raw: clone(b[:1])}, 1
	case c < 0x20:
		return KeyEvent{Code: KeyRune, Rune: rune(c + 0x40), Mod: ModCtrl, Raw: clone(b[:1])}, 1
	}
	if !utf8.FullRune(b) {
		if final {
			return KeyEvent{Code: KeyRune, Rune: utf8.RuneError, Raw: clone(b)}, len(b)
		}
		return nil, 0
	}
	r, n := utf8.DecodeRune(b)
	return KeyEvent{Code: KeyRune, Rune: r, Raw: clone(b[:n])}, n
}

func clone(b []byte) []byte { return append([]byte(nil), b...) }

func modFromParam(p int) Mod {
	if p <= 1 {
		return 0
	}
	p--
	var m Mod
	if p&1 != 0 {
		m |= ModShift
	}
	if p&2 != 0 {
		m |= ModAlt
	}
	if p&4 != 0 {
		m |= ModCtrl
	}
	return m
}

func parseCSI(b []byte, final bool) (Event, int) {
	// X10 mouse: ESC [ M cb cx cy
	if len(b) >= 3 && b[2] == 'M' {
		if len(b) < 6 {
			if final {
				return KeyEvent{Code: KeyUnknown, Raw: clone(b)}, len(b)
			}
			return nil, 0
		}
		return decodeMouse(int(b[3])-32, int(b[4])-33, int(b[5])-33, false, false), 6
	}
	// Find the final byte.
	j := 2
	for j < len(b) && b[j] >= 0x20 && b[j] <= 0x3f {
		j++
	}
	if j >= len(b) {
		if final || len(b) > 64 {
			return KeyEvent{Code: KeyUnknown, Raw: clone(b)}, len(b)
		}
		return nil, 0
	}
	fin := b[j]
	params := string(b[2:j])
	n := j + 1
	raw := clone(b[:n])

	if strings.HasPrefix(params, "<") && (fin == 'M' || fin == 'm') {
		f := strings.Split(params[1:], ";")
		if len(f) != 3 {
			return nil, n
		}
		cb, _ := strconv.Atoi(f[0])
		x, _ := strconv.Atoi(f[1])
		y, _ := strconv.Atoi(f[2])
		return decodeMouse(cb, x-1, y-1, true, fin == 'm'), n
	}
	ps := strings.Split(params, ";")
	p := func(i int) int {
		if i >= len(ps) {
			return 0
		}
		v, _ := strconv.Atoi(ps[i])
		return v
	}
	switch fin {
	case 'A', 'B', 'C', 'D', 'H', 'F', 'P', 'Q', 'R', 'S':
		code := map[byte]KeyCode{'A': KeyUp, 'B': KeyDown, 'C': KeyRight, 'D': KeyLeft, 'H': KeyHome, 'F': KeyEnd,
			'P': KeyF1, 'Q': KeyF2, 'R': KeyF3, 'S': KeyF4}[fin]
		return KeyEvent{Code: code, Mod: modFromParam(p(1)), Raw: raw}, n
	case 'Z':
		return KeyEvent{Code: KeyTab, Mod: ModShift, Raw: raw}, n
	case 'I':
		return FocusEvent{Focused: true}, n
	case 'O':
		return FocusEvent{Focused: false}, n
	case '~':
		num := p(0)
		if num == 200 {
			// Bracketed paste: collect until ESC [ 201 ~
			end := indexOf(b[n:], []byte("\x1b[201~"))
			if end < 0 {
				if len(b) > maxPaste {
					return PasteEvent{Text: clone(b[n:])}, len(b)
				}
				return nil, 0
			}
			return PasteEvent{Text: clone(b[n : n+end])}, n + end + 6
		}
		code := KeyUnknown
		switch num {
		case 1, 7:
			code = KeyHome
		case 2:
			code = KeyInsert
		case 3:
			code = KeyDelete
		case 4, 8:
			code = KeyEnd
		case 5:
			code = KeyPgUp
		case 6:
			code = KeyPgDown
		case 11, 12, 13, 14, 15:
			code = KeyF1 + KeyCode(num-11)
		case 17, 18, 19, 20, 21:
			code = KeyF6 + KeyCode(num-17)
		case 23, 24:
			code = KeyF11 + KeyCode(num-23)
		}
		return KeyEvent{Code: code, Mod: modFromParam(p(1)), Raw: raw}, n
	}
	return KeyEvent{Code: KeyUnknown, Raw: raw}, n
}

func indexOf(b, sub []byte) int {
	return strings.Index(string(b), string(sub))
}

func decodeMouse(cb, x, y int, sgr, release bool) Event {
	var mod Mod
	if cb&4 != 0 {
		mod |= ModShift
	}
	if cb&8 != 0 {
		mod |= ModAlt
	}
	if cb&16 != 0 {
		mod |= ModCtrl
	}
	motion := cb&32 != 0
	btn := cb & 3
	ev := MouseEvent{X: x, Y: y, Mod: mod}
	if cb&64 != 0 {
		if btn == 0 {
			ev.Button = WheelUp
		} else if btn == 1 {
			ev.Button = WheelDown
		} else {
			return nil
		}
		ev.Action = MousePress
		return ev
	}
	switch btn {
	case 0:
		ev.Button = ButtonLeft
	case 1:
		ev.Button = ButtonMiddle
	case 2:
		ev.Button = ButtonRight
	case 3:
		ev.Button = ButtonNone
	}
	switch {
	case motion:
		ev.Action = MouseMotion
	case release || (!sgr && btn == 3):
		ev.Action = MouseRelease
	default:
		ev.Action = MousePress
	}
	return ev
}
