package up

import (
	"regexp"
	"strings"
	"time"

	"github.com/holtonma/hopper/cli/internal/panes"
)

func (u *upper) now() string { return u.env.Clock.Now().UTC().Format(time.RFC3339) }

// capture is a block's screen with its styles, or "" and false.
func (u *upper) capture(block string) (string, bool) {
	screen, err := panes.Rex(u.ctx, rexLimit, nil, block, []string{"capture"}, "--trim", "--format", "vt")
	return screen, err == nil
}

// quiet says whether one read shows Claude idle: its whole input box there and empty (a dim hint counts as
// empty), nothing that says it works or goes on by itself, and no busy report from it.
func (u *upper) quiet(block string) (string, bool) {
	screen, ok := u.capture(block)
	if !ok {
		return "", false
	}
	scr, box := panes.ReadBox(screen)
	if !scr.Prompt || box != "" || scr.Auto || scr.Interrupt {
		return scr.Above, false
	}
	return scr.Above, !panes.Busy(panes.ProgramStatus(u.ctx, block, rexLimit))
}

// idle says whether Claude is idle on two reads 30 seconds apart, with the same screen both times.
func (u *upper) idle(block string) bool {
	first, ok := u.quiet(block)
	if !ok || u.env.Clock.Sleep(u.ctx, between) != nil {
		return false
	}
	second, ok := u.quiet(block)
	return ok && first == second
}

// idleWithin waits for Claude to be idle, for at most reads reads.
func (u *upper) idleWithin(block string, reads int) bool {
	for i := 0; i < reads; i++ {
		if i > 0 && u.env.Clock.Sleep(u.ctx, between) != nil {
			return false
		}
		if u.idle(block) {
			return true
		}
		if u.ctx.Err() != nil {
			return false
		}
	}
	return false
}

var (
	questionWords = regexp.MustCompile(`(?i)do you trust the files in this folder|trust this folder|do you want to proceed|do you want to make this edit`)
	menuLine      = regexp.MustCompile(`^[\s│┃]*❯\s*1\.`)
)

// question says whether a block shows a question that waits for an answer: no input box, and at the end of
// the screen the words of a trust or permission question with a numbered menu below them. Words in the
// conversation above an empty box are not one.
func (u *upper) question(block string) bool {
	screen, ok := u.capture(block)
	return ok && isQuestion(screen)
}

func isQuestion(screen string) bool {
	scr, _ := panes.ReadBox(screen)
	if scr.Prompt {
		return false
	}
	lines := strings.Split(stripped(screen), "\n")
	lines = lines[max(0, len(lines)-25):]
	asked := -1
	for i, line := range lines {
		if questionWords.MatchString(line) {
			asked = i
		}
	}
	if asked < 0 {
		return false
	}
	for _, line := range lines[asked+1:] {
		if menuLine.MatchString(line) {
			return true
		}
	}
	return false
}

var escape = regexp.MustCompile("\x1b\\[[0-9;:?]*[@-~]")

// stripped is a screen without its styles.
func stripped(screen string) string {
	return strings.TrimRight(escape.ReplaceAllString(strings.ReplaceAll(screen, "\r", ""), ""), "\n")
}
