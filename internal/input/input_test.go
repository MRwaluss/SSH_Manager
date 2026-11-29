package input

import (
	"reflect"
	"testing"
)

func keys(t *testing.T, data string, final bool) []string {
	t.Helper()
	evs, _ := Parse([]byte(data), final)
	var out []string
	for _, e := range evs {
		switch k := e.(type) {
		case KeyEvent:
			out = append(out, k.String())
		case MouseEvent:
			out = append(out, "mouse")
		case PasteEvent:
			out = append(out, "paste:"+string(k.Text))
		}
	}
	return out
}

func TestParseKeys(t *testing.T) {
	cases := map[string][]string{
		"a":                    {"a"},
		"N":                    {"N"},
		"\x00":                 {"ctrl+space"},
		"\x01":                 {"ctrl+a"},
		"\r":                   {"enter"},
		"\t":                   {"tab"},
		"\x1b[Z":               {"shift+tab"},
		"\x1b[A":               {"up"},
		"\x1bOB":               {"down"},
		"\x1b[1;5C":            {"ctrl+right"},
		"\x1b[5~":              {"pgup"},
		"\x1b[3;2~":            {"shift+delete"},
		"\x1b[15~":             {"f5"},
		"\x1bx":                {"alt+x"},
		"ż":                    {"ż"},
		"\x7f":                 {"backspace"},
		"\x1b[200~hi\x1b[201~": {"paste:hi"},
	}
	for in, want := range cases {
		if got := keys(t, in, true); !reflect.DeepEqual(got, want) {
			t.Errorf("%q: got %v want %v", in, got, want)
		}
	}
}

func TestIncompleteSequences(t *testing.T) {
	evs, n := Parse([]byte("ab\x1b["), false)
	if len(evs) != 2 || n != 2 {
		t.Fatalf("got %d events consumed %d", len(evs), n)
	}
	evs, n = Parse([]byte("\x1b"), true)
	if len(evs) != 1 || n != 1 || evs[0].(KeyEvent).Code != KeyEsc {
		t.Fatalf("lone esc: %v %d", evs, n)
	}
	// Partial UTF-8.
	_, n = Parse([]byte{0xc5}, false)
	if n != 0 {
		t.Fatalf("partial utf8 consumed")
	}
	// Paste without end marker waits.
	_, n = Parse([]byte("\x1b[200~abc"), true)
	if n != 0 {
		t.Fatalf("incomplete paste consumed")
	}
}

func TestMouse(t *testing.T) {
	evs, _ := Parse([]byte("\x1b[<0;10;5M\x1b[<0;10;5m\x1b[<64;1;1M\x1b[<34;3;4M"), true)
	want := []MouseEvent{
		{X: 9, Y: 4, Button: ButtonLeft, Action: MousePress},
		{X: 9, Y: 4, Button: ButtonLeft, Action: MouseRelease},
		{X: 0, Y: 0, Button: WheelUp, Action: MousePress},
		{X: 2, Y: 3, Button: ButtonRight, Action: MouseMotion},
	}
	if len(evs) != len(want) {
		t.Fatalf("got %d events", len(evs))
	}
	for i := range want {
		if evs[i].(MouseEvent) != want[i] {
			t.Errorf("%d: got %+v want %+v", i, evs[i], want[i])
		}
	}
}

func TestRawPreserved(t *testing.T) {
	evs, _ := Parse([]byte("\x1b[1;5A"), true)
	if string(evs[0].(KeyEvent).Raw) != "\x1b[1;5A" {
		t.Fatalf("raw %q", evs[0].(KeyEvent).Raw)
	}
}

func TestNormalizeKeySpec(t *testing.T) {
	cases := map[string]string{
		"Ctrl+Space": "ctrl+space",
		"ctrl+a":     "ctrl+a",
		"C-b":        "ctrl+b",
		"Shift+Tab":  "shift+tab",
		"?":          "?",
		"N":          "N",
		"shift+n":    "N",
		"PageUp":     "pgup",
		"F5":         "f5",
		"bogus+x":    "",
	}
	for in, want := range cases {
		if got := NormalizeKeySpec(in); got != want {
			t.Errorf("%q: got %q want %q", in, got, want)
		}
	}
}
