package train

import (
	"bytes"
	"context"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/holtonma/hopper/cli/internal/checkout"
	"github.com/holtonma/hopper/cli/internal/jsontext"
	"github.com/holtonma/hopper/cli/internal/proc"
	"github.com/holtonma/hopper/cli/internal/run"
)

// A train's environment: the settings' env, what the repo's commands and git hooks need. Only the commands that run
// in the release folder get it, never hopper's own process. With no settings read, it is only HOPPER_SLOT, which says
// who runs them: a repo can give its train and each lane their own test database or port. use_train_env in
// lib/hopper/cmd_depart.sh is the same, for depart until #345.

// gitWithin is how long a git in the release folder may take: it can run the repo's hooks.
const gitWithin = time.Hour

// testVars are hopper's own settings for a run of the tests; nothing else sees them.
var testVars = []string{"HOPPER_FAILED_TESTS", "HOPPER_RETRY_TESTS"}

type trainEnv struct {
	env  run.Env
	path []string // path_prepend, in order
	set  []string // NAME=value
}

// Each git runs as "git", found on hopper's own PATH, never on path_prepend: a program's lookup uses this process's
// PATH, not the one it gets (os/exec).

// expandTilde turns a leading ~ into the home folder, as expand_tilde does.
func expandTilde(env run.Env, word string) string {
	if word == "~" {
		return env.Getenv("HOME")
	}
	if rest, ok := strings.CutPrefix(word, "~/"); ok {
		return env.Getenv("HOME") + "/" + rest
	}
	return word
}

// newTrainEnv reads the env of settings, which may be nil.
func newTrainEnv(env run.Env, s *jsontext.Object) *trainEnv {
	e := &trainEnv{env: env}
	if s == nil {
		return e
	}
	vars := jsontext.Child(s, "env")
	if list, ok := vars.Get("path_prepend").([]any); ok {
		for _, v := range list {
			if text := jsontext.Text(v); text != "" {
				e.path = append(e.path, expandTilde(env, text))
			}
		}
	}
	set := jsontext.Child(vars, "set")
	for _, key := range set.Keys() {
		e.set = append(e.set, key+"="+expandTilde(env, jsontext.Text(set.Get(key))))
	}
	return e
}

// pathValue is the PATH that the train's commands get.
func (e *trainEnv) pathValue() string {
	path := ""
	for _, folder := range e.path {
		path += folder + ":"
	}
	return path + e.env.Getenv("PATH")
}

// vars are the settings that a command in the train's environment gets on top of hopper's own. failed and retry are
// the lists of failed tests, for the tests only.
func (e *trainEnv) vars(failed, retry string) []string {
	var vars []string
	if len(e.path) > 0 {
		vars = append(vars, "PATH="+e.pathValue())
	}
	vars = append(vars, e.set...)
	if failed != "" {
		vars = append(vars, "HOPPER_FAILED_TESTS="+failed)
	}
	if retry != "" {
		vars = append(vars, "HOPPER_RETRY_TESTS="+retry)
	}
	return append(vars, "HOPPER_SLOT=train") // last: also over a lane's, when assemble runs in its pane
}

// hopperOnly are the settings hopper gives its own program alone (cli_exec in lib/hopper/go.sh). In shell they
// weren't exported, so nothing a train runs saw them: not its tests, and not a git hook or filter (#355).
var hopperOnly = []string{"HOPPER_HOME"}

// unset are the settings a command in the train's environment doesn't get: hopperOnly, and another run's lists of
// failed tests, when hopper itself is being tested, unless this one has its own. The train's own set comes after.
func (e *trainEnv) unset(failed, retry string) []string {
	names := slices.Clone(hopperOnly)
	if failed == "" {
		names = append(names, testVars[0])
	}
	if retry == "" {
		names = append(names, testVars[1])
	}
	return names
}

// run runs git in dir with the train's environment, for whatever can run a hook or a filter. What it prints goes to
// stdout, or is returned when that is nil; what it says goes to stderr, or nowhere when that is nil.
func (e *trainEnv) run(ctx context.Context, dir string, stdout, stderr io.Writer, extra []string, args ...string) (string, error) {
	var answer bytes.Buffer
	cmd := proc.Cmd{
		Name: "git", Args: append([]string{"-C", dir}, args...), Env: append(e.vars("", ""), extra...), Unset: e.unset("", ""),
		Timeout: gitWithin, Stop: 10 * time.Second, Stdin: strings.NewReader(""), Stdout: stdout, Stderr: stderr,
	}
	if stdout == nil {
		cmd.Stdout = &answer
	}
	_, err := proc.Run(ctx, cmd)
	return strings.TrimRight(answer.String(), "\n"), err
}

// gitIn is train_git: git in dir with the train's environment, all it prints to out (or nowhere).
func (e *trainEnv) gitIn(ctx context.Context, dir string, out io.Writer, args ...string) error {
	if out == nil {
		out = io.Discard
	}
	_, err := e.run(ctx, dir, out, out, nil, args...)
	return err
}

// gitAnswer is train_git whose answer is wanted; what it says goes to stderr (or nowhere).
func (e *trainEnv) gitAnswer(ctx context.Context, dir string, stderr io.Writer, args ...string) (string, error) {
	return e.run(ctx, dir, nil, stderr, nil, args...)
}

// noPrompt is no_prompt_env: a git that asks for nothing.
func (e *trainEnv) noPrompt(ctx context.Context, dir string) []string {
	extra, err := checkout.NoPrompt(ctx, e.env, dir)
	if err != nil {
		return []string{"GIT_TERMINAL_PROMPT=0", "GIT_SSH_COMMAND=ssh -o BatchMode=yes -o ConnectTimeout=10"}
	}
	return extra
}

// origin is git_origin: git in dir against origin, never asking for a password, all it prints to out (or nowhere).
func (e *trainEnv) origin(ctx context.Context, dir string, out io.Writer, args ...string) error {
	if out == nil {
		out = io.Discard
	}
	_, err := e.run(ctx, dir, out, out, e.noPrompt(ctx, dir), args...)
	return err
}

// originAnswer is git_origin whose answer is wanted; what it says goes to stderr (or nowhere).
func (e *trainEnv) originAnswer(ctx context.Context, dir string, stderr io.Writer, args ...string) (string, error) {
	return e.run(ctx, dir, nil, stderr, e.noPrompt(ctx, dir), args...)
}
