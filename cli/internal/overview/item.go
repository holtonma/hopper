package overview

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"

	"github.com/holtonma/hopper/cli/internal/gh"
	"github.com/holtonma/hopper/cli/internal/run"
)

// RunItem is hopper board-item OWNER/REPO NUMBER: an issue or a pull request with its text, newest comments
// and pull requests, as JSON for the board. It only reads. bin/hopper doesn't hand it over: the board runs
// it as this program.
func RunItem(ctx context.Context, args []string, env run.Env) int {
	if len(args) != 2 || !validRepo(args[0]) || validNumber(args[1]) == 0 {
		return env.Fail(run.Usage, "board-item takes one owner/repo and a number.")
	}
	if !gh.Installed() {
		return env.Fail(run.Error, "gh is needed (https://cli.github.com).")
	}
	item, err := gh.New(env).BoardItem(ctx, args[0], validNumber(args[1]))
	if err != nil {
		return env.Fail(run.Error, fmt.Sprintf("couldn't read %s#%s (%v); check gh auth status and try again.", args[0], args[1], err))
	}
	text, err := json.Marshal(item)
	if err != nil {
		return env.Fail(run.Error, "couldn't put the item together; run it again.")
	}
	if _, err := fmt.Fprintf(env.Stdout, "%s\n", text); err != nil {
		return env.Fail(run.Error, fmt.Sprintf("can't print the answer: %v.", err))
	}
	return run.OK
}

// maxNumber is the largest issue number the board asks for.
const maxNumber = 1_000_000_000

// validNumber is an issue number written in digits alone, from 1 to maxNumber, or 0.
func validNumber(text string) int {
	if text == "" || len(text) > 10 {
		return 0
	}
	for _, c := range text {
		if c < '0' || c > '9' {
			return 0
		}
	}
	n, err := strconv.Atoi(text)
	if err != nil || n < 1 || n > maxNumber {
		return 0
	}
	return n
}
