package train

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/holtonma/hopper/cli/internal/checkout"
	"github.com/holtonma/hopper/cli/internal/config"
	"github.com/holtonma/hopper/cli/internal/gh"
	"github.com/holtonma/hopper/cli/internal/jsontext"
	"github.com/holtonma/hopper/cli/internal/lanes"
	"github.com/holtonma/hopper/cli/internal/proc"
	"github.com/holtonma/hopper/cli/internal/refs"
	"github.com/holtonma/hopper/cli/internal/run"
	"github.com/holtonma/hopper/cli/internal/trainstate"
)

// The release folder, <checkout>-train: a clone of the repo's main checkout, with its own .git folder. Trains are
// built there, and the conductor session runs there so rex-pair's audit of the train reads the release branch. Not a
// worktree: that keeps its git data in the main checkout, where a reviewer that may only read its own folder can't
// see it (#28).

// releaseFolder makes or reuses the release folder of a repo's checkout, and returns its path. dir is the repo's
// folder in the registry; open is the open train's ID, or "".
type releaseFolder struct {
	env      run.Env
	te       *trainEnv
	repo     string
	dir      string
	checkout string
	open     string
	config   string // the config file, for the message about the old folder
}

// commonDir is common_dir: the real path of a folder's common git dir.
func commonDir(ctx context.Context, dir string) (string, bool) {
	c, ok, err := checkout.Ask(ctx, dir, "rev-parse", "--git-common-dir")
	if err != nil || !ok || c == "" {
		return "", false
	}
	if !filepath.IsAbs(c) {
		c = filepath.Join(dir, c)
	}
	real, err := filepath.EvalSymlinks(c)
	if err != nil {
		return "", false
	}
	return real, true
}

// cloneKeys are the checkout's local git settings that a worktree would share, and a clone gets too.
var cloneKeys = `^(url\..*\.(insteadof|pushinsteadof)|remote\.origin\.pushurl|core\.(sshcommand|excludesfile|attributesfile|autocrlf|eol)|user\.(name|email|signingkey)|commit\.gpgsign|gpg\.format)$`

// clone clones the checkout's origin into dest, which must not exist, with its own copy of every object. On failure the
// error is git's first error line, or what else went wrong.
func (r *releaseFolder) clone(ctx context.Context, dest string, more ...string) error {
	url, ok, err := checkout.Ask(ctx, r.checkout, "config", "--get", "remote.origin.url")
	if err != nil || !ok || url == "" {
		return errors.New(r.checkout + " has no origin")
	}
	conf := []string{"-c", "hopper.releaseFolder=true"}
	if entries, _, err := checkout.Ask(ctx, r.checkout, "config", "--local", "--includes", "-z", "--get-regexp", cloneKeys); err == nil {
		// Each entry is "key<newline>value"; a key alone means true.
		for _, entry := range strings.Split(entries, "\x00") {
			if entry == "" {
				continue
			}
			if key, value, ok := strings.Cut(entry, "\n"); ok {
				conf = append(conf, "-c", key+"="+value)
			} else {
				conf = append(conf, "-c", entry+"=true")
			}
		}
	}
	conf = append(conf, "--origin", "origin") // whatever clone.defaultRemoteName says
	vars := r.te.noPrompt(ctx, r.checkout)
	cloneWith := func(stderr io.Writer, args ...string) error {
		_, err := proc.Run(ctx, proc.Cmd{
			Name: "git", Args: append(append(append([]string{"clone", "-q"}, args...), conf...), append(more, "--", url, dest)...),
			Env: append(vars, r.te.vars("", "")...), Unset: r.te.unset("", ""), Stdin: strings.NewReader(""),
			Stdout: io.Discard, Stderr: stderr, Timeout: gitWithin, Stop: 10 * time.Second,
		})
		return err
	}
	// Borrowing the checkout's objects only saves time. When it lacks some (a partial clone), that fails, and a
	// plain clone works.
	if cloneWith(io.Discard, "--reference-if-able", r.checkout, "--dissociate") != nil {
		if err := os.RemoveAll(dest); err != nil {
			return err
		}
		var said bytes.Buffer
		if cloneWith(&said) != nil {
			return errors.New(firstError(said.String()))
		}
	}
	common, ok := commonDir(ctx, r.checkout)
	if !ok {
		return errors.New("couldn't copy " + r.checkout + "'s ignore rules")
	}
	for _, f := range []string{"exclude", "attributes"} {
		text, err := os.ReadFile(common + "/info/" + f)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			return errors.New("couldn't copy " + r.checkout + "'s ignore rules")
		}
		if os.MkdirAll(dest+"/.git/info", 0o777) != nil || os.WriteFile(dest+"/.git/info/"+f, text, 0o666) != nil {
			return errors.New("couldn't copy " + r.checkout + "'s ignore rules")
		}
	}
	return nil
}

