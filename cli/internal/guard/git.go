package guard

import (
	"errors"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/holtonma/hopper/cli/internal/proc"
)

// notGitHub is a remote that is neither GitHub nor an enabled repo under another host name.
const notGitHub = "-"

const sayGitWhat = "the release-train guard can't tell what this git command does; write it out."

// git asks git something about the repo in dir. False when git says no; anything else that goes
// wrong, such as a git that hangs, refuses the whole command.
func (c *checker) git(dir string, args ...string) (string, bool) {
	out, err := proc.Run(c.ctx, proc.Cmd{Name: "git", Args: append([]string{"-C", dir}, args...), Timeout: 10 * time.Second})
	if err == nil {
		return strings.TrimRight(string(out), "\n"), true
	}
	var exit interface{ ExitCode() int }
	if (!errors.As(err, &exit) || exit.ExitCode() < 0) && c.failed == nil {
		c.failed = err
	}
	return "", false
}

var (
	githubURL = regexp.MustCompile(`^(?:git@github\.com:|ssh://git@github\.com/|https?://github\.com/|https://[^/]*@github\.com/)([A-Za-z0-9._-]+/[A-Za-z0-9._-]+)$`)
	urlTail   = regexp.MustCompile(`[:/]([^:/]+/[^:/]+)$`)
)

func trimURL(address string) string {
	return strings.TrimSuffix(strings.TrimSuffix(address, "/"), ".git")
}

// githubRepo is the owner/repo of a GitHub remote's address.
func githubRepo(address string) (string, bool) {
	found := githubURL.FindStringSubmatch(trimURL(address))
	if found == nil {
		return "", false
	}
	return found[1], true
}

// repoOf is the repo that a remote's address means. An enabled repo's name under any host is that
// repo, because ssh's settings can give github.com another name.
func (c *checker) repoOf(address string) string {
	if repo, ok := githubRepo(address); ok {
		return repo
	}
	lower := strings.ToLower(address)
	if tail := urlTail.FindStringSubmatch(trimURL(lower)); tail != nil && c.enabled(tail[1]) {
		return tail[1]
	}
	if strings.Contains(lower, "github.com") {
		return unknownRepo
	}
	return notGitHub
}

// gitCall is what a git command's own options say.
type gitCall struct {
	dir         string
	pushDefault string
	moved       bool // options or variables change which repo it works on
	rewired     bool // they change its settings, so a remote may be anything
	remapped    bool // they may change which branch a pushed one goes to
	later       bool // the branch pushed from isn't checked out yet
}

// variable notes a variable that git listens to.
func (g *gitCall) variable(name string) {
	g.moved = g.moved || slices.Contains([]string{"GIT_DIR", "GIT_WORK_TREE", "GIT_COMMON_DIR", "GIT_NAMESPACE"}, name)
	if strings.HasPrefix(name, "GIT_CONFIG") {
		g.rewired, g.remapped = true, true
	}
}

func (c *checker) checkGit(one call, sc scope) string {
	g := gitCall{dir: sc.dir}
	sc.followed = nil // what git runs is in another shell
	for name := range sc.assigned {
		g.variable(name)
	}
	for _, a := range one.env {
		g.variable(a.name)
	}
	args, why := g.options(c, one.args)
	if why != "" || len(args) == 0 {
		return why
	}
	g.rewired, g.remapped = g.rewired || c.changed.settings, g.remapped || c.changed.mapping
	if g.moved || g.rewired {
		g.dir = ""
	}
	if !args[0].known() && !one.guess {
		return sayGitWhat
	}
	sc.dir = g.dir
	rest := args[1:]
	defer c.changed.noteGit(args[0].text, rest)
	after := func(name string) int { return slices.IndexFunc(rest, func(w word) bool { return w.text == name }) }
	switch args[0].text {
	case "config":
		if text := strings.ToLower(join(args)); strings.Contains(text, "alias.") && c.aliasDangerous(text) {
			return sayAliases
		}
	case "push", "send-pack", "http-push":
		return c.checkPush(g, rest, one.guess)
	case "subtree":
		if at := after("push"); at >= 0 {
			return c.checkPush(g, slices.Concat(rest[:at], rest[at+1:]), one.guess)
		}
	case "submodule":
		if at := after("foreach"); at >= 0 {
			sc.dir = ""
			rest = rest[at+1:]
			for len(rest) > 0 && rest[0].isFlag() {
				rest = rest[1:]
			}
			return c.check(join(rest), sc)
		}
	case "rebase":
		return c.checkRebase(rest, sc)
	default:
		return c.checkAlias(one, args, sc)
	}
	return ""
}

