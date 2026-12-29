// Package growth checks the rule that hopper gets no new shell (#288): lib/ and bin/ may not have more
// lines than on the base branch, unless a new file in scripts/shell-growth/ allows it and says why.
package growth

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/holtonma/hopper/cli/internal/checkout"
	"github.com/holtonma/hopper/cli/internal/run"
)

const reasons = "scripts/shell-growth"

var (
	shell = []string{"lib", "bin"}

	// The branch that depart's revert makes (revertBranch in cli/internal/train/revert.go).
	revertBranch = regexp.MustCompile(`^revert/[0-9]{8}-[0-9]+$`)
	reasonName   = regexp.MustCompile(`^[1-9][0-9]*-[a-z0-9]+(-[a-z0-9]+)*\.md$`)
	reasonText   = regexp.MustCompile(`^\+([1-9][0-9]{0,5})\n\n\s*\S`)
)

// errNoBase says that there is no commit to compare with.
var errNoBase = errors.New("there is no origin/main to compare the shell code with; fetch it and try again")

// Run checks the checkout that dir is in and returns the exit code.
func Run(ctx context.Context, dir string, env run.Env) int {
	message, err := check(ctx, dir, env.Getenv)
	if errors.Is(err, errNoBase) && env.Getenv("CI") == "" {
		message, err = "no origin/main to compare with here; skipping the check (CI runs it).", nil
	}
	out, code := env.Stdout, run.OK
	if err != nil {
		out, code, message = env.Stderr, run.Error, err.Error()
	}
	// There is nowhere left to say that this failed.
	_, _ = fmt.Fprintf(out, "shell-growth: %s\n", message)
	return code
}

func check(ctx context.Context, dir string, getenv func(string) string) (string, error) {
	// A revert of a train that removed shell brings it back. Were it refused, the bad train would stay on main.
	if branch := getenv("GITHUB_HEAD_REF"); revertBranch.MatchString(branch) {
		return branch + " reverts a train, so its shell code may grow.", nil
	}
	top, ok, err := checkout.Top(ctx, dir)
	if err != nil {
		return "", err
	}
	if !ok {
		return "", errors.New("this isn't a git checkout; run make lint in one")
	}
	base, err := findBase(ctx, top, getenv("GITHUB_BASE_REF") != "")
	if err != nil {
		return "", err
	}
	before, err := countAt(ctx, top, base)
	if err != nil {
		return "", err
	}
	now, err := countNow(ctx, top)
	if err != nil {
		return "", err
	}
	allowed, err := allowance(ctx, top, base)
	if err != nil {
		return "", err
	}
	was, is := sum(before), sum(now)
	if is-was <= allowed {
		return fmt.Sprintf("ok (%d lines of shell, %d on the base %.7s)", is, was, base), nil
	}
	var grew strings.Builder
	for _, name := range slices.Sorted(maps.Keys(now)) {
		if more := now[name] - before[name]; more > 0 {
			fmt.Fprintf(&grew, "\n  %s +%d", name, more)
		}
	}
	return "", fmt.Errorf("these files grew:%s\nshell grew by %d lines (%d to %d) and %d are allowed; write new behaviour in Go "+
		"(CLAUDE.md, \"No new shell\"), or, for a bug fix in a command still in shell or a hand-over to Go, "+
		"give the reason in %s/ (see its README.md)", grew.String(), is-was, was, is, allowed, reasons)
}

// findBase returns the commit that the work tree is compared with.
func findBase(ctx context.Context, top string, pullRequest bool) (string, error) {
	if pullRequest {
		return mergedInto(ctx, top)
	}
	base, ok, err := checkout.Ask(ctx, top, "merge-base", "HEAD", "refs/remotes/origin/main")
	if err != nil {
		return "", err
	}
	if !ok || base == "" {
		return "", errNoBase
	}
	return base, nil
}

// mergedInto returns the base of the pull request that CI checked out. HEAD is GitHub's merge of the two,
// so that is its first parent. The checkout is one commit deep: git only tells a parent from the commit's
// own text, and the parent itself must be fetched.
func mergedInto(ctx context.Context, top string) (string, error) {
	text, err := git(ctx, top, "cat-file", "-p", "HEAD")
	if err != nil {
		return "", err
	}
	head, _, _ := strings.Cut(text, "\n\n")
	var parents []string
	for line := range strings.Lines(head) {
		if sha, ok := strings.CutPrefix(line, "parent "); ok {
			parents = append(parents, strings.TrimSpace(sha))
		}
	}
	if len(parents) != 2 {
		return "", errors.New("HEAD isn't the merge commit that GitHub makes for a pull request; check out refs/pull/N/merge")
	}
	base := parents[0]
	if _, ok, err := checkout.Ask(ctx, top, "cat-file", "-e", base+"^{commit}"); ok || err != nil {
		return base, err
	}
	fetch := checkout.Git{Dir: top, Args: []string{"fetch", "-q", "--no-tags", "--depth=1", "origin", base},
		Env: []string{"GIT_TERMINAL_PROMPT=0"}, Limit: 2 * time.Minute, Writes: true}
	if err := fetch.Run(ctx); err != nil {
		return "", fmt.Errorf("couldn't fetch the base %.7s to compare with; run the job again: %w: %s", base, err, strings.TrimSpace(fetch.Said))
	}
	return base, nil
}

