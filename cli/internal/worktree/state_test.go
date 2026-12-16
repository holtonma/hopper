package worktree

import (
	"context"
	"errors"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

// state runs hopper checkout-state. HOME stands for the place's.
func (p *place) state(args ...string) (int, string) {
	p.t.Helper()
	for i := range args {
		args[i] = strings.ReplaceAll(args[i], "HOME", p.home)
	}
	var out strings.Builder
	code := RunState(p.t.Context(), args, p.env(&out))
	return code, strings.ReplaceAll(out.String()+p.stderr.String(), p.home, "HOME")
}

func (p *place) says(dir, want string) {
	p.t.Helper()
	if code, got := p.state("HOME/" + dir); code != 0 || got != want+"\n" {
		p.t.Errorf("exit %d, %q\nwant %q", code, got, want)
	}
}

func TestCheckoutState(t *testing.T) {
	p := newPlace(t)
	app := "git/app"
	p.says(app, "ok: HOME/git/app is clean on main")
	p.commit("origin", "b")
	p.git("-C", app, "fetch", "-q", "origin")
	p.says(app, "ok: HOME/git/app is clean on main") // behind isn't in the way
	p.commit(app, "c")
	p.write(app+"/a", "changed")
	p.write(app+"/d", "")
	p.git("-C", app, "add", "d")
	p.write(app+"/e", "")
	p.says(app, "not ok: HOME/git/app is on main; 1 staged, 1 unstaged, 1 untracked, 1 ahead, 1 behind")

	p.git("-C", app, "worktree", "add", "-q", "-b", "fix", p.home+"/git/fix", "origin/main")
	p.git("-C", app, "config", "branch.fix.hopperIssue", "o/app#3")
	p.says("git/fix", "not ok: HOME/git/fix is on fix; default main (made for o/app#3)")
	code, out := p.state("HOME/git/fix", "--json")
	want := `{
  "path": "HOME/git/fix",
  "branch": "fix",
  "detached": false,
  "default_branch": "main",
  "staged": 0,
  "unstaged": 0,
  "untracked": 0,
  "ahead": 0,
  "behind": 0,
  "issue": "o/app#3",
  "linked_worktree": true,
  "on_default": false,
  "clean": true,
  "ok": false
}
`
	if code != 0 || out != want {
		t.Errorf("exit %d\n%s", code, out)
	}
	p.git("-C", "git/fix", "switch", "-q", "--detach")
	p.says("git/fix", "not ok: HOME/git/fix is detached HEAD; default main")
	if _, out := p.state("HOME/git/fix", "--json"); !strings.Contains(out, `"branch": null`) || !strings.Contains(out, `"ahead": null`) {
		t.Errorf("detached:\n%s", out)
	}
	p.git("init", "-q", "-b", "trunk", "new")
	p.says("new", "not ok: HOME/new is on trunk; default branch unknown")
}

func TestCheckoutStateThatCantSay(t *testing.T) {
	p := newPlace(t)
	for args, want := range map[string]string{
		"--nope": "2 hopper: unknown option for checkout-state: --nope (see hopper checkout-state --help)\n",
		"a b":    "2 hopper: checkout-state takes one folder.\n",
		"HOME":   "1 hopper: not a git checkout: HOME\n",
	} {
		code, got := p.state(strings.Fields(args)...)
		if got = strconv.Itoa(code) + " " + got; got != want {
			t.Errorf("%s: got %q, want %q", args, got, want)
		}
	}
	t.Chdir(p.home + "/git/app")
	if code, got := p.state(); code != 0 || got != "ok: HOME/git/app is clean on main\n" {
		t.Errorf("without a folder: exit %d, %q", code, got)
	}
	p.gitThat(`case " $* " in *' status '*) exit 1 ;; esac`)
	if code, got := p.state(); code != 1 || got != "hopper: can't read the git status of HOME/git/app.\n" {
		t.Errorf("a status that fails is never clean: exit %d, %q", code, got)
	}
	t.Setenv("PATH", p.home)
	if code, got := p.state(); code != 1 || got != "hopper: gh is needed (https://cli.github.com).\n" {
		t.Errorf("without gh: exit %d, %q", code, got)
	}
}

// A question that is cut off at any point is an error, never an answer.
func TestStoppedInTheMiddle(t *testing.T) {
	p := newPlace(t)
	p.git("-C", "origin", "branch", "fix")
	p.git("-C", "git/app", "branch", "-q", "fix", "origin/main")
	p.pulls(pull("5", `"fix"`, "T"))
	log := p.home + "/count"
	for name, try := range map[string]func(context.Context) int{
		"checkout-state": func(ctx context.Context) int {
			return RunState(ctx, []string{p.home + "/git/app"}, p.env(new(strings.Builder)))
		},
		"worktree": func(ctx context.Context) int {
			return Run(ctx, []string{"o/app#1"}, p.env(new(strings.Builder)))
		},
	} {
		for n := 1; ; n++ {
			p.remove("count")
			p.remove("stopped")
			// The nth git says that it runs, and then waits until it is stopped.
			p.gitThat(`echo x >>'` + log + `'
if [ "$(grep -c x '` + log + `')" -eq ` + strconv.Itoa(n) + ` ]; then : >'` + p.home + `/stopped'; exec sleep 60; fi`)
			ctx, cancel := context.WithCancel(t.Context())
			done := make(chan int)
			go func() { done <- try(ctx) }()
			code, reached := -1, false
			for code < 0 {
				select {
				case code = <-done:
				case <-t.Context().Done():
					t.Fatal("the test was stopped")
				case <-time.After(5 * time.Millisecond):
					if _, err := os.Stat(p.home + "/stopped"); err == nil {
						reached = true
						cancel()
					} else if !errors.Is(err, os.ErrNotExist) {
						t.Fatal(err)
					}
				}
			}
			cancel()
			if !reached {
				if code != 0 || n < 6 {
					t.Errorf("%s: whole at git number %d: exit %d, %s", name, n, code, &p.stderr)
				}
				break
			}
			if code != 1 || p.stderr.Len() == 0 {
				t.Errorf("%s: stopped in git number %d: exit %d, %q", name, n, code, &p.stderr)
			}
			p.remove("bin/git")
			p.remove("git/app-gardenlanternsflicker") // made before a later git was stopped
			p.git("-C", "git/app", "worktree", "prune")
		}
	}
}

// full is a stdout that can't be written.
type full struct{}

func (full) Write([]byte) (int, error) { return 0, errors.New("no space") }

func TestAnAnswerThatCantBePrinted(t *testing.T) {
	p := newPlace(t)
	env := p.env(new(strings.Builder))
	env.Stdout = full{}
	if code := RunState(t.Context(), []string{p.home + "/git/app"}, env); code != 1 || p.stderr.String() != "hopper: can't print the answer: no space.\n" {
		t.Errorf("exit %d, %q", code, &p.stderr)
	}
}

func TestCount(t *testing.T) {
	tests := []struct {
		status string
		want   [3]int
	}{
		{"", [3]int{}},
		{"?? a\x00?? b\x00", [3]int{0, 0, 2}},
		{"MM a\x00 M b\x00A  c\x00", [3]int{2, 2, 0}},
		{"R  new\x00old\x00 M c\x00", [3]int{1, 1, 0}},
		{" R new\x00?? old\x00", [3]int{0, 1, 0}}, // the old path, whatever it looks like
		{" C new\x00old\x00?? x\x00", [3]int{0, 1, 1}},
		{"UU a\x00", [3]int{1, 1, 0}},
	}
	for _, tt := range tests {
		var s state
		s.count(tt.status)
		if got := [3]int{s.staged, s.unstaged, s.untracked}; got != tt.want {
			t.Errorf("%q: got %v, want %v", tt.status, got, tt.want)
		}
	}
}