// notAliases are common commands of git itself, which no alias can replace, so git isn't asked.
var notAliases = []string{"add", "am", "apply", "archive", "bisect", "blame", "branch", "cat-file", "checkout", "cherry-pick",
	"clean", "clone", "commit", "describe", "diff", "fetch", "for-each-ref", "grep", "init", "log", "ls-files", "ls-remote",
	"ls-tree", "merge", "merge-base", "merge-tree", "mv", "pull", "reflog", "remote", "reset", "restore", "rev-list",
	"rev-parse", "revert", "rm", "show", "show-ref", "stash", "status", "switch", "symbolic-ref", "tag", "update-ref", "worktree"}

// checkAlias checks what a command that is an alias in git's settings runs. In an unknown folder, only
// the settings for every repo are known.
func (c *checker) checkAlias(one call, args []word, sc scope) string {
	name := args[0].text
	if !args[0].known() || slices.Contains(notAliases, name) || strings.Trim(strings.ToLower(name), "abcdefghijklmnopqrstuvwxyz0123456789-") != "" {
		return ""
	}
	dir := sc.dir
	if dir == "" {
		dir = "/"
	}
	value, ok := c.git(dir, "config", "--get", "alias."+name)
	if !ok {
		return ""
	}
	if sc.depth++; sc.depth > 4 {
		return sayDeep
	}
	if command, ok := strings.CutPrefix(strings.TrimSpace(value), "!"); ok {
		return c.check(command+" "+join(args[1:]), sc)
	}
	var words []word
	for text := range strings.FieldsSeq(value) {
		words = append(words, plain(strings.Trim(text, `'"`)))
	}
	one.args = slices.Concat(words, args[1:])
	return c.checkGit(one, sc)
}

// checkRebase checks the commands that git rebase --exec runs.
func (c *checker) checkRebase(args []word, sc scope) string {
	for i, w := range args {
		text, ok := strings.CutPrefix(w.text, "--exec=")
		if !ok {
			text, ok = strings.CutPrefix(w.text, "-x")
		}
		if (w.text == "-x" || w.text == "--exec") && i+1 < len(args) {
			text, ok = args[i+1].text, true
		}
		if ok {
			if why := c.check(text, sc); why != "" {
				return why
			}
		}
	}
	return ""
}

// options reads the options before git's subcommand, and returns the words from there on.
func (g *gitCall) options(c *checker, args []word) ([]word, string) {
	for len(args) > 0 && args[0].isFlag() {
		text := args[0].text
		value, n := word{}, 1
		switch {
		case slices.Contains([]string{"-C", "-c", "--config-env", "--git-dir", "--work-tree", "--namespace"}, text):
			if n = 2; len(args) > 1 {
				value = args[1]
			}
		case strings.HasPrefix(text, "-C") || strings.HasPrefix(text, "-c"):
			value = part(args[0], text[2:])
			text = text[:2]
		default:
			text, _, _ = strings.Cut(text, "=")
		}
		switch text {
		case "-C":
			g.enter(c, value)
		case "-c":
			if why := g.setting(c, value); why != "" {
				return nil, why
			}
		case "--config-env":
			g.rewired, g.remapped = true, true
		case "--git-dir", "--work-tree", "--namespace":
			g.moved = true
		}
		args = args[min(n, len(args)):]
	}
	return args, ""
}

// enter follows -C.
func (g *gitCall) enter(c *checker, w word) {
	if !w.known() {
		g.dir = ""
		return
	}
	to := c.pathOf(w.text, g.dir)
	if to == "" && g.dir != "" {
		to = g.dir + "/" + w.text
	}
	if to != "" {
		g.dir = enter(to)
	}
}

