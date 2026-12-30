package overview

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/holtonma/hopper/cli/internal/gh"
	"github.com/holtonma/hopper/cli/internal/run"
)

// RunIssues is hopper board-issues OWNER/REPO [CURSOR]: one page of a repo's open issues, the newest first,
// with the cursor of the next page, as JSON for the board. It only reads. bin/hopper doesn't hand it over: the
// board runs it as this program.
func RunIssues(ctx context.Context, args []string, env run.Env) int {
	if len(args) < 1 || len(args) > 2 || !validRepo(args[0]) || len(args) == 2 && !validCursor(args[1]) {
		return env.Fail(run.Usage, "board-issues takes one owner/repo and, after the first page, its cursor.")
	}
	if !gh.Installed() {
		return env.Fail(run.Error, "gh is needed (https://cli.github.com).")
	}
	after := ""
	if len(args) == 2 {
		after = args[1]
	}
	page, err := gh.New(env).BoardIssues(ctx, args[0], after)
	if err != nil {
		return env.Fail(run.Error, fmt.Sprintf("couldn't read the open issues of %s (%v); check gh auth status and try again.", args[0], err))
	}
	text, err := json.Marshal(page)
	if err != nil {
		return env.Fail(run.Error, "couldn't put the issues together; run it again.")
	}
	if _, err := fmt.Fprintf(env.Stdout, "%s\n", text); err != nil {
		return env.Fail(run.Error, fmt.Sprintf("can't print the answer: %v.", err))
	}
	return run.OK
}

// validCursor is a page cursor as GitHub gives them: base64 letters, at most 256, never taken for an option.
func validCursor(text string) bool {
	if text == "" || len(text) > 256 || text[0] == '-' {
		return false
	}
	for _, c := range text {
		ok := c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '+' || c == '/' || c == '=' || c == '_' || c == '-'
		if !ok {
			return false
		}
	}
	return true
}
