package worktree

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/holtonma/hopper/cli/internal/run"
)

// place is a HOME with an origin, its clone git/app, and a gh on PATH that answers from the files
// kind, title, pulls and head. One that isn't there makes the call fail.
type place struct {
	t      *testing.T
	home   string
	vars   map[string]string
	stderr strings.Builder
}

func newPlace(t *testing.T) *place {
	t.Helper()
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	p := &place{t: t, home: home, vars: map[string]string{"HOME": home}}
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(home, "gitconfig"))
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("PATH", filepath.Join(home, "bin")+":"+os.Getenv("PATH"))
	p.program("gh", `cd '`+home+`' || exit 9
case "$*" in
  *HopperItemId*) cat kind ;;
  *HopperIssuePrs*) cat pulls ;;
  *headRefName*) cat head ;;
  *title*) cat title ;;
  *) exit 1 ;;
esac 2>/dev/null`)
	p.write("kind", "Issue C\n")
	p.write("title", "Garden lanterns flicker\n")
	p.pulls()
	p.write(".config/hopper/config", "owner=o\nproject=1\ncheckout.o/app="+home+"/git/app\n")

	p.git("init", "-q", "-b", "main", "origin")
	p.commit("origin", "a")
	p.git("clone", "-q", home+"/origin", "git/app")
	return p
}

func (p *place) write(name, text string) {
	p.t.Helper()
	file := filepath.Join(p.home, name)
	if err := os.MkdirAll(filepath.Dir(file), 0o777); err != nil {
		p.t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(text), 0o666); err != nil {
		p.t.Fatal(err)
	}
}

func (p *place) program(name, script string) {
	p.t.Helper()
	p.write("bin/"+name, "#!/bin/sh\n"+script+"\n")
	if err := os.Chmod(filepath.Join(p.home, "bin", name), 0o777); err != nil {
		p.t.Fatal(err)
	}
}

// gitThat puts a git on PATH that runs script first. The real one is "$GIT".
func (p *place) gitThat(script string) {
	p.t.Helper()
	real, err := exec.LookPath("git")
	if err != nil {
		p.t.Fatal(err)
	}
	p.program("git", "GIT='"+real+"'\n"+script+"\nexec \"$GIT\" \"$@\"")
	p.t.Cleanup(func() { _ = os.Remove(filepath.Join(p.home, "bin/git")) })
}

func (p *place) remove(name string) {
	p.t.Helper()
	if err := os.RemoveAll(filepath.Join(p.home, name)); err != nil {
		p.t.Fatal(err)
	}
}

func (p *place) git(args ...string) string {
	p.t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@example.com"}, args...)...)
	cmd.Dir = p.home
	out, err := cmd.CombinedOutput()
	if err != nil {
		p.t.Fatalf("git %q: %v\n%s", args, err, out)
	}
	return strings.TrimSuffix(string(out), "\n")
}

// commit adds a file to the checkout dir and commits it.
func (p *place) commit(dir, file string) {
	p.t.Helper()
	p.write(dir+"/"+file, file)
	p.git("-C", dir, "add", file)
	p.git("-C", dir, "commit", "-q", "-m", file)
}

// pulls sets the issue's pull requests.
func (p *place) pulls(all ...string) {
	p.write("pulls", `{"data":{"repository":{"issue":{"closedByPullRequestsReferences":{"nodes":[`+strings.Join(all, ",")+`]}}}}}`)
}

func pull(number, branch, at string) string {
	return `{"number":` + number + `,"state":"OPEN","headRefName":` + branch + `,"createdAt":"` + at + `","repository":{"nameWithOwner":"o/app"}}`
}

func (p *place) env(out *strings.Builder) run.Env {
	p.stderr.Reset()
	return run.Env{Getenv: func(name string) string { return p.vars[name] }, Stdout: out, Stderr: &p.stderr}
}

// want runs hopper worktree. HOME in what it says stands for the place's.
func (p *place) want(args string, code int, stdout, stderr string) {
	p.t.Helper()
	var out strings.Builder
	got := Run(p.t.Context(), strings.Fields(strings.ReplaceAll(args, "HOME", p.home)), p.env(&out))
	stdout, stderr = strings.ReplaceAll(stdout, "HOME", p.home), strings.ReplaceAll(stderr, "HOME", p.home)
	if got != code || out.String() != stdout || p.stderr.String() != stderr {
		p.t.Errorf("worktree %s: exit %d\nstdout %q\nstderr %q\nwant %d\nstdout %q\nstderr %q", args, got, &out, &p.stderr, code, stdout, stderr)
	}
}

const (
	fresh = "HOME/git/app-gardenlanternsflicker"
	made  = "hopper: new worktree " + fresh + " on "
)

