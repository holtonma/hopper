package queue

import (
	"regexp"
	"strings"
	"unicode"

	"github.com/holtonma/hopper/cli/internal/board"
	"github.com/holtonma/hopper/cli/internal/gh"
	"github.com/holtonma/hopper/cli/internal/jsontext"
)

// said is what an item's comments tell a lane.
type said struct {
	bump    *comment // a train sent the item back, and nobody has said anything since
	prep    *prep    // the newest Duet prep
	answers []comment
}

// comment is a comment without its carriage returns.
type comment struct {
	at   *string
	body string
}

// prep is a Duet prep: the spec of an item, written before a lane takes it.
type prep struct {
	at                           *string
	verdict, plannedAt, replaces string // "" when it doesn't say
}

// space is any white space, as unicode.IsSpace has it; \s is only that of ASCII.
const space = `\s\v\x{85}\p{Z}`

var (
	prepLine    = regexp.MustCompile(`^Duet prep( \(supersedes the one from ([0-9]{4}-[0-9]{2}-[0-9]{2})\))?:$`)
	mergedLine  = regexp.MustCompile(`^Merged in [0-9a-f]{7,40}\.$`)
	verdictLine = regexp.MustCompile(`^[` + space + `>*_` + "`" + `-]*Verdict[*_]*:[*_` + "`" + space + `]*([A-Za-z0-9-]+)`)
	plannedLine = regexp.MustCompile(`^[` + space + `>*_` + "`" + `-]*Planned at[*_]*:[*_` + "`" + space + `]*([0-9a-fA-F]{7,40})(?:[^0-9A-Za-z]|$)`)
)

// machine are the starts of comments that hopper, a train or a lane wrote.
var machine = []string{"Duet prep", "Lane park:", "Train bump:", "Train revert:", "Train exclusion:",
	"Implemented in ", "Shipped", ended}

// ended starts the comment of a hold that ended. It says nothing about the bump before it.
const ended = "No longer waiting:"

// listen reads an item's comments, oldest first.
func listen(comments []gh.Comment, item board.Item) said {
	var s said
	for _, c := range comments {
		now := comment{at: c.CreatedAt, body: strings.ReplaceAll(c.Body, "\r", "")}
		first, _, _ := strings.Cut(strings.TrimLeftFunc(now.body, unicode.IsSpace), "\n")
		first = strings.TrimRightFunc(first, unicode.IsSpace)
		if strings.HasPrefix(first, "Train bump:") {
			s.bump = &now
		} else if !strings.HasPrefix(first, ended) {
			s.bump = nil
		}
		if found := prepLine.FindStringSubmatch(first); found != nil {
			s.prep = &prep{at: now.at, replaces: found[2],
				verdict: inLine(verdictLine, now.body), plannedAt: inLine(plannedLine, now.body)}
			// What was said before the newest prep is in it, except what is marked as an answer.
			s.answers = marked(s.answers)
			continue
		}
		if now.marked() || s.prep != nil && !byMachine(first) {
			s.answers = append(s.answers, now)
		}
	}
	if s.prep != nil && s.prep.verdict == "" {
		for _, label := range []string{"ready-for-claude", "needs-owner"} {
			if labelled(item, label) {
				s.prep.verdict = label
				break
			}
		}
	}
	return s
}

// marked says whether the owner marked a comment as an answer.
func (c comment) marked() bool {
	return strings.HasPrefix(strings.TrimLeftFunc(c.body, unicode.IsSpace), "Owner answer:")
}

func marked(comments []comment) []comment {
	var kept []comment
	for _, c := range comments {
		if c.marked() {
			kept = append(kept, c)
		}
	}
	return kept
}

func byMachine(first string) bool {
	for _, start := range machine {
		if strings.HasPrefix(first, start) {
			return true
		}
	}
	return mergedLine.MatchString(first)
}

// inLine returns what a pattern finds in the first line that has it, in lower case, or "".
func inLine(pattern *regexp.Regexp, body string) string {
	for line := range strings.SplitSeq(body, "\n") {
		if found := pattern.FindStringSubmatch(line); found != nil {
			return jsontext.Lower(found[1])
		}
	}
	return ""
}

func (c *comment) public() any {
	if c == nil {
		return nil
	}
	return object("at", value(c.at), "body", c.body)
}

func publicAll(comments []comment) []any {
	all := []any{}
	for _, c := range comments {
		all = append(all, c.public())
	}
	return all
}

func (p *prep) public() any {
	if p == nil {
		return nil
	}
	return object("at", value(p.at), "verdict", orNull(p.verdict), "planned_at", orNull(p.plannedAt), "supersedes", orNull(p.replaces))
}

func orNull(text string) any {
	if text == "" {
		return nil
	}
	return text
}
