package worktree

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/holtonma/hopper/cli/internal/checkout"
	"github.com/holtonma/hopper/cli/internal/config"
	"github.com/holtonma/hopper/cli/internal/gh"
	"github.com/holtonma/hopper/cli/internal/refs"
	"github.com/holtonma/hopper/cli/internal/run"
)

// How long git may take. Adding a worktree can run the user's own hooks.
const (
	fetchLimit = 10 * time.Minute
	addLimit   = 30 * time.Minute
)

// maker is one run of hopper worktree.
type maker struct {
	env    run.Env
	client *gh.Client
	ref    refs.Ref
	base   string // the checkout that the worktree is added to
	path   string // the new worktree
	// how long git may take, shorter in tests
	fetchWithin, addWithin time.Duration
}

// problem is an error that ends the command, with its sentence and its exit code.
type problem struct {
	code int
	text string
}

func (p *problem) Error() string { return p.text }

func failed(format string, args ...any) error {
	return &problem{run.Error, fmt.Sprintf(format, args...)}
}

func usage(format string, args ...any) error {
	return &problem{run.Usage, fmt.Sprintf(format, args...)}
}

// Run is hopper worktree, and hopper worktree prune (see prune.go): a fresh worktree for an issue, beside the base checkout, on a new branch from an
// up-to-date origin/<default>. An issue that has an open pull request, and a pull request, get one on
// the pull request's branch. It prints only the worktree's path.
func Run(ctx context.Context, args []string, env run.Env) int {
	if len(args) > 0 && args[0] == "prune" {
		return runPrune(ctx, args[1:], env)
	}
	m := maker{env: env, fetchWithin: fetchLimit, addWithin: addLimit}
	err := m.run(ctx, args)
	if err == nil {
		return say(env, m.path)
	}
	if p, ok := errors.AsType[*problem](err); ok {
		return env.Fail(p.code, p.text)
	}
	return env.Fail(run.Error, err.Error()+".")
}

func (m *maker) run(ctx context.Context, args []string) error {
	if !gh.Installed() {
		return failed(noGH)
	}
	var text, dir string
	for ; len(args) > 0; args = args[1:] {
		switch arg := args[0]; {
		case arg == "--dir":
			if len(args) < 2 {
				return usage("--dir needs a folder.")
			}
			dir = args[1]
			args = args[1:]
		case strings.HasPrefix(arg, "-"):
			return usage("unknown option for worktree: %s (see hopper worktree --help)", arg)
		case text != "":
			return usage("worktree takes one issue ref.")
		default:
			text = arg
		}
	}
	if text == "" {
		return usage("usage: hopper worktree REF [--dir DIR]")
	}
	m.client = gh.New(m.env)
	var err error
	if m.ref, err = refs.Parse(text, func() (string, error) { return m.client.CurrentRepo(ctx) }); err != nil {
		return usage("%s", err)
	}
	if err := m.findBase(ctx, dir); err != nil {
		return err
	}
	number := strconv.Itoa(m.ref.Number)
	pull := m.client.IsPull(ctx, m.ref.Repo, number)
	title, err := m.client.IssueTitle(ctx, m.ref.Repo, number)
	if err != nil {
		return failed("can't read %s. Check the ref and gh auth status.", m.ref)
	}
	name := checkout.Name(m.ref, title)
	m.path = filepath.Join(filepath.Dir(m.base), name)
	if _, err := os.Stat(m.path); err == nil {
		return failed("%s already exists. Use it, or remove it first.", m.path)
	}
	if pull {
		// On the pull request's own branch, so that what is reviewed there and pushed is its head.
		branch, fork, err := m.client.PullHead(ctx, m.ref.Repo, number)
		if err != nil {
			return failed("can't read %s's branch. Check the ref and gh auth status.", m.ref)
		}
		if fork {
			return failed("%s is from a fork; PRs from forks can't be worked here. Ask the owner.", m.ref)
		}
		return m.onBranch(ctx, branch, m.ref.String())
	}
	// A lane must never start a second pull request for an issue that has one.
	pulls, err := m.client.IssuePulls(ctx, m.ref.Repo, number)
	if err != nil {
		return failed("can't tell whether %s has an open PR; check gh auth status and try again.", m.ref)
	}
	if open := gh.OpenPulls(m.ref.Repo, pulls); len(open) > 0 {
		if len(open) > 1 {
			m.env.Note(fmt.Sprintf("%s has %d open PRs; using the newest, %s.", m.ref, len(open), open[0].Ref()))
		}
		branch := ""
		if open[0].HeadRefName != nil {
			branch = *open[0].HeadRefName
		}
		return m.onBranch(ctx, branch, open[0].Ref())
	}
	return m.onNew(ctx, name)
}

