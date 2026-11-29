package config

import (
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"
)

// This file implements the small YAML subset used by the configuration
// files: block mappings, block sequences (including sequences of mappings),
// flow-free scalars, single and double quoted strings and comments.

// Map is an ordered YAML mapping.
type Map struct {
	Keys   []string
	Values map[string]any
}

func newMap() *Map { return &Map{Values: map[string]any{}} }

// Get returns the value stored under key.
func (m *Map) Get(key string) (any, bool) {
	if m == nil {
		return nil, false
	}
	v, ok := m.Values[key]
	return v, ok
}

// String returns a scalar value or def.
func (m *Map) String(key, def string) string {
	v, ok := m.Get(key)
	if !ok {
		return def
	}
	if s, ok := v.(string); ok {
		return s
	}
	return def
}

// Int returns an integer value or def.
func (m *Map) Int(key string, def int) int {
	s := m.String(key, "")
	if s == "" {
		return def
	}
	n, err := strconv.Atoi(s)
	if err != nil {
		return def
	}
	return n
}

// Bool returns a boolean value or def.
func (m *Map) Bool(key string, def bool) bool {
	switch strings.ToLower(m.String(key, "")) {
	case "true", "yes", "on":
		return true
	case "false", "no", "off":
		return false
	}
	return def
}

// Sub returns a nested mapping (nil if absent).
func (m *Map) Sub(key string) *Map {
	v, _ := m.Get(key)
	sm, _ := v.(*Map)
	return sm
}

// List returns a nested sequence (nil if absent).
func (m *Map) List(key string) []any {
	v, _ := m.Get(key)
	l, _ := v.([]any)
	return l
}

type yline struct {
	indent int
	text   string
	num    int
}

// ParseYAML parses a document whose root is a mapping.
func ParseYAML(data []byte) (*Map, error) {
	if !utf8.Valid(data) {
		return nil, fmt.Errorf("yaml: invalid UTF-8")
	}
	var lines []yline
	for i, raw := range strings.Split(string(data), "\n") {
		raw = strings.TrimRight(raw, "\r")
		if strings.Contains(raw, "\t") && strings.TrimLeft(raw, " ") != strings.TrimLeft(raw, " \t") {
			return nil, fmt.Errorf("yaml line %d: tabs are not allowed for indentation", i+1)
		}
		text := stripComment(raw)
		if strings.TrimSpace(text) == "" || strings.TrimSpace(text) == "---" {
			continue
		}
		ind := len(text) - len(strings.TrimLeft(text, " "))
		lines = append(lines, yline{indent: ind, text: strings.TrimRight(text[ind:], " "), num: i + 1})
	}
	p := &yparser{lines: lines}
	if len(lines) == 0 {
		return newMap(), nil
	}
	v, err := p.parseBlock(lines[0].indent)
	if err != nil {
		return nil, err
	}
	if p.pos < len(p.lines) {
		return nil, fmt.Errorf("yaml line %d: unexpected indentation", p.lines[p.pos].num)
	}
	m, ok := v.(*Map)
	if !ok {
		return nil, fmt.Errorf("yaml: root must be a mapping")
	}
	return m, nil
}

func stripComment(s string) string {
	inS, inD := false, false
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '\\' && inD:
			i++
		case c == '"' && !inS:
			inD = !inD
		case c == '\'' && !inD:
			inS = !inS
		case c == '#' && !inS && !inD && (i == 0 || s[i-1] == ' '):
			return s[:i]
		}
	}
	return s
}

type yparser struct {
	lines []yline
	pos   int
}

func (p *yparser) parseBlock(indent int) (any, error) {
	if p.pos >= len(p.lines) {
		return nil, nil
	}
	l := p.lines[p.pos]
	if l.text == "-" || strings.HasPrefix(l.text, "- ") {
		return p.parseSeq(indent)
	}
	return p.parseMap(indent)
}

