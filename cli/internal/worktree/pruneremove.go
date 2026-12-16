package worktree

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/holtonma/hopper/cli/internal/checkout"
	"github.com/holtonma/hopper/cli/internal/proc"
)

// one looks at a worktree, and removes it if it can go and is the one that --remove names.
func (p *pruner) one(ctx context.Context, c *clone, t tree, i *item) {
	l := &look{p: p, c: c, t: t}
	l.protected(ctx)
	l.local(ctx)
	if len(l.reasons) == 0 {
		l.merged(ctx)
	}
	i.reasons, i.why = l.reasons, l.why
	if !i.removable() {
		return
	}
	i.size = p.size(ctx, t.path)
	if p.only == "" {
		return
	}
	last := p.lastLook(ctx, c, t)
	i.reasons = last.reasons
	if last.why != "" {
		i.why = last.why
	}
	if !i.removable() || ctx.Err() != nil {
		return
	}
	g := checkout.Git{Dir: c.main, Args: []string{"worktree", "remove", t.path}, Limit: p.limits.remove, Writes: true}
	if err := g.Run(ctx); errors.Is(err, checkout.ErrSlow) {
		i.failed = fmt.Sprintf("git took more than %s to remove it, so hopper stopped it; look at what is left of that folder", p.limits.remove)
	} else if err != nil {
		why, _, _ := strings.Cut(g.Said, "\n")
		i.failed = "git couldn't remove it: " + why
	} else {
		i.removed = true
		i.branchDeleted, i.note = last.dropBranch(ctx)
	}
}

// size returns how many bytes a folder takes, or nil when du can't say.
func (p *pruner) size(ctx context.Context, path string) *int64 {
	out, err := proc.Run(ctx, proc.Cmd{Name: "du", Args: []string{"-sk", path}, Timeout: p.limits.size})
	fields := strings.Fields(string(out))
	if err != nil || len(fields) == 0 {
		return nil
	}
	size, err := strconv.ParseInt(fields[0], 10, 64) // an int ends at 2 GB on a 32-bit system
	if err != nil {
		return nil
	}
	size *= 1024
	return &size
}

// lastLook makes every check again, right before a removal, because time has passed. What needs the network
// comes first, and what happened in the folder meanwhile last.
func (p *pruner) lastLook(ctx context.Context, c *clone, t tree) *look {
	l := &look{p: p, c: c, t: t}
	mark, err := p.marker(ctx, t.path)
	if err != nil {
		l.keep("%s", err)
		return l
	}
	trees, ok := p.trees(ctx, c.main)
	now := slices.IndexFunc(trees, func(other tree) bool { return other.path == t.path })
	if !ok || now < 0 {
		l.keep("git doesn't list it as a worktree any more")
		return l
	}
	// The lock is the one of now. The branch and the commit stay those of the first look, so that a change
	// is found.
	c.trees, l.t.locked = trees, trees[now].locked
	p.issues = nil
	p.fetch(ctx, c)
	if release, err := checkout.IsRelease(ctx, t.path); err != nil {
		l.keep("can't tell whether it is a release folder: %s", err)
	} else if release {
		l.keep("it is a release folder")
	}
	l.protected(ctx)
	l.merged(ctx)
	p.use = p.inUse(ctx)
	l.local(ctx)
	if len(l.reasons) == 0 {
		l.still(mark)
	}
	return l
}