func TestANewBranch(t *testing.T) {
	p := newPlace(t)
	p.commit("origin", "later") // only a fetch brings it
	p.want("o/app#12", 0, fresh+"\n", made+"app-gardenlanternsflicker, from origin/main\n")
	tree := "git/app-gardenlanternsflicker"
	if got := p.git("-C", tree, "rev-parse", "HEAD"); got != p.git("-C", "origin", "rev-parse", "HEAD") {
		t.Errorf("it starts at %s", got)
	}
	if got := p.git("-C", tree, "config", "branch.app-gardenlanternsflicker.hopperIssue"); got != "o/app#12" {
		t.Errorf("it is for %q", got)
	}
	if got := p.git("-C", tree, "for-each-ref", "--format=%(upstream)", "refs/heads/app-gardenlanternsflicker"); got != "" {
		t.Errorf("its upstream is %q", got)
	}
	p.want("o/app#12", 1, "", "hopper: "+fresh+" already exists. Use it, or remove it first.\n")
	p.git("-C", "git/app", "worktree", "remove", p.home+"/"+tree)
	p.want("o/app#12", 1, "", "hopper: the branch app-gardenlanternsflicker already exists in HOME/git/app. Use it, or delete it first.\n")
	p.git("-C", "git/app", "branch", "-q", "-D", "app-gardenlanternsflicker")

	// Without the network it starts from what is here.
	p.git("-C", "git/app", "remote", "set-url", "origin", p.home+"/gone")
	p.want("o/app#12 --dir HOME/git/app", 0, fresh+"\n",
		"hopper: couldn't fetch origin/main; starting from the local copy, which may be behind.\n"+made+"app-gardenlanternsflicker, from origin/main\n")
}

func TestAPullRequestsBranch(t *testing.T) {
	p := newPlace(t)
	p.git("-C", "origin", "switch", "-q", "-c", "fix/a")
	p.commit("origin", "fix")
	p.git("-C", "origin", "switch", "-q", "main")
	p.write("kind", "PullRequest C\n")
	p.write("head", "fix/a false\n")
	p.want("o/app#5", 0, fresh+"\n", made+"fix/a, the branch of o/app#5\n")
	tree := p.home + "/git/app-gardenlanternsflicker"
	if got := p.git("-C", tree, "rev-parse", "--abbrev-ref", "@{u}"); got != "origin/fix/a" {
		t.Errorf("its upstream is %s", got)
	}
	if got := p.git("-C", tree, "config", "branch.fix/a.hopperIssue"); got != "o/app#5" {
		t.Errorf("it is for %s", got)
	}

	// An issue with open pull requests gets the newest one's branch.
	p.write("kind", "Issue C\n")
	p.write("title", "Other words entirely\n")
	p.pulls(pull("5", `"fix/a"`, "2026-01-02"), pull("4", `"old"`, "2026-01-01"))
	newest := "hopper: o/app#12 has 2 open PRs; using the newest, o/app#5.\n"
	p.want("o/app#12", 1, "", newest+"hopper: the branch fix/a is already checked out in another worktree. Use that one.\n")
	p.git("-C", "git/app", "worktree", "remove", tree)
	p.git("-C", "origin", "switch", "-q", "fix/a")
	p.commit("origin", "more")
	p.git("-C", "origin", "switch", "-q", "main")
	other := "HOME/git/app-wordsentirely"
	p.want("o/app#12", 0, other+"\n", newest+"hopper: new worktree "+other+" on fix/a, the branch of o/app#5\n")
	tree = p.home + "/git/app-wordsentirely"
	if got := p.git("-C", tree, "rev-parse", "HEAD"); got != p.git("-C", "origin", "rev-parse", "fix/a") {
		t.Errorf("the local branch that was behind is at %s", got)
	}

	// One with commits that are only here is left alone.
	p.commit("git/app-wordsentirely", "mine")
	mine := p.git("-C", tree, "rev-parse", "HEAD")
	p.git("-C", "git/app", "worktree", "remove", tree)
	p.pulls(pull("5", `"fix/a"`, "2026-01-02"))
	p.want("o/app#12", 1, "", "hopper: the local branch fix/a has commits that aren't on origin. Push or remove them first.\n")
	if got := p.git("-C", "git/app", "rev-parse", "fix/a"); got != mine {
		t.Errorf("fix/a moved to %s", got)
	}
}

