package worktree

// hopper worktree prune lists the worktrees that are merged, clean, pushed, idle and not in use, and says why
// the others stay. --remove PATH removes one of the first. Whatever can't be determined is a reason to keep
// a worktree, and so is any file that the removal would lose. Never git worktree remove --force, never git
// branch -D, and never git worktree prune.

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/holtonma/hopper/cli/internal/board"
	"github.com/holtonma/hopper/cli/internal/checkout"
	"github.com/holtonma/hopper/cli/internal/config"
	"github.com/holtonma/hopper/cli/internal/gh"
	"github.com/holtonma/hopper/cli/internal/jsontext"
	"github.com/holtonma/hopper/cli/internal/refs"
	"github.com/holtonma/hopper/cli/internal/run"
)

// pruneArgs is what the user asked for.
type pruneArgs struct {
	repo, only, mode string // mode is "", install, uninstall or report
	all, asJSON, dry bool
	older            time.Duration
}

// pruner is one run of hopper worktree prune.
type pruner struct {
	env    run.Env
	client *gh.Client
	cfg    *config.Config
	idle   time.Time // what changed after this is too new
	only   string    // the worktree to remove, or ""
	use    inUse
	issues *issues // what the board says, once it was read
	items  []*item
	limits limits
}

// limits are how long the slow programs may take, and how to read a file's change time; tests have others.
type limits struct {
	ask, status, fetch, remove, lsof, size time.Duration
	changed                                func(fs.FileInfo) (second int64, device uint64)
}

var pruneLimits = limits{
	ask: time.Minute, status: 5 * time.Minute, fetch: fetchLimit, remove: 30 * time.Minute, lsof: 2 * time.Minute, size: 10 * time.Minute,
	changed: changed,
}

// issues is the board, or nil in it when it can't be read.
type issues struct{ board *board.Board }

// item is a worktree in the answer.
type item struct {
	path, repo, checkout, branch, head, issue string
	main, missing                             bool
	reasons                                   []string // why it stays
	why                                       string   // what makes it safe to remove
	size                                      *int64   // bytes
	removed, branchDeleted                    bool
	note, failed                              string
}

func (i *item) removable() bool { return len(i.reasons) == 0 }

func nothing(text string) error { return &problem{run.Nothing, text} }

var olderThan = regexp.MustCompile(`^[1-9][0-9]{0,3}[hd]$`)

func readPruneArgs(args []string) (a pruneArgs, err error) {
	given, older := len(args), ""
	for ; len(args) > 0; args = args[1:] {
		next := ""
		if len(args) > 1 {
			next = args[1]
		}
		switch arg := args[0]; {
		case arg == "--all":
			a.all = true
		case arg == "--json":
			a.asJSON = true
		case arg == "--dry-run":
			a.dry = true
		case arg == "--install" || arg == "--uninstall" || arg == "--report":
			if a.mode != "" {
				return a, usage("use only one of --install, --uninstall and --report.")
			}
			a.mode = arg[2:]
		case arg == "--older-than":
			if next == "" {
				return a, usage("--older-than needs a value.")
			}
			older = next
			args = args[1:]
		case arg == "--remove":
			if a.only != "" {
				return a, usage("--remove takes one worktree; run it once for each.")
			}
			if next == "" || next[0] == '-' {
				return a, usage("--remove needs the path of a worktree.")
			}
			a.only = next
			args = args[1:]
		case strings.HasPrefix(arg, "-"):
			return a, usage("unknown option for worktree prune: %s (see hopper worktree --help)", arg)
		case a.repo != "":
			return a, usage("worktree prune takes one owner/repo.")
		case !refs.ValidRepo(arg):
			return a, usage("worktree prune takes owner/repo: %s", arg)
		default:
			a.repo = arg
		}
	}
	if older != "" && !olderThan.MatchString(older) {
		return a, usage("--older-than takes hours or days, such as 24h or 7d: %s", older)
	}
	if a.repo != "" && a.all {
		return a, usage("name one repo or use --all, not both.")
	}
	if a.dry && a.mode != "install" {
		return a, usage("--dry-run goes with --install.")
	}
	if a.only != "" && (a.repo != "" || a.mode != "" || a.all) {
		return a, usage("--remove takes one worktree: no repo, --all, --install, --uninstall or --report with it.")
	}
	switch a.mode {
	case "install", "uninstall":
		if want := map[bool]int{false: 1, true: 2}[a.dry]; given != want {
			return a, usage("--%s goes on its own (the daily run only lists, for every repo).", a.mode)
		}
	case "report":
		if a.asJSON || a.repo != "" {
			return a, usage("--report lists every repo for the daily run: no repo or --json with it.")
		}
		a.all = true
	}
	a.older = 24 * time.Hour
	if older != "" {
		count, err := strconv.Atoi(older[:len(older)-1])
		if err != nil {
			return a, err
		}
		a.older = time.Duration(count) * time.Hour
		if strings.HasSuffix(older, "d") {
			a.older *= 24
		}
	}
	return a, nil
}

