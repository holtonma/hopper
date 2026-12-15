package wake

import (
	"hash/crc32"
	"math/bits"
	"regexp"
	"strconv"
	"strings"

	"github.com/holtonma/hopper/cli/internal/jsontext"
)

// screen is what a captured screen shows.
type screen struct {
	// prompt: the whole input box is there and empty: one line, only ❯ or >, between two rules.
	prompt bool
	// auto: Claude Code is working, or will go on by itself.
	auto bool
	// above is what is above the box: the same on two runs means an idle pane. The footer isn't part of
	// it, because status lines change while nothing happens.
	above string
	// line is the last message line above the box (of 5), without its bullet, also when the box has a
	// draft in it; without a box it is the last one on the screen. Hints, and the "Worked for 3m" line that
	// can follow a limit banner, are passed over.
	line string
	// near is the last line with limit words, for the log.
	near string
	// interrupt: the screen offers to interrupt Claude Code, so it is working. This looks at the end of
	// the screen, with or without a whole box.
	interrupt bool
}

// space is every kind of white space, for inside a [...]: Go's own \s is ASCII only.
const space = `\s\v\x{85}\p{Z}`

var (
	ruleLine   = regexp.MustCompile(`^[` + space + `]*[╭╰┌└├]?[─━]{3,}`)
	emptyInput = regexp.MustCompile(`^[` + space + `]*[│┃]?[` + space + `]*[❯>][` + space + `]*[│┃]?$`)
	anyInput   = regexp.MustCompile(`^[` + space + `]*[│┃]?[` + space + `]*[❯>]( |$)`)
	// Every line that emptyInput takes, and a draft too: it is where the messages end.
	boxInput   = regexp.MustCompile(`^[` + space + `]*[│┃]?[` + space + `]*[❯>]([` + space + `│┃]|$)`)
	hintLine   = regexp.MustCompile(`^[` + space + `]*(⎿[` + space + `]*)?/[a-z][a-z-]*( |$)`)
	workedLine = regexp.MustCompile(`^[` + space + `]*[✻✽✶✳✢·*][` + space + `]+[^` + space + `]+ for [0-9]+[smhd]`)
	bullet     = regexp.MustCompile(`^[` + space + `⎿⏺●•│]+`)
	endSpace   = regexp.MustCompile(`[` + space + `]+$`)
	limitWords = regexp.MustCompile(`(?i)usage limit|hit your .*limit|limit reached|resets? (at )?[0-9]`)
	goingOn    = regexp.MustCompile(`(?i)esc to interrupt|continu(e|ing) automatically`)
	interrupts = regexp.MustCompile(`(?i)esc to interrupt`)
)

// readScreen reads the last 60 lines of a captured screen.
func readScreen(captured string) screen {
	text := strings.TrimRight(strings.ReplaceAll(captured, "\x00", ""), "\n")
	lines := last(60, strings.Split(string(jsontext.Clean([]byte(text))), "\n"))
	var rules []int
	for i, line := range lines {
		lines[i] = endSpace.ReplaceAllString(strings.ReplaceAll(line, "\u00a0", " "), "")
		if ruleLine.MatchString(lines[i]) {
			rules = append(rules, i)
		}
	}
	s := screen{interrupt: matches(interrupts, last(10, filled(lines)))}
	n := len(rules)
	up := lines
	if n >= 2 && boxInput.MatchString(lines[rules[n-2]+1]) {
		up = lines[:rules[n-2]]
	}
	var messages []string
	for _, line := range filled(up) {
		if !ruleLine.MatchString(line) {
			messages = append(messages, line)
		}
	}
	messages = last(5, messages)
	for i := len(messages) - 1; i >= 0; i-- {
		if !hintLine.MatchString(messages[i]) && !workedLine.MatchString(messages[i]) {
			s.line = bullet.ReplaceAllString(messages[i], "")
			break
		}
	}
	if n < 2 || rules[n-1] != rules[n-2]+2 || !emptyInput.MatchString(lines[rules[n-2]+1]) {
		s.near = lastMatch(limitWords, last(15, filled(lines)))
		return s
	}
	box := rules[n-2]
	below := lines[box+3:]
	for len(below) > 0 && below[len(below)-1] == "" {
		below = below[:len(below)-1]
	}
	if len(below) > 8 || matches(anyInput, below) { // a menu, or not the input box
		s.near = lastMatch(limitWords, last(15, filled(lines)))
		return s
	}
	s.prompt = true
	s.auto = matches(goingOn, below) || matches(goingOn, messages)
	s.above = strings.Join(last(40, up), "\n")
	s.near = lastMatch(limitWords, last(15, filled(up)))
	return s
}

func last(n int, lines []string) []string { return lines[max(0, len(lines)-n):] }

func filled(lines []string) []string {
	var found []string
	for _, line := range lines {
		if line != "" {
			found = append(found, line)
		}
	}
	return found
}

func matches(pattern *regexp.Regexp, lines []string) bool { return lastMatch(pattern, lines) != "" }

// lastMatch returns the last line that matches, or "". No pattern here matches an empty line.
func lastMatch(pattern *regexp.Regexp, lines []string) string {
	for i := len(lines) - 1; i >= 0; i-- {
		if pattern.MatchString(lines[i]) {
			return lines[i]
		}
	}
	return ""
}

// sum is what the cksum command says of a text without the line ends at its end: CRC-LENGTH. The state
// files keep these, so a pause that an older hopper noted goes on.
func sum(text string) string {
	data := []byte(strings.TrimRight(text, "\n"))
	size := len(data)
	for n := size; n > 0; n >>= 8 {
		data = append(data, byte(n))
	}
	// cksum's CRC is the usual one with the bits of each byte, and of the result, the other way round.
	// The usual one starts from all ones and cksum from zero, hence the odd start.
	for i := range data {
		data[i] = bits.Reverse8(data[i])
	}
	crc := bits.Reverse32(crc32.Update(^uint32(0), crc32.IEEETable, data))
	return strconv.FormatUint(uint64(crc), 10) + "-" + strconv.Itoa(size)
}