func TestWhatWorktreeRefuses(t *testing.T) {
	p := newPlace(t)
	p.want("", 2, "", "hopper: usage: hopper worktree REF [--dir DIR]\n")
	p.want("o/app#1 o/app#2", 2, "", "hopper: worktree takes one issue ref.\n")
	p.want("o/app#1 --dir", 2, "", "hopper: --dir needs a folder.\n")
	p.want("--nope", 2, "", "hopper: unknown option for worktree: --nope (see hopper worktree --help)\n")
	p.want("o/app#1 --dir HOME", 1, "", "hopper: not a git checkout: HOME\n")
	var out strings.Builder
	if code := Run(t.Context(), []string{"nonsense#"}, p.env(&out)); code != 2 {
		t.Errorf("a bad ref is exit %d", code)
	}
	if code := Run(t.Context(), []string{"o/none#1"}, p.env(&out)); code != 3 || !strings.Contains(p.stderr.String(), "no local checkout of o/none found") {
		t.Errorf("no checkout: exit %d, %q", code, &p.stderr)
	}
	p.git("clone", "-q", "origin", "line\nend")
	if code := Run(t.Context(), []string{"o/app#1", "--dir", p.home + "/line\nend"}, p.env(&out)); code != 1 ||
		!strings.Contains(p.stderr.String(), "has a line end in its path") {
		t.Errorf("a line end: exit %d, %q", code, &p.stderr)
	}

	pulls, err := os.ReadFile(filepath.Join(p.home, "pulls"))
	if err != nil {
		t.Fatal(err)
	}
	p.write("pulls", "{}")
	p.want("o/app#12", 1, "", "hopper: can't tell whether o/app#12 has an open PR; check gh auth status and try again.\n")
	p.write("pulls", string(pulls))
	for branch, shown := range map[string]string{"null": "", `"-x"`: "-x", `"a..b"`: "a..b"} {
		p.pulls(pull("5", branch, "T"))
		p.want("o/app#12", 1, "", "hopper: o/app#5's branch name isn't usable here: "+shown+"\n")
	}
	p.pulls(pull("5", `"gone"`, "T"))
	p.want("o/app#12", 1, "", "hopper: couldn't fetch gone from origin. Check your network and access, then try again.\n")

	p.write("kind", "PullRequest C\n")
	p.want("o/app#5", 1, "", "hopper: can't read o/app#5's branch. Check the ref and gh auth status.\n")
	p.write("head", "main true\n")
	p.want("o/app#5", 1, "", "hopper: o/app#5 is from a fork; PRs from forks can't be worked here. Ask the owner.\n")
	p.remove("title")
	p.want("o/app#5", 1, "", "hopper: can't read o/app#5. Check the ref and gh auth status.\n")
	if got := p.git("-C", "git/app", "worktree", "list"); strings.Contains(got, "\n") {
		t.Errorf("a refusal made a worktree:\n%s", got)
	}

	t.Setenv("PATH", p.home)
	p.want("o/app#1", 1, "", "hopper: gh is needed (https://cli.github.com).\n")
}

func TestACheckoutWithoutADefaultBranch(t *testing.T) {
	p := newPlace(t)
	p.git("init", "-q", "bare")
	p.want("o/app#1 --dir HOME/bare", 1, "", "hopper: can't tell the default branch of HOME/bare; run git remote set-head origin --auto there.\n")
	p.git("-C", "bare", "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/dev")
	p.want("o/app#1 --dir HOME/bare", 1, "", "hopper: couldn't fetch origin/dev; starting from the local copy, which may be behind.\n"+
		"hopper: HOME/bare has no origin/dev to start from. Fetch it, then try again.\n")
}

// What each git command that fails is called. script fails when the arguments have a word.
func TestGitThatFails(t *testing.T) {
	p := newPlace(t)
	p.git("-C", "origin", "branch", "fix")
	fails := func(words string) string {
		return `case " $* " in *" ` + words + ` "*) echo 'fatal: no' >&2; exit 1 ;; esac`
	}
	clean := func() {
		p.remove("bin/git")
		p.remove("git/app-gardenlanternsflicker")
		p.git("-C", "git/app", "worktree", "prune")
		p.git("-C", "git/app", "for-each-ref", "refs/heads/fix", "refs/heads/app-gardenlanternsflicker")
		for _, branch := range []string{"fix", "app-gardenlanternsflicker"} {
			p.git("-C", "git/app", "update-ref", "-d", "refs/heads/"+branch)
		}
	}
	p.gitThat(fails("worktree add"))
	p.want("o/app#1", 1, "", "hopper: git couldn't create the worktree "+fresh+": fatal: no\n")
	clean()
	p.gitThat(fails("config branch.app-gardenlanternsflicker.hopperIssue"))
	p.want("o/app#1", 1, "", "hopper: made "+fresh+", but couldn't record which issue it is for.\n")
	clean()
	p.pulls(pull("5", `"fix"`, "T"))
	p.gitThat(fails("worktree add"))
	p.want("o/app#1", 1, "", "hopper: git couldn't create the worktree "+fresh+": fatal: no\n")
	clean()
	p.gitThat(fails("--set-upstream-to=origin/fix"))
	p.want("o/app#1", 1, "", "hopper: made "+fresh+", but couldn't set its upstream to origin/fix.\n")
	clean()
	p.git("-C", "git/app", "branch", "-q", "fix", "origin/main")
	p.gitThat(fails("branch -q -f"))
	p.want("o/app#1", 1, "", "hopper: couldn't fast-forward the local branch fix.\n")
	clean()
	p.gitThat(fails("config branch.fix.hopperIssue"))
	p.want("o/app#1", 1, "", "hopper: made "+fresh+", but couldn't record which issue it is for.\n")
}

