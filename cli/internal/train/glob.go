package train

import (
	"slices"
	"strings"
	"unicode"
)

// The patterns of the settings' exclusions are those of a shell's case: * crosses folders, which it doesn't in
// path.Match.

// pathMatches says whether a path matches one of the patterns. One with a line end or a tab in it also
// matches when a part of it does: a match keeps a car off the trains, so it is better to have one too many.
func pathMatches(path string, patterns []string) bool {
	parts := []string{path}
	if strings.ContainsAny(path, "\n\t") {
		parts = append(parts, strings.FieldsFunc(path, func(r rune) bool { return r == '\n' || r == '\t' })...)
	}
	return slices.ContainsFunc(patterns, func(pattern string) bool {
		glob := parseGlob(pattern)
		return slices.ContainsFunc(parts, func(part string) bool { return matchGlob(glob, []rune(part)) })
	})
}

// piece is a part of a pattern: a star, or what one character must be.
type piece struct {
	star bool
	fits func(rune) bool
}

func parseGlob(pattern string) []piece {
	var glob []piece
	for text := []rune(pattern); len(text) > 0; {
		r := text[0]
		text = text[1:]
		switch r {
		case '*':
			glob = append(glob, piece{star: true})
			continue
		case '?':
			glob = append(glob, piece{fits: func(rune) bool { return true }})
			continue
		case '[':
			if fits, rest, ok := parseSet(text); ok {
				glob = append(glob, piece{fits: fits})
				text = rest
				continue
			}
		case '\\':
			if len(text) > 0 {
				r, text = text[0], text[1:]
			}
		}
		glob = append(glob, piece{fits: func(c rune) bool { return c == r }})
	}
	return glob
}

// parseSet reads a [set] from after its bracket. ok is false when it has no end: the bracket is then one like
// any other character.
func parseSet(text []rune) (fits func(rune) bool, rest []rune, ok bool) {
	not := len(text) > 0 && (text[0] == '!' || text[0] == '^')
	if not {
		text = text[1:]
	}
	var parts []func(rune) bool
	for first := true; len(text) > 0; first = false {
		if text[0] == ']' && !first {
			return func(c rune) bool {
				return slices.ContainsFunc(parts, func(fits func(rune) bool) bool { return fits(c) }) != not
			}, text[1:], true
		}
		if class, after, ok := parseClass(text); ok {
			parts = append(parts, class)
			text = after
			continue
		}
		var low, high rune
		if low, text, ok = setRune(text); !ok {
			break
		}
		high = low
		if len(text) > 1 && text[0] == '-' && text[1] != ']' {
			if high, text, ok = setRune(text[1:]); !ok {
				break
			}
		}
		parts = append(parts, func(c rune) bool { return low <= c && c <= high })
	}
	return nil, nil, false
}

// setRune reads one character of a set, which a \ can be before.
func setRune(text []rune) (r rune, rest []rune, ok bool) {
	if text[0] == '\\' {
		if text = text[1:]; len(text) == 0 {
			return 0, nil, false
		}
	}
	return text[0], text[1:], true
}

var classes = map[string]func(rune) bool{
	"alpha":  unicode.IsLetter,
	"digit":  func(r rune) bool { return r >= '0' && r <= '9' },
	"alnum":  func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) },
	"upper":  unicode.IsUpper,
	"lower":  unicode.IsLower,
	"space":  unicode.IsSpace,
	"blank":  func(r rune) bool { return r == ' ' || r == '\t' },
	"punct":  func(r rune) bool { return unicode.IsPunct(r) || unicode.IsSymbol(r) },
	"cntrl":  unicode.IsControl,
	"print":  unicode.IsPrint,
	"graph":  func(r rune) bool { return unicode.IsGraphic(r) && !unicode.IsSpace(r) },
	"xdigit": func(r rune) bool { return strings.ContainsRune("0123456789abcdefABCDEF", r) },
}

// parseClass reads a [:class:] in a set. One that there isn't fits nothing.
func parseClass(text []rune) (fits func(rune) bool, rest []rune, ok bool) {
	name, found := strings.CutPrefix(string(text), "[:")
	if !found {
		return nil, nil, false
	}
	name, after, found := strings.Cut(name, ":]")
	if !found {
		return nil, nil, false
	}
	if fits, ok = classes[name]; !ok {
		fits = func(rune) bool { return false }
	}
	return fits, []rune(after), true
}

func matchGlob(glob []piece, text []rune) bool {
	// Where to go on when what comes after the last star doesn't fit: one character further.
	star, from := -1, 0
	g, t := 0, 0
	for t < len(text) {
		switch {
		case g < len(glob) && glob[g].star:
			star, from = g, t
			g++
		case g < len(glob) && glob[g].fits(text[t]):
			g++
			t++
		case star >= 0:
			from++
			g, t = star+1, from
		default:
			return false
		}
	}
	return !slices.ContainsFunc(glob[g:], func(p piece) bool { return !p.star })
}
