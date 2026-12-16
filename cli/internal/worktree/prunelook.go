package worktree

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/holtonma/hopper/cli/internal/board"
	"github.com/holtonma/hopper/cli/internal/checkout"
	"github.com/holtonma/hopper/cli/internal/gh"
	"github.com/holtonma/hopper/cli/internal/jsontext"
	"github.com/holtonma/hopper/cli/internal/proc"
	"github.com/holtonma/hopper/cli/internal/refs"
)

// ---- what is in use ------------------------------------------------------------------------

// inUse has the folders that processes and registered panes are in, or why nobody can tell.
type inUse struct {
	dirs []string
	why  string
}

// unreadable is what lsof shows on Linux for a process of someone else.
var unreadable = regexp.MustCompile(`^/proc/[^/]*/cwd \(`)

// inUse asks lsof and reads the panes of hopper wake. lsof must show our own folder, or its silence about
// the others means nothing.
func (p *pruner) inUse(ctx context.Context) inUse {
	unknown := func(why string) inUse { return inUse{why: "can't tell whether it is in use: " + why} }
	if !proc.Find("lsof") {
		return unknown("lsof isn't on PATH")
	}
	out, err := proc.Run(ctx, proc.Cmd{Name: "lsof", Args: []string{"-w", "-a", "-d", "cwd", "-F", "n"}, Timeout: p.limits.lsof})
	// It exits 1 for small things too; what counts is what it lists, if it came to its end.
	var exit interface{ ExitCode() int }
	if err != nil && (!errors.As(err, &exit) || exit.ExitCode() < 0) {
		return unknown("lsof didn't finish")
	}
	var use inUse
	for line := range strings.SplitSeq(string(out), "\n") {
		if dir, ok := strings.CutPrefix(line, "n"); ok && !unreadable.MatchString(dir) {
			use.dirs = append(use.dirs, dir)
		}
	}
	if here, err := checkout.Physical("."); err != nil || !slices.Contains(use.dirs, here) {
		return unknown("lsof doesn't show this process's own folder")
	}
	state, err := p.env.StateDir()
	if err != nil {
		return unknown(err.Error())
	}
	// One JSON file for each pane, with the folder it works in as .dir.
	panes := state + "/wake"
	entries, err := os.ReadDir(panes)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return unknown(panes + " is unreadable")
	}
	for _, entry := range entries {
		file := panes + "/" + entry.Name()
		if strings.HasPrefix(entry.Name(), ".") || !strings.HasSuffix(file, ".json") {
			continue
		}
		info, err := os.Stat(file)
		if errors.Is(err, fs.ErrNotExist) || err == nil && !info.Mode().IsRegular() {
			continue // a pane that was unregistered just now
		}
		dir, ok := paneDir(file)
		if !ok {
			return unknown(file + " is unreadable")
		}
		use.dirs = append(use.dirs, dir)
	}
	return use
}

func paneDir(file string) (string, bool) {
	text, err := os.ReadFile(file)
	if err != nil {
		return "", false
	}
	values := jsontext.NewDecoder(text)
	value, err := values.Next()
	if err != nil {
		return "", false
	}
	if _, err := values.Next(); !errors.Is(err, io.EOF) { // more than one, or broken text after it
		return "", false
	}
	pane, ok := value.(*jsontext.Object)
	if !ok {
		return "", false
	}
	dir, ok := pane.Get("dir").(string)
	return dir, ok
}

// ---- one clone -----------------------------------------------------------------------------

// clone is a repo with its worktrees.
type clone struct {
	dir, repo, common, main string
	def                     string // the default branch, or "" when it isn't known
	fetched                 bool   // origin's default branch was fetched just now
	trees                   []tree // the main checkout first
}

// tree is a worktree as git lists it.
type tree struct {
	path, head, branch string // branch is "" when detached
	locked             bool
}

// trees reads the list of worktrees.
func (p *pruner) trees(ctx context.Context, dir string) ([]tree, bool) {
	list := checkout.Git{Dir: dir, Args: []string{"worktree", "list", "--porcelain", "-z"}, Limit: p.limits.ask}
	end := "\x00"
	if list.Run(ctx) != nil {
		// -z needs git 2.36. Without it a path with a line break is cut short, and so never matches.
		list.Args, end = list.Args[:3], "\n"
		if list.Run(ctx) != nil {
			return nil, false
		}
	}
	var trees []tree
	for line := range strings.SplitSeq(list.Out, end) {
		if path, ok := strings.CutPrefix(line, "worktree "); ok {
			trees = append(trees, tree{path: path})
			continue
		}
		if len(trees) == 0 {
			continue
		}
		last := &trees[len(trees)-1]
		if head, ok := strings.CutPrefix(line, "HEAD "); ok {
			last.head = head
		} else if branch, ok := strings.CutPrefix(line, "branch refs/heads/"); ok {
			last.branch = branch
		} else if line == "locked" || strings.HasPrefix(line, "locked ") {
			last.locked = true
		}
	}
	return trees, true
}

