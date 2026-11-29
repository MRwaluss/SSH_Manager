package vt

import (
	"unicode/utf8"
)

type pstate int

const (
	stGround pstate = iota
	stEsc
	stCSI
	stOSC
	stOSCEsc
	stString // DCS, SOS, PM, APC: ignored until ST
	stStringEsc
)

const maxOSC = 4096

type parser struct {
	state   pstate
	inter   []byte // intermediate bytes
	params  []byte // raw CSI parameter bytes
	osc     []byte
	utf8buf [4]byte
	utf8n   int
}

func (t *Terminal) parse(data []byte) {
	p := &t.p
	for i := 0; i < len(data); i++ {
		b := data[i]
		switch p.state {
		case stGround:
			if b >= 0x20 && b < 0x7f {
				p.utf8n = 0
				t.put(rune(b))
				continue
			}
			if b >= 0x80 {
				// UTF-8 continuation of a multi-byte sequence.
				if p.utf8n > 0 || b >= 0xc0 {
					if b >= 0xc0 && p.utf8n > 0 {
						// New lead byte while a sequence was pending: flush invalid.
						t.put(utf8.RuneError)
						p.utf8n = 0
					}
					p.utf8buf[p.utf8n] = b
					p.utf8n++
					if utf8.FullRune(p.utf8buf[:p.utf8n]) {
						r, _ := utf8.DecodeRune(p.utf8buf[:p.utf8n])
						p.utf8n = 0
						t.put(r)
					} else if p.utf8n == 4 {
						p.utf8n = 0
						t.put(utf8.RuneError)
					}
					continue
				}
				// Stray continuation byte.
				t.put(utf8.RuneError)
				continue
			}
			if p.utf8n > 0 {
				p.utf8n = 0
				t.put(utf8.RuneError)
			}
			if b == 0x1b {
				p.state = stEsc
				p.inter = p.inter[:0]
				continue
			}
			t.execute(b)
		case stEsc:
			switch {
			case b == 0x18 || b == 0x1a:
				p.state = stGround
			case b == 0x1b:
				p.inter = p.inter[:0]
			case b < 0x20:
				t.execute(b)
			case b >= 0x20 && b <= 0x2f:
				p.inter = append(p.inter, b)
			case b == '[' && len(p.inter) == 0:
				p.state = stCSI
				p.params = p.params[:0]
			case b == ']' && len(p.inter) == 0:
				p.state = stOSC
				p.osc = p.osc[:0]
			case (b == 'P' || b == 'X' || b == '^' || b == '_') && len(p.inter) == 0:
				p.state = stString
			default:
				p.state = stGround
				t.escDispatch(p.inter, b)
			}
		case stCSI:
			switch {
			case b == 0x18 || b == 0x1a:
				p.state = stGround
			case b == 0x1b:
				p.state = stEsc
				p.inter = p.inter[:0]
			case b < 0x20:
				t.execute(b)
			case b >= 0x20 && b <= 0x2f:
				p.inter = append(p.inter, b)
			case b >= 0x30 && b <= 0x3f:
				if len(p.params) < 256 {
					p.params = append(p.params, b)
				}
			case b >= 0x40 && b <= 0x7e:
				p.state = stGround
				t.csiDispatch(p.params, p.inter, b)
				p.inter = p.inter[:0]
			default:
				// 0x7f and others are ignored.
			}
		case stOSC:
			switch b {
			case 0x07:
				p.state = stGround
				t.oscDispatch(p.osc)
			case 0x1b:
				p.state = stOSCEsc
			case 0x18, 0x1a:
				p.state = stGround
			default:
				if len(p.osc) < maxOSC {
					p.osc = append(p.osc, b)
				}
			}
		case stOSCEsc:
			if b == '\\' {
				p.state = stGround
				t.oscDispatch(p.osc)
			} else {
				// Not ST: abort OSC and treat as a new escape sequence.
				p.state = stEsc
				p.inter = p.inter[:0]
				i--
			}
		case stString:
			switch b {
			case 0x1b:
				p.state = stStringEsc
			case 0x18, 0x1a, 0x07:
				p.state = stGround
			}
		case stStringEsc:
			if b == '\\' {
				p.state = stGround
			} else {
				p.state = stString
			}
		}
	}
}

// csiParams parses raw parameter bytes into groups of colon separated
// sub-parameters. A missing value is reported as -1.
type csiParams struct {
	private byte
	groups  [][]int
}

func parseParams(raw []byte) csiParams {
	var cp csiParams
	if len(raw) > 0 && (raw[0] == '?' || raw[0] == '>' || raw[0] == '<' || raw[0] == '=') {
		cp.private = raw[0]
		raw = raw[1:]
	}
	if len(raw) == 0 {
		return cp
	}
	group := []int{-1}
	for _, b := range raw {
		switch {
		case b >= '0' && b <= '9':
			v := group[len(group)-1]
			if v < 0 {
				v = 0
			}
			if v < 100000 {
				v = v*10 + int(b-'0')
			}
			group[len(group)-1] = v
		case b == ':':
			group = append(group, -1)
		case b == ';':
			cp.groups = append(cp.groups, group)
			group = []int{-1}
		}
		if len(cp.groups) > 64 {
			break
		}
	}
	cp.groups = append(cp.groups, group)
	return cp
}

// get returns parameter i, or def when it is missing or zero.
func (c csiParams) get(i, def int) int {
	if i >= len(c.groups) {
		return def
	}
	v := c.groups[i][0]
	if v <= 0 {
		return def
	}
	return v
}

// raw returns parameter i, or def when it is missing (zero is kept).
func (c csiParams) raw(i, def int) int {
	if i >= len(c.groups) {
		return def
	}
	v := c.groups[i][0]
	if v < 0 {
		return def
	}
	return v
}

func (c csiParams) n() int { return len(c.groups) }