var errorLine = regexp.MustCompile(`(?m)^(fatal|error):.*$`)

func firstError(said string) string { return errorLine.FindString(said) }

// make makes the release folder wt. It is built in a temp folder first, so a failure leaves nothing half made.
func (r *releaseFolder) make(ctx context.Context, wt string) error {
	tmp, err := os.MkdirTemp(filepath.Dir(wt), filepath.Base(wt)+".")
	if err != nil {
		return lanes.Fail(run.Error, "can't make a temp folder beside "+wt+".")
	}
	defer os.RemoveAll(tmp)
	if err := r.clone(ctx, tmp+"/clone"); err != nil {
		why := err.Error()
		if why == "" {
			why = "no reason given"
		}
		return lanes.Fail(run.Error, "git couldn't clone the release folder "+wt+": "+why)
	}
	def, err := checkout.DefaultBranch(ctx, tmp+"/clone")
	if err != nil || def == "" || r.te.gitIn(ctx, tmp+"/clone", nil, "switch", "-q", "--detach", "origin/"+def) != nil ||
		exists(wt) || os.Rename(tmp+"/clone", wt) != nil {
		return lanes.Fail(run.Error, "couldn't put the new release folder at "+wt+"; try again.")
	}
	return nil
}

func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

// migrate turns the clean worktree wt of the checkout (from before #28) into a clone, in place: sessions are open in
// the folder, and its ignored files (local config, installed packages) must stay. Only .git is replaced, and only
// once the clone is known to see the folder as clean.
func (r *releaseFolder) migrate(ctx context.Context, wt string) error {
	gitDir, ok, err := checkout.Ask(ctx, wt, "rev-parse", "--absolute-git-dir")
	if err != nil || !ok {
		return lanes.Fail(run.Error, "git can't read "+wt+"; move it away.")
	}
	if exists(gitDir + "/modules") {
		return lanes.Fail(run.Error, "the release folder "+wt+" is a worktree with submodules, which hopper can't turn into a clone; remove it with git worktree remove.")
	}
	tmp, err := os.MkdirTemp(filepath.Dir(wt), filepath.Base(wt)+".")
	if err != nil {
		return lanes.Fail(run.Error, "can't make a temp folder beside "+wt+".")
	}
	keep := false // when the old .git is in there
	defer func() {
		if !keep {
			_ = os.RemoveAll(tmp)
		}
	}()
	clone := tmp + "/clone"
	if err := r.clone(ctx, clone, "--no-checkout"); err != nil {
		why := err.Error()
		if why == "" {
			why = "no reason given"
		}
		return lanes.Fail(run.Error, "git couldn't clone the release folder "+wt+": "+why)
	}
	// The folder's files become exactly commit h, then the clone's index does.
	def, err := checkout.DefaultBranch(ctx, clone)
	h := ""
	if err == nil {
		h, ok, err = checkout.Ask(ctx, clone, "rev-parse", "-q", "--verify", "refs/remotes/origin/"+def+"^{commit}")
	}
	if err != nil || !ok || h == "" || r.te.origin(ctx, r.checkout, nil, "fetch", "-q", "origin", def) != nil {
		return lanes.Fail(run.Error, "couldn't fetch "+def+" to turn the worktree "+wt+" into a clone; it is still a worktree. Try again.")
	}
	// Never over an ignored file: git would replace it without a word when h has that path.
	if r.te.gitIn(ctx, wt, nil, "switch", "-q", "--no-overwrite-ignore", "--detach", h) != nil {
		return lanes.Fail(run.Error, fmt.Sprintf("couldn't move the release folder %s to origin/%s; nothing in it changed. If git switch --no-overwrite-ignore --detach %s there names an ignored file, move that file away, then try again.",
			wt, def, h[:min(12, len(h))]))
	}
	dirty, err := "", r.te.gitIn(ctx, clone, nil, "update-ref", "--no-deref", "HEAD", h)
	if err == nil {
		err = r.te.gitIn(ctx, clone, nil, "read-tree", h)
	}
	if err == nil {
		dirty, err = r.te.run(ctx, ".", nil, nil, nil, "--git-dir="+clone+"/.git", "--work-tree="+wt, "status", "--porcelain")
	}
	if err != nil {
		return lanes.Fail(run.Error, "couldn't turn the worktree "+wt+" into a clone; it is still a worktree. Try again.")
	}
	if dirty != "" {
		var names []string
		for i, line := range strings.Split(dirty, "\n") {
			if i == 3 {
				break
			}
			if len(line) > 3 {
				line = line[3:]
			} else {
				line = ""
			}
			names = append(names, line)
		}
		return lanes.Fail(run.Error, "the release folder "+wt+" would have uncommitted changes as a clone ("+strings.Join(names, ", ")+"); clean it first.")
	}
	// The old .git file goes into an empty stand-in, for git to remove with its registration.
	old := tmp + "/old"
	if os.Mkdir(old, 0o777) != nil || os.Rename(wt+"/.git", old+"/.git") != nil {
		return lanes.Fail(run.Error, "couldn't move "+wt+"/.git; it is still a worktree.")
	}
	if os.Rename(clone+"/.git", wt+"/.git") != nil {
		if os.Rename(old+"/.git", wt+"/.git") != nil {
			keep = true
			return lanes.Fail(run.Error, "couldn't put "+wt+"/.git back; it is in "+old+".")
		}
		return lanes.Fail(run.Error, "couldn't move the clone into "+wt+"; it is still a worktree.")
	}
	// Absolute: a relative one is wrong here.
	_ = os.WriteFile(old+"/.git", []byte("gitdir: "+gitDir+"\n"), 0o666)
	_, _, _ = checkout.Ask(ctx, r.checkout, "worktree", "repair", old)
	if _, ok, err := checkout.Ask(ctx, r.checkout, "worktree", "remove", "--force", old); err != nil || !ok {
		r.env.Note(fmt.Sprintf("%s is a clone now, but git could not remove its old worktree entry; delete the folder %s by hand.", wt, gitDir))
	}
	r.env.Note("the release folder " + wt + " is a clone now, not a worktree.")
	return nil
}