func (p *yparser) parseSeq(indent int) ([]any, error) {
	var out []any
	for p.pos < len(p.lines) {
		l := p.lines[p.pos]
		if l.indent < indent {
			break
		}
		if l.indent > indent {
			return nil, fmt.Errorf("yaml line %d: unexpected indentation", l.num)
		}
		if !(l.text == "-" || strings.HasPrefix(l.text, "- ")) {
			break
		}
		rest := strings.TrimSpace(strings.TrimPrefix(l.text, "-"))
		if rest == "" {
			p.pos++
			if p.pos < len(p.lines) && p.lines[p.pos].indent > indent {
				v, err := p.parseBlock(p.lines[p.pos].indent)
				if err != nil {
					return nil, err
				}
				out = append(out, v)
			} else {
				out = append(out, "")
			}
			continue
		}
		if k, _, isKV := splitKey(rest); isKV && k != "" {
			// "- key: value" starts a mapping indented at indent+2.
			childIndent := indent + (len(l.text) - len(strings.TrimLeft(strings.TrimPrefix(l.text, "-"), " ")))
			p.lines[p.pos] = yline{indent: childIndent, text: rest, num: l.num}
			m, err := p.parseMap(childIndent)
			if err != nil {
				return nil, err
			}
			out = append(out, m)
			continue
		}
		s, err := parseScalar(rest)
		if err != nil {
			return nil, fmt.Errorf("yaml line %d: %v", l.num, err)
		}
		out = append(out, s)
		p.pos++
	}
	return out, nil
}

func (p *yparser) parseMap(indent int) (*Map, error) {
	m := newMap()
	for p.pos < len(p.lines) {
		l := p.lines[p.pos]
		if l.indent < indent {
			break
		}
		if l.indent > indent {
			return nil, fmt.Errorf("yaml line %d: unexpected indentation", l.num)
		}
		if strings.HasPrefix(l.text, "- ") || l.text == "-" {
			break
		}
		k, v, ok := splitKey(l.text)
		if !ok {
			return nil, fmt.Errorf("yaml line %d: expected 'key: value'", l.num)
		}
		key, err := parseScalar(k)
		if err != nil {
			return nil, fmt.Errorf("yaml line %d: %v", l.num, err)
		}
		p.pos++
		var val any
		if strings.TrimSpace(v) == "" {
			if p.pos < len(p.lines) && (p.lines[p.pos].indent > indent ||
				(p.lines[p.pos].indent == indent && strings.HasPrefix(p.lines[p.pos].text, "- "))) {
				val, err = p.parseBlock(p.lines[p.pos].indent)
				if err != nil {
					return nil, err
				}
			} else {
				val = ""
			}
		} else {
			val, err = parseScalar(strings.TrimSpace(v))
			if err != nil {
				return nil, fmt.Errorf("yaml line %d: %v", l.num, err)
			}
		}
		if _, dup := m.Values[key]; !dup {
			m.Keys = append(m.Keys, key)
		}
		m.Values[key] = val
	}
	return m, nil
}

// splitKey splits "key: value" honoring quoted keys.
func splitKey(s string) (string, string, bool) {
	if len(s) > 0 && (s[0] == '"' || s[0] == '\'') {
		q := s[0]
		for i := 1; i < len(s); i++ {
			if s[i] == '\\' && q == '"' {
				i++
				continue
			}
			if s[i] == q {
				if q == '\'' && i+1 < len(s) && s[i+1] == '\'' {
					i++
					continue
				}
				rest := s[i+1:]
				if strings.HasPrefix(rest, ":") && (len(rest) == 1 || rest[1] == ' ') {
					return s[:i+1], rest[1:], true
				}
				return "", "", false
			}
		}
		return "", "", false
	}
	for i := 0; i < len(s); i++ {
		if s[i] == ':' && (i+1 == len(s) || s[i+1] == ' ') {
			return strings.TrimSpace(s[:i]), s[i+1:], true
		}
	}
	return "", "", false
}

