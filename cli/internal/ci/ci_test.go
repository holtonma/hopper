package ci

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/holtonma/hopper/cli/internal/gh"
	"github.com/holtonma/hopper/cli/internal/run"
)

// box is a git repo with main, a fake gh that answers from files, and the settings GitHub Actions gives.
type box struct {
	t        *testing.T
	root, gh string
	vars     map[string]string
	out, err strings.Builder
}

func newBox(t *testing.T) *box {
	t.Helper()
	for name, value := range map[string]string{"GIT_CONFIG_GLOBAL": "/dev/null", "GIT_CONFIG_SYSTEM": "/dev/null",
		"GIT_AUTHOR_NAME": "t", "GIT_AUTHOR_EMAIL": "t@example.com", "GIT_COMMITTER_NAME": "t", "GIT_COMMITTER_EMAIL": "t@example.com"} {
		t.Setenv(name, value)
	}
	b := &box{t: t, root: t.TempDir(), gh: t.TempDir()}
	b.git("init", "-q", "-b", "main", ".")
	b.save("a", "a")
	program := filepath.Join(b.gh, "gh")
	script := `#!/bin/sh
for a; do
  case "$a" in
    */commits/*/pulls) f=heads ;;
    */pulls/*) f=pull ;;
    */jobs) f=jobs ;;
    */runs) f=runs ;;
  esac
done
printf '%s\n' "$f" >>"` + b.gh + `/log"
[ ! -e "` + b.gh + `/$f.exit" ] || { echo "$f down" >&2; exit 1; }
cat "` + b.gh + `/$f"
`
	if err := os.WriteFile(program, []byte(script), 0o777); err != nil {
		t.Fatal(err)
	}
	b.vars = map[string]string{"HOPPER_GH": program, "GITHUB_REPOSITORY": "o/app"}
	return b
}

