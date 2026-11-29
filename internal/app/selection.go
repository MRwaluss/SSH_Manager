package app

import (
	"encoding/base64"
	"os"
	"os/exec"
	"strings"
	"time"
)

// selection is a mouse text selection inside one terminal, in absolute
// line coordinates so it stays attached to the text while output scrolls.
type selection struct {
	active   bool
	dragging bool
	tabID    string
	aLine    int
	aX       int
	bLine    int
	bX       int
}

func (s selection) ordered() (l1, x1, l2, x2 int) {
	l1, x1, l2, x2 = s.aLine, s.aX, s.bLine, s.bX
	if l1 > l2 || (l1 == l2 && x1 > x2) {
		l1, x1, l2, x2 = l2, x2, l1, x1
	}
	return
}

func (s selection) contains(line, x int) bool {
	l1, x1, l2, x2 := s.ordered()
	if line < l1 || line > l2 {
		return false
	}
	if line == l1 && x < x1 {
		return false
	}
	if line == l2 && x > x2 {
		return false
	}
	return true
}

func (s selection) empty() bool {
	return !s.active || (s.aLine == s.bLine && s.aX == s.bX)
}

// copyToClipboard stores text in the internal clipboard and sends it to the
// host terminal's clipboard (OSC 52), plus wl-copy/xclip when available.
func (a *App) copyToClipboard(text string) {
	if text == "" {
		return
	}
	a.clip = text
	enc := base64.StdEncoding.EncodeToString([]byte(text))
	if len(enc) < 1<<20 {
		a.host.WriteRaw([]byte("\x1b]52;c;" + enc + "\x07"))
	}
	var tools [][]string
	if os.Getenv("WAYLAND_DISPLAY") != "" {
		tools = append(tools, []string{"wl-copy"})
	}
	if os.Getenv("DISPLAY") != "" {
		tools = append(tools, []string{"xclip", "-selection", "clipboard"}, []string{"xsel", "--clipboard", "--input"})
	}
	for _, t := range tools {
		if p, err := exec.LookPath(t[0]); err == nil {
			go func(p string, args []string) {
				cmd := exec.Command(p, args...)
				cmd.Stdin = strings.NewReader(text)
				done := make(chan struct{})
				go func() { cmd.Run(); close(done) }()
				select {
				case <-done:
				case <-time.After(5 * time.Second):
					if cmd.Process != nil {
						cmd.Process.Kill()
					}
				}
			}(p, t[1:])
			break
		}
	}
	n := len([]rune(text))
	a.notify("Copied "+itoa(n)+" characters", msgInfo)
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var b []byte
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	if neg {
		b = append([]byte{'-'}, b...)
	}
	return string(b)
}