// findBase sets base: the top of the checkout at dir, or else of the one that hopper where gives.
func (m *maker) findBase(ctx context.Context, dir string) error {
	if dir == "" {
		cfg, err := config.Load(m.env)
		if err != nil {
			return failed("%s", err)
		}
		dir, err = checkout.Find(ctx, m.env, cfg, m.ref.Repo)
		if errors.Is(err, checkout.ErrNone) {
			return &problem{run.Nothing, err.Error() + "."}
		} else if err != nil {
			return failed("%s", err)
		}
	}
	top, ok, err := checkout.Top(ctx, dir)
	if err != nil {
		return err
	}
	if !ok {
		return failed("not a git checkout: %s", dir)
	}
	if strings.Contains(top, "\n") {
		return failed("the checkout of %s has a line end in its path, which hopper can't use; rename the folder.", m.ref.Repo)
	}
	m.base = top
	return nil
}

// has says whether the base has a ref.
func (m *maker) has(ctx context.Context, ref string) (bool, error) {
	_, ok, err := checkout.Ask(ctx, m.base, "rev-parse", "-q", "--verify", ref)
	return ok, err
}

// onBranch makes the worktree on the branch of the pull request pull, from origin. A local branch of that
// name is used only when it is at or behind origin's.
func (m *maker) onBranch(ctx context.Context, branch, pull string) error {
	usable := false
	if branch != "" {
		var err error
		if _, usable, err = checkout.Ask(ctx, ".", "check-ref-format", "--branch", branch); err != nil {
			return err
		}
	}
	if !usable {
		return failed("%s's branch name isn't usable here: %s", pull, branch)
	}
	local, remote := "refs/heads/"+branch, "refs/remotes/origin/"+branch
	if err := m.fetch(ctx, "+"+local+":"+remote); errors.Is(err, checkout.ErrSlow) {
		return failed("git took more than %s to fetch %s from origin into %s, so hopper stopped it. Check your network, then try again.",
			m.fetchWithin, branch, m.base)
	} else if err != nil {
		return failed("couldn't fetch %s from origin. Check your network and access, then try again.", branch)
	}
	exists, err := m.has(ctx, local)
	if err != nil {
		return err
	}
	if exists {
		trees, _, err := checkout.Ask(ctx, m.base, "worktree", "list", "--porcelain")
		if err != nil {
			return err
		}
		if slices.Contains(strings.Split(trees, "\n"), "branch "+local) {
			return failed("the branch %s is already checked out in another worktree. Use that one.", branch)
		}
		if _, behind, err := checkout.Ask(ctx, m.base, "merge-base", "--is-ancestor", local, remote); err != nil {
			return err
		} else if !behind {
			return failed("the local branch %s has commits that aren't on origin. Push or remove them first.", branch)
		}
		forward := checkout.Git{Dir: m.base, Args: []string{"branch", "-q", "-f", branch, "origin/" + branch}, Writes: true}
		if forward.Run(ctx) != nil {
			return failed("couldn't fast-forward the local branch %s.", branch)
		}
		err = m.add(ctx, branch, m.path, branch)
		if err != nil {
			return err
		}
	} else if err := m.add(ctx, branch, "-b", branch, m.path, "origin/"+branch); err != nil {
		return err
	}
	upstream := checkout.Git{Dir: m.path, Args: []string{"branch", "-q", "--set-upstream-to=origin/" + branch}, Writes: true}
	if upstream.Run(ctx) != nil {
		return failed("made %s, but couldn't set its upstream to origin/%s.", m.path, branch)
	}
	if err := m.record(ctx, branch); err != nil {
		return err
	}
	m.env.Note(fmt.Sprintf("new worktree %s on %s, the branch of %s", m.path, branch, pull))
	return nil
}

