package candidates

import (
	"regexp"
	"strings"
	"unicode"

	"github.com/holtonma/hopper/cli/internal/board"
	"github.com/holtonma/hopper/cli/internal/gh"
	"github.com/holtonma/hopper/cli/internal/jsontext"
)

// Said is what an item's comments tell a lane.
type Said struct {
	Bump    *Comment // a train sent the item back, and nobody has said anything since
	Prep    *Prep    // the newest Duet prep
	Answers []Comment
}

// Comment is a comment without its carriage returns.
type Comment struct {
	At   *string
	Body string
}

// Prep is a Duet prep: the spec of an item, written before a lane takes it.
type Prep struct {
	At                           *string
	Verdict, PlannedAt, Replaces string // "" when it doesn't say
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
func listen(comments []gh.Comment, item board.Item) Said {
	var s Said
	for _, c := range comments {
		now := Comment{At: c.CreatedAt, Body: strings.ReplaceAll(c.Body, "\r", "")}
		first, _, _ := strings.Cut(strings.TrimLeftFunc(now.Body, unicode.IsSpace), "\n")
		first = strings.TrimRightFunc(first, unicode.IsSpace)
		if strings.HasPrefix(first, "Train bump:") {
			s.Bump = &now
		} else if !strings.HasPrefix(first, ended) {
			s.Bump = nil
		}
		if found := prepLine.FindStringSubmatch(first); found != nil {
			s.Prep = &Prep{At: now.At, Replaces: found[2],
				Verdict: inLine(verdictLine, now.Body), PlannedAt: inLine(plannedLine, now.Body)}
			// What was said before the newest prep is in it, except what is marked as an answer.
			s.Answers = marked(s.Answers)
			continue
		}
		if now.marked() || s.Prep != nil && !byMachine(first) {
			s.Answers = append(s.Answers, now)
		}
	}
	if s.Prep != nil && s.Prep.Verdict == "" {
		for _, label := range []string{"ready-for-claude", "needs-owner"} {
			if labelled(item, label) {
				s.Prep.Verdict = label
				break
			}
		}
	}
	return s
}

// marked says whether the owner marked a comment as an answer.
func (c Comment) marked() bool {
	return strings.HasPrefix(strings.TrimLeftFunc(c.Body, unicode.IsSpace), "Owner answer:")
}

func marked(comments []Comment) []Comment {
	var kept []Comment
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