// ok says whether wt is a whole repo of its own: nothing borrowed, nothing missing.
func (r *releaseFolder) ok(ctx context.Context, wt string) bool {
	common, found := commonDir(ctx, wt)
	real, err := filepath.EvalSymlinks(wt)
	return found && err == nil && common == real+"/.git" && !exists(wt+"/.git/objects/info/alternates") &&
		r.te.gitIn(ctx, wt, nil, "status", "--porcelain") == nil &&
		r.te.gitIn(ctx, wt, nil, "fsck", "--connectivity-only", "--no-dangling") == nil
}

// clean fails unless wt has no uncommitted changes.
func (r *releaseFolder) clean(ctx context.Context, wt string) error {
	out, err := r.te.gitAnswer(ctx, wt, nil, "status", "--porcelain")
	if err != nil {
		return lanes.Fail(run.Error, "git can't read the release folder "+wt+"; move it away.")
	}
	if out != "" {
		return lanes.Fail(run.Error, "the release folder "+wt+" has uncommitted changes; clean it first.")
	}
	return nil
}

// get makes the release folder if needed, else reuses it when it is clean, and returns its path.
func (r *releaseFolder) get(ctx context.Context) (string, error) {
	wt := r.checkout + "-train"
	if why := releaseFolderProblem(r.dir, r.repo, r.checkout, r.config); why != "" {
		return "", lanes.Fail(run.Error, why)
	}
	info, err := os.Stat(wt + "/.git")
	switch {
	case !exists(wt):
		return wt, r.make(ctx, wt)
	case err == nil && info.Mode().IsRegular():
		ours, ok1 := commonDir(ctx, wt)
		theirs, ok2 := commonDir(ctx, r.checkout)
		if !ok1 || !ok2 || ours != theirs {
			return "", lanes.Fail(run.Error, wt+" exists and isn't a worktree of "+r.checkout+"; move it away.")
		}
		if err := r.clean(ctx, wt); err != nil {
			return "", err
		}
		// An open train's release branch and review are in there: the next one gets the clone.
		if r.open == "" {
			return wt, r.migrate(ctx, wt)
		}
		return wt, nil
	case err == nil && info.IsDir():
		if mark, ok, err := checkout.Ask(ctx, ".", "config", "--file", wt+"/.git/config", "--get", "hopper.releaseFolder"); err != nil || !ok || mark != "true" {
			return "", lanes.Fail(run.Error, wt+" exists and isn't a release folder that hopper made; move it away.")
		}
		if r.ok(ctx, wt) {
			return wt, r.clean(ctx, wt)
		}
		if r.open != "" {
			return "", lanes.Fail(run.Error, fmt.Sprintf("the release folder %s is broken, and train %s is open in it; abandon it first (hopper train abandon %s %s).", wt, r.open, r.repo, r.open))
		}
		// Kept, not deleted: a broken repo can't show that it had nothing to lose.
		aside := wt + ".broken-" + r.env.Clock.Now().Format("20060102150405")
		if exists(aside) || os.Rename(wt, aside) != nil {
			return "", lanes.Fail(run.Error, "couldn't move the broken release folder "+wt+" away; do it by hand.")
		}
		r.env.Note("the release folder " + wt + " was broken; it is now " + aside + ". Reopen any session that was in it.")
		return wt, r.make(ctx, wt)
	}
	return "", lanes.Fail(run.Error, wt+" exists and isn't a git checkout; move it away.")
}

