package overview

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/holtonma/hopper/cli/internal/gh"
	"github.com/holtonma/hopper/cli/internal/run"
)

// RunPulls is hopper board-pulls OWNER/REPO: a repo's open pull requests, with their checks and review, as
// JSON for the board. It only reads. bin/hopper doesn't hand it over: the board runs it as this program.
func RunPulls(ctx context.Context, args []string, env run.Env) int {
	if len(args) != 1 || !validRepo(args[0]) {
		return env.Fail(run.Usage, "board-pulls takes one owner/repo.")
	}
	if !gh.Installed() {
		return env.Fail(run.Error, "gh is needed (https://cli.github.com).")
	}
	pulls, err := gh.New(env).BoardPulls(ctx, args[0])
	if err != nil {
		return env.Fail(run.Error, fmt.Sprintf("couldn't read the open pull requests of %s (%v); check gh auth status and try again.", args[0], err))
	}
	text, err := json.Marshal(pulls)
	if err != nil {
		return env.Fail(run.Error, "couldn't put the pull requests together; run it again.")
	}
	if _, err := fmt.Fprintf(env.Stdout, "%s\n", text); err != nil {
		return env.Fail(run.Error, fmt.Sprintf("can't print the answer: %v.", err))
	}
	return run.OK
}