func (b *box) git(args ...string) string {
	b.t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = b.root
	out, err := cmd.CombinedOutput()
	if err != nil {
		b.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// save commits FILE with TEXT, and returns the commit.
func (b *box) save(file, text string) string {
	b.t.Helper()
	if err := os.MkdirAll(filepath.Dir(filepath.Join(b.root, file)), 0o777); err != nil {
		b.t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(b.root, file), []byte(text), 0o666); err != nil {
		b.t.Fatal(err)
	}
	b.git("add", file)
	b.git("commit", "-q", "-m", file)
	return b.git("rev-parse", "HEAD")
}

// answer sets what gh says for a route: pull, heads, runs or jobs.
func (b *box) answer(route, text string) {
	b.t.Helper()
	if err := os.WriteFile(filepath.Join(b.gh, route), []byte(text+"\n"), 0o666); err != nil {
		b.t.Fatal(err)
	}
}

func (b *box) fails(route string) {
	b.t.Helper()
	if err := os.WriteFile(filepath.Join(b.gh, route+".exit"), nil, 0o666); err != nil {
		b.t.Fatal(err)
	}
}

func (b *box) asked() string {
	text, _ := os.ReadFile(filepath.Join(b.gh, "log"))
	_ = os.Remove(filepath.Join(b.gh, "log"))
	return strings.TrimSpace(string(text))
}

func (b *box) env() run.Env {
	b.out.Reset()
	b.err.Reset()
	return run.Env{Getenv: func(name string) string { return b.vars[name] }, Stdout: &b.out, Stderr: &b.err}
}

func (b *box) run(args ...string) int { return Run(context.Background(), b.root, args, b.env()) }

// branch makes branch NAME from main with FILES (name, text pairs), merges it into main without a fast-forward on
// a copy of main called merge, as GitHub's test merge does, and returns the head and the merge.
func (b *box) branch(name string, files ...string) (head, merge string) {
	b.t.Helper()
	b.git("switch", "-q", "-c", name, "main")
	for i := 0; i+1 < len(files); i += 2 {
		head = b.save(files[i], files[i+1])
	}
	b.git("switch", "-q", "-C", "merge", "main")
	b.git("merge", "-q", "--no-ff", "-m", "merge", name)
	merge = b.git("rev-parse", "HEAD")
	b.git("switch", "-q", "main")
	return head, merge
}

func (b *box) event(name string, ev any) {
	b.t.Helper()
	text, err := json.Marshal(ev)
	if err != nil {
		b.t.Fatal(err)
	}
	file := filepath.Join(b.gh, "event.json")
	if err := os.WriteFile(file, text, 0o666); err != nil {
		b.t.Fatal(err)
	}
	b.vars["GITHUB_EVENT_NAME"], b.vars["GITHUB_EVENT_PATH"] = name, file
}

func pull(number int, branch, title string) map[string]any {
	return map[string]any{"number": number, "pull_request": map[string]any{"title": title, "head": map[string]any{"ref": branch}}}
}

func (b *box) plan() decision {
	return plan(context.Background(), b.root, gh.New(b.env()), b.env())
}

func TestRunArguments(t *testing.T) {
	b := newBox(t)
	for _, args := range [][]string{{}, {"nope"}, {"plan", "x"}, {"repeats"}, {"repeats", "main", "main"},
		{"repeats", strings.Repeat("a", 40)}, {"repeats", strings.Repeat("a", 40), ""}, {"macos-tests"}, {"macos-tests", ""},
		{"bash-parse", "x"}} {
		if code := b.run(args...); code != run.Usage {
			t.Errorf("%q: exit %d, want 2", args, code)
		}
	}
	delete(b.vars, "GITHUB_REPOSITORY")
	if code := b.run("repeats", strings.Repeat("a", 40), "main"); code != run.Usage ||
		!strings.Contains(b.err.String(), "set GITHUB_REPOSITORY") {
		t.Errorf("without a repo: exit %d, %q", code, b.err.String())
	}
	if code := Run(context.Background(), t.TempDir(), []string{"plan"}, b.env()); code != run.Error ||
		b.err.String() != "ci: run ci in a checkout of the repo; git couldn't find one.\n" {
		t.Errorf("outside a checkout: exit %d, %q", code, b.err.String())
	}
}

func TestPlanForAPullRequest(t *testing.T) {
	b := newBox(t)
	_, merge := b.branch("fix", "lib/x.sh", "x")
	b.vars["GITHUB_SHA"] = merge
	b.event("pull_request", pull(7, "fix", "Fix x"))
	b.answer("pull", `{"title": "Fix x", "head_ref": "fix", "head_repo": "o/app", "labels": ["bug"]}`)
	if code := b.run("plan"); code != run.OK || b.out.String() != "tested=false\nfull=false\nwhy="+whyShort+"\n" ||
		b.err.String() != "ci: "+whyShort+"\n" {
		t.Errorf("an ordinary PR: exit %d, %q, %q", code, b.out.String(), b.err.String())
	}
	if got := b.asked(); got != "pull" {
		t.Errorf("asked %q", got)
	}

	for _, c := range []struct {
		name, live string
		event      map[string]any
		why        string
	}{
		{"a release branch", "", pull(7, "release/2026-12-25-1", "Fix x"), whyTrain},
		{"a train's title", "", pull(7, "fix", "Train 20261225-1"), whyTrain},
		{"a release branch now", `{"title": "Fix x", "head_ref": "release/x", "head_repo": "o/app", "labels": []}`, pull(7, "fix", "Fix x"), whyTrain},
		{"a train's title now", `{"title": "Train 1", "head_ref": "fix", "head_repo": "o/app", "labels": []}`, pull(7, "fix", "Fix x"), whyTrain},
		{"the label", `{"title": "Fix x", "head_ref": "fix", "head_repo": "o/app", "labels": ["bug", "full-mac-tests"]}`, pull(7, "fix", "Fix x"), whyAsked},
		{"no number", "", map[string]any{"pull_request": map[string]any{}}, whyEvent},
		{"no pull request", "", map[string]any{"number": 7}, whyEvent},
	} {
		if c.live != "" {
			b.answer("pull", c.live)
		}
		b.event("pull_request", c.event)
		if d := b.plan(); d != (decision{full: true, why: c.why}) {
			t.Errorf("%s: got %+v", c.name, d)
		}
	}
	b.answer("pull", `{"title": "Fix x", "head_ref": "fix", "head_repo": "o/app", "labels": []}`)
	b.event("pull_request", pull(7, "fix", "Fix x"))
	b.fails("pull")
	if d := b.plan(); d != (decision{full: true, why: whyUnread}) {
		t.Errorf("a PR that can't be read: got %+v", d)
	}
}

func TestPlanForChangesToCI(t *testing.T) {
	b := newBox(t)
	b.answer("pull", `{"title": "t", "head_ref": "f", "head_repo": "o/app", "labels": []}`)
	b.event("pull_request", pull(7, "f", "t"))
	for i, file := range []string{".github/workflows/ci.yml", "Makefile", "scripts/test", "scripts/test-parts", "scripts/deps",
		"test/helpers.bash", "test/macos-tests", "cli/cmd/ci/main.go", "cli/internal/ci/plan.go", "cli/internal/gh/ci.go"} {
		_, merge := b.branch("f"+string(rune('a'+i)), "lib/y", "y", file, "x")
		b.vars["GITHUB_SHA"] = merge
		if d := b.plan(); d != (decision{full: true, why: whyChanges}) {
			t.Errorf("%s: got %+v", file, d)
		}
	}
	// Moving the list away changes it too: both of a rename's paths count.
	b.git("switch", "-q", "-c", "moved", "main")
	b.save("test/macos-tests", "test/unit/a.bats\n")
	b.git("switch", "-q", "main")
	b.git("merge", "-q", "moved")
	b.git("switch", "-q", "-c", "away", "main")
	b.git("mv", "test/macos-tests", "test/mac-list")
	b.git("commit", "-q", "-m", "away")
	b.git("switch", "-q", "-C", "merge", "main")
	b.git("merge", "-q", "--no-ff", "-m", "merge", "away")
	b.vars["GITHUB_SHA"] = b.git("rev-parse", "HEAD")
	b.git("switch", "-q", "main")
	if d := b.plan(); d != (decision{full: true, why: whyChanges}) {
		t.Errorf("a rename: got %+v", d)
	}
	// A path that git would quote, as it isn't plain ASCII, still counts.
	_, merge := b.branch("accent", ".github/workflows/été \"x\".yml", "x")
	b.vars["GITHUB_SHA"] = merge
	if d := b.plan(); d != (decision{full: true, why: whyChanges}) {
		t.Errorf("a path git quotes: got %+v", d)
	}
	// Only the paths named: test/scripts-test is no runner, and a file next to the list isn't it.
	_, merge = b.branch("near", "scripts/test-other", "x", "test/macos-tests-old", "x", "github/x", "x")
	b.vars["GITHUB_SHA"] = merge
	if d := b.plan(); d.full {
		t.Errorf("paths that only look like them: got %+v", d)
	}
	// The commit tested must be a merge of two, and one that git knows.
	b.vars["GITHUB_SHA"] = b.git("rev-parse", "near")
	if d := b.plan(); d != (decision{full: true, why: whyNoMerge}) {
		t.Errorf("one parent: got %+v", d)
	}
	b.vars["GITHUB_SHA"] = strings.Repeat("0", 40)
	if d := b.plan(); d != (decision{full: true, why: whyNoMerge}) {
		t.Errorf("an unknown commit: got %+v", d)
	}
}

func TestPlanWithoutItsFacts(t *testing.T) {
	b := newBox(t)
	b.vars["GITHUB_SHA"] = b.git("rev-parse", "HEAD")
	if d := b.plan(); d != (decision{full: true, why: whyEvent}) {
		t.Errorf("no event: got %+v", d)
	}
	b.event("pull_request", pull(7, "f", "t"))
	if err := os.WriteFile(b.vars["GITHUB_EVENT_PATH"], []byte("{"), 0o666); err != nil {
		t.Fatal(err)
	}
	if d := b.plan(); d != (decision{full: true, why: whyEvent}) {
		t.Errorf("an event that isn't JSON: got %+v", d)
	}
	b.event("pull_request", pull(7, "f", "t"))
	for name, value := range map[string]string{"GITHUB_SHA": "main", "GITHUB_REPOSITORY": ""} {
		kept := b.vars[name]
		b.vars[name] = value
		if d := b.plan(); d != (decision{full: true, why: whyEvent}) {
			t.Errorf("%s=%q: got %+v", name, value, d)
		}
		b.vars[name] = kept
	}
	b.event("workflow_dispatch", map[string]any{})
	if d := b.plan(); d != (decision{full: true, why: whyOther}) {
		t.Errorf("another event: got %+v", d)
	}
	for _, ref := range []string{"refs/tags/v1", "", "refs/heads/"} {
		b.event("push", map[string]any{"ref": ref})
		if d := b.plan(); d != (decision{full: true, why: whyNotPush}) {
			t.Errorf("a push of %q: got %+v", ref, d)
		}
	}
	if b.asked() != "" {
		t.Error("asked GitHub without a pull request")
	}
	for _, why := range []string{whyRepeated, whyPush, whyNotPush, whyEvent, whyOther, whyTrain, whyUnread, whyAsked,
		whyNoMerge, whyNoDiff, whyChanges, whyShort} {
		if strings.ContainsAny(why, "\r\n") {
			t.Errorf("%q has a line end", why)
		}
	}
}

func TestPlanWritesItsOutput(t *testing.T) {
	b := newBox(t)
	env := b.env()
	env.Stdout = failing{}
	b.vars["GITHUB_SHA"] = b.git("rev-parse", "HEAD")
	if code := planCommand(context.Background(), b.root, env); code != run.Error ||
		!strings.Contains(b.err.String(), "the Mac jobs run in full") {
		t.Errorf("exit %d, %q", code, b.err.String())
	}
}

type failing struct{}

func (failing) Write([]byte) (int, error) { return 0, os.ErrClosed }