// openTrain returns the ID of a repo's open train, or "".
func openTrain(dir string) string {
	for _, t := range trainstate.Read(dir) {
		if t.Open() {
			return t.ID
		}
	}
	return ""
}

// trainWorktree is hopper train worktree [OWNER/REPO]: the release folder, made if needed.
func trainWorktree(ctx context.Context, args []string, env run.Env) int {
	if !gh.Installed() {
		return env.Fail(run.Error, noGH)
	}
	repo := ""
	for _, arg := range args {
		switch {
		case strings.HasPrefix(arg, "-"):
			return env.Fail(run.Usage, "unknown option for train worktree: "+arg)
		case repo != "":
			return env.Fail(run.Usage, "train worktree takes one owner/repo.")
		default:
			repo = arg
		}
	}
	repo, code := repoArg(ctx, env, "worktree", repo)
	if code != run.OK {
		return code
	}
	cfg, err := config.Load(env)
	if err != nil {
		return env.Fail(run.Error, err.Error())
	}
	quiet := env
	quiet.Stderr = io.Discard
	co, err := checkout.Find(ctx, quiet, cfg, repo)
	if errors.Is(err, checkout.ErrNone) {
		return env.Fail(run.Error, "no local checkout of "+repo+"; clone it first.")
	}
	if err != nil {
		return env.Fail(run.Error, err.Error())
	}
	if strings.Contains(co, "\n") {
		// Cut short, it can be the folder of another repo.
		return env.Fail(run.Error, "the checkout of "+repo+" has a line end in its path, which hopper can't use; rename the folder.")
	}
	state, err := env.StateDir()
	if err != nil {
		return env.Fail(run.Error, err.Error()+".")
	}
	dir := state + "/trains/" + repo
	r := &releaseFolder{env: env, te: newTrainEnv(env, nil), repo: repo, dir: dir, checkout: co, open: openTrain(dir), config: cfg.File}
	wt, err := r.get(ctx)
	if err != nil {
		return lanes.Exit(ctx, env, err)
	}
	return say(env, wt)
}

// repoArg is repo_or_current: the repo given, checked, or else the one of the folder we are in, in lower case.
func repoArg(ctx context.Context, env run.Env, what, repo string) (string, int) {
	if repo == "" {
		found, err := gh.New(env).CurrentRepo(ctx)
		if err != nil || found == "" {
			return "", env.Fail(run.Usage, "not in a GitHub checkout; use hopper train "+what+" owner/repo")
		}
		return jsontext.Lower(found), run.OK
	}
	if !refs.ValidRepo(repo) {
		return "", env.Fail(run.Usage, "train "+what+" takes owner/repo: "+repo)
	}
	return jsontext.Lower(repo), run.OK
}
