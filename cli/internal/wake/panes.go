package wake

import (
	"context"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/holtonma/hopper/cli/internal/jsontext"
	"github.com/holtonma/hopper/cli/internal/proc"
	"github.com/holtonma/hopper/cli/internal/run"
)

var wholeSeconds = regexp.MustCompile(`^[1-9][0-9]{0,3}$`)

// showPanes is wake panes SECONDS, for hopper desk and not for users: what the panes named on stdin, one
// block per line, are doing. It prints {BLOCK: STATE}, or null without rex. SECONDS is how long rex may
// take for each answer.
func showPanes(ctx context.Context, args []string, env run.Env) int {
	if len(args) != 1 || !wholeSeconds.MatchString(args[0]) {
		return env.Fail(run.Usage, "wake panes takes the seconds that rex may take for an answer, from 1 to 9999, and the blocks on stdin.")
	}
	seconds, err := strconv.Atoi(args[0])
	if err != nil {
		return env.Fail(run.Usage, err.Error()+".")
	}
	text, err := io.ReadAll(env.Stdin)
	if err != nil {
		return env.Fail(run.Error, fmt.Sprintf("can't read the blocks on stdin: %v.", err))
	}
	if !proc.Find("rex") {
		return say(env, "null")
	}
	var blocks []string
	for block := range strings.Lines(string(text)) {
		block = strings.TrimSuffix(block, "\n")
		if block != "" && !slices.Contains(blocks, block) {
			blocks = append(blocks, block)
		}
	}
	// All at once, so that one pane whose rex hangs doesn't hold up the others.
	states := make([]string, len(blocks))
	var asked sync.WaitGroup
	for i, block := range blocks {
		asked.Add(1)
		go func() {
			defer asked.Done()
			states[i] = paneState(ctx, block, time.Duration(seconds)*time.Second)
		}()
	}
	asked.Wait()
	answer := &jsontext.Object{}
	for i, block := range blocks {
		answer.Set(block, states[i])
	}
	return say(env, jsontext.Compact(answer))
}

// paneState is what a pane is doing: working, idle, waiting (at a prompt), gone or unknown.
func paneState(ctx context.Context, block string, limit time.Duration) string {
	captured, problem := capture(ctx, block, limit)
	if problem != nil {
		if problem.notFound {
			return "gone"
		}
		return "unknown"
	}
	status := programStatus(ctx, block, limit)
	switch {
	case status == "working":
		return "working"
	case busy(status):
		return "waiting"
	case status != "":
		return "idle"
	}
	// No report: what the screen shows.
	scr := readScreen(captured)
	switch {
	case scr.auto:
		return "working"
	case scr.prompt:
		return "idle"
	}
	return "unknown"
}