// onNew makes the worktree on a new branch from origin's default branch.
func (m *maker) onNew(ctx context.Context, name string) error {
	main, err := checkout.DefaultBranch(ctx, m.base)
	if err != nil {
		return err
	}
	if main == "" {
		return failed("can't tell the default branch of %s; run git remote set-head origin --auto there.", m.base)
	}
	if exists, err := m.has(ctx, "refs/heads/"+name); err != nil {
		return err
	} else if exists {
		return failed("the branch %s already exists in %s. Use it, or delete it first.", name, m.base)
	}
	if err := m.fetch(ctx, main); errors.Is(err, checkout.ErrSlow) {
		m.env.Note(fmt.Sprintf("git took more than %s to fetch origin/%s, so hopper stopped it; starting from the local copy, which may be behind.",
			m.fetchWithin, main))
	} else if err != nil {
		m.env.Note(fmt.Sprintf("couldn't fetch origin/%s; starting from the local copy, which may be behind.", main))
	}
	start := "origin/" + main
	if exists, err := m.has(ctx, "refs/remotes/"+start); err != nil {
		return err
	} else if !exists {
		return failed("%s has no %s to start from. Fetch it, then try again.", m.base, start)
	}
	if err := m.add(ctx, name, "--no-track", "-b", name, m.path, start); err != nil {
		return err
	}
	if err := m.record(ctx, name); err != nil {
		return err
	}
	m.env.Note(fmt.Sprintf("new worktree %s on %s, from %s", m.path, name, start))
	return nil
}

// fetch fetches from origin without asking the user anything.
func (m *maker) fetch(ctx context.Context, what string) error {
	env, err := noPrompt(ctx, m.env, m.base)
	if err != nil {
		return err
	}
	g := checkout.Git{Dir: m.base, Args: []string{"fetch", "-q", "origin", what}, Env: env, Limit: m.fetchWithin, Writes: true}
	return g.Run(ctx)
}

// noPrompt is the environment for a git that asks the user nothing. ssh is told so only when the user hasn't
// chosen an ssh command of their own (GIT_SSH_COMMAND or core.sshCommand), so that their key setup still
// works. no_prompt_env in lib/hopper/cmd_checkout.sh is the same.
func noPrompt(ctx context.Context, env run.Env, dir string) ([]string, error) {
	vars := []string{"GIT_TERMINAL_PROMPT=0"}
	if env.Getenv("GIT_SSH_COMMAND") == "" {
		own, _, err := checkout.Ask(ctx, dir, "config", "--get", "core.sshCommand")
		if err != nil {
			return nil, err
		}
		if own == "" {
			vars = append(vars, "GIT_SSH_COMMAND=ssh -o BatchMode=yes -o ConnectTimeout=10")
		}
	}
	return vars, nil
}

// add runs git worktree add, for a worktree on branch.
func (m *maker) add(ctx context.Context, branch string, args ...string) error {
	g := checkout.Git{Dir: m.base, Args: append([]string{"worktree", "add", "-q"}, args...), Limit: m.addWithin, Writes: true}
	err := g.Run(ctx)
	if errors.Is(err, checkout.ErrSlow) {
		return failed("git took more than %s to create the worktree %s, so hopper stopped it. Look at what is left of that folder and of the branch %s in %s, and remove them before you try again.",
			m.addWithin, m.path, branch, m.base)
	}
	if err != nil {
		why, _, _ := strings.Cut(g.Said, "\n")
		return failed("git couldn't create the worktree %s: %s", m.path, why)
	}
	return nil
}

// record keeps what the worktree is for, for checkout-state.
func (m *maker) record(ctx context.Context, branch string) error {
	g := checkout.Git{Dir: m.path, Args: []string{"config", "branch." + branch + ".hopperIssue", m.ref.String()}, Writes: true}
	if g.Run(ctx) != nil {
		return failed("made %s, but couldn't record which issue it is for.", m.path)
	}
	return nil
}
