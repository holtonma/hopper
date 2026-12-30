package screens

import (
	"strings"
	"unicode"
)

// The standard library has no table of how wide a character is on a terminal. This one has the common
// cases: combining marks take no cell, and the East Asian wide and fullwidth blocks and the emoji take two.
var wide = []struct{ from, to rune }{
	{0x1100, 0x115F}, {0x231A, 0x231B}, {0x2329, 0x232A}, {0x23E9, 0x23EC}, {0x23F0, 0x23F0}, {0x23F3, 0x23F3},
	{0x25FD, 0x25FE}, {0x2614, 0x2615}, {0x2648, 0x2653}, {0x267F, 0x267F}, {0x2693, 0x2693}, {0x26A1, 0x26A1},
	{0x26AA, 0x26AB}, {0x26BD, 0x26BE}, {0x26C4, 0x26C5}, {0x26CE, 0x26CE}, {0x26D4, 0x26D4}, {0x26EA, 0x26EA},
	{0x26F2, 0x26F3}, {0x26F5, 0x26F5}, {0x26FA, 0x26FA}, {0x26FD, 0x26FD}, {0x2705, 0x2705}, {0x270A, 0x270B},
	{0x2728, 0x2728}, {0x274C, 0x274C}, {0x274E, 0x274E}, {0x2753, 0x2755}, {0x2757, 0x2757}, {0x2795, 0x2797},
	{0x27B0, 0x27B0}, {0x27BF, 0x27BF}, {0x2B1B, 0x2B1C}, {0x2B50, 0x2B50}, {0x2B55, 0x2B55},
	{0x2E80, 0x303E}, {0x3041, 0x33FF}, {0x3400, 0x4DBF}, {0x4E00, 0x9FFF}, {0xA000, 0xA4CF}, {0xA960, 0xA97F},
	{0xAC00, 0xD7A3}, {0xF900, 0xFAFF}, {0xFE10, 0xFE19}, {0xFE30, 0xFE6F}, {0xFF00, 0xFF60}, {0xFFE0, 0xFFE6},
	{0x16FE0, 0x18AFF}, {0x1B000, 0x1B2FF}, {0x1F004, 0x1F004}, {0x1F0CF, 0x1F0CF}, {0x1F18E, 0x1F18E},
	{0x1F191, 0x1F19A}, {0x1F200, 0x1F2FF}, {0x1F300, 0x1F64F}, {0x1F680, 0x1F6FF}, {0x1F7E0, 0x1F7EB},
	{0x1F90C, 0x1F9FF}, {0x1FA70, 0x1FAFF}, {0x20000, 0x3FFFD},
}

// cells is how many cells of a terminal a character takes.
func cells(r rune) int {
	if unicode.In(r, unicode.Mn, unicode.Me) || r == 0x200B {
		return 0
	}
	if r < 0x1100 {
		return 1
	}
	for _, w := range wide {
		if r >= w.from && r <= w.to {
			return 2
		}
	}
	return 1
}

// Width is how many cells text takes.
func Width(s string) int {
	n := 0
	for _, r := range s {
		n += cells(r)
	}
	return n
}

// Cut returns the longest start of s that takes at most n cells. When it had to leave something out, it
// ends in "…".
func Cut(s string, n int) string {
	if n <= 0 {
		return ""
	}
	if Width(s) <= n {
		return s
	}
	var b strings.Builder
	used := 0
	for _, r := range s {
		w := cells(r)
		if used+w > n-1 {
			break
		}
		b.WriteRune(r)
		used += w
	}
	return b.String() + "…"
}

// Fit is Cut, padded with spaces to n cells.
func Fit(s string, n int) string {
	s = Cut(s, n)
	return s + strings.Repeat(" ", max(0, n-Width(s)))
}

// Right is Cut, with spaces in front to n cells.
func Right(s string, n int) string {
	s = Cut(s, n)
	return strings.Repeat(" ", max(0, n-Width(s))) + s
}

// Wrap breaks a line into lines of at most n cells, between words where it can. Its indent is kept on
// every line, when that leaves room; a word longer than a line is broken.
func Wrap(s string, n int) []string {
	if n <= 0 {
		return nil
	}
	trimmed := strings.TrimLeft(s, " ")
	indent := strings.Repeat(" ", min(len(s)-len(trimmed), n/2))
	if trimmed == "" {
		return []string{""}
	}
	var out []string
	cur := indent
	for _, word := range strings.Fields(trimmed) {
		switch {
		case cur == indent:
		case Width(cur)+1+Width(word) <= n:
			cur += " "
		default:
			out = append(out, cur)
			cur = indent
		}
		for Width(cur)+Width(word) > n {
			head, rest := Split(word, n-Width(cur))
			out = append(out, cur+head)
			cur, word = indent, rest
		}
		cur += word
	}
	return append(out, cur)
}

// Split returns the longest start of s that takes at most n cells (at least one character, when s has
// any), and the rest. Nothing is left out, and nothing is added.
func Split(s string, n int) (string, string) {
	used := 0
	for i, r := range s {
		w := cells(r)
		if used+w > n && i > 0 {
			return s[:i], s[i:]
		}
		used += w
	}
	return s, ""
}

// Pieces breaks s into pieces of at most n cells, with nothing left out: for an address to copy.
func Pieces(s string, n int) []string {
	var out []string
	for s != "" {
		var head string
		head, s = Split(s, max(1, n))
		out = append(out, head)
	}
	return out
}