func TestTheFetchNeverAsks(t *testing.T) {
	p := newPlace(t)
	log := filepath.Join(p.home, "asked")
	p.gitThat(`case " $* " in *' fetch '*) echo "$GIT_TERMINAL_PROMPT|$GIT_SSH_COMMAND" >>'` + log + `'; exit 1 ;; esac`)
	run := func() string {
		t.Helper()
		p.remove("asked")
		var out strings.Builder
		if code := Run(t.Context(), []string{"o/app#1"}, p.env(&out)); code != 0 {
			t.Fatalf("exit %d: %s", code, &p.stderr)
		}
		text, err := os.ReadFile(log)
		if err != nil {
			t.Fatal(err)
		}
		p.git("-C", "git/app", "worktree", "remove", "--force", p.home+"/git/app-gardenlanternsflicker")
		p.git("-C", "git/app", "branch", "-q", "-D", "app-gardenlanternsflicker")
		return string(text)
	}
	if got := run(); got != "0|ssh -o BatchMode=yes -o ConnectTimeout=10\n" {
		t.Errorf("got %q", got)
	}
	// An ssh command of the user's own stays.
	p.git("-C", "git/app", "config", "core.sshCommand", "ssh -i key")
	if got := run(); got != "0|\n" {
		t.Errorf("with core.sshCommand: %q", got)
	}
	p.git("-C", "git/app", "config", "--unset", "core.sshCommand")
	t.Setenv("GIT_SSH_COMMAND", "mine")
	p.vars["GIT_SSH_COMMAND"] = "mine"
	if got := run(); got != "0|mine\n" {
		t.Errorf("with GIT_SSH_COMMAND: %q", got)
	}
}

// A git worktree add that takes too long, with a child (such as a hook) that the TERM doesn't reach.
func TestAnAddThatTakesTooLong(t *testing.T) {
	p := newPlace(t)
	p.gitThat(`case " $* " in *' worktree add '*) trap 'exit 1' TERM; sleep 60 & wait; exit 1 ;; esac`)
	var out strings.Builder
	m := maker{env: p.env(&out), fetchWithin: fetchLimit, addWithin: 300 * time.Millisecond}
	started := time.Now()
	err := m.run(t.Context(), []string{"o/app#1"})
	want := strings.ReplaceAll("git took more than 300ms to create the worktree "+fresh+", so hopper stopped it. Look at what is left of that folder"+
		" and of the branch app-gardenlanternsflicker in HOME/git/app, and remove them before you try again.", "HOME", p.home)
	if err == nil || err.Error() != want {
		t.Errorf("got %v\nwant %s", err, want)
	}
	if took := time.Since(started); took > 40*time.Second {
		t.Errorf("it waited %s for the child", took)
	}
}

func TestAFetchThatTakesTooLong(t *testing.T) {
	p := newPlace(t)
	p.gitThat(`case " $* " in *' fetch '*) exec sleep 60 ;; esac`)
	var out strings.Builder
	m := maker{env: p.env(&out), fetchWithin: 300 * time.Millisecond, addWithin: addLimit}
	p.pulls(pull("5", `"fix"`, "T"))
	want := "git took more than 300ms to fetch fix from origin into " + p.home + "/git/app, so hopper stopped it. Check your network, then try again."
	if err := m.run(t.Context(), []string{"o/app#1"}); err == nil || err.Error() != want {
		t.Errorf("got %v\nwant %s", err, want)
	}
	// A new branch starts from what is here.
	p.pulls()
	if err := m.run(t.Context(), []string{"o/app#1"}); err != nil || !strings.HasPrefix(p.stderr.String(),
		"hopper: git took more than 300ms to fetch origin/main, so hopper stopped it; starting from the local copy, which may be behind.\n") {
		t.Errorf("got %v, %q", err, &p.stderr)
	}
}