func runPrune(ctx context.Context, args []string, env run.Env) int {
	return prune(ctx, args, env, pruneLimits)
}

func prune(ctx context.Context, args []string, env run.Env, limits limits) int {
	err := func() error {
		if !gh.Installed() {
			return failed(noGH)
		}
		a, err := readPruneArgs(args)
		if err != nil {
			return err
		}
		switch a.mode {
		case "install":
			return pruneInstall(ctx, env, a.dry)
		case "uninstall":
			return pruneUninstall(ctx, env)
		}
		p := &pruner{env: env, client: gh.New(env), limits: limits}
		return p.run(ctx, a)
	}()
	if err == nil {
		return run.OK
	}
	if p, ok := errors.AsType[*problem](err); ok {
		if p.text == "" { // said already
			return p.code
		}
		return env.Fail(p.code, p.text)
	}
	return env.Fail(run.Error, err.Error()+".")
}

func (p *pruner) run(ctx context.Context, a pruneArgs) error {
	// A git that a hook started this from would answer for its own repo.
	for _, name := range []string{"GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_COMMON_DIR"} {
		if err := os.Unsetenv(name); err != nil {
			return err
		}
	}
	var err error
	if a.only != "" {
		if p.only, a.repo, err = theOne(ctx, a.only); err != nil {
			return err
		}
	} else if !a.all && a.repo == "" {
		if a.repo, err = checkout.Repo(ctx, "."); err != nil {
			return err
		}
		if a.repo == "" {
			return usage("not in a GitHub checkout; use hopper worktree prune owner/repo, or --all.")
		}
	}
	now, err := p.env.Unix()
	if err != nil {
		return err
	}
	p.idle = time.Unix(now, 0).Add(-a.older)
	if p.cfg, err = config.Load(p.env); err != nil {
		return err
	}
	clones := []string{p.only}
	if p.only == "" {
		clones = checkout.Clones(ctx, p.env, p.cfg, a.repo)
	}
	if len(clones) == 0 && a.repo != "" {
		return nothing("no local checkout of " + a.repo + " found under: " + strings.Join(p.cfg.Roots(), ",") + ".")
	}
	p.use = p.inUse(ctx)
	for _, dir := range clones {
		p.clone(ctx, dir)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if a.mode == "report" {
		return p.report(ctx)
	}
	if p.only != "" && len(p.items) == 0 {
		return failed("git doesn't list %s as a worktree; hopper worktree prune --all shows those it does.", p.only)
	}
	if err := p.print(a.asJSON); err != nil {
		return err
	}
	return p.outcome()
}

// theOne returns the real path and the repo of the worktree that --remove names. Only a worktree's own
// folder will do: from one inside it, git would answer for the worktree.
func theOne(ctx context.Context, path string) (dir, repo string, err error) {
	dir, err = checkout.Physical(path)
	if err == nil {
		_, err = os.Stat(dir + "/.git")
	}
	if err != nil {
		return "", "", failed("%s isn't the folder of a worktree; hopper worktree prune --all lists them.", path)
	}
	release, err := checkout.IsRelease(ctx, dir)
	if err != nil {
		return "", "", err
	}
	if release {
		return "", "", failed("%s is a release folder, which prune never removes.", dir)
	}
	if repo, err = checkout.Repo(ctx, dir); err != nil {
		return "", "", err
	}
	if repo == "" {
		return "", "", failed("%s isn't a checkout of a GitHub repo; look at it by hand.", dir)
	}
	return dir, repo, nil
}

// outcome is how the command ends, after the answer was printed.
func (p *pruner) outcome() error {
	linked, removed := false, false
	for _, i := range p.items {
		if i.failed != "" {
			return &problem{run.Error, ""}
		}
		linked = linked || !i.main
		removed = removed || i.removed
	}
	if p.only != "" && !removed {
		return nothing(p.only + " stays.")
	}
	if p.only == "" && !linked {
		return nothing("no worktrees besides the main checkout.")
	}
	return nil
}

// print prints the worktrees.
func (p *pruner) print(asJSON bool) error {
	text := p.text()
	if asJSON {
		list := make([]any, 0, len(p.items))
		for _, i := range p.items {
			list = append(list, i.public())
		}
		text = jsontext.Indent(list) + "\n"
	}
	return write(p.env, text)
}
