// Package ci decides how much of the test suite a CI run needs on a Mac (#362): the full suite on a train's release
// PR, and a short run on an ordinary pull request. cmd/ci runs it in .github/workflows/ci.yml.
//
//	ci plan                  what this run's Mac jobs do: tested=, full= and why= lines for $GITHUB_OUTPUT
//	ci repeats SHA BRANCH    true when a full run already passed on exactly the files of SHA, a merge into BRANCH
//	ci macos-tests OUT       the tests of test/macos-tests, for HOPPER_RETRY_TESTS
//	ci bash-parse            /bin/bash -n on every shell script
package ci

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/holtonma/hopper/cli/internal/checkout"
	"github.com/holtonma/hopper/cli/internal/gh"
	"github.com/holtonma/hopper/cli/internal/proc"
	"github.com/holtonma/hopper/cli/internal/run"
)

const usage = "usage: ci plan | ci repeats SHA BRANCH | ci macos-tests OUT | ci bash-parse"

// gitTime is how long one git command may take.
const gitTime = 2 * time.Minute

// Run runs the command that args name, in the checkout that dir is in, and returns its exit code.
func Run(ctx context.Context, dir string, args []string, env run.Env) int {
	if len(args) == 0 {
		return say(env, run.Usage, usage)
	}
	root, ok, err := checkout.Top(ctx, dir)
	if err != nil || !ok {
		return say(env, run.Error, "run ci in a checkout of the repo; git couldn't find one.")
	}
	switch args[0] {
	case "plan":
		if len(args) != 1 {
			return say(env, run.Usage, usage)
		}
		return planCommand(ctx, root, env)
	case "repeats":
		if len(args) != 3 || !sha40.MatchString(args[1]) || args[2] == "" || env.Getenv("GITHUB_REPOSITORY") == "" {
			return say(env, run.Usage, "give one full commit SHA and its branch, and set GITHUB_REPOSITORY to OWNER/REPO.")
		}
		_, _ = fmt.Fprintln(env.Stdout, repeats(ctx, root, gh.New(env), env, env.Getenv("GITHUB_REPOSITORY"), args[1], args[2]))
		return run.OK
	case "macos-tests":
		if len(args) != 2 || args[1] == "" {
			return say(env, run.Usage, usage)
		}
		return macosCommand(root, args[1], env)
	case "bash-parse":
		if len(args) != 1 {
			return say(env, run.Usage, usage)
		}
		return bashParse(ctx, root, env)
	}
	return say(env, run.Usage, usage)
}

// say tells the user one sentence on stderr and returns code.
func say(env run.Env, code int, message string) int {
	note(env, message)
	return code
}

func note(env run.Env, message string) {
	// There is nowhere left to say that this failed.
	_, _ = fmt.Fprintf(env.Stderr, "ci: %s\n", message)
}

// git runs git in root and returns what it printed, without the line end at the end.
func git(ctx context.Context, root string, args ...string) (string, error) {
	out, err := proc.Run(ctx, proc.Cmd{Name: "git", Args: args, Dir: root, Timeout: gitTime})
	return strings.TrimRight(string(out), "\n"), err
}
