// Package screens draws hopper board's screens as lines of text: Home, a repo, and the help. It knows
// nothing of terminals or of Rex: it gets data, keys, a size and the time, and gives back a Frame and what
// the board should load next. Where a Frame is drawn is up to the caller.
package screens

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// Clean makes text from GitHub or hopper safe to draw: control characters (C0, DEL and C1, so every escape
// sequence loses its ESC or CSI), format characters (bidi overrides, zero-width ones), line and paragraph
// separators and bytes that aren't UTF-8 are gone. Tabs and line ends become one space, and the ends are
// trimmed.
func Clean(s string) string {
	s = dropEscapes(s)
	var b strings.Builder
	space := false
	for len(s) > 0 {
		r, size := utf8.DecodeRuneInString(s)
		s = s[size:]
		switch {
		case r == utf8.RuneError && size <= 1:
			continue
		case r == '\t' || r == '\n' || r == '\r' || unicode.In(r, unicode.Zl, unicode.Zp):
			space = true
			continue
		case unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || unicode.Is(unicode.Co, r) || unicode.Is(unicode.Cs, r):
			continue
		}
		if space && b.Len() > 0 {
			b.WriteByte(' ')
		}
		space = false
		b.WriteRune(r)
	}
	return strings.TrimSpace(b.String())
}

// CleanLines is Clean for a text of many lines, such as an issue's body: each line is cleaned as Clean
// does, but keeps its indent (a tab is four spaces), and more than one empty line in a row is one. The
// empty lines at its start and end are gone.
func CleanLines(s string) []string {
	s = strings.NewReplacer("\r\n", "\n", "\r", "\n", "\u2028", "\n", "\u2029", "\n").Replace(dropEscapes(s))
	var out []string
	for _, raw := range strings.Split(s, "\n") {
		var b strings.Builder
		for len(raw) > 0 {
			r, size := utf8.DecodeRuneInString(raw)
			raw = raw[size:]
			switch {
			case r == utf8.RuneError && size <= 1:
			case r == '\t':
				b.WriteString("    ")
			case unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || unicode.Is(unicode.Co, r) || unicode.Is(unicode.Cs, r):
			default:
				b.WriteRune(r)
			}
		}
		text := strings.TrimRight(b.String(), " ")
		if text == "" && (len(out) == 0 || out[len(out)-1] == "") {
			continue
		}
		out = append(out, text)
	}
	if len(out) > 0 && out[len(out)-1] == "" {
		out = out[:len(out)-1]
	}
	return out
}

// dropEscapes takes out whole terminal escape sequences, so that none of what they carry is left as text:
// CSI (ESC [ or U+009B, up to its final byte), OSC, DCS, SOS, PM and APC (ESC ] P X ^ _ or their C1 forms,
// up to BEL or ST), and ESC with one other character. What is left of a sequence cut short is dropped too.
// Clean then takes out every control character that remains.
func dropEscapes(s string) string {
	if !strings.ContainsAny(s, "\x1b\u009b\u009d\u0090\u0098\u009e\u009f") {
		return s
	}
	var b strings.Builder
	for len(s) > 0 {
		r, size := utf8.DecodeRuneInString(s)
		kind := rune(0)
		switch {
		case r == 0x1b && len(s) > 1:
			kind, size = rune(s[1]), 2
			for kind >= 0x20 && kind <= 0x2f && size < len(s) { // intermediates, as in ESC ( B: up to the final byte
				kind, size = rune(s[size]), size+1
			}
		case r == 0x1b:
			return b.String()
		case r == 0x9b:
			kind = '['
		case r == 0x9d || r == 0x90 || r == 0x98 || r == 0x9e || r == 0x9f:
			kind = ']'
		default:
			b.WriteString(s[:size])
			s = s[size:]
			continue
		}
		s = s[size:]
		switch kind {
		case '[':
			end := strings.IndexFunc(s, func(c rune) bool { return c >= 0x40 && c <= 0x7e })
			if end < 0 {
				return b.String()
			}
			s = s[end+1:]
		case ']', 'P', 'X', '^', '_':
			end, stop := len(s), len(s)
			if i := strings.IndexByte(s, 0x07); i >= 0 {
				end, stop = i, i+1
			}
			if i := strings.Index(s, "\x1b\\"); i >= 0 && i < end {
				end, stop = i, i+2
			}
			if i := strings.IndexRune(s, 0x9c); i >= 0 && i < end {
				end, stop = i, i+utf8.RuneLen(0x9c)
			}
			s = s[stop:]
		}
	}
	return b.String()
}