// setting follows -c NAME=VALUE.
func (g *gitCall) setting(c *checker, w word) string {
	name, value, _ := strings.Cut(strings.ToLower(w.text), "=")
	area, _, _ := strings.Cut(name, ".")
	switch {
	case !w.known() && strings.ContainsAny(name, "$`"):
		g.rewired, g.remapped = true, true
	case name == "push.default":
		if g.pushDefault = value; !w.known() {
			g.pushDefault = "matching"
		}
	case area == "alias":
		if c.aliasDangerous(w.text) {
			return sayAliases
		}
	case slices.Contains([]string{"remote", "url", "branch", "include", "includeif"}, area):
		g.rewired, g.remapped = true, g.remapped || remaps(name)
	}
	return ""
}

// pushArgs are the arguments of a git push.
type pushArgs struct {
	remote string // "" when none is named
	option string // what --repo names
	refs   []word
	all    bool
	delete bool
	unsure bool // an argument may be anything, flags included
}

// shortened says that text is the option or a shortened form of it, as git takes them.
func shortened(text, option string) bool {
	return len(text) > 2 && strings.HasPrefix(option, text)
}

// unknownFlag says that it can't be told which flag a word is. A value after = may be unknown.
func unknownFlag(w word) bool {
	name, _, _ := strings.Cut(w.text, "=")
	return !w.known() && !strings.HasPrefix(name, "-o") && strings.ContainsAny(name, "$`")
}

// pushOption is the remote that --repo names.
func pushOption(w word) string {
	if !w.known() {
		return unknownRepo
	}
	return w.text
}

func readPush(args []word) pushArgs {
	var p pushArgs
	var positional []word
	values := []string{"-o", "--push-option", "--receive-pack", "--exec", "--recurse-submodules", "--repo", "-P", "--prefix"}
	flags := true
	for i := 0; i < len(args); i++ {
		w := args[i]
		switch text := w.text; {
		case !flags || !w.isFlag():
			p.unsure = p.unsure || w.splits()
			positional = append(positional, w)
		case text == "--":
			flags = false
		case unknownFlag(w):
			p.unsure = true
		case shortened(text, "--all"), shortened(text, "--mirror"), shortened(text, "--branches"):
			p.all = true
		case strings.HasPrefix(text, "--repo="):
			p.option = pushOption(part(w, text[len("--repo="):]))
		case slices.Contains(values, text):
			if i++; text == "--repo" && i < len(args) {
				p.option = pushOption(args[i])
			}
		case shortened(text, "--delete"):
			p.delete = true
		case !strings.HasPrefix(text, "--"): // a group such as -fd; o and P take the rest of it, or the next word
			group, value, takes := text, "", false
			if at := strings.IndexAny(text, "oP"); at >= 0 {
				group, value, takes = text[:at], text[at+1:], true
			}
			p.delete = p.delete || strings.Contains(group, "d")
			if takes && value == "" {
				i++
			}
		}
	}
	if len(positional) > 0 {
		p.remote, p.refs = positional[0].text, positional[1:]
		if !positional[0].known() {
			p.remote = unknownRepo
		}
	}
	return p
}

// readings are the ways to read a push with --repo: git takes a remote among the arguments over it,
// but which argument is meant as one is easy to get wrong, so both must be fine.
func (p pushArgs) readings() []pushArgs {
	if p.option == "" {
		return []pushArgs{p}
	}
	other := p
	other.remote = p.option
	if p.remote == "" {
		return []pushArgs{other}
	}
	other.refs = append([]word{plain(p.remote)}, p.refs...)
	return []pushArgs{p, other}
}

// destinations are the repos that a remote (a name or an address) pushes to.
func (c *checker) destinations(g gitCall, remote string) []string {
	if remote == unknownRepo || g.rewired {
		return []string{unknownRepo}
	}
	lines, ok := "", false
	if g.dir != "" { // first, as a remote's name may look like an address
		lines, ok = c.git(g.dir, "remote", "get-url", "--push", "--all", remote)
	}
	if !ok && isAddress(remote) {
		return []string{c.repoOf(c.rewritten(g.dir, remote))}
	}
	if !ok {
		return []string{unknownRepo}
	}
	var repos []string
	for line := range strings.Lines(lines) {
		repos = append(repos, c.repoOf(strings.TrimSpace(line)))
	}
	return repos
}

