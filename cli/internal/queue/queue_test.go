package queue

import (
	"context"
	"errors"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/holtonma/hopper/cli/internal/run"
)

type command = func(context.Context, []string, run.Env) int

// world is a HOME, and a gh on PATH that answers from files: repo, kind, title, issue, pull and
// board. One that isn't there makes the call fail.
type world struct {
	t    *testing.T
	home string
	vars map[string]string
}

func newWorld(t *testing.T) *world {
	t.Helper()
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	w := &world{t: t, home: home, vars: map[string]string{"HOME": home}}
	w.write("bin/gh", `#!/bin/sh
cd "`+home+`" || exit 9
case "$*" in
  'repo view '*) cat repo ;;
  *HopperItemId*) cat kind ;;
  *HopperProject*) cat board ;;
  'issue view '*'title -q .title') cat title ;;
  'issue view '*) cat issue ;;
  'pr view '*) cat pull ;;
esac 2>/dev/null
`)
	if err := os.Chmod(filepath.Join(home, "bin/gh"), 0o777); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", filepath.Join(home, "bin")+":"+os.Getenv("PATH"))
	w.write("repo", "o/app\n")
	w.write("kind", "Issue I\n")
	w.write(".config/hopper/config", "owner=o\nproject=1\n")
	w.board(items...)
	return w
}

func (w *world) write(name, text string) {
	w.t.Helper()
	file := filepath.Join(w.home, name)
	if err := os.MkdirAll(filepath.Dir(file), 0o777); err != nil {
		w.t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(text), 0o666); err != nil {
		w.t.Fatal(err)
	}
}

func (w *world) remove(name string) {
	w.t.Helper()
	if err := os.Remove(filepath.Join(w.home, name)); err != nil {
		w.t.Fatal(err)
	}
}

func (w *world) board(nodes ...string) {
	w.write("board", `{"data":{"repositoryOwner":{"projectV2":{"id":"P","title":"H","url":"u","fields":{"nodes":[]},
	"items":{"pageInfo":{"hasNextPage":false,"endCursor":null},"nodes":[`+strings.Join(nodes, ",")+`]}}}}}`)
}

// node is an item of the board. more is added to it, and replaces what is there.
func node(kind, repo, number, state, labels, blockers, more string) string {
	return `{"id":"I` + number + `","content":{"__typename":"` + kind + `","id":"C","number":` + number + `,"title":"T` + number + `",
	"url":"u/` + number + `","state":"` + state + `","repository":{"nameWithOwner":"` + repo + `"},
	"labels":{"totalCount":0,"nodes":[` + labels + `]},"blockedBy":{"nodes":[` + blockers + `]}}` + more + `}`
}

var items = []string{
	node("Issue", "o/app", "1", "OPEN", `{"name":"Bug"},{"name":"b, c"}`, "", `,"priority":{"name":"P2"},"queue":{"number":2.0}`),
	node("Issue", "o/web", "2", "OPEN", "", "", `,"priority":{"name":"P0"},"status":{"name":"Todo"}`),
	node("PullRequest", "O/App", "3", "OPEN", "", "", `,"priority":{"name":"P1"},"status":{"name":"In Progress"},"queue":{"number":1.5}`),
	node("Issue", "o/app", "4", "CLOSED", "", "", ""),
	node("Issue", "o/app", "5", "OPEN", "", "", `,"isArchived":true`),
	node("Issue", "o/app", "6", "OPEN", "",
		`{"id":"B","number":1,"state":"OPEN","repository":{"nameWithOwner":"O/app"}},{"id":"B","number":2,"state":"OPEN","repository":{"nameWithOwner":"o/web"}}`, ""),
}

func (w *world) run(c command, args ...string) (code int, stdout, stderr string) {
	var out, said strings.Builder
	code = c(w.t.Context(), args, run.Env{
		Getenv: func(name string) string { return w.vars[name] }, Stdout: &out, Stderr: &said,
	})
	return code, out.String(), said.String()
}

