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

// look is what one read of a block's screen shows.
type look struct {
	above   string // what is above the input box
	quiet   bool   // Claude idle: the whole input box there and empty (a dim hint counts as empty), nothing that says it works or goes on by itself, and no busy report from it
	asked   bool   // a trust or permission question waits for an answer
	started bool   // Claude shows its input box, or works
	working bool   // Claude works, or goes on by itself
}

// read reads a block's screen once; false when rex couldn't.
func (u *upper) read(block string) (look, bool) {
	screen, ok := u.capture(block)
	if !ok {
		return look{}, false
	}
	if isQuestion(screen) {
		return look{asked: true, started: true}, true
	}
	scr, box := panes.ReadBox(screen)
	status := panes.ProgramStatus(u.ctx, block, rexLimit)
	l := look{above: scr.Above, working: scr.Auto || scr.Interrupt || status == "working"}
	l.started = scr.Prompt || l.working
	l.quiet = scr.Prompt && box == "" && !scr.Auto && !scr.Interrupt && !panes.Busy(status)
	return l, true
}

// What a wait saw.
const (
	notYet = iota // not within its reads
	seen          // what it waited for
	asked         // a question on the screen
)

// idleWithin waits for Claude to be idle: two reads in a row, 30 seconds apart, quiet and with the same screen.
// It reads at most reads times, and stops at a question.
func (u *upper) idleWithin(block string, reads int) int {
	before, quietBefore := "", false
	for i := 0; i < reads; i++ {
		if i > 0 && u.env.Clock.Sleep(u.ctx, between) != nil {
			return notYet
		}
		l, ok := u.read(block)
		switch {
		case !ok:
			quietBefore = false
			continue
		case l.asked:
			return asked
		case l.quiet && quietBefore && l.above == before:
			return seen
		}
		before, quietBefore = l.above, l.quiet
	}
	return notYet
}

// idle says whether Claude is idle now: on two reads 30 seconds apart.
func (u *upper) idle(block string) bool { return u.idleWithin(block, 2) == seen }

// startedWithin waits for Claude to show its input box or work, for at most reads reads, and stops at a question.
// working says whether it saw Claude work.
func (u *upper) startedWithin(block string, reads int) (state int, working bool) {
	for i := 0; i < reads; i++ {
		if i > 0 && u.env.Clock.Sleep(u.ctx, between) != nil {
			return notYet, false
		}
		if l, ok := u.read(block); ok && l.asked {
			return asked, false
		} else if ok && l.started {
			return seen, l.working
		}
	}
	return notYet, false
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