// isAddress says that what isn't a known remote is an address. A name such as app.git may be one that
// the command makes first; none has a : in it, or starts with a / or a dot.
func isAddress(remote string) bool {
	if strings.HasSuffix(remote, ".git") {
		return strings.Contains(remote, ":") || strings.HasPrefix(remote, "/") || strings.HasPrefix(remote, ".")
	}
	return strings.Contains(remote, "://") || strings.Contains(remote, "@") && strings.Contains(remote, ":")
}

// rewritten is where git pushes when it is given an address: url.BASE.pushInsteadOf is used over
// url.BASE.insteadOf, and the longest match of each. In an unknown folder, only the settings for
// every repo are known.
func (c *checker) rewritten(dir, address string) string {
	if dir == "" {
		dir = "/"
	}
	settings, _ := c.git(dir, "config", "-z", "--get-regexp", `^url\..*\.(push)?insteadof$`)
	prefixes, found := map[bool]string{}, map[bool]string{} // by whether it is for pushes only
	for setting := range strings.SplitSeq(settings, "\x00") {
		name, prefix, ok := strings.Cut(setting, "\n")
		base, push := strings.CutSuffix(strings.TrimPrefix(name, "url."), ".pushinsteadof")
		base = strings.TrimSuffix(base, ".insteadof")
		if _, again := found[push]; ok && strings.HasPrefix(address, prefix) && (!again || len(prefix) > len(prefixes[push])) {
			prefixes[push], found[push] = prefix, base+address[len(prefix):]
		}
	}
	for _, push := range []bool{true, false} {
		if to, ok := found[push]; ok {
			return to
		}
	}
	return address
}

func (c *checker) checkPush(g gitCall, args []word, guess bool) string {
	p := readPush(args)
	if guess && p.unsure {
		return ""
	}
	current := ""
	if g.dir != "" {
		current, _ = c.git(g.dir, "symbolic-ref", "-q", "--short", "HEAD")
	}
	for i, branch := range append([]string{current}, c.changed.branches...) {
		g.later = i > 0
		for _, p := range p.readings() {
			if p.remote == "" {
				p.remote = c.pushRemote(g.dir, branch)
			}
			for _, repo := range c.destinations(g, p.remote) {
				if repo != notGitHub && c.blocked(repo) && c.reachesDefault(g, p, branch, c.defaults(repo)) {
					return "pushes to a release-train repo's default branch go only through hopper train depart (" + shown(repo) + ")."
				}
			}
		}
	}
	return ""
}

// pushRemote is the remote of a push that names none.
func (c *checker) pushRemote(dir, current string) string {
	if dir == "" {
		return "origin"
	}
	keys := []string{"remote.pushDefault"}
	if current != "" {
		keys = []string{"branch." + current + ".pushRemote", "remote.pushDefault", "branch." + current + ".remote"}
	}
	for _, key := range keys {
		if name, ok := c.git(dir, "config", "--get", key); ok && name != "" {
			return name
		}
	}
	return "origin"
}

// reachesDefault says whether a push may update one of the default branches.
func (c *checker) reachesDefault(g gitCall, p pushArgs, current string, defaults []string) bool {
	if p.all || p.unsure {
		return true
	}
	refs := p.refs
	if len(refs) == 0 {
		for _, target := range c.pushTargets(g, p.remote, current) {
			refs = append(refs, plain(target))
		}
	}
	for _, w := range refs {
		ref := strings.TrimPrefix(w.text, "+")
		if !w.known() || w.globs() || ref == ":" {
			return true
		}
		if _, to, ok := strings.Cut(ref, ":"); ok && !p.delete {
			ref = to
		}
		if ref == "HEAD" || ref == "@" {
			ref = current
		}
		if ref == "" || strings.Contains(ref, "*") || strings.HasPrefix(ref, "@{") {
			return true
		}
		mapped := []string{ref}
		if len(p.refs) > 0 && !p.delete && !strings.Contains(w.text, ":") {
			mapped = append(mapped, c.mapped(g, p.remote, ref)...)
		}
		for _, branch := range defaults {
			if slices.ContainsFunc(mapped, func(to string) bool { return to == "" || shortBranch(to) == branch }) {
				return true
			}
		}
	}
	return false
}