// countAt returns the number of lines of each shell file in a commit.
func countAt(ctx context.Context, top, commit string) (map[string]int, error) {
	g := checkout.Git{Dir: top, Args: append([]string{"grep", "-c", "-z", "-a", "--no-color", "-e", "", commit, "--"}, shell...)}
	if err := g.Run(ctx); err != nil && (g.Out != "" || g.Said != "" || errors.Is(err, checkout.ErrSlow) || ctx.Err() != nil) {
		return nil, fmt.Errorf("git couldn't count the lines at %.7s: %w: %s", commit, err, strings.TrimSpace(g.Said))
	} // else it found no lines at all, which it calls a failure too
	lines := map[string]int{}
	for rest := g.Out; rest != ""; {
		name, after, _ := strings.Cut(rest, "\x00")
		number, next, _ := strings.Cut(after, "\n")
		count, err := strconv.Atoi(number)
		if err != nil {
			return nil, fmt.Errorf("can't read git's count of the lines at %.7s: %w", commit, err)
		}
		lines[strings.TrimPrefix(name, commit+":")] = count
		rest = next
	}
	return lines, nil
}

// countNow does the same for the work tree. git grep --untracked would leave out a tracked file that
// someone's own ignore rules match, such as bin/.
func countNow(ctx context.Context, top string) (map[string]int, error) {
	names, err := present(ctx, top, shell...)
	if err != nil {
		return nil, err
	}
	lines := map[string]int{}
	for _, name := range names {
		text, err := os.ReadFile(filepath.Join(top, name))
		if err != nil {
			return nil, fmt.Errorf("can't count the lines of %s: %w", name, err)
		}
		lines[name] = bytes.Count(text, []byte("\n"))
		if len(text) > 0 && text[len(text)-1] != '\n' {
			lines[name]++
		}
	}
	return lines, nil
}

// present lists the plain files below folders that git has or would add.
func present(ctx context.Context, top string, folders ...string) ([]string, error) {
	out, err := git(ctx, top, append([]string{"ls-files", "-z", "-co", "--exclude-standard", "--"}, folders...)...)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, name := range split(out) {
		info, err := os.Lstat(filepath.Join(top, name))
		if errors.Is(err, os.ErrNotExist) {
			continue // deleted, but not staged
		}
		if err != nil {
			return nil, fmt.Errorf("can't look at %s: %w", name, err)
		}
		if info.Mode().IsRegular() {
			names = append(names, name)
		}
	}
	return names, nil
}

// allowance returns how many lines the reasons that the base doesn't have yet allow together.
func allowance(ctx context.Context, top, base string) (int, error) {
	out, err := git(ctx, top, "ls-tree", "-r", "-z", "--name-only", base, "--", reasons+"/")
	if err != nil {
		return 0, err
	}
	old := split(out)
	names, err := present(ctx, top, reasons)
	if err != nil {
		return 0, err
	}
	total := 0
	for _, name := range names {
		if name == reasons+"/README.md" || slices.Contains(old, name) {
			continue
		}
		if !reasonName.MatchString(strings.TrimPrefix(name, reasons+"/")) {
			return 0, fmt.Errorf("%s: name it <issue or PR number>-<slug>.md, with a-z, 0-9 and - in the slug", name)
		}
		text, err := os.ReadFile(filepath.Join(top, name))
		if err != nil {
			return 0, fmt.Errorf("can't read %s: %w", name, err)
		}
		found := reasonText.FindSubmatch(text)
		if found == nil {
			return 0, fmt.Errorf("%s: write +N (the lines of shell it allows) on the first line, then an empty line, then the reason", name)
		}
		lines, err := strconv.Atoi(string(found[1]))
		if err != nil {
			return 0, fmt.Errorf("%s: %w", name, err)
		}
		total += lines
	}
	return total, nil
}

func git(ctx context.Context, top string, args ...string) (string, error) {
	g := checkout.Git{Dir: top, Args: args}
	if err := g.Run(ctx); err != nil {
		return "", fmt.Errorf("git %s failed; check this checkout and try again: %w: %s", args[0], err, strings.TrimSpace(g.Said))
	}
	return g.Out, nil
}

// split takes apart a list in which each name ends in a NUL, and leaves out repeats: git lists a file
// with a merge conflict once for each side.
func split(list string) []string {
	if list == "" {
		return nil
	}
	return slices.Compact(strings.Split(strings.TrimSuffix(list, "\x00"), "\x00"))
}

func sum(lines map[string]int) int {
	total := 0
	for _, count := range lines {
		total += count
	}
	return total
}