// clone looks at every worktree of the clone at dir, or only at the one to remove, and removes that if it
// can go.
func (p *pruner) clone(ctx context.Context, dir string) {
	repo, err := checkout.Repo(ctx, dir)
	common, ok, commonErr := checkout.CommonDir(ctx, dir)
	if err != nil || commonErr != nil || !ok || repo == "" {
		p.env.Note(fmt.Sprintf("git can't tell which repo %s is of; left alone.", dir))
		return
	}
	c := &clone{dir: dir, repo: repo, common: common}
	if c.trees, ok = p.trees(ctx, dir); !ok {
		p.env.Note(fmt.Sprintf("git can't list the worktrees of %s; left alone.", dir))
		return
	}
	if len(c.trees) == 0 {
		return
	}
	c.main = c.trees[0].path
	pick := -1
	if p.only != "" {
		pick = slices.IndexFunc(c.trees, func(t tree) bool {
			real, err := checkout.Physical(t.path)
			return err == nil && real == p.only
		})
		if pick < 0 {
			return
		}
	}
	if pick <= 0 {
		main := p.item(ctx, c, c.trees[0])
		main.main, main.reasons = true, []string{"the main checkout"}
	}
	if pick == 0 || len(c.trees) == 1 {
		return
	}
	p.fetch(ctx, c)
	for n, t := range c.trees[1:] {
		if pick >= 0 && pick != n+1 {
			continue
		}
		i := p.item(ctx, c, t)
		if _, err := os.Stat(t.path); errors.Is(err, fs.ErrNotExist) {
			i.missing, i.reasons = true, []string{p.missing(ctx, c, t)}
			continue
		}
		p.one(ctx, c, t, i)
	}
}

// item adds a worktree to the answer.
func (p *pruner) item(ctx context.Context, c *clone, t tree) *item {
	i := &item{path: t.path, repo: c.repo, checkout: c.main, branch: t.branch, head: t.head}
	i.issue, _ = issueOf(ctx, c, t) // an error is a reason to keep it: see protected
	p.items = append(p.items, i)
	return i
}

// fetch finds the default branch and brings it up to date. No automatic maintenance after it: that runs git
// worktree prune, also for a list.
func (p *pruner) fetch(ctx context.Context, c *clone) {
	c.fetched = false
	var err error
	if c.def, err = checkout.DefaultBranch(ctx, c.dir); err != nil {
		c.def = ""
	}
	if c.def == "" {
		return
	}
	env, err := checkout.NoPrompt(ctx, p.env, c.main)
	if err == nil {
		g := checkout.Git{Dir: c.main, Env: env, Limit: p.limits.fetch, Writes: true,
			Args: []string{"-c", "maintenance.auto=false", "-c", "gc.auto=0", "fetch", "-q", "origin", c.def}}
		err = g.Run(ctx)
	}
	if c.fetched = err == nil; !c.fetched {
		p.env.Note(fmt.Sprintf("couldn't fetch origin/%s in %s, so what is merged into it stays; check git fetch there.", c.def, c.main))
	}
}

// missing is what to say about a worktree whose folder is gone. Its entry is left alone: git worktree prune
// clears all such entries of the clone at once, and one can be the last to know a commit.
func (p *pruner) missing(ctx context.Context, c *clone, t tree) string {
	if t.locked {
		return "its folder is gone, but it is locked (git worktree lock)"
	}
	if t.branch == "" {
		if refs, ok, err := checkout.Ask(ctx, c.main, "for-each-ref", "--count=1", "--contains", t.head); err != nil || !ok || refs == "" {
			short := t.head[:min(12, len(t.head))]
			return fmt.Sprintf("its folder is gone, and no branch has its commit %s; to keep that, run git branch NAME %s in %s", short, short, c.main)
		}
	}
	return "its folder is gone; if it was moved, run git worktree repair in it. git worktree prune in " + c.main +
		" clears all such entries there, so look at each first"
}

// issueOf returns the issue that hopper worktree recorded for the branch, or "".
func issueOf(ctx context.Context, c *clone, t tree) (string, error) {
	if t.branch == "" {
		return "", nil
	}
	issue, _, err := checkout.Answer(ctx, c.main, "config", "--get", "branch."+t.branch+".hopperIssue")
	return issue, err
}

