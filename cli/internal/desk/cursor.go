package desk

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"regexp"
	"strconv"
	"strings"

	"github.com/holtonma/hopper/cli/internal/events"
	"github.com/holtonma/hopper/cli/internal/files"
	"github.com/holtonma/hopper/cli/internal/jsontext"
	"github.com/holtonma/hopper/cli/internal/run"
)

// The cursor is how far in the events log the desk got: the end that hopper events printed.

var cursorText = regexp.MustCompile(`^(0|[1-9][0-9]{0,17})$`)

func parseCursor(text string) (int64, bool) {
	if !cursorText.MatchString(text) {
		return 0, false
	}
	n, err := strconv.ParseInt(text, 10, 64)
	return n, err == nil
}

var errDamaged = errors.New("the cursor is damaged")

// savedCursor reads the saved cursor. The error is fs.ErrNotExist when there is none, or errDamaged.
func savedCursor(file string) (int64, error) {
	text, err := os.ReadFile(file)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, fs.ErrNotExist
	}
	n, ok := parseCursor(strings.TrimRight(string(text), "\n"))
	if err != nil || !ok {
		return 0, errDamaged
	}
	return n, nil
}

// logEnd is the end of the events log, from the only code that opens it. What is wrong goes to stderr.
func logEnd(ctx context.Context, env run.Env, stderr io.Writer) (int64, bool) {
	var out strings.Builder
	env.Stdout, env.Stderr = &out, stderr
	if events.Run(ctx, []string{"--end"}, env) != run.OK {
		return 0, false
	}
	return parseCursor(strings.TrimRight(out.String(), "\n"))
}

func runCursor(ctx context.Context, args []string, env run.Env) int {
	if len(args) > 1 {
		return env.Fail(run.Usage, "usage: hopper desk cursor [N]")
	}
	dir, err := folder(env)
	if err != nil {
		return env.Fail(run.Error, err.Error()+".")
	}
	file := dir + "/cursor"
	if len(args) == 0 {
		n, err := savedCursor(file)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			return env.Fail(run.Nothing, "no cursor is saved yet; hopper desk brief says where to go on from.")
		case err != nil:
			return env.Fail(run.Error, "the cursor in "+file+" is damaged; save one with hopper desk cursor N.")
		}
		return say(env, strconv.FormatInt(n, 10)+"\n")
	}
	n, ok := parseCursor(args[0])
	if !ok {
		return env.Fail(run.Usage, "desk cursor takes the end that hopper events printed, a number: "+args[0])
	}
	end, ok := logEnd(ctx, env, env.Stderr)
	if !ok {
		return env.Fail(run.Error, "can't read the end of the events log (see above), so the cursor wasn't saved.")
	}
	if n > end {
		return env.Fail(run.Error, fmt.Sprintf("the events log ends at %d, so a cursor of %d would hide events; save %d or less.", end, n, end))
	}
	if err := os.MkdirAll(dir, 0o777); err != nil {
		return env.Fail(run.Error, "can't create "+dir)
	}
	if err := files.Publish(file, args[0]+"\n"); err != nil {
		return env.Fail(run.Error, "can't write "+file)
	}
	return say(env, "saved: go on from event "+args[0]+"\n")
}

// cursorJSON is {saved, end, from}, and error when the log's end or the saved cursor can't be read. With a
// damaged cursor the desk starts at the log's beginning: it may repeat a push, but never lose one.
func cursorJSON(ctx context.Context, env run.Env, dir string) *jsontext.Object {
	var saved, end, from any
	var problems []string
	n, err := savedCursor(dir + "/cursor")
	damaged := errors.Is(err, errDamaged)
	if damaged {
		problems = append(problems, "the saved cursor in "+dir+"/cursor is damaged, so go on from event 0, the log's beginning, and save a new one with hopper desk cursor N.")
	}
	if err == nil {
		saved = n
	}
	last, ok := logEnd(ctx, env, io.Discard)
	if ok {
		end = last
	} else {
		problems = append(problems, "can't read the events log; run hopper events --end on that machine to see why.")
	}
	switch {
	case damaged:
		from = 0
	case ok && (saved == nil || n > last):
		from = end
	default:
		from = saved
	}
	o := object("saved", saved, "end", end, "from", from)
	if len(problems) > 0 {
		o.Set("error", strings.Join(problems, " Also: "))
	}
	return o
}
