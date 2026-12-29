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