// ---- the checks ------------------------------------------------------------------------------

// look is one look at a worktree whose folder is there.
type look struct {
	p       *pruner
	c       *clone
	t       tree
	reasons []string // why it stays
	// inDefault says that its commit is in origin's default branch, and why says what makes it safe elsewhere.
	inDefault bool
	why       string
}

func (l *look) keep(format string, args ...any) {
	l.reasons = append(l.reasons, fmt.Sprintf(format, args...))
}

var number = regexp.MustCompile(`^[0-9]+$`)

// protected has why a worktree stays whatever state it is in: locked, a release or lane folder, or its
// issue is being worked on.
func (l *look) protected(ctx context.Context) {
	if l.t.locked {
		l.keep("locked (git worktree lock)")
	}
	for _, other := range l.c.trees {
		if l.t.path == other.path+"-train" {
			l.keep("the release folder of %s", other.path)
		} else if lane, ok := strings.CutPrefix(l.t.path, other.path+"-lane"); ok && number.MatchString(lane) {
			l.keep("a lane's folder")
		}
	}
	issue, err := issueOf(ctx, l.c, l.t)
	if err != nil {
		l.keep("can't tell which issue it is for: %s", err)
		return
	}
	if issue == "" {
		return
	}
	ref, err := refs.Parse(issue, func() (string, error) { return l.c.repo, nil })
	if err != nil {
		l.keep("can't tell whether its issue is being worked on: %s", err)
		return
	}
	b := l.p.board(ctx)
	if b == nil {
		l.keep("can't read the board to see whether %s is being worked on", issue)
		return
	}
	if found, ok := b.Find(ref); ok && found.Status != nil {
		if status := jsontext.Lower(*found.Status); status == "in progress" || status == "in review" {
			l.keep("%s is %s", issue, status)
		}
	}
}

// board returns the board, read once for each look, or nil when it can't be read.
func (p *pruner) board(ctx context.Context) *board.Board {
	if p.issues == nil {
		p.issues = &issues{}
		project, err := p.cfg.Project()
		if err == nil {
			p.issues.board, err = board.Load(ctx, p.env, p.client, project)
		}
		if err != nil {
			p.issues.board = nil
			p.env.Note(err.Error())
		}
	}
	return p.issues.board
}

// git runs a git that only reads, and returns what it prints. ok is false when it fails in any way.
func (l *look) git(ctx context.Context, args ...string) (string, bool) {
	g := checkout.Git{Dir: l.t.path, Args: append([]string{"--no-optional-locks"}, args...), Limit: l.p.limits.status}
	err := g.Run(ctx)
	return g.Out, err == nil
}

// there says whether there is something at a path. When nobody can tell, there is.
func there(path string) bool {
	_, err := os.Stat(path)
	return !errors.Is(err, fs.ErrNotExist)
}

// local has the checks that need no network.
func (l *look) local(ctx context.Context) {
	path := l.t.path
	real, err := checkout.Physical(path)
	// Without its .git file, git would answer for the checkout around the folder.
	common, ok, commonErr := checkout.CommonDir(ctx, path)
	top, topOK := l.git(ctx, "rev-parse", "--show-toplevel")
	gitDir, dirOK := l.git(ctx, "rev-parse", "--absolute-git-dir")
	if err != nil || commonErr != nil || !ok || common != l.c.common || !topOK || strings.TrimSuffix(top, "\n") != real || !dirOK {
		l.keep("git can't read it as a worktree of %s", l.c.main)
		return
	}
	gitDir = strings.TrimSuffix(gitDir, "\n")
	head, _, headErr := checkout.Answer(ctx, path, "rev-parse", "-q", "--verify", "HEAD")
	branch, _, branchErr := checkout.Answer(ctx, path, "symbolic-ref", "-q", "HEAD")
	if headErr != nil || branchErr != nil {
		l.keep("%s", errors.Join(headErr, branchErr))
		return
	}
	if head != l.t.head || strings.TrimPrefix(branch, "refs/heads/") != l.t.branch {
		l.keep("its branch or commit just changed")
		return
	}

	status, ok := l.git(ctx, "status", "--porcelain=v1", "-z", "--untracked-files=normal", "--ignore-submodules=none")
	if !ok {
		l.keep("can't read its git status")
		return
	}
	if status != "" {
		l.keep("uncommitted changes or untracked files")
	}
	if slices.ContainsFunc([]string{"rebase-merge", "rebase-apply", "MERGE_HEAD", "CHERRY_PICK_HEAD", "REVERT_HEAD", "BISECT_LOG"},
		func(name string) bool { return there(gitDir + "/" + name) }) {
		l.keep("a rebase, merge or bisect is in progress")
	}
	listed, ok := l.git(ctx, "ls-files", "-v", "-z")
	if !ok {
		l.keep("can't list its files")
		return
	}
	l.tracked(listed)
	l.ignored(ctx)
	staged, ok := l.git(ctx, "ls-files", "-s", "-z")
	if !ok || there(gitDir+"/modules") || strings.HasPrefix(staged, "160000 ") || strings.Contains(staged, "\x00160000 ") {
		l.keep("it has submodules")
	}
	for _, other := range l.c.trees {
		if inside(other.path, path) || inside(other.path, real) {
			l.keep("another worktree is inside it: %s", other.path)
		}
	}
	l.nested(real)
	l.used(real)
}

