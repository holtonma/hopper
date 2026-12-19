package checkout

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/holtonma/hopper/cli/internal/jsontext"
	"github.com/holtonma/hopper/cli/internal/proc"
	"github.com/holtonma/hopper/cli/internal/run"
)

// Git is a run of git in a checkout. Its messages are in Said, not on the user's screen.
type Git struct {
	Dir   string
	Args  []string
	Env   []string      // settings (NAME=value) besides the process's own
	Limit time.Duration // how long it may take; a minute when 0
	// Writes says that it changes something. At the limit it then gets a moment to clean up.
	Writes bool

	Out, Said string
}

// ErrSlow says that git was stopped because it took too long.
var ErrSlow = errors.New("git took too long")

// Run runs it. An error is ErrSlow, the reason why ctx ended, or that of a git that failed.
func (g *Git) Run(ctx context.Context) error {
	var said bytes.Buffer
	cmd := proc.Cmd{Name: "git", Args: append([]string{"-C", g.Dir}, g.Args...), Env: g.Env, Stderr: &said, Timeout: g.Limit}
	if cmd.Timeout == 0 {
		cmd.Timeout = time.Minute
	}
	if g.Writes {
		cmd.Stop = 10 * time.Second
	}
	out, err := proc.Run(ctx, cmd)
	g.Out, g.Said = string(out), said.String()
	if errors.Is(err, proc.ErrTimeout) {
		return ErrSlow
	}
	return err
}

// Ask asks git about dir, and returns its answer without the line ends at the end. ok is false when git
// has no answer. A git that takes too long is an error: going on without its answer could be wrong.
func Ask(ctx context.Context, dir string, args ...string) (out string, ok bool, err error) {
	g := Git{Dir: dir, Args: args}
	err = g.Run(ctx)
	if errors.Is(err, ErrSlow) || ctx.Err() != nil {
		return "", false, fmt.Errorf("git didn't answer in %s; check that folder and try again", dir)
	}
	return strings.TrimRight(g.Out, "\n"), err == nil, nil
}

// Top returns the top folder of the checkout that dir is in, without links in it. ok is false when dir
// isn't in one. Only git's own line end is taken off: what is left without another can be the folder of
// another repo.
func Top(ctx context.Context, dir string) (top string, ok bool, err error) {
	g := Git{Dir: dir, Args: []string{"rev-parse", "--show-toplevel"}}
	err = g.Run(ctx)
	if errors.Is(err, ErrSlow) || ctx.Err() != nil {
		return "", false, fmt.Errorf("git didn't answer in %s; check that folder and try again", dir)
	}
	top = strings.TrimSuffix(g.Out, "\n")
	if err != nil || top == "" {
		return "", false, nil
	}
	top, err = Physical(top)
	return top, err == nil, err
}

// DefaultBranch returns the default branch of a checkout (main, master, ...), from origin/HEAD, else
// origin/main or origin/master; "" when there is none of these. It doesn't use the network. default_branch in
// lib/hopper/cmd_checkout.sh is the same.
func DefaultBranch(ctx context.Context, dir string) (string, error) {
	ref, ok, err := Answer(ctx, dir, "symbolic-ref", "-q", "--short", "refs/remotes/origin/HEAD")
	if err != nil {
		return "", err
	}
	if ok && ref != "" {
		return strings.TrimPrefix(ref, "origin/"), nil
	}
	for _, branch := range []string{"main", "master"} {
		if _, ok, err = Answer(ctx, dir, "rev-parse", "-q", "--verify", "refs/remotes/origin/"+branch); ok || err != nil {
			return branch, err
		}
	}
	return "", nil
}

// IsMain says whether dir is a repo's main checkout: its git folder is the one that all its
// worktrees share (true with --separate-git-dir too). It isn't when git can't say.
func IsMain(ctx context.Context, dir string) (bool, error) {
	out, ok, err := Ask(ctx, dir, "rev-parse", "--git-dir", "--git-common-dir")
	if !ok || err != nil {
		return false, err
	}
	lines := strings.Split(out, "\n")
	if len(lines) != 2 || lines[0] == "" || lines[1] == "" {
		return false, nil
	}
	for i, path := range lines {
		if !filepath.IsAbs(path) {
			path = dir + "/" + path
		}
		if lines[i], err = Physical(path); err != nil {
			return false, nil // an old git repeats the options that it doesn't know
		}
	}
	return lines[0] == lines[1], nil
}

// Answer asks git about dir like Ask, for a decision that a wrong "no" would make unsafe. ok is false only
// when git says no, which is exit code 1 of config --get, symbolic-ref -q, rev-parse -q --verify and
// merge-base --is-ancestor. Every other failure is an error: a broken config, a git that was killed or
// couldn't start, or one that takes too long.
func Answer(ctx context.Context, dir string, args ...string) (out string, ok bool, err error) {
	g := Git{Dir: dir, Args: args}
	err = g.Run(ctx)
	var exit interface{ ExitCode() int }
	switch {
	case err == nil:
		return strings.TrimRight(g.Out, "\n"), true, nil
	case errors.Is(err, ErrSlow) || ctx.Err() != nil:
		return "", false, fmt.Errorf("git didn't answer in %s; check that folder and try again", dir)
	case errors.As(err, &exit) && exit.ExitCode() == 1:
		return "", false, nil
	}
	return "", false, fmt.Errorf("git %s failed in %s; check that folder and try again", args[0], dir)
}

// NoPrompt is the environment for a git that asks the user nothing. ssh is told so only when the user hasn't
// chosen an ssh command of their own (GIT_SSH_COMMAND or core.sshCommand), so that their key setup still
// works. no_prompt_env in lib/hopper/cmd_checkout.sh is the same.
func NoPrompt(ctx context.Context, env run.Env, dir string) ([]string, error) {
	vars := []string{"GIT_TERMINAL_PROMPT=0"}
	if env.Getenv("GIT_SSH_COMMAND") == "" {
		own, _, err := Ask(ctx, dir, "config", "--get", "core.sshCommand")
		if err != nil {
			return nil, err
		}
		if own == "" {
			vars = append(vars, "GIT_SSH_COMMAND=ssh -o BatchMode=yes -o ConnectTimeout=10")
		}
	}
	return vars, nil
}

// OriginOf returns the repo of a folder's origin on GitHub, in lower case, or "".
func OriginOf(ctx context.Context, dir string) (string, error) {
	url, ok, err := Ask(ctx, dir, "config", "--get", "remote.origin.url")
	if !ok || err != nil {
		return "", err
	}
	return jsontext.Lower(Origin(url)), nil
}
