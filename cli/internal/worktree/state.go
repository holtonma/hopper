// Package worktree has hopper checkout-state (is this a clean place to start an issue?), hopper worktree (a
// fresh one for an issue or a pull request) and hopper worktree prune (which ones can go). None changes
// anyone's work: no stash, switch, reset or discard, and prune removes only what is safe elsewhere.
package worktree

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/holtonma/hopper/cli/internal/checkout"
	"github.com/holtonma/hopper/cli/internal/gh"
	"github.com/holtonma/hopper/cli/internal/jsontext"
	"github.com/holtonma/hopper/cli/internal/run"
)

const noGH = "gh is needed (https://cli.github.com)."

// state is what checkout-state says about a checkout.
type state struct {
	path, branch, main          string // branch is "" when detached, main when it isn't known
	detached, linked            bool
	staged, unstaged, untracked int
	ahead, behind               *int   // nil without an upstream
	issue                       string // what hopper worktree made it for, or ""
}

// RunState is hopper checkout-state.
func RunState(ctx context.Context, args []string, env run.Env) int {
	if !gh.Installed() {
		return env.Fail(run.Error, noGH)
	}
	dir, asJSON := "", false
	for _, arg := range args {
		switch {
		case arg == "--json":
			asJSON = true
		case strings.HasPrefix(arg, "-"):
			return env.Fail(run.Usage, "unknown option for checkout-state: "+arg+" (see hopper checkout-state --help)")
		case dir != "":
			return env.Fail(run.Usage, "checkout-state takes one folder.")
		default:
			dir = arg
		}
	}
	if dir == "" {
		dir = "."
	}
	top, ok, err := checkout.Top(ctx, dir)
	if err != nil {
		return env.Fail(run.Error, err.Error()+".")
	}
	if !ok {
		return env.Fail(run.Error, "not a git checkout: "+dir)
	}
	s, err := read(ctx, top)
	if err != nil {
		return env.Fail(run.Error, err.Error()+".")
	}
	if asJSON {
		return say(env, jsontext.Indent(s.public()))
	}
	return say(env, s.line())
}

// read asks git about the checkout whose top folder is top. An error is the sentence for the user,
// without its full stop.
func read(ctx context.Context, top string) (state, error) {
	s := state{path: top}
	branch, on, err := checkout.Ask(ctx, top, "symbolic-ref", "-q", "--short", "HEAD")
	if err != nil {
		return s, err
	}
	if s.detached = !on; on {
		s.branch = branch
	}
	if s.main, err = checkout.DefaultBranch(ctx, top); err != nil {
		return s, err
	}
	status := checkout.Git{Dir: top, Limit: 5 * time.Minute,
		Args: []string{"--no-optional-locks", "status", "--porcelain=v1", "-z", "--untracked-files=normal"}}
	if err := status.Run(ctx); errors.Is(err, checkout.ErrSlow) {
		return s, fmt.Errorf("git status took too long in %s; try again", top)
	} else if err != nil { // never clean
		return s, fmt.Errorf("can't read the git status of %s", top)
	}
	s.count(status.Out)
	counts, ok, err := checkout.Ask(ctx, top, "rev-list", "--left-right", "--count", "@{u}...HEAD")
	if err != nil {
		return s, err
	}
	// "<behind> <ahead>": the upstream is on the left.
	if sides := strings.Fields(counts); ok && len(sides) == 2 {
		behind, notBehind := strconv.Atoi(sides[0])
		ahead, notAhead := strconv.Atoi(sides[1])
		if notBehind == nil && notAhead == nil {
			s.behind, s.ahead = &behind, &ahead
		}
	}
	if s.branch != "" {
		if s.issue, ok, err = checkout.Ask(ctx, top, "config", "--get", "branch."+s.branch+".hopperIssue"); err != nil {
			return s, err
		} else if !ok {
			s.issue = ""
		}
	}
	main, err := checkout.IsMain(ctx, top)
	s.linked = !main
	return s, err
}

// count reads git status -z: one "XY path" for each path, where a rename or a copy has its old path as
// the next field.
func (s *state) count(status string) {
	fields := strings.Split(strings.TrimSuffix(status, "\x00"), "\x00")
	for i := 0; i < len(fields); i++ {
		if len(fields[i]) < 2 {
			continue
		}
		x, y := fields[i][0], fields[i][1]
		if x == '?' {
			s.untracked++
			continue
		}
		if x != ' ' {
			s.staged++
		}
		if y != ' ' {
			s.unstaged++
		}
		if strings.ContainsAny(fields[i][:2], "RC") {
			i++
		}
	}
}

func (s state) onDefault() bool { return s.branch != "" && s.branch == s.main }

func (s state) clean() bool { return s.staged+s.unstaged+s.untracked == 0 }

func (s state) ok() bool { return s.clean() && s.onDefault() && !s.detached && some(s.ahead) == 0 }

func some(count *int) int {
	if count == nil {
		return 0
	}
	return *count
}

func (s state) public() *jsontext.Object {
	text := func(t string) any {
		if t == "" {
			return nil
		}
		return string(jsontext.Clean([]byte(t)))
	}
	count := func(n *int) any {
		if n == nil {
			return nil
		}
		return *n
	}
	var o jsontext.Object
	o.Set("path", text(s.path))
	o.Set("branch", text(s.branch))
	o.Set("detached", s.detached)
	o.Set("default_branch", text(s.main))
	o.Set("staged", s.staged)
	o.Set("unstaged", s.unstaged)
	o.Set("untracked", s.untracked)
	o.Set("ahead", count(s.ahead))
	o.Set("behind", count(s.behind))
	o.Set("issue", text(s.issue))
	o.Set("linked_worktree", s.linked)
	o.Set("on_default", s.onDefault())
	o.Set("clean", s.clean())
	o.Set("ok", s.ok())
	return &o
}

// line is the state in one line.
func (s state) line() string {
	line := "ok: " + s.path + " is clean on " + s.branch
	if !s.ok() {
		line = "not ok: " + s.path + " is on " + s.branch
		if s.detached {
			line = "not ok: " + s.path + " is detached HEAD"
		}
		var parts []string
		if s.main == "" {
			parts = append(parts, "default branch unknown")
		} else if !s.onDefault() {
			parts = append(parts, "default "+s.main)
		}
		for _, part := range []struct {
			count int
			name  string
		}{{s.staged, "staged"}, {s.unstaged, "unstaged"}, {s.untracked, "untracked"}, {some(s.ahead), "ahead"}, {some(s.behind), "behind"}} {
			if part.count > 0 {
				parts = append(parts, strconv.Itoa(part.count)+" "+part.name)
			}
		}
		if len(parts) > 0 {
			line += "; " + strings.Join(parts, ", ")
		}
	}
	if s.issue != "" {
		line += " (made for " + s.issue + ")"
	}
	return string(jsontext.Clean([]byte(line)))
}

// say prints the answer on a line of its own.
func say(env run.Env, text string) int {
	if _, err := io.WriteString(env.Stdout, text+"\n"); err != nil {
		return env.Fail(run.Error, fmt.Sprintf("can't print the answer: %v.", err))
	}
	return run.OK
}