// inside says whether a path is below a folder.
func inside(path, dir string) bool { return strings.HasPrefix(path, dir+"/") }

// tracked reads git ls-files -v -z: a letter, a space and a path for each file.
func (l *look) tracked(listed string) {
	hidden, recent := false, false
	for entry := range strings.SplitSeq(strings.TrimSuffix(listed, "\x00"), "\x00") {
		if len(entry) < 3 {
			continue
		}
		file := l.t.path + "/" + entry[2:]
		// Lowercase: assume-unchanged. S: skip-worktree. git status shows no edits in either.
		hidden = hidden || entry[0] >= 'a' && entry[0] <= 'z' || entry[0] == 'S' && there(file)
		if !recent {
			info, err := os.Stat(file)
			if err != nil { // not there (sparse), or a link to nowhere: then the link counts
				info, err = os.Lstat(file)
			}
			recent = err == nil && info.ModTime().After(l.p.idle) || err != nil && !errors.Is(err, fs.ErrNotExist)
		}
	}
	if hidden {
		l.keep("git is told to ignore changes in some files (assume-unchanged or skip-worktree)")
	}
	if recent {
		l.keep("changed within --older-than")
	}
}

// rebuilt says whether an ignored path is what a package manager, Python or the Finder puts back. Such a
// folder ends in /: a file or a link with its name counts, and so does an ignored file among tracked ones in
// node_modules.
func rebuilt(path string) bool {
	path = "/" + path
	for _, end := range []string{"/node_modules/", "/vendor/bundle/", "/__pycache__/", "/.DS_Store"} {
		if strings.HasSuffix(path, end) {
			return true
		}
	}
	// uv and Python ignore a .venv from inside it.
	return strings.Contains(path, "/.venv/") || strings.Contains(path, "/__pycache__/") && strings.HasSuffix(path, ".pyc")
}

// ignored files keep a worktree, because git worktree remove deletes them with the folder without a word.
func (l *look) ignored(ctx context.Context) {
	out, ok := l.git(ctx, "status", "--porcelain=v1", "-z", "--untracked-files=normal", "--ignored=matching")
	if !ok {
		l.keep("can't list its ignored files")
		return
	}
	var names []string
	count := 0
	for entry := range strings.SplitSeq(out, "\x00") {
		path, ok := strings.CutPrefix(entry, "!! ")
		if !ok || rebuilt(path) {
			continue
		}
		if count++; count <= 3 {
			names = append(names, strings.Map(func(r rune) rune {
				if unicode.IsControl(r) {
					return '?'
				}
				return r
			}, string(jsontext.Clean([]byte(path)))))
		}
	}
	if count == 0 {
		return
	}
	more := ""
	if count > 3 {
		more = fmt.Sprintf(" and %d more", count-3)
	}
	l.keep("ignored files that can't be rebuilt: %s%s", strings.Join(names, ", "), more)
}

// nested looks for another checkout: one in an ignored folder, node_modules too, can hold commits that are
// nowhere else. A bare one has no .git, but a HEAD beside its objects and refs.
func (l *look) nested(real string) {
	found := ""
	err := filepath.WalkDir(real, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || path == real {
			return err
		}
		switch name := entry.Name(); {
		case path == real+"/.git" && entry.IsDir():
			return fs.SkipDir
		case path == real+"/.git":
			return nil
		case name == ".git", name == "HEAD" && isFolder(filepath.Dir(path)+"/objects") && isFolder(filepath.Dir(path)+"/refs"):
			found = strings.TrimPrefix(path, real+"/")
			return fs.SkipAll
		}
		return nil
	})
	if err != nil {
		l.keep("can't look into all its folders")
	} else if found != "" {
		l.keep("another git checkout is inside it: %s", found)
	}
}

