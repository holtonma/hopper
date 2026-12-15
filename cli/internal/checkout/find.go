// Package checkout knows where a repo is checked out on this machine, and how work on an issue is
// named.
package checkout

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/holtonma/hopper/cli/internal/config"
	"github.com/holtonma/hopper/cli/internal/jsontext"
	"github.com/holtonma/hopper/cli/internal/proc"
	"github.com/holtonma/hopper/cli/internal/refs"
	"github.com/holtonma/hopper/cli/internal/run"
)

// ErrNone says that a repo has no checkout here.
var ErrNone = errors.New("no local checkout")

// Find returns the absolute path of the local checkout of a repo. One that the config names wins. Of
// several main checkouts, one named like the repo wins, else the first in the order of the roots and
// then of the names (app-lane1 sorts before app). A linked worktree is used only when there is no main
// checkout, and the user is told. A release folder never is. An error is the sentence for the user,
// without its full stop; it is ErrNone when there is no checkout.
func Find(ctx context.Context, env run.Env, cfg *config.Config, repo string) (string, error) {
	if dir, _ := cfg.Checkout(repo); dir != "" {
		dir = cfg.ExpandTilde(dir)
		if !isDir(dir) {
			return "", fmt.Errorf("the checkout set for %s in %s doesn't exist: %s", repo, cfg.File, dir)
		}
		return physical(dir)
	}
	_, name, _ := strings.Cut(repo, "/")
	first, worktree := "", ""
	for _, root := range cfg.Roots() {
		for _, entry := range folders(root) {
			dir := root + "/" + entry
			ours, err := isCheckoutOf(ctx, dir, repo)
			if err != nil {
				return "", err
			}
			if !ours {
				continue
			}
			main, err := isMain(ctx, dir)
			if err != nil {
				return "", err
			}
			switch {
			case main && jsontext.Lower(entry) == jsontext.Lower(name):
				return physical(dir)
			case main && first == "":
				first = dir
			case !main && worktree == "":
				worktree = dir
			}
		}
	}
	if first != "" {
		return physical(first)
	}
	if worktree != "" {
		dir, err := physical(worktree)
		if err == nil {
			env.Note(fmt.Sprintf("no main checkout of %s found; using the worktree at %s", repo, dir))
		}
		return dir, err
	}
	return "", fmt.Errorf("%w of %s found under: %s. Clone it, or set checkout.%s=<dir> in %s",
		ErrNone, repo, strings.Join(cfg.Roots(), ","), repo, cfg.File)
}

// folders are the names of the folders in root that have a .git, links to folders too, in the order
// that the shell's root/*/ gives: by byte, with the slash.
func folders(root string) []string {
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil // a root that isn't there has no checkouts
	}
	var names []string
	for _, entry := range entries {
		name := entry.Name()
		if strings.HasPrefix(name, ".") || !isDir(root+"/"+name) {
			continue
		}
		if _, err := os.Stat(root + "/" + name + "/.git"); err == nil {
			names = append(names, name)
		}
	}
	slices.SortFunc(names, func(a, b string) int { return strings.Compare(a+"/", b+"/") })
	return names
}

// isCheckoutOf says whether dir's origin is the repo, and it isn't a clone that hopper made for
// release trains.
func isCheckoutOf(ctx context.Context, dir, repo string) (bool, error) {
	url, ok, err := git(ctx, dir, "remote", "get-url", "origin")
	if !ok || err != nil || !strings.EqualFold(Origin(url), repo) {
		return false, err
	}
	release, _, err := git(ctx, dir, "config", "--local", "--get", "hopper.releaseFolder")
	return release != "true", err
}

// Origin returns the owner/repo of a remote's URL on github.com, or "".
func Origin(url string) string {
	rest := ""
	for _, start := range []string{"git@github.com:", "ssh://git@github.com/", "https://github.com/", "http://github.com/"} {
		if after, ok := strings.CutPrefix(url, start); ok {
			rest = after
			break
		}
	}
	if after, ok := strings.CutPrefix(url, "https://"); ok && rest == "" {
		_, rest, _ = strings.Cut(after, "@github.com/") // with a user name
	}
	rest = strings.TrimSuffix(strings.TrimSuffix(rest, "/"), ".git")
	if !refs.ValidRepo(rest) {
		return ""
	}
	return rest
}

// isMain says whether dir is a repo's main checkout: its git folder is the one that all its
// worktrees share (true with --separate-git-dir too). It isn't when git can't say.
func isMain(ctx context.Context, dir string) (bool, error) {
	out, ok, err := git(ctx, dir, "rev-parse", "--git-dir", "--git-common-dir")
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
		if lines[i], err = physical(path); err != nil {
			return false, nil // an old git repeats the options that it doesn't know
		}
	}
	return lines[0] == lines[1], nil
}

// git asks git about dir. ok is false when git has no answer. A git that takes too long is an error:
// going on without its answer could give the wrong checkout.
func git(ctx context.Context, dir string, args ...string) (out string, ok bool, err error) {
	text, err := proc.Run(ctx, proc.Cmd{Name: "git", Args: append([]string{"-C", dir}, args...), Timeout: time.Minute})
	if errors.Is(err, proc.ErrTimeout) || ctx.Err() != nil {
		return "", false, fmt.Errorf("git didn't answer in %s; check that folder and try again", dir)
	}
	return strings.TrimRight(string(text), "\n"), err == nil, nil
}

func isDir(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

// physical returns the absolute path of a folder without links in it, as cd -P and pwd -P do.
func physical(dir string) (string, error) {
	if !filepath.IsAbs(dir) {
		here, err := os.Getwd()
		if err != nil {
			return "", fmt.Errorf("can't tell which folder this is: %w", err)
		}
		dir = here + "/" + dir // not filepath.Join, which takes a .. after a link for the wrong folder
	}
	real, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", fmt.Errorf("can't open %s: %w", dir, err)
	}
	return real, nil
}