// marker returns the time, in whole seconds, that a change of a file in the worktree would have now. It comes
// from the file system itself, whose clock and precision can be others than ours: from a file beside the
// worktree, as one in it would change its folder. The second has just begun, so that everything that changed
// before is in an earlier one.
func (p *pruner) marker(ctx context.Context, path string) (int64, error) {
	real, err := checkout.Physical(path)
	if err != nil {
		return 0, err
	}
	info, err := os.Lstat(real)
	if err != nil {
		return 0, fmt.Errorf("can't read the folder: %w", err)
	}
	_, device := p.limits.changed(info)
	parent := filepath.Dir(real)
	first := int64(0)
	for try := range 60 {
		info, err := touched(parent)
		if err != nil {
			return 0, fmt.Errorf("can't write in %s, which tells what changes during the last look", parent)
		}
		second, on := p.limits.changed(info)
		if on != device {
			return 0, fmt.Errorf("it isn't on the file system of %s, so hopper can't tell what changes during the last look", parent)
		}
		if try == 0 {
			first = second
		} else if second > first {
			return second, nil
		}
		if err := p.env.Clock.Sleep(ctx, 50*time.Millisecond); err != nil {
			return 0, err
		}
	}
	return 0, fmt.Errorf("the clock of the file system of %s stands still, so hopper can't tell what changes during the last look", parent)
}

// touched makes a file in dir, removes it, and returns what it was.
func touched(dir string) (fs.FileInfo, error) {
	file, err := os.CreateTemp(dir, ".hopper-prune-")
	if err != nil {
		return nil, err
	}
	info, err := file.Stat()
	return info, errors.Join(err, file.Close(), os.Remove(file.Name()))
}

// still keeps the worktree if anything in it changed since the marker, besides what can be put back. The
// change time can't be set back, as the modification time can, and a rename changes it too, or that of the
// folder around.
func (l *look) still(mark int64) {
	real, err := checkout.Physical(l.t.path)
	moved := false
	if err == nil {
		err = filepath.WalkDir(real, func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if entry.IsDir() && path != real {
				switch name := entry.Name(); {
				case name == "node_modules", name == ".venv", name == "__pycache__", strings.HasSuffix(path, "/vendor/bundle"):
					return fs.SkipDir
				}
			}
			info, err := entry.Info()
			if err != nil {
				return err
			}
			if second, _ := l.p.limits.changed(info); second >= mark {
				moved = true
				return fs.SkipAll
			}
			return nil
		})
	}
	if err != nil {
		l.keep("can't look into all its folders")
	} else if moved {
		l.keep("it changed during the last look at it")
	}
}

// dropBranch runs git branch -d, which refuses a branch with commits that aren't merged. That looks at the
// branch's upstream, else at what the main checkout has checked out, which is often behind: for a branch that
// is in origin's default, say so for this one command.
func (l *look) dropBranch(ctx context.Context) (deleted bool, note string) {
	branch, main := l.t.branch, l.c.main
	if branch == "" {
		return false, ""
	}
	if branch == l.c.def {
		return false, "the branch " + branch + " stays: it is the default branch"
	}
	var args []string
	if l.inDefault {
		tracks, err := hasUpstream(ctx, main, branch)
		if err != nil {
			return false, "the branch " + branch + " stays: " + err.Error()
		}
		if !tracks && !strings.Contains(branch, "=") { // -c can't name one with =
			// One that is gone. It fails for a branch without any.
			gone := checkout.Git{Dir: main, Args: []string{"branch", "--unset-upstream", branch}, Writes: true}
			_ = gone.Run(ctx)
			args = []string{"-c", "branch." + branch + ".remote=origin", "-c", "branch." + branch + ".merge=refs/heads/" + l.c.def}
		}
	}
	g := checkout.Git{Dir: main, Args: append(args, "branch", "-d", branch), Writes: true}
	if g.Run(ctx) != nil {
		return false, "the branch " + branch + " stays: git branch -d can't see that it is merged"
	}
	return true, ""
}

// hasUpstream says whether a branch has an upstream that is there.
func hasUpstream(ctx context.Context, dir, branch string) (bool, error) {
	ref, ok, err := checkout.Ask(ctx, dir, "for-each-ref", "--format=%(upstream)", "refs/heads/"+branch)
	if err != nil {
		return false, err
	}
	if !ok {
		return false, errors.New("git can't tell its upstream")
	}
	if ref == "" {
		return false, nil
	}
	_, ok, err = checkout.Answer(ctx, dir, "rev-parse", "-q", "--verify", ref)
	return ok, err
}