func isFolder(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

func (l *look) used(real string) {
	// lsof writes other characters in a way of its own.
	plain := !strings.ContainsFunc(real, func(r rune) bool { return r < ' ' || r > '~' || r == '\\' })
	switch {
	case l.p.use.why != "":
		l.keep("%s", l.p.use.why)
	case !plain:
		l.keep("can't tell whether it is in use: lsof can't show its path plainly")
	case slices.ContainsFunc(l.p.use.dirs, func(dir string) bool { return inside(dir+"/", real) || inside(dir+"/", l.t.path) }):
		l.keep("in use: a process or a registered pane is in it")
	}
}

// merged looks whether the commit is merged and on GitHub, and sets inDefault and why.
func (l *look) merged(ctx context.Context) {
	c, branch := l.c, l.t.branch
	if c.def == "" {
		l.keep("can't tell the default branch; run git remote set-head origin --auto in %s", c.main)
		return
	}
	if branch == "" {
		if in, err := l.inOrigin(ctx); err != nil {
			l.keep("%s", err)
		} else if !c.fetched {
			l.keep("detached, and couldn't fetch origin/%s to see whether its commit is there", c.def)
		} else if !in {
			l.keep("detached at a commit that isn't in origin/%s", c.def)
		}
		return
	}
	// GitHub first: a branch that is in origin's default can still have an open pull request to another base,
	// and origin's default can move while GitHub answers.
	upstream, err := l.upstream(ctx)
	if err != nil {
		l.keep("can't tell which branch %s was pushed to: %s", branch, err)
		return
	}
	names := []string{branch}
	if upstream != "" && upstream != branch {
		names = append(names, upstream)
	}
	var pulls []gh.BranchPull
	for _, name := range names {
		more, err := l.p.client.BranchPulls(ctx, c.repo, name)
		if err != nil {
			l.keep("GitHub can't say whether %s has an open or a merged PR", name)
			return
		}
		pulls = append(pulls, more...)
	}
	for _, pull := range pulls {
		if pull.State == "OPEN" {
			l.keep("PR #%d is open", pull.Number)
			return
		}
	}
	if in, err := l.inOrigin(ctx); err != nil {
		l.keep("%s", err)
		return
	} else if in {
		return
	}
	if len(pulls) == 0 {
		where := "not in"
		if !c.fetched {
			where = "couldn't fetch"
		}
		l.keep("not merged: %s origin/%s, and %s has no PR", where, c.def, branch)
		return
	}
	// GitHub keeps a pull request's commits even when its branch is deleted. origin/BRANCH proves nothing: it
	// can outlive the branch, and commits pushed after the merge were never merged.
	for _, merged := range []bool{true, false} {
		for _, pull := range pulls {
			if (pull.State == "MERGED") != merged || !l.isIn(ctx, pull.Head) {
				continue
			}
			l.why = fmt.Sprintf("PR #%d merged", pull.Number)
			if !merged {
				l.why = fmt.Sprintf("PR #%d closed, not merged", pull.Number)
			}
			return
		}
	}
	l.keep("it has commits that are in no merged or closed PR")
}

// isIn says whether the worktree's commit is in a pull request whose last commit is head. One that isn't in
// this clone proves nothing.
func (l *look) isIn(ctx context.Context, head string) bool {
	if head == l.t.head {
		return true
	}
	_, ok, err := checkout.Ask(ctx, l.c.main, "merge-base", "--is-ancestor", l.t.head, head)
	return ok && err == nil
}

// inOrigin says whether the commit is in origin's default branch. A copy that couldn't be fetched proves
// nothing: origin may have dropped the commit since.
func (l *look) inOrigin(ctx context.Context) (bool, error) {
	if !l.c.fetched {
		return false, nil
	}
	_, in, err := checkout.Answer(ctx, l.c.main, "merge-base", "--is-ancestor", l.t.head, "refs/remotes/origin/"+l.c.def)
	if in {
		l.inDefault, l.why = true, "merged into "+l.c.def
	}
	return in, err
}

// upstream returns the branch on origin that this one tracks, unless that is the default one. It can be the
// branch that this one was pushed to, or only the one it started from.
func (l *look) upstream(ctx context.Context) (string, error) {
	remote, _, err := checkout.Answer(ctx, l.c.main, "config", "--get", "branch."+l.t.branch+".remote")
	if err != nil || remote != "origin" {
		return "", err
	}
	merge, _, err := checkout.Answer(ctx, l.c.main, "config", "--get", "branch."+l.t.branch+".merge")
	name, ok := strings.CutPrefix(merge, "refs/heads/")
	if !ok || name == l.c.def {
		return "", err
	}
	return name, err
}