func (w *world) want(c command, args string, code int, stdout, stderr string) {
	w.t.Helper()
	gotCode, gotOut, gotSaid := w.run(c, strings.Fields(args)...)
	if gotCode != code || gotOut != stdout || gotSaid != stderr {
		w.t.Errorf("%q: exit %d\nstdout %q\nstderr %q\nwant %d\nstdout %q\nstderr %q", args, gotCode, gotOut, gotSaid, code, stdout, stderr)
	}
}

const (
	one   = "P2  o/app#1  T1  [Bug, b, c]  (Todo)\n"
	two   = "P0  o/web#2  T2  (Todo)\n"
	three = "P1  PR O/App#3  T3  (In Progress)\n"
	four  = "-  o/app#4  T4  (Done)\n"
	six   = "-  o/app#6  T6  (Waiting for #1, o/web#2)\n"
	note  = "hopper: showing o/app only (--all for the whole board)\n"
)

func TestList(t *testing.T) {
	w := newWorld(t)
	for args, want := range map[string]string{
		"--all":                              two + three + one + six,
		"--all --done":                       two + three + one + four + six,
		"--all --done --status done":         four,
		"--all --status todo":                two + one,
		"--all --status IN-PROGRESS":         three,
		"--all --status waiting":             six,
		"--all --status needs-you":           "",
		"--all --status in-review":           "",
		"--all --limit 02":                   two + three,
		"--all --limit 0":                    two + three + one + six,
		"--all --limit 99999999999999999999": two + three + one + six,
		"--all --label bug":                  one,
		"--all --label bug --label x":        "",
		"--repo O/WEB":                       two,
	} {
		w.want(RunList, args, 0, want, "")
	}
	w.want(RunList, "", 0, three+one+six, note)
	w.want(RunList, "--repo o/none --json", 0, "[]\n", "")
	w.remove("repo")
	w.want(RunList, "", 0, two+three+one+six, "")
	w.want(RunList, "--repo o/app --limit 1 --label bug --json", 0, `[
  {
    "ref": "o/app#1",
    "kind": "issue",
    "repo": "o/app",
    "number": 1,
    "title": "T1",
    "url": "u/1",
    "state": "OPEN",
    "labels": [
      "Bug",
      "b, c"
    ],
    "priority": "P2",
    "status": null,
    "queue": 2.0,
    "position": 0,
    "waiting_for": []
  }
]
`, "")
}

func TestUsage(t *testing.T) {
	w := newWorld(t)
	tests := []struct {
		command command
		args    string
		want    string
	}{
		{RunList, "--nope", "unknown option for list: --nope (see hopper list --help)"},
		{RunList, "--label", "--label needs a value."},
		{RunList, "--repo app", "--repo takes owner/repo: app"},
		{RunList, "--limit x", "--limit takes a number: x"},
		{RunList, "--status nope", "unknown status: nope (todo, in-progress, needs-you, in-review, done)"},
		{RunList, "--all --repo o/app", "use --repo or --all, not both."},
		{RunNext, "--status todo", "unknown option for next: --status (see hopper next --help)"},
		{RunNext, "--all --repo o/app", "use --repo or --all, not both."},
		{RunQueue, "--all", "unknown queue command: --all (show, add, rm, clear)"},
		{RunQueue, "--json --all", "unknown option for queue: --all (see hopper queue --help)"},
		{RunBrief, "", "brief takes one issue or PR ref (see hopper brief --help)"},
		{RunBrief, "x", "not an issue ref: x (use 12, #12 or owner/repo#12)"},
		{RunName, "1 2", "name takes one issue ref (see hopper name --help)"},
		{RunName, "x", "not an issue ref: x (use 12, #12 or owner/repo#12)"},
		{RunWhere, "", "where takes one issue ref or owner/repo (see hopper where --help)"},
		{RunWhere, "app", "not a repo: app (use owner/repo or an issue ref)"},
		{RunWhere, "0", "not an issue ref: 0 (use 12, #12 or owner/repo#12)"},
	}
	for _, tt := range tests {
		w.want(tt.command, tt.args, 2, "", "hopper: "+tt.want+"\n")
	}
}