func parseScalar(s string) (string, error) {
	if s == "" {
		return "", nil
	}
	switch s[0] {
	case '"':
		if len(s) < 2 || s[len(s)-1] != '"' {
			return "", fmt.Errorf("unterminated string")
		}
		return unquoteDouble(s[1 : len(s)-1])
	case '\'':
		if len(s) < 2 || s[len(s)-1] != '\'' {
			return "", fmt.Errorf("unterminated string")
		}
		return strings.ReplaceAll(s[1:len(s)-1], "''", "'"), nil
	}
	if s == "~" || s == "null" {
		return "", nil
	}
	return s, nil
}

func unquoteDouble(s string) (string, error) {
	var sb strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c != '\\' {
			sb.WriteByte(c)
			continue
		}
		i++
		if i >= len(s) {
			return "", fmt.Errorf("bad escape")
		}
		switch s[i] {
		case 'n':
			sb.WriteByte('\n')
		case 't':
			sb.WriteByte('\t')
		case 'r':
			sb.WriteByte('\r')
		case '0':
			sb.WriteByte(0)
		case '\\', '"', '/':
			sb.WriteByte(s[i])
		case 'x':
			if i+2 >= len(s) {
				return "", fmt.Errorf("bad escape")
			}
			v, err := strconv.ParseUint(s[i+1:i+3], 16, 8)
			if err != nil {
				return "", err
			}
			sb.WriteRune(rune(v))
			i += 2
		case 'u':
			if i+4 >= len(s) {
				return "", fmt.Errorf("bad escape")
			}
			v, err := strconv.ParseUint(s[i+1:i+5], 16, 32)
			if err != nil {
				return "", err
			}
			sb.WriteRune(rune(v))
			i += 4
		default:
			return "", fmt.Errorf("unknown escape \\%c", s[i])
		}
	}
	return sb.String(), nil
}

// Quote returns s as a YAML double-quoted scalar.
func Quote(s string) string {
	var sb strings.Builder
	sb.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"':
			sb.WriteString(`\"`)
		case '\\':
			sb.WriteString(`\\`)
		case '\n':
			sb.WriteString(`\n`)
		case '\t':
			sb.WriteString(`\t`)
		case '\r':
			sb.WriteString(`\r`)
		default:
			if r < 0x20 || r == 0x7f {
				fmt.Fprintf(&sb, `\u%04x`, r)
			} else {
				sb.WriteRune(r)
			}
		}
	}
	sb.WriteByte('"')
	return sb.String()
}

// Writer builds YAML documents.
type Writer struct {
	sb     strings.Builder
	indent int
}

// Comment writes a comment line.
func (w *Writer) Comment(s string) {
	w.pad()
	w.sb.WriteString("# " + s + "\n")
}

// Scalar writes "key: value" with a quoted string.
func (w *Writer) String(key, val string) {
	w.pad()
	w.sb.WriteString(key + ": " + Quote(val) + "\n")
}

// Raw writes "key: value" without quoting (numbers, booleans).
func (w *Writer) Raw(key string, val any) {
	w.pad()
	fmt.Fprintf(&w.sb, "%s: %v\n", key, val)
}

// Begin opens a nested mapping or sequence under key.
func (w *Writer) Begin(key string) {
	w.pad()
	w.sb.WriteString(key + ":\n")
	w.indent += 2
}

// End closes a nested block.
func (w *Writer) End() { w.indent -= 2 }

// Item starts a sequence item that is a mapping; the first key is written
// on the dash line.
func (w *Writer) Item() { w.pad(); w.sb.WriteString("-\n"); w.indent += 2 }

// ListString writes a scalar sequence item.
func (w *Writer) ListString(val string) {
	w.pad()
	w.sb.WriteString("- " + Quote(val) + "\n")
}

// Blank writes an empty line.
func (w *Writer) Blank() { w.sb.WriteString("\n") }

func (w *Writer) pad() { w.sb.WriteString(strings.Repeat(" ", w.indent)) }

// Bytes returns the document.
func (w *Writer) Bytes() []byte { return []byte(w.sb.String()) }
