package panes

import (
	"regexp"
	"strconv"
	"strings"
)

// escape is a terminal control sequence, as rex capture --format vt writes them.
var escape = regexp.MustCompile("\x1b\\[([0-9;:?]*)([@-~])")

// styled takes the sequences out of one line. typed is the line without its dim text: Claude Code shows
// its own hint or suggestion dim in an empty input box, and what was typed never. dim goes on to the next line.
func styled(line string, dim bool) (all, typed string, after bool) {
	var full, strong strings.Builder
	add := func(text string) {
		full.WriteString(text)
		if !dim {
			strong.WriteString(text)
		}
	}
	for {
		at := escape.FindStringSubmatchIndex(line)
		if at == nil {
			add(line)
			return full.String(), strong.String(), dim
		}
		add(line[:at[0]])
		args, command := line[at[2]:at[3]], line[at[4]:at[5]]
		switch command {
		case "m":
			dim = dimAfter(args, dim)
		case "C": // blank cells are written as a move to the right
			n, err := strconv.Atoi(args)
			if err != nil {
				n = 1
			}
			add(strings.Repeat(" ", min(n, 1000)))
		}
		line = line[at[1]:]
	}
}

// dimAfter says whether text is dim after a sequence with these numbers.
func dimAfter(args string, dim bool) bool {
	codes := strings.Split(args, ";")
	for i := 0; i < len(codes); i++ {
		switch codes[i] {
		case "", "0", "22":
			dim = false
		case "2":
			dim = true
		case "38", "48", "58": // a color: 2 and three numbers, or 5 and one
			if i+1 < len(codes) && codes[i+1] == "2" {
				i += 4
			} else {
				i += 2
			}
		}
	}
	return dim
}

// ReadBox reads a screen captured with its styles. The screen it returns is as if the input box was empty,
// and box is what was typed in it, without white space, as a long text is wrapped over lines.
func ReadBox(captured string) (scr Screen, box string) {
	var all, typed []string
	dim := false
	for line := range strings.Lines(captured) {
		var full, strong string
		full, strong, dim = styled(strings.TrimRight(line, "\r\n"), dim)
		all, typed = append(all, full), append(typed, strong)
	}
	var rules []int
	for i, line := range all {
		if ruleLine.MatchString(line) {
			rules = append(rules, i)
		}
	}
	n := len(rules)
	if n < 2 || rules[n-1] < rules[n-2]+2 || !boxInput.MatchString(all[rules[n-2]+1]) {
		return ReadScreen(strings.Join(all, "\n")), ""
	}
	top, bottom := rules[n-2], rules[n-1]
	box = strings.Join(strings.Fields(strings.Join(typed[top+1:bottom], " ")), "")
	box = strings.Trim(box, "│┃")
	for _, mark := range []string{"❯", ">"} {
		if rest, ok := strings.CutPrefix(box, mark); ok {
			box = rest
			break
		}
	}
	lines := append(append([]string{}, all[:top+1]...), "❯")
	return ReadScreen(strings.Join(append(lines, all[bottom:]...), "\n")), box
}
