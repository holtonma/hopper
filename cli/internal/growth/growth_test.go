package growth

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/holtonma/hopper/cli/internal/run"
)

// repo is a checkout whose origin/main has 5 lines of shell: 3 in lib/hopper/a.sh and 2 in bin/hopper.
type repo struct {
	t   *testing.T
	dir string
	env map[string]string
}

func newRepo(t *testing.T) *repo {
	t.Helper()
	home := t.TempDir()
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(home, "gitconfig"))
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	r := &repo{t: t, dir: filepath.Join(home, "app"), env: map[string]string{}}
	if err := os.Mkdir(r.dir, 0o777); err != nil {
		t.Fatal(err)
	}
	r.git("init", "-q", "-b", "main")
	r.git("config", "--global", "user.name", "Test")
	r.git("config", "--global", "user.email", "test@example.com")
	r.write("lib/hopper/a.sh", "1\n2\n3\n")
	r.write("bin/hopper", "1\n2\n")
	r.write("cli/main.go", "package main\n")
	r.write(".gitignore", "*.log\n")
	r.write(reasons+"/README.md", "The format.\n")
	r.write(reasons+"/1-old.md", "+50\n\nSpent already.\n")
	r.commit()
	r.landed()
	r.git("switch", "-q", "-c", "work")
	return r
}