func TestNext(t *testing.T) {
	w := newWorld(t)
	w.want(RunNext, "--all", 0, one, "")        // queued
	w.want(RunNext, "--repo o/web", 0, two, "") // nothing queued there
	w.want(RunNext, "", 0, one, note)           // the queue's first isn't Todo
	if _, out, _ := w.run(RunNext, "--all", "--json"); !strings.HasPrefix(out, "{\n  \"ref\": \"o/app#1\",\n") || !strings.HasSuffix(out, "\n}\n") {
		t.Errorf("got %s", out)
	}
	w.want(RunNext, "--all --label x", 3, "", "hopper: nothing to do: no Todo items match.\n")
	w.want(RunNext, "--label x", 3, "", note+"hopper: nothing to do in o/app: no Todo items match. hopper next --all looks at the whole board.\n")
}

func TestQueue(t *testing.T) {
	w := newWorld(t)
	w.want(RunQueue, "", 0, "1. "+three+"2. "+one, "")
	if _, out, _ := w.run(RunQueue, "--json"); !strings.Contains(out, `"queue": 1.5,`) || !strings.Contains(out, `"queue": 2.0,`) {
		t.Errorf("the queue must be as GitHub wrote it: %s", out)
	}
	for _, odd := range []string{`1e999`, `"2.0"`, `"x"`, `true`} {
		w.board(node("Issue", "o/app", "1", "OPEN", "", "", `,"queue":{"number":`+odd+`}`))
		const all = "hopper: can't read all of project 1 of o: "
		for args, c := range map[string]command{"--json": RunQueue, "--all --json": RunNext} {
			w.want(c, args, 1, "", all+odd+" isn't a number. Try again, or check: hopper doctor\n")
		}
	}
}

func TestNoBoard(t *testing.T) {
	w := newWorld(t)
	w.remove("board")
	for _, c := range []command{RunList, RunNext, RunQueue} {
		if code, out, said := w.run(c); code != 1 || out != "" || !strings.HasSuffix(said, "hopper: can't read project 1 of o. Check: hopper doctor\n") {
			t.Errorf("got %d, %q, %q", code, out, said)
		}
	}
	w.remove(".config/hopper/config")
	w.want(RunQueue, "", 1, "", "hopper: no Hopper project is set up yet. Run: hopper init\n")
	w.vars = nil
	for c, args := range map[string]command{"": RunQueue, "o/app": RunWhere} {
		if code, _, said := w.run(args, strings.Fields(c)...); code != 1 || !strings.Contains(said, "set HOME") {
			t.Errorf("without HOME: %d, %q", code, said)
		}
	}
}

func TestNoGH(t *testing.T) {
	w := newWorld(t)
	t.Setenv("PATH", t.TempDir())
	for _, c := range []command{RunList, RunNext, RunQueue, RunBrief, RunName} {
		w.want(c, "--nope", 1, "", "hopper: gh is needed (https://cli.github.com).\n")
	}
	w.want(RunWhere, "12", 2, "", "hopper: can't tell which repo #12 is in here; use owner/repo#12\n")
}

