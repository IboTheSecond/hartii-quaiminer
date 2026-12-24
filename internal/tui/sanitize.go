package tui

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// Sanitize converts dynamic text to printable ASCII cells. Rendering trusted
// Unicode artwork separately keeps alignment independent of peer text.
func Sanitize(input string, cells int) string {
	if cells <= 0 {
		return ""
	}
	const (
		textMode = iota
		escape
		intermediate
		csi
		osc
		controlString
	)
	mode := textMode
	escaped := false
	var output strings.Builder
	for len(input) > 0 {
		r, n := utf8.DecodeRuneInString(input)
		if r == utf8.RuneError && n == 1 && input[0] >= 0x80 && input[0] <= 0x9f {
			r = rune(input[0])
		}
		input = input[n:]
		switch mode {
		case escape:
			switch r {
			case '[':
				mode = csi
			case ']':
				mode = osc
			case 'P', 'X', '^', '_':
				mode = controlString
			default:
				mode = textMode
				if r >= 0x20 && r <= 0x2f {
					mode = intermediate
				}
			}
			continue
		case intermediate:
			if r >= 0x30 && r <= 0x7e {
				mode = textMode
			}
			continue
		case csi:
			if r >= 0x40 && r <= 0x7e {
				mode = textMode
			}
			continue
		case osc, controlString:
			if r == 0x9c || (mode == osc && r == '\a') || (escaped && r == '\\') {
				mode = textMode
			}
			escaped = r == 0x1b
			continue
		}
		switch r {
		case 0x1b:
			mode = escape
			continue
		case 0x9b:
			mode = csi
			continue
		case 0x9d:
			mode, escaped = osc, false
			continue
		case 0x90, 0x98, 0x9e, 0x9f:
			mode, escaped = controlString, false
			continue
		case '\r', '\n', '\t', ' ':
			if output.Len() == 0 || strings.HasSuffix(output.String(), " ") {
				continue
			}
			r = ' '
		default:
			if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || unicode.IsMark(r) {
				continue
			}
			if r > 0x7e {
				r = '?'
			}
		}
		if output.Len() == cells {
			if cells <= 3 {
				return strings.Repeat(".", cells)
			}
			return strings.TrimRight(output.String()[:cells-3], " ") + "..."
		}
		output.WriteByte(byte(r))
	}
	return strings.TrimSpace(output.String())
}