// shortBranch is a branch's name without refs/heads/ or heads/.
func shortBranch(ref string) string {
	return strings.TrimPrefix(strings.TrimPrefix(ref, "refs/"), "heads/")
}

// pushDefaultMode is push.default, or "" when it isn't set.
func (c *checker) pushDefaultMode(g gitCall) string {
	if g.pushDefault != "" {
		return g.pushDefault
	}
	mode, _ := c.git(g.dir, "config", "--get", "push.default")
	return strings.ToLower(mode)
}

// mapped are the branches that git's settings give a branch that is pushed by its name alone, "" for
// one that can't be told.
func (c *checker) mapped(g gitCall, remote, ref string) []string {
	if g.remapped {
		return []string{""}
	}
	if g.dir == "" {
		return nil
	}
	var found []string
	ref = shortBranch(ref)
	specs, _ := c.git(g.dir, "config", "--get-all", "remote."+remote+".push")
	for spec := range strings.Lines(specs) {
		from, to, ok := strings.Cut(strings.TrimPrefix(strings.TrimSpace(spec), "+"), ":")
		if !ok || from == "" {
			continue
		}
		start, end, pattern := strings.Cut(shortBranch(from), "*")
		switch {
		case !pattern && start == ref:
			found = append(found, to)
		case pattern && len(ref) >= len(start)+len(end) && strings.HasPrefix(ref, start) && strings.HasSuffix(ref, end):
			found = append(found, strings.Replace(to, "*", ref[len(start):len(ref)-len(end)], 1))
		}
	}
	if mode := c.pushDefaultMode(g); mode == "upstream" || mode == "tracking" {
		if to, ok := c.git(g.dir, "config", "--get", "branch."+ref+".merge"); ok {
			found = append(found, to)
		}
	}
	return found
}

// pushTargets are the branches that a push without one updates, "" for what can't be told.
func (c *checker) pushTargets(g gitCall, remote, current string) []string {
	if g.dir == "" || g.later && current == "" {
		return []string{""}
	}
	mirror, ok := c.git(g.dir, "config", "--get", "remote."+remote+".mirror")
	if ok && !slices.Contains([]string{"false", "no", "off", "0"}, strings.ToLower(mirror)) {
		return []string{""}
	}
	specs, _ := c.git(g.dir, "config", "--get-all", "remote."+remote+".push")
	switch {
	case strings.ContainsAny(specs, "*:"):
		return []string{""}
	case specs != "":
		return strings.Split(specs, "\n")
	}
	return []string{c.pushTarget(g, remote, current)}
}

// pushTarget is the branch that git chooses by itself, or "" when it is more than one.
func (c *checker) pushTarget(g gitCall, remote, current string) string {
	mode := c.pushDefaultMode(g)
	if mode == "matching" {
		return ""
	}
	from := "@{push}"
	if g.later {
		from = current + from
	}
	ask := []string{"rev-parse", "--symbolic-full-name", from}
	if slices.Contains([]string{"nothing", "current", "upstream", "tracking", "simple"}, g.pushDefault) {
		ask = append([]string{"-c", "push.default=" + g.pushDefault}, ask...)
	}
	if full, ok := c.git(g.dir, ask...); ok && full != "" {
		if branch, ok := strings.CutPrefix(full, "refs/remotes/"+remote+"/"); ok {
			return branch
		}
		_, branch, _ := strings.Cut(strings.TrimPrefix(full, "refs/remotes/"), "/")
		return branch
	}
	// No remote-tracking ref yet: work it out the way git would.
	if mode == "upstream" || mode == "tracking" {
		branch, _ := c.git(g.dir, "config", "--get", "branch."+current+".merge")
		return branch
	}
	return current
}