func (r *repo) git(args ...string) string {
	r.t.Helper()
	out, err := exec.Command("git", append([]string{"-C", r.dir}, args...)...).CombinedOutput()
	if err != nil {
		r.t.Fatalf("git %q: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func (r *repo) write(name, text string) {
	r.t.Helper()
	path := filepath.Join(r.dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o777); err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o666); err != nil {
		r.t.Fatal(err)
	}
}

func (r *repo) remove(name string) {
	r.t.Helper()
	if err := os.Remove(filepath.Join(r.dir, name)); err != nil {
		r.t.Fatal(err)
	}
}

func (r *repo) commit() {
	r.t.Helper()
	r.git("add", "-A")
	r.git("commit", "-q", "--allow-empty", "-m", "x")
}

// landed makes HEAD what origin/main is.
func (r *repo) landed() { r.git("update-ref", "refs/remotes/origin/main", "HEAD") }

func (r *repo) check(ctx context.Context) (code int, stdout, stderr string) {
	var out, problems bytes.Buffer
	code = Run(ctx, r.dir, run.Env{Getenv: func(name string) string { return r.env[name] }, Stdout: &out, Stderr: &problems})
	return code, out.String(), problems.String()
}

func (r *repo) passes(want string) {
	r.t.Helper()
	code, out, problems := r.check(r.t.Context())
	if code != run.OK || problems != "" || !strings.Contains(out, want) {
		r.t.Errorf("got %d, %q, %q; want it to pass with %q", code, out, problems, want)
	}
}

func (r *repo) fails(want string) {
	r.t.Helper()
	code, out, problems := r.check(r.t.Context())
	if code != run.Error || out != "" || !strings.Contains(problems, want) {
		r.t.Errorf("got %d, %q, %q; want it to fail with %q", code, out, problems, want)
	}
}

func TestMoreShellFails(t *testing.T) {
	r := newRepo(t)
	r.write("lib/hopper/a.sh", "1\n2\n3\n4\n5\n")
	r.commit()
	code, out, problems := r.check(t.Context())
	want := `shell-growth: these files grew:
  lib/hopper/a.sh +2
shell grew by 2 lines (5 to 7) and 0 are allowed; write new behaviour in Go (CLAUDE.md, "No new shell"), or, ` +
		"for a bug fix in a command still in shell or a hand-over to Go, give the reason in scripts/shell-growth/ (see its README.md)\n"
	if code != run.Error || out != "" || problems != want {
		t.Errorf("got %d, %q and:\n%s\nwant:\n%s", code, out, problems, want)
	}
}

func TestWhatPasses(t *testing.T) {
	for name, change := range map[string]func(*repo){
		"nothing":    func(*repo) {},
		"less shell": func(r *repo) { r.write("lib/hopper/a.sh", "1\n") },
		"a file less": func(r *repo) {
			r.remove("lib/hopper/a.sh") // not staged
		},
		"no shell left": func(r *repo) { r.git("rm", "-q", "-r", "lib", "bin") },
		"only Go":       func(r *repo) { r.write("cli/main.go", "package main\n\nfunc main() {}\n") },
		"moved lines": func(r *repo) {
			r.write("lib/hopper/a.sh", "1\n")
			r.write("lib/hopper/b.sh", "2\n3\n")
		},
		"an ignored file": func(r *repo) { r.write("lib/x.log", "1\n2\n") },
		"a link": func(r *repo) {
			if err := os.Symlink("hopper", filepath.Join(r.dir, "bin/link")); err != nil {
				r.t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRepo(t)
			change(r)
			r.passes("ok (")
			r.commit()
			r.passes("ok (")
		})
	}
}

func TestWhatCounts(t *testing.T) {
	for name, change := range map[string]func(*repo){
		"a new file":                func(r *repo) { r.write("lib/hopper/b.sh", "1\n") },
		"a file without .sh":        func(r *repo) { r.write("bin/other", "1\n") },
		"a last line without end":   func(r *repo) { r.write("bin/hopper", "1\n2\n3") },
		"a name with a line end":    func(r *repo) { r.write("lib/a\nb", "1\n") },
		"a tracked but ignored one": func(r *repo) { r.write(".gitignore", "bin/\n"); r.write("bin/hopper", "1\n2\n3\n") },
	} {
		t.Run(name, func(t *testing.T) {
			r := newRepo(t)
			change(r)
			r.fails("shell grew by 1 lines (5 to 6)")
		})
	}
}

// The first shell of a repo without any: git's count fails when it finds no line.
func TestNoShellOnTheBase(t *testing.T) {
	r := newRepo(t)
	r.git("rm", "-q", "-r", "lib", "bin")
	r.commit()
	r.landed()
	r.write("lib/a.sh", "1\n")
	r.fails("shell grew by 1 lines (0 to 1)")
}

// main lost shell after this branch left it: the branch didn't add any.
func TestBranchBehindMain(t *testing.T) {
	r := newRepo(t)
	r.git("switch", "-q", "main")
	r.write("lib/hopper/a.sh", "1\n")
	r.commit()
	r.landed()
	r.git("switch", "-q", "work")
	r.passes("5 on the base")
	r.git("merge", "-q", "--no-edit", "origin/main")
	r.passes("3 on the base")
}

func TestAllowance(t *testing.T) {
	r := newRepo(t)
	r.write("bin/hopper", "1\n2\n3\n4\n5\n")
	r.fails("grew by 3 lines (5 to 8) and 0 are allowed") // the old reason doesn't count
	r.write(reasons+"/12-fix.md", "+2\n\nA lock fix.\n")
	r.fails("and 2 are allowed")
	r.write(reasons+"/13-other-fix.md", "+1\n\nAnother.\n")
	r.passes("ok (8 lines")
	r.commit()
	r.passes("ok (8 lines")
	r.landed()
	r.write("bin/hopper", "1\n2\n3\n4\n5\n6\n")
	r.fails("grew by 1 lines (8 to 9) and 0 are allowed")
}

func TestBadReasons(t *testing.T) {
	const format = "write +N"
	for _, c := range []struct{ name, text, want string }{
		{"fix.md", "+2\n\nWhy.\n", "name it"},
		{"12-Fix.md", "+2\n\nWhy.\n", "name it"},
		{"more/12-fix.md", "+2\n\nWhy.\n", "name it"},
		{"12-fix.md", "", format},
		{"12-fix.md", "2\n\nWhy.\n", format},
		{"12-fix.md", "+0\n\nWhy.\n", format},
		{"12-fix.md", "+12345678\n\nWhy.\n", format},
		{"12-fix.md", "+2\nWhy.\n", format},
		{"12-fix.md", "+2\n\n \n", format},
	} {
		r := newRepo(t)
		r.write(reasons+"/"+c.name, c.text)
		r.fails(reasons + "/" + c.name + ": " + c.want)
	}
}

// pullRequest is what CI checks out: only GitHub's merge of the branch, with none of its parents.
func (r *repo) pullRequest() *repo {
	r.t.Helper()
	r.commit()
	r.git("switch", "-q", "--detach", "main")
	r.git("merge", "-q", "--no-ff", "--no-edit", "work")
	r.git("branch", "-f", "merged")
	ci := &repo{t: r.t, dir: r.dir + "-ci", env: map[string]string{"CI": "true", "GITHUB_BASE_REF": "main"}}
	if out, err := exec.Command("git", "clone", "-q", "--depth=1", "--branch=merged", "file://"+r.dir, ci.dir).CombinedOutput(); err != nil {
		r.t.Fatalf("%v\n%s", err, out)
	}
	return ci
}

func TestPullRequestInCI(t *testing.T) {
	r := newRepo(t)
	r.write("bin/hopper", "1\n2\n3\n")
	ci := r.pullRequest()
	ci.fails("shell grew by 1 lines (5 to 6)")
	ci.fails("shell grew by 1 lines (5 to 6)") // the base is there now

	r = newRepo(t)
	r.write("bin/hopper", "1\n")
	r.pullRequest().passes("ok (4 lines of shell, 5 on the base")
}

func TestPullRequestWithoutABase(t *testing.T) {
	r := newRepo(t)
	ci := r.pullRequest()
	ci.git("remote", "set-url", "origin", filepath.Join(r.dir, "none"))
	ci.fails("couldn't fetch the base")

	r.env = map[string]string{"CI": "true", "GITHUB_BASE_REF": "main"}
	r.git("switch", "-q", "work")
	r.fails("isn't the merge commit")
}

// A train's revert brings back the shell that the train removed, and must reach main.
func TestRevertOfATrain(t *testing.T) {
	r := newRepo(t)
	r.write("bin/hopper", "1\n2\n3\n")
	r.env["GITHUB_HEAD_REF"] = "revert/20261216-2"
	r.passes("revert/20261216-2 reverts a train")
	for _, branch := range []string{"revert/mine", "revert/20261216-2-more", "x/revert/20261216-2"} {
		r.env["GITHUB_HEAD_REF"] = branch
		r.fails("shell grew by 1 lines")
	}
}

func TestNothingToCompareWith(t *testing.T) {
	r := newRepo(t)
	r.git("update-ref", "-d", "refs/remotes/origin/main")
	r.passes("skipping the check")
	r.env["CI"] = "true"
	r.fails("no origin/main to compare")

	r = newRepo(t)
	r.dir = t.TempDir()
	r.fails("isn't a git checkout")
	r.git("init", "-q") // the pre-commit hook's snapshot: no commit yet
	r.passes("skipping the check")
	r.env["GITHUB_BASE_REF"] = "main"
	r.fails("git cat-file failed")
}

func TestStopped(t *testing.T) {
	r := newRepo(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if code, _, problems := r.check(ctx); code != run.Error || problems == "" {
		t.Errorf("got %d, %q", code, problems)
	}
}

// What git can't answer is a failure, never zero lines.
func TestGitThatFails(t *testing.T) {
	r := newRepo(t)
	const none = "0123456789012345678901234567890123456789"
	if lines, err := countAt(t.Context(), r.dir, none); err == nil {
		t.Errorf("counted %v at a commit that isn't there", lines)
	}
	if lines, err := allowance(t.Context(), r.dir, none); err == nil {
		t.Errorf("allowed %d against a commit that isn't there", lines)
	}
	r.write(".git/index", "broken")
	r.fails("git ls-files failed")
}
