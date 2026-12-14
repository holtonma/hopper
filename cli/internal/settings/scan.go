package settings

import (
	"fmt"
	"regexp"
	"strings"
)

// maxDepth is how deep the settings may be nested. The deepest one there is, windows.open[].days, has 5.
const maxDepth = 16

// plainNumber is how a number must be written. jq and bash read the settings too, and each reads 3.0,
// 3e0, 03 or a very large number in its own way. Nine digits are safe in all of them, also in seconds.
var plainNumber = regexp.MustCompile(`^(?:0|-?[1-9][0-9]{0,8})$`)

// scan looks at the text of the settings, whether it is JSON or not: is it nested too deep, and on
// which line, if any, is the first number that isn't plain. The values that are read from it can't say: 03 is
// no value, and of a key that is there twice only the last one is left.
func scan(text string) (deep bool, oddLine int) {
	depth := 0
	for at := 0; at < len(text); {
		switch c := text[at]; {
		case c == '"':
			at = afterString(text, at)
			continue
		case c == '[' || c == '{':
			if depth++; depth > maxDepth {
				return true, oddLine
			}
		case c == ']' || c == '}':
			depth = max(depth-1, 0)
		case inWord(c):
			start := at
			for at < len(text) && inWord(text[at]) {
				at++
			}
			if word := text[start:at]; oddLine == 0 && !isLetter(c) && !plainNumber.MatchString(word) {
				oddLine = 1 + strings.Count(text[:start], "\n")
			}
			continue
		}
		at++
	}
	return false, oddLine
}

// afterString returns where the string that starts at a quote ends, or the end of a text that is cut off.
func afterString(text string, at int) int {
	for at++; at < len(text); at++ {
		switch text[at] {
		case '\\':
			at++
		case '"':
			return at + 1
		}
	}
	return len(text)
}

func isLetter(c byte) bool { return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' }

func inWord(c byte) bool {
	return isLetter(c) || c >= '0' && c <= '9' || c == '.' || c == '+' || c == '-'
}

// oddNumber is the problem with a number that isn't plain. It doesn't show the number: in env.set it
// may be a secret.
func oddNumber(line int) string {
	return fmt.Sprintf("numbers in the settings must be plain whole numbers of at most 9 digits, like 3 (see line %d)", line)
}