func TestBrief(t *testing.T) {
	w := newWorld(t)
	w.write("issue", `{"title":"T %d","url":"u","state":"OPEN","body":"B\r\n","labels":[{"name":"a"},{"name":"b"}],
	"author":{"login":"alice"},"createdAt":"D","comments":[{"author":null,"body":"c1"},{"author":{"login":""},"createdAt":"","body":""}]}`)
	const start = "URL: u\nState: OPEN   Priority: "
	const end = "\nLabels: a, b\nOpened by alice on D\n\nB\r\n\n\n--- Comments (2)\n\n@unknown, ?:\nc1\n\n@, :\n\n"
	w.want(RunBrief, "1", 0, "o/app#1: T %d\n"+start+"P2   Status: Todo"+end, "")
	w.want(RunBrief, "O/app#6", 0, "O/app#6: T %d\n"+start+"-   Status: Waiting for #1, o/web#2"+end, "")
	w.want(RunBrief, "9", 0, "o/app#9: T %d\n"+start+"-   Status: not in Hopper"+end, "")
	w.remove("board")
	if code, out, _ := w.run(RunBrief, "1"); code != 1 || out != "" {
		t.Errorf("without the board: %d, %q", code, out)
	}
	w.write(".config/hopper/config", "owner=o\n")
	w.want(RunBrief, "1", 0, "o/app#1: T %d\n"+start+"-   Status: not in Hopper"+end, "")

	w.write("kind", "PullRequest P\n")
	w.write("pull", `{"title":"PR","url":"u","state":"OPEN","body":null,"labels":[],"comments":[],"headRefName":"fix","isDraft":true,
	"isCrossRepository":true,"files":[{"path":"a b","changeType":"ADDED"},{"path":"c"}]}`)
	w.want(RunBrief, "3", 0, "o/app#3: PR\nPull request: fix -> ? (draft) (from a fork)\n"+start+"-   Status: not in Hopper\nLabels: -\n"+
		"Opened by unknown on ?\n\n(no description)\n\n--- Files (2)\nadded  a b\n?  c\n\n--- Comments (0)\n", "")
	// A null, or an answer without its comments, isn't an issue without any.
	for _, kind := range []string{"Issue", "PullRequest"} {
		w.write("kind", kind+" X\n")
		for _, odd := range []string{`null`, `{}`, `{"title":"T","comments":null}`} {
			w.write("issue", odd)
			w.write("pull", odd)
			w.want(RunBrief, "3", 1, "", "hopper: can't read o/app#3: gh's answer isn't what hopper expects (it has no comments list). Try again, or update gh.\n")
		}
	}
	w.write("pull", "")
	if code, out, said := w.run(RunBrief, "3"); code != 1 || out != "" || !strings.Contains(said, "can't read o/app#3: gh's answer isn't") {
		t.Errorf("an empty answer: %d, %q, %q", code, out, said)
	}
	w.remove("pull")
	if code, _, said := w.run(RunBrief, "3"); code != 1 || !strings.HasSuffix(said, "hopper: can't read o/app#3. Check the ref and gh auth status.\n") {
		t.Errorf("a failure: %d, %q", code, said)
	}
}

func TestRunName(t *testing.T) {
	w := newWorld(t)
	w.write("title", "Sitemap freshness\n")
	w.want(RunName, "12", 0, "app-sitemapfreshness\n", "")
	w.write("title", "\n")
	w.want(RunName, "o/web#12", 0, "web-12\n", "")
	w.remove("title")
	if code, out, said := w.run(RunName, "12"); code != 1 || out != "" || !strings.HasSuffix(said, "hopper: can't read o/app#12. Check the ref and gh auth status.\n") {
		t.Errorf("got %d, %q, %q", code, out, said)
	}
}

func TestWhere(t *testing.T) {
	w := newWorld(t)
	code, _, said := w.run(RunWhere, "o/app")
	if code != 3 || !strings.HasPrefix(said, "hopper: no local checkout of o/app found under: "+w.home+"/git. Clone it") {
		t.Errorf("got %d, %q", code, said)
	}
	dir := filepath.Join(w.home, "git", "app")
	for _, args := range [][]string{{"init", "-q", dir}, {"-C", dir, "remote", "add", "origin", "git@github.com:o/app.git"}} {
		if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	}
	for _, args := range []string{"o/app", "O/APP#7", "#7", "7"} {
		w.want(RunWhere, args, 0, dir+"\n", "")
	}
	w.write(".config/hopper/config", "checkout.o/app=/nope\n")
	w.want(RunWhere, "o/app", 1, "", "hopper: the checkout set for o/app in "+w.home+"/.config/hopper/config doesn't exist: /nope\n")
}

type full struct{}

func (full) Write([]byte) (int, error) { return 0, errors.New("disk full") }

func TestAnswerThatCannotBePrinted(t *testing.T) {
	var said strings.Builder
	if code := say(run.Env{Stdout: full{}, Stderr: &said}, "x"); code != 1 || said.String() != "hopper: can't print the answer: disk full.\n" {
		t.Errorf("got %d, %q", code, &said)
	}
}

func TestLimitBeyondInt(t *testing.T) {
	f, err := parse("list", []string{"--limit", "99999999999999999999"}, "--limit")
	if err != nil || f.limit != math.MaxInt {
		t.Errorf("got %d, %v", f.limit, err)
	}
}
