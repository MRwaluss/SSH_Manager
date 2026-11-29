// Package cell defines the character cell model shared by the terminal
// emulator and the TUI renderer: colors, attributes, styled cells and
// Unicode display width.
package cell

// Color is a terminal color: the default color, one of the 256 indexed
// colors or a 24-bit RGB color.
type Color uint32

const (
	// Default is the terminal's default foreground or background.
	Default     Color = 0
	kindIndexed       = 1 << 24
	kindRGB           = 2 << 24
	kindMask          = 0xff << 24
)

// Indexed returns an indexed (0-255) color.
func Indexed(i uint8) Color { return Color(kindIndexed | uint32(i)) }

// RGB returns a true color.
func RGB(r, g, b uint8) Color { return Color(kindRGB | uint32(r)<<16 | uint32(g)<<8 | uint32(b)) }

// Hex parses "#rrggbb" into a true color; invalid input yields Default.
func Hex(s string) Color {
	if len(s) != 7 || s[0] != '#' {
		return Default
	}
	var v uint32
	for _, c := range s[1:] {
		v <<= 4
		switch {
		case c >= '0' && c <= '9':
			v |= uint32(c - '0')
		case c >= 'a' && c <= 'f':
			v |= uint32(c-'a') + 10
		case c >= 'A' && c <= 'F':
			v |= uint32(c-'A') + 10
		default:
			return Default
		}
	}
	return Color(kindRGB | v)
}

// IsDefault reports whether c is the default color.
func (c Color) IsDefault() bool { return c&kindMask == 0 }

// IsIndexed reports whether c is an indexed color.
func (c Color) IsIndexed() bool { return c&kindMask == kindIndexed }

// IsRGB reports whether c is a true color.
func (c Color) IsRGB() bool { return c&kindMask == kindRGB }

// Index returns the palette index of an indexed color.
func (c Color) Index() uint8 { return uint8(c) }

// Components returns the RGB components of a true color.
func (c Color) Components() (r, g, b uint8) { return uint8(c >> 16), uint8(c >> 8), uint8(c) }

// Attr is a bit set of text attributes.
type Attr uint16

// Text attributes.
const (
	Bold Attr = 1 << iota
	Dim
	Italic
	Underline
	Blink
	Reverse
	Hidden
	Strike
)

// Style is the visual style of a cell.
type Style struct {
	Fg   Color
	Bg   Color
	Attr Attr
}

// Cell is one character cell. Width is 1 for normal characters, 2 for the
// first half of a wide character and 0 for the second half of a wide
// character (a continuation cell).
type Cell struct {
	Rune  rune
	Comb  string // combining characters appended to Rune
	Width int8
	Style Style
}

// Blank returns an empty cell with the given style.
func Blank(s Style) Cell { return Cell{Rune: ' ', Width: 1, Style: s} }

// String returns the text of the cell.
func (c Cell) String() string {
	if c.Width == 0 {
		return ""
	}
	r := c.Rune
	if r == 0 {
		r = ' '
	}
	if c.Comb == "" {
		return string(r)
	}
	return string(r) + c.Comb
}
