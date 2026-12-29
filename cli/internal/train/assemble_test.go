package train

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/holtonma/hopper/cli/internal/clock"
	"github.com/holtonma/hopper/cli/internal/jsontext"
	"github.com/holtonma/hopper/cli/internal/proc"
	"github.com/holtonma/hopper/cli/internal/run"
	"github.com/holtonma/hopper/cli/internal/trainstate"
)

// A test binary that is started as train-exec is train-exec: assemble starts this program for each command of the
// tests.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == "train-exec" {
		if name := os.Getenv("HOPPER_TEST_SYSTEM"); name != "" { // the tests' own: what macOS does, on any machine
			system = name
		}
		os.Exit(RunTrainExec(context.Background(), os.Args[2:], run.Env{Getenv: os.Getenv, Stdout: os.Stdout, Stderr: os.Stderr}))
	}
	os.Exit(m.Run())
}

// What GitHub says besides the gate's answers, for assemble.
const assembleRoutes = `  *'query HopperReleasePrs('*) case "$*" in *after=*) answer=release-2 ;; *) answer=release ;; esac ;;
  *'query HopperPullState('*) answer=pullstate ;;
  'pr create'*) [ ! -e create.err ] || { cat create.err >&2; exit 1; }; cat >pr-body; echo "$*" >>created; cat pr-url; exit 0 ;;
  'pr close'*) echo "$*" >>closed; [ ! -e close.err ] || exit 1; exit 0 ;;
`

const noReleasePRs = `{"data": {"repository": {"pullRequests": {"pageInfo": {"hasNextPage": false, "endCursor": null}, "nodes": []}}}}`

// assembleBox is a gate box whose repo has ready cars to assemble.
type assembleBox struct {
	*gateBox
	now    time.Time
	moved  func() bool // the clock is 3 days later once this says so
	board  []string    // the calls of the board's commands
	code   map[string]int
	answer map[string]string
	vars   map[string]string
	mu     sync.Mutex
}

func newAssemble(t *testing.T) *assembleBox {
	t.Helper()
	b := &assembleBox{gateBox: newGate(t), now: time.Date(2027, 1, 6, 10, 0, 0, 0, time.UTC), code: map[string]int{}, answer: map[string]string{}}
	b.vars = map[string]string{"HOME": b.dir, "XDG_STATE_HOME": b.dir + "/state", "HOPPER_POLL_SECONDS": "0"}
	b.moved = func() bool { return false }
	b.write("bin/gh", strings.Replace(routes, "case \"$*\" in\n", "case \"$*\" in\n"+assembleRoutes, 1))
	b.write("release", noReleasePRs)
	b.write("pullstate", `{"state": "OPEN"}`)
	b.write("pr-url", "https://github.com/O/App/pull/900\n")
	b.write("settings", strings.Replace(gateSettings, `"tests": [["true"]]`, `"tests": [["true"]], "notify": {"push": false}`, 1))
	b.pulls, b.items = nil, nil
	board := func(name string) boardCommand {
		return func(_ context.Context, args []string, env run.Env) int {
			b.mu.Lock()
			defer b.mu.Unlock()
			b.board = append(b.board, name+" "+strings.Join(args, " "))
			fmt.Fprint(env.Stdout, b.answer[name])
			return b.code[name]
		}
	}
	SetBoard(board("status"), board("front"), board("add"), board("queue"), board("shipped"))
	t.Cleanup(func() { SetBoard(nil, nil, nil, nil, nil) })
	b.answer["status"] = "true\n"
	return b
}

// env is the env of a run of assemble: its clock moves only when the test says.
func (b *assembleBox) assembleEnv() run.Env {
	e := b.env()
	e.Getenv = func(name string) string { return b.vars[name] }
	e.Clock = clock.Clock{
		Now: func() time.Time {
			if b.moved() {
				return b.now.Add(72 * time.Hour)
			}
			return b.now
		},
		Sleep: func(ctx context.Context, _ time.Duration) error { return ctx.Err() },
	}
	return e
}

// car adds car n: a branch from main that writes text to file, its PR n and its issue n+1, In review and reviewed.
func (b *assembleBox) car(n int, file, text string) string {
	b.t.Helper()
	branch := fmt.Sprintf("car-%d", n)
	b.git("git/app", "switch", "-q", "-c", branch, "main")
	head := b.commit(file, text)
	b.git("git/app", "push", "-q", "origin", branch)
	b.git("git/app", "switch", "-q", "main")
	b.pull(n, fields{"headRefOid": head, "headRefName": branch, "files": filesOf(file), "commits": ciOf(head, ran("test", "SUCCESS"))})
	b.item(n+1, "In review")
	b.review(fmt.Sprintf("hopper-app-%d", n+1), head)
	b.answers()
	return head
}

// onMain commits on main and pushes it.
func (b *assembleBox) onMain(file, text string) string {
	b.t.Helper()
	b.git("git/app", "switch", "-q", "main")
	head := b.commit(file, text)
	b.git("git/app", "push", "-q", "origin", "main")
	return head
}

// tests sets the settings' tests.
func (b *assembleBox) tests(commands string) {
	b.t.Helper()
	text, err := os.ReadFile("settings")
	if err != nil {
		b.t.Fatal(err)
	}
	s := jsontext.ParseObject(text)
	s.Set("tests", jsontext.ParseObject([]byte(`{"t": `+commands+`}`)).Get("t"))
	b.write("settings", jsontext.Indent(s))
}

// assemble runs it, and returns its JSON on success.
func (b *assembleBox) assemble(code int, args ...string) *jsontext.Object {
	b.t.Helper()
	got := Run(b.t.Context(), append([]string{"assemble"}, append(args, "o/app")...), b.assembleEnv())
	if got != code {
		b.t.Fatalf("assemble = %d, want %d:\n%s%s", got, code, &b.stdout, &b.stderr)
	}
	if code != run.OK {
		return nil
	}
	o := jsontext.ParseObject([]byte(b.stdout.String()))
	if o == nil {
		b.t.Fatalf("assemble printed %s", &b.stdout)
	}
	return o
}

func (b *assembleBox) read(name string) string {
	b.t.Helper()
	text, err := os.ReadFile(name)
	if err != nil {
		b.t.Fatal(err)
	}
	return string(text)
}

func (b *assembleBox) state(id string) *jsontext.Object {
	b.t.Helper()
	return jsontext.ParseObject([]byte(b.read(app + "/runs/" + id + "/state.json")))
}

func field(o *jsontext.Object, key string) string { return jsontext.Compact(o.Get(key)) }

func TestAssembleTwoCars(t *testing.T) {
	b := newAssemble(t)
	h1 := b.car(301, "a.txt", "a\n")
	b.car(303, "b.txt", "b\n")
	o := b.assemble(run.OK)
	const id = "20270106-1"
	for key, want := range map[string]string{
		"train": `"` + id + `"`, "release_pr": "900", "cars": `["o/app#301","o/app#303"]`, "bumped": "[]", "left_out": "[]",
		"review_id": `"train-o-app-` + id + `"`, "worktree": `"` + b.dir + `/git/app-train"`, "checks_reused": "null", "parked": "[]",
		"flaky_tests": "[]", "merged_by_rule": "[]", "ci_failed": "[]", "conflicts": "[]",
	} {
		if got := field(o, key); got != want {
			t.Errorf("%s = %s, want %s", key, got, want)
		}
	}
	st := b.state(id)
	if field(st, "status") != `"open"` || field(st, "phase") != `"assembled"` || field(jsontext.Child(st, "release"), "branch") != `"release/2027-01-06-1"` {
		t.Errorf("the state is %s", jsontext.Compact(st))
	}
	cars := st.Get("cars").([]any)
	if c := cars[0].(*jsontext.Object); strings.Join(c.Keys(), ",") != "pr,number,url,title,head,head_branch,kind,item,files,merged_by_rule" ||
		field(c, "head") != `"`+h1+`"` {
		t.Errorf("a car is %s", jsontext.Compact(c))
	}
	body := b.read("pr-body")
	if !strings.HasPrefix(body, "Release train "+id+" for o/app: 2 car(s) on main at "+b.base[:7]+".\n") ||
		!strings.Contains(body, "| o/app#301 | o/app#302 | PR 301 | "+h1[:7]+" |") {
		t.Errorf("the body is %s", body)
	}
	plan := b.read(b.dir + "/.claude/plans/train-o-app-" + id + ".md")
	for _, want := range []string{"# Release train " + id + " for o/app\n", "## Overlaps\n\nNone by file.\n", "## When to hold the train",
		"### o/app#301: PR 301\n\n(No plan copy found for review hopper-app-302.)"} {
		if !strings.Contains(plan, want) {
			t.Errorf("the plan has no %q:\n%s", want, plan)
		}
	}
	// The release branch is on origin, with a merge for each car that names the train.
	log := b.git(".", "-C", "origin.git", "log", "--format=%s", "release/2027-01-06-1")
	if !strings.HasPrefix(log, "Train "+id+": o/app#303 PR 303\nTrain "+id+": o/app#301 PR 301\n") {
		t.Errorf("the branch is %s", log)
	}
	if b.board != nil {
		t.Errorf("the board was written: %q", b.board)
	}
	// Another one now: the open train is up to date, so it stays.
	b.write("head", b.base)
	b.assemble(run.Error)
	if !strings.Contains(b.stderr.String(), "train "+id+" of o/app is still open; depart or abandon it first") {
		t.Errorf("stderr: %s", &b.stderr)
	}
}

func TestAssembleBumpsAndLeavesOut(t *testing.T) {
	b := newAssemble(t)
	b.car(301, "a.txt", "car\n") // a.txt is 1 on main: it changes it too
	b.car(303, "b.txt", "one\n")
	b.car(305, "b.txt", "two\n") // only with 303
	b.onMain("a.txt", "main\n")
	o := b.assemble(run.OK)
	if got := field(o, "cars"); got != `["o/app#303"]` {
		t.Errorf("cars %s", got)
	}
	bumped := o.Get("bumped").([]any)[0].(*jsontext.Object)
	if !strings.HasPrefix(text(bumped, "reason"), "o/app#301 conflicts with the default branch in a.txt. Bring the branch up to date") {
		t.Errorf("bumped %s", jsontext.Compact(bumped))
	}
	left := o.Get("left_out").([]any)[0].(*jsontext.Object)
	if text(left, "reason") != "conflicts with o/app#303 in b.txt; it waits for a later train" {
		t.Errorf("left out %s", jsontext.Compact(left))
	}
	if len(b.board) != 2 || !strings.HasPrefix(b.board[0], "status o/app#302 todo --comment Train bump: 20270106-1\no/app#301 conflicts") ||
		b.board[1] != "front --front o/app#302" {
		t.Errorf("board %q", b.board)
	}
	if !strings.Contains(b.stderr.String(), "left out: o/app#305 conflicts with o/app#303 in b.txt") {
		t.Errorf("stderr %s", &b.stderr)
	}
	events := b.read(b.dir + "/state/hopper/events.jsonl")
	if !strings.Contains(events, `"kind":"bumped"`) || !strings.Contains(events, `"conflict":{"real":true,"paths":["a.txt"],"path_count":1`) {
		t.Errorf("events %s", events)
	}
}

func TestAssembleEveryCarBumped(t *testing.T) {
	b := newAssemble(t)
	b.car(301, "a.txt", "car\n")
	b.onMain("a.txt", "main\n")
	b.code["status"], b.code["front"] = 1, 1
	b.answer["status"] = ""
	b.assemble(run.Nothing)
	for _, want := range []string{"couldn't send o/app#302 back to Todo; do it by hand.", "couldn't put o/app#302 first in the queue.",
		"no train for o/app: every car was bumped."} {
		if !strings.Contains(b.stderr.String(), want) {
			t.Errorf("stderr has no %q: %s", want, &b.stderr)
		}
	}
	if _, err := os.Stat(app + "/runs/20270106-1"); err == nil {
		t.Error("the run was kept")
	}
}

func TestBoardStopsTheTrain(t *testing.T) {
	for _, code := range []int{130, 143} {
		b := newAssemble(t)
		b.car(301, "a.txt", "car\n")
		b.onMain("a.txt", "main\n")
		b.code["front"] = code
		b.assemble(code)
		if strings.Contains(b.stderr.String(), "first in the queue") {
			t.Errorf("%d: %s", code, &b.stderr)
		}
	}
	// A park, too.
	b := newAssemble(t)
	b.car(301, "app/auth/x", "x\n")
	b.code["status"] = 130
	b.assemble(130)
	if len(b.board) != 1 || !strings.HasPrefix(b.board[0], "status --reason exclusion o/app#302 needs-you --comment Train exclusion: o/app#301 needs") {
		t.Errorf("board %q", b.board)
	}
}

func TestAssembleParks(t *testing.T) {
	b := newAssemble(t)
	b.car(301, "app/auth/x", "x\n")
	b.car(303, "b.txt", "b\n")
	o := b.assemble(run.OK)
	if field(o, "parked") != `["o/app#301"]` || !strings.Contains(b.stderr.String(), "parked for the owner (excluded from trains): o/app#301\n") {
		t.Errorf("parked %s: %s", field(o, "parked"), &b.stderr)
	}
	if _, err := os.Stat(app + "/park-failed"); err == nil {
		t.Error("park-failed is there")
	}
	// One that couldn't be parked.
	b = newAssemble(t)
	b.car(301, "app/auth/x", "x\n")
	b.answer["status"] = ""
	b.assemble(run.Nothing)
	if !strings.Contains(b.stderr.String(), "couldn't park o/app#302; set it to Needs you by hand.") || b.read(app+"/park-failed") == "" {
		t.Errorf("stderr %s", &b.stderr)
	}
}

func TestAssembleSendsBack(t *testing.T) {
	b := newAssemble(t)
	head := b.car(301, "a.txt", "car\n")
	b.car(303, "b.txt", "b\n")
	b.pulls[0]["commits"] = ciOf(head, ran("test", "FAILURE"))
	b.pulls[0]["mergeable"] = "CONFLICTING"
	b.answers()
	b.write("pullstate", b.json(fields{"state": "OPEN", "headRefOid": head}))
	b.onMain("a.txt", "main\n")
	o := b.assemble(run.OK)
	if field(o, "ci_failed") != `["o/app#301"]` || field(o, "conflicts") != `["o/app#301"]` {
		t.Errorf("%s", jsontext.Compact(o))
	}
	if len(b.board) != 2 || !strings.HasPrefix(b.board[0], "status o/app#302 todo --comment Train bump: ci-20270106\no/app#301 can't go in a train: its required checks failed on commit "+
		head[:7]+" (test failure), and it conflicts") {
		t.Errorf("board %q", b.board)
	}
	for _, want := range []string{"sent back to their lanes (CI failed): o/app#301\n", "sent back to their lanes (conflict with the default branch): o/app#301\n"} {
		if !strings.Contains(b.stderr.String(), want) {
			t.Errorf("stderr has no %q: %s", want, &b.stderr)
		}
	}
}

// The lane pushed a new head after the gate read the failed checks of the old one (#368): the car waits for the next
// round, with or without a conflict, and so it does when GitHub doesn't say what its head is now.
func TestAssembleLeavesACarWhoseHeadMoved(t *testing.T) {
	for name, tt := range map[string]struct {
		conflict bool
		state    string // what GitHub says of the PR after the gate, or "" for a failed read
		why      string
	}{
		"moved":                 {state: `{"state": "OPEN", "headRefOid": "` + strings.Repeat("e", 40) + `"}`, why: "its head moved since its checks were read."},
		"moved, conflicting":    {conflict: true, state: `{"state": "OPEN", "headRefOid": "` + strings.Repeat("e", 40) + `"}`, why: "its head moved since its checks were read."},
		"no head in the answer": {state: `{"state": "OPEN"}`, why: "couldn't read its head on GitHub."},
		"read failed":           {why: "couldn't read its head on GitHub."},
	} {
		t.Run(name, func(t *testing.T) {
			b := newAssemble(t)
			head := b.car(301, "a.txt", "car\n")
			b.car(303, "b.txt", "b\n")
			b.pulls[0]["commits"] = ciOf(head, ran("test", "FAILURE"))
			if tt.conflict {
				b.pulls[0]["mergeable"] = "CONFLICTING"
				b.onMain("a.txt", "main\n")
			}
			b.answers()
			b.write("pullstate", tt.state)
			if tt.state == "" {
				b.write("pullstate.err", "HTTP 502\n")
			}
			o := b.assemble(run.OK)
			if field(o, "ci_failed") != `[]` || field(o, "conflicts") != `[]` || field(o, "cars") != `["o/app#303"]` {
				t.Errorf("%s", jsontext.Compact(o))
			}
			if slices.ContainsFunc(b.board, func(call string) bool { return strings.Contains(call, "o/app#302") }) {
				t.Errorf("board %q", b.board)
			}
			if want := "left o/app#301 for the next round: " + tt.why; !strings.Contains(b.stderr.String(), want) || strings.Contains(b.stderr.String(), "sent back") {
				t.Errorf("stderr has no %q: %s", want, &b.stderr)
			}
			if events, _ := os.ReadFile(b.dir + "/state/hopper/events.jsonl"); strings.Contains(string(events), `"bumped"`) {
				t.Errorf("events %s", events)
			}
		})
	}
}

func TestAssembleFailingTests(t *testing.T) {
	b := newAssemble(t)
	b.car(301, "a.txt", "a\n")
	b.car(303, "b.txt", "b\n")
	b.write("bin/check", "#!/bin/sh\necho all of it\nif [ -e b.txt ]; then [ -z \"$HOPPER_FAILED_TESTS\" ] || printf 't/one\\tbreaks\\n' >\"$HOPPER_FAILED_TESTS\"; exit 1; fi\n")
	b.tests(`[["check"]]`)
	b.vars["PATH"] = b.dir + "/bin:" + os.Getenv("PATH")
	t.Setenv("PATH", b.vars["PATH"])
	o := b.assemble(run.OK)
	if field(o, "cars") != `["o/app#301"]` || field(o, "bumped") != `[{"pr":"o/app#303","reason":"The train's tests failed with it."}]` {
		t.Errorf("%s", jsontext.Compact(o))
	}
	logs, err := os.ReadDir(app + "/test-logs")
	if err != nil || len(logs) != 1 {
		t.Fatalf("logs %v, %v", logs, err)
	}
	comment := b.board[0]
	for _, want := range []string{"The train's tests failed with o/app#303 added to o/app#301.", "\nThe tests that failed:\n- t/one: breaks\nThe tests' last lines:\n```\n",
		"\nThe whole log is kept on the conductor's machine as test-logs/" + logs[0].Name() + " in the repo's trains folder."} {
		if !strings.Contains(comment, want) {
			t.Errorf("the bump has no %q: %s", want, comment)
		}
	}
	if strings.Contains(comment, b.dir) {
		t.Errorf("the bump names a path: %s", comment)
	}
	// The event's text is as it was before the names and the log (#343).
	events := b.read(b.dir + "/state/hopper/events.jsonl")
	if !strings.Contains(events, `again. The tests' last lines:\n`+"```"+`\n$ check`) || strings.Contains(events, "The tests that failed") ||
		strings.Contains(events, "The whole log is kept") {
		t.Errorf("events %s", events)
	}
}

func TestAssembleBrokenBase(t *testing.T) {
	b := newAssemble(t)
	b.car(301, "a.txt", "a\n")
	b.tests(`[["false"]]`)
	b.assemble(run.Nothing)
	if !strings.Contains(b.stderr.String(), "without any car, so no car was bumped for it") || b.board != nil {
		t.Errorf("stderr %s, board %q", &b.stderr, b.board)
	}
	if broken := b.read(app + "/broken-base"); !strings.HasPrefix(broken, `{"sha":"`+b.base+`","ready":[{"head":`) {
		t.Errorf("broken-base %s", broken)
	}
}

func TestAssembleFlakyTests(t *testing.T) {
	b := newAssemble(t)
	b.car(301, "a.txt", "a\n")
	b.write("bin/flaky", "#!/bin/sh\n[ -n \"$HOPPER_RETRY_TESTS\" ] && exit 0\nprintf 't/a\\tslow\\n' >\"$HOPPER_FAILED_TESTS\"\nexit 1\n")
	b.tests(`[["flaky", "x"]]`)
	b.vars["PATH"] = b.dir + "/bin:" + os.Getenv("PATH")
	t.Setenv("PATH", b.vars["PATH"])
	o := b.assemble(run.OK)
	if got := field(o, "flaky_tests"); got != `[{"command":"flaky x","with":"o/app#301","tests":["t/a: slow"]}]` {
		t.Errorf("flaky %s", got)
	}
	if !strings.Contains(b.stderr.String(), "flaky test: t/a: slow (failed once with o/app#301, then passed)") {
		t.Errorf("stderr %s", &b.stderr)
	}
	if !b.state("20270106-1").Has("flaky_tests") {
		t.Error("the state has no flaky tests")
	}
}

func TestAssembleArguments(t *testing.T) {
	b := newAssemble(t)
	for args, want := range map[string]string{
		"--skip":       "--skip needs PR numbers, like --skip 250,251.",
		"--skip x o/a": "--skip takes PR numbers, like --skip 250,251: x",
		"--x":          "unknown option for train assemble: --x",
		"o/a o/b":      "train assemble takes one owner/repo.",
		"not-a-repo":   "train assemble takes owner/repo: not-a-repo",
		"other/repo":   "other/repo can't depart: not enabled: the owner runs hopper train enable other/repo",
	} {
		code := Run(t.Context(), append([]string{"assemble"}, strings.Fields(args)...), b.assembleEnv())
		if code == run.OK || !strings.Contains(b.stderr.String(), want) {
			t.Errorf("%q = %d, %s", args, code, &b.stderr)
		}
	}
	// No ready car, or only one that is skipped.
	b.answers()
	b.assemble(run.Nothing)
	if !strings.Contains(b.stderr.String(), "no ready cars in o/app; lanes are working.") {
		t.Errorf("stderr %s", &b.stderr)
	}
	b.car(301, "a.txt", "a\n")
	b.assemble(run.Nothing, "--skip", "1,301")
	// A gate that refuses.
	b.write("settings.err", "HTTP 500")
	b.assemble(run.Error)
	if !strings.Contains(b.stderr.String(), "o/app can't depart: settings: couldn't read") {
		t.Errorf("stderr %s", &b.stderr)
	}
	b.remove("settings.err")
	b.write("cars.err", "no")
	b.assemble(run.Error)
	b.remove("cars.err")
}

// After the push, a later look at the release PRs goes back to the time assemble started, even when the machine slept
// for days in between (audit 1, #113): page 1 has a PR from between that cutoff and the one a later clock would give.
func TestAssembleCutoffStays(t *testing.T) {
	b := newAssemble(t)
	b.car(301, "a.txt", "a\n")
	b.moved = func() bool { _, err := os.Stat("pushed"); return err == nil }
	b.write("origin.git/hooks/post-receive", "#!/bin/sh\ntouch ../pushed\ncp ../release-2-later ../release-2\n")
	b.write("release", `{"data": {"repository": {"pullRequests": {"pageInfo": {"hasNextPage": true, "endCursor": "c1"},
      "nodes": [{"createdAt": "2027-01-05T10:00:00Z", "headRefName": "x", "isCrossRepository": false}]}}}}`)
	b.write("release-2", noReleasePRs)
	b.write("release-2-later", `{"data": {"repository": {"pullRequests": {"pageInfo": {"hasNextPage": false, "endCursor": null},
      "nodes": [{"createdAt": "2027-01-04T10:00:00Z", "headRefName": "release/2027-01-06-1", "isCrossRepository": false}]}}}}`)
	b.assemble(run.Error)
	if !strings.Contains(b.stderr.String(), "another train already used the number 20270106-1, so no PR was opened.") {
		t.Errorf("stderr %s", &b.stderr)
	}
	if _, err := os.Stat("created"); err == nil {
		t.Error("a PR was opened")
	}
	if !b.moved() {
		t.Error("the clock didn't move")
	}
}

func TestAssembleRenumbers(t *testing.T) {
	b := newAssemble(t)
	b.car(301, "a.txt", "a\n")
	// Another train takes -1 while this one is built: the first push of it fails.
	b.write("origin.git/hooks/pre-receive", fmt.Sprintf(`#!/bin/sh
while read old new ref; do
  if [ "$ref" = refs/heads/release/2027-01-06-1 ] && [ ! -e ../took ]; then
    touch ../took
    env -u GIT_QUARANTINE_PATH git update-ref "$ref" %s
    exit 1
  fi
done
`, b.base))
	o := b.assemble(run.OK)
	if field(o, "train") != `"20270106-2"` || !strings.Contains(b.stderr.String(), "another train took the number 20270106-1; this one is now 20270106-2.") {
		t.Errorf("%s: %s", jsontext.Compact(o), &b.stderr)
	}
	if body := b.read("pr-body"); !strings.Contains(body, "Built as 20270106-1, until another train took that number.") {
		t.Errorf("body %s", body)
	}
	if _, err := os.Stat(app + "/runs/20270106-1"); err == nil {
		t.Error("the old run folder is there")
	}
}

func TestAssembleReplacesAnOutdatedTrain(t *testing.T) {
	b := newAssemble(t)
	b.car(301, "a.txt", "a\n")
	b.assemble(run.OK)
	b.write("head", "moved")
	b.git("git/app-train", "switch", "-q", "--detach")
	o := b.assemble(run.OK)
	if field(o, "train") != `"20270106-2"` || !strings.Contains(b.stderr.String(), "train 20270106-1 was out of date (main moved since it was assembled); abandoned it.") {
		t.Errorf("%s: %s", jsontext.Compact(o), &b.stderr)
	}
	old := b.state("20270106-1")
	if field(old, "status") != `"abandoned"` || field(old, "abandoned_for") != `"base-moved"` {
		t.Errorf("the old train %s", jsontext.Compact(old))
	}
	if closed := b.read("closed"); closed != "pr close 900 -R o/app --comment Train 20270106-1 abandoned: the default branch moved since assembly\n" {
		t.Errorf("closed %q", closed)
	}
}

func TestAssembleCarMergedByHand(t *testing.T) {
	b := newAssemble(t)
	b.car(301, "a.txt", "a\n")
	h := b.car(303, "b.txt", "b\n")
	// main moves while the tests run, and has 303 by then.
	b.write("bin/check", fmt.Sprintf("#!/bin/sh\n[ -e %[1]s/moved ] && exit 0\ntouch %[1]s/moved\ngit -C %[1]s/git/app switch -q main\ngit -C %[1]s/git/app merge -q --no-ff -m by-hand %[2]s\ngit -C %[1]s/git/app push -q origin main\n", b.dir, h))
	b.tests(`[["check"]]`)
	b.vars["PATH"] = b.dir + "/bin:" + os.Getenv("PATH")
	t.Setenv("PATH", b.vars["PATH"])
	o := b.assemble(run.OK)
	if field(o, "cars") != `["o/app#301"]` || !strings.Contains(b.stderr.String(), "o/app#303 is merged into main already; the train goes without it.") {
		t.Errorf("%s: %s", jsontext.Compact(o), &b.stderr)
	}
}

func TestAssembleCatchesUp(t *testing.T) {
	b := newAssemble(t)
	b.car(301, "a.txt", "a\n")
	b.write("bin/check", fmt.Sprintf("#!/bin/sh\n[ -e %[1]s/moved ] && exit 0\ntouch %[1]s/moved\ngit -C %[1]s/git/app switch -q main\necho c >%[1]s/git/app/c.txt\ngit -C %[1]s/git/app add -A\ngit -C %[1]s/git/app commit -q -m c\ngit -C %[1]s/git/app push -q origin main\n", b.dir))
	b.tests(`[["check"]]`)
	b.vars["PATH"] = b.dir + "/bin:" + os.Getenv("PATH")
	t.Setenv("PATH", b.vars["PATH"])
	b.assemble(run.OK)
	if !strings.Contains(b.stderr.String(), "main moved to") {
		t.Errorf("stderr %s", &b.stderr)
	}
	plan := b.read(b.dir + "/.claude/plans/train-o-app-20270106-1.md")
	if !strings.Contains(plan, "main moved while the train was tested, so the release branch also merges main itself, after the cars.") {
		t.Errorf("plan %s", plan)
	}
}

func TestAssembleWithoutReview(t *testing.T) {
	b := newAssemble(t)
	b.car(301, "a.txt", "a\n")
	text := b.read("settings")
	b.write("settings", strings.Replace(text, `"cars_per_train": 3`, `"cars_per_train": 3, "review": false`, 1))
	o := b.assemble(run.OK)
	if field(o, "review_id") != "null" || field(o, "plan") != "null" {
		t.Errorf("%s", jsontext.Compact(o))
	}
}

func TestAssembleCantOpenThePR(t *testing.T) {
	b := newAssemble(t)
	b.car(301, "a.txt", "a\n")
	b.write("create.err", "no")
	b.assemble(run.Error)
	if !strings.Contains(b.stderr.String(), "pushed release/2027-01-06-1, but couldn't open its PR") {
		t.Errorf("stderr %s", &b.stderr)
	}
	b = newAssemble(t)
	b.car(301, "a.txt", "a\n")
	b.write("pr-url", "https://github.com/O/App/pull/x\n")
	b.assemble(run.Error)
	if !strings.Contains(b.stderr.String(), "couldn't read the release PR's number from: https://github.com/O/App/pull/x") {
		t.Errorf("stderr %s", &b.stderr)
	}
}

func TestAssembleSettingsChanged(t *testing.T) {
	b := newAssemble(t)
	b.car(301, "a.txt", "a\n")
	// The gate reads them at main; assemble reads them again at its base, by commit.
	b.write("bin/gh", strings.Replace(b.read("bin/gh"), "*contents/.hopper/*) answer=settings ;;",
		`*contents/.hopper/*ref=main*) answer=settings ;;
  *contents/.hopper/*) answer=later ;;`, 1))
	b.write("later", strings.Replace(b.read("settings"), `"per_day": 2`, `"per_day": 3`, 1))
	b.assemble(run.Nothing)
	if !strings.Contains(b.stderr.String(), "no train for o/app: .hopper/conductor.json changed on main meanwhile") {
		t.Errorf("stderr %s", &b.stderr)
	}
	b.write("later.err", "HTTP 500")
	b.assemble(run.Error)
	if !strings.Contains(b.stderr.String(), "can't read .hopper/conductor.json from o/app at") {
		t.Errorf("stderr %s", &b.stderr)
	}
}

func TestTrainWorktree(t *testing.T) {
	b := newAssemble(t)
	wt := b.dir + "/git/app-train"
	want := func(code int, stdout, stderr string, args ...string) {
		t.Helper()
		got := Run(t.Context(), append([]string{"worktree"}, args...), b.assembleEnv())
		if got != code || b.stdout.String() != stdout || !strings.Contains(b.stderr.String(), stderr) {
			t.Errorf("worktree %q = %d, %s%s", args, got, &b.stdout, &b.stderr)
		}
	}
	want(run.OK, wt+"\n", "", "o/app")
	if got := b.git("git/app-train", "config", "hopper.releaseFolder"); got != "true" {
		t.Errorf("the mark is %q", got)
	}
	want(run.OK, wt+"\n", "", "o/app") // again: reused
	b.write("git/app-train/new.txt", "x")
	want(run.Error, "", "the release folder "+wt+" has uncommitted changes; clean it first.", "o/app")
	b.remove("git/app-train/new.txt")
	// Broken: moved aside, and made again.
	b.remove("git/app-train/.git/HEAD")
	want(run.OK, wt+"\n", "was broken; it is now "+wt+".broken-", "o/app")
	want(run.Usage, "", "unknown option for train worktree: --x", "--x")
	want(run.Usage, "", "train worktree takes one owner/repo.", "a/b", "c/d")
	want(run.Usage, "", "train worktree takes owner/repo: x", "x")
	if err := os.RemoveAll(wt); err != nil {
		t.Fatal(err)
	}
	b.write(wt+"/file", "x")
	want(run.Error, "", wt+" exists and isn't a git checkout; move it away.", "o/app")
	if err := os.RemoveAll(wt); err != nil {
		t.Fatal(err)
	}
	b.git(".", "init", "-q", wt)
	want(run.Error, "", wt+" exists and isn't a release folder that hopper made; move it away.", "o/app")
	if err := os.RemoveAll(wt); err != nil {
		t.Fatal(err)
	}
	// A worktree from before #28 becomes a clone.
	b.git("git/app", "worktree", "add", "-q", "--detach", wt, "main")
	b.write("git/app/.git/info/exclude", "*.local\n")
	b.write(wt+"/ignored.local", "keep") // ignored, so the folder is clean
	want(run.OK, wt+"\n", "the release folder "+wt+" is a clone now, not a worktree.", "o/app")
	if got := b.read(wt + "/ignored.local"); got != "keep" {
		t.Errorf("the file is %q", got)
	}
	// No checkout.
	b.write(".config/hopper/config", "owner=o\nproject=1\ncheckout.o/app="+b.dir+"/nowhere\n")
	want(run.Error, "", "doesn't exist", "o/app")
	// A checkout with a line end in its path: cut short, it could be another repo's folder (#95).
	odd := b.dir + "/git/app\n"
	b.git(".", "init", "-q", odd)
	b.git(odd, "remote", "add", "origin", "git@github.com:o/app.git")
	b.write(".config/hopper/config", "owner=o\nproject=1\nroot="+b.dir+"/git\n")
	want(run.Error, "", "hopper: the checkout of o/app has a line end in its path, which hopper can't use; rename the folder.", "o/app")
}

func TestTrainExec(t *testing.T) {
	dir := t.TempDir()
	env := func() (run.Env, *strings.Builder) {
		var stderr strings.Builder
		return run.Env{Getenv: os.Getenv, Stdout: &stderr, Stderr: &stderr}, &stderr
	}
	e, said := env()
	for _, args := range [][]string{{"x"}, {dir, "1", "--path"}, {dir, "1", "--x"}, {dir, "1", "--"}, {dir, "x", "--", "true"}} {
		if code := RunTrainExec(t.Context(), args, e); code != run.Usage {
			t.Errorf("%q = %d, %s", args, code, said)
		}
	}
	// hopper is gone: nothing runs, and the mark goes, and the folder with it.
	lock := dir + "/train.lock"
	if err := os.Mkdir(lock, 0o777); err != nil {
		t.Fatal(err)
	}
	if code := RunTrainExec(t.Context(), []string{lock, "999999999", "--", "true"}, e); code != run.Error {
		t.Errorf("a dead hopper: %d", code)
	}
	if _, err := os.Stat(lock); err == nil {
		t.Error("the lock is there")
	}
	// hopper lives, but without its mark.
	if err := os.Mkdir(lock, 0o777); err != nil {
		t.Fatal(err)
	}
	self := fmt.Sprint(os.Getppid()) // hopper: alive, and not this process, whose own mark would count as hopper's
	if code := RunTrainExec(t.Context(), []string{lock, self, "--", "true"}, e); code != run.Error {
		t.Errorf("no mark: %d", code)
	}
	// With it: a command that isn't there.
	if err := os.Mkdir(lock, 0o777); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(lock+"/pid."+self, []byte(`{"pid": 1, "doing": "assemble", "train": "20270106-1", "proc": "x"}`), 0o666); err != nil {
		t.Fatal(err)
	}
	e, said = env()
	if code := RunTrainExec(t.Context(), []string{lock, self, "--path", dir, "--set", "A=1", "--unset", "B", "--", "no-such-thing"}, e); code != 127 ||
		said.String() != "hopper: no-such-thing: command not found\n" {
		t.Errorf("not found: %d, %s", code, said)
	}
	note := trainstate.ReadObject(fmt.Sprintf("%s/pid.%d", lock, os.Getpid()))
	if note == nil || note.Get("command") != true || note.Get("train") != "20270106-1" {
		t.Errorf("its note %v", note)
	}
	// A path with a / that isn't there: 127, as bash says.
	e, said = env()
	if code := RunTrainExec(t.Context(), []string{lock, self, "--", "./bin/missing"}, e); code != 127 ||
		said.String() != "hopper: ./bin/missing: no such file or directory\n" {
		t.Errorf("a missing path: %d, %s", code, said)
	}
	// One that is there but isn't a program: 126.
	e, said = env()
	if code := RunTrainExec(t.Context(), []string{lock, self, "--", dir}, e); code != 126 {
		t.Errorf("a folder: %d, %s", code, said)
	}
}

// A file with the x bit that isn't text goes to bash, as a script without #! does, and bash refuses it: 126. It is
// run by a process of its own, which the exec replaces.
func TestTrainExecBinaryFile(t *testing.T) {
	dir := t.TempDir()
	lock := dir + "/train.lock"
	if err := os.Mkdir(lock, 0o777); err != nil {
		t.Fatal(err)
	}
	self := strconv.Itoa(os.Getpid())
	if err := os.WriteFile(lock+"/pid."+self, []byte(`{"pid": 1, "doing": "assemble", "train": null, "proc": "x"}`), 0o666); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dir+"/binary", []byte{0x7f, 0, 1, 2, 0, 3}, 0o777); err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), os.Args[0], "train-exec", lock, self, "--", dir+"/binary")
	out, err := cmd.CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 126 || !strings.Contains(string(out), "cannot execute binary file") {
		t.Errorf("got %v: %s", err, out)
	}
}

func TestTestCommandsRunInTheTrainsEnvironment(t *testing.T) {
	b := newAssemble(t)
	b.car(301, "a.txt", "a\n")
	b.write("tools/probe", "#!/bin/sh\necho \"$HOPPER_SLOT $X ${HOPPER_RETRY_TESTS:-none} $0\" >"+b.dir+"/probe.out\n")
	b.write("tools/noshebang", "echo plain >"+b.dir+"/plain.out\n")
	// A git on path_prepend is for the repo's commands: hopper's own gits still run the one on its PATH.
	b.write("tools/git", "#!/bin/sh\ntouch "+b.dir+"/shadowed\nexit 1\n")
	text := b.read("settings")
	b.write("settings", strings.Replace(text, `"tests": [["true"]]`,
		`"tests": [["probe"], ["noshebang"]], "env": {"path_prepend": ["~/tools"], "set": {"X": "~/x"}}`, 1))
	t.Setenv("HOPPER_RETRY_TESTS", "leftover")
	b.assemble(run.OK)
	if got := b.read(b.dir + "/probe.out"); got != "train "+b.dir+"/x none "+b.dir+"/tools/probe\n" {
		t.Errorf("probe said %q", got)
	}
	if got := b.read(b.dir + "/plain.out"); got != "plain\n" {
		t.Errorf("plain said %q", got)
	}
	if _, err := os.Stat(b.dir + "/shadowed"); err == nil {
		t.Error("hopper ran the git on path_prepend")
	}
}

// A train's test command gets the environment that shell's run_argv gave it before #351: hopper's own, without the
// HOPPER_HOME that hopper gives its own program alone, with the train's settings on top. Nothing else (#355).
func TestTestCommandsGetTheEnvironmentOfShell(t *testing.T) {
	b := newAssemble(t)
	b.car(301, "a.txt", "a\n")
	b.write("tools/probe", "#!/bin/sh\nenv >"+b.dir+"/env.out\n")
	b.write("settings", strings.Replace(b.read("settings"), `"tests": [["true"]]`,
		`"tests": [["probe"]], "env": {"path_prepend": ["~/tools"], "set": {"X": "~/x"}}`, 1))
	t.Setenv("HOPPER_HOME", b.dir+"/hopper")
	t.Setenv("KEPT", "yes")
	b.assemble(run.OK)
	lines := func(environ []string) []string {
		all := strings.Split(strings.Join(environ, "\n"), "\n")
		all = slices.DeleteFunc(all, func(line string) bool {
			for _, own := range []string{"PWD=", "OLDPWD=", "SHLVL=", "_="} { // what sh adds itself
				if strings.HasPrefix(line, own) {
					return true
				}
			}
			return false
		})
		slices.Sort(all)
		return all
	}
	want := append(proc.Without(os.Environ(), "HOPPER_HOME", "HOPPER_RETRY_TESTS", "HOPPER_FAILED_TESTS", "HOPPER_SLOT", "HOPPER_BUILD_SLOT", "PATH", "X"),
		"PATH="+b.dir+"/tools:"+os.Getenv("PATH"), "X="+b.dir+"/x",
		"HOPPER_FAILED_TESTS="+b.dir+"/"+app+"/runs/20270106-1/failed-tests", "HOPPER_SLOT=train", "HOPPER_BUILD_SLOT=1")
	got := lines(strings.Split(strings.TrimSuffix(b.read(b.dir+"/env.out"), "\n"), "\n"))
	if w := lines(want); !slices.Equal(got, w) {
		t.Errorf("the tests' environment differs from shell's:\n got %q\nwant %q", got, w)
	}
	if !slices.Contains(got, "KEPT=yes") {
		t.Error("an ordinary setting is missing")
	}
}

// On macOS a mark's proc comes from ps: the one on hopper's PATH, never one on path_prepend, which could give the
// command another identity and its mark cleared. And a command on both PATHs is path_prepend's.
func TestTestCommandsMarkTheirLockAsOnMacOS(t *testing.T) {
	b := newAssemble(t)
	b.car(301, "a.txt", "a\n")
	lock := b.dir + "/" + app + "/train.lock"
	b.write("tools/probe", "#!/bin/sh\ncp "+lock+"/pid.$$ "+b.dir+"/note.out\n")
	b.write("tools/ps", "#!/bin/sh\necho 'Thu Jan  1 00:00:00 1970'\n")
	b.write("bin/ps", "#!/bin/sh\necho 'Wed Jan  6 10:00:00 2027'\n")
	b.write("bin/probe", "#!/bin/sh\ntouch "+b.dir+"/hoppers-probe\n")
	b.write("settings", strings.Replace(b.read("settings"), `"tests": [["true"]]`,
		`"tests": [["probe"]], "env": {"path_prepend": ["~/tools"]}`, 1))
	b.vars["PATH"] = b.dir + "/bin:" + os.Getenv("PATH")
	t.Setenv("PATH", b.vars["PATH"])
	t.Setenv("HOPPER_TEST_SYSTEM", "darwin")
	b.assemble(run.OK)
	note := trainstate.ReadObject(b.dir + "/note.out")
	if note == nil || note.Get("proc") != "ps Wed Jan 6 10:00:00 2027" || note.Get("command") != true {
		t.Errorf("the mark's note is %v", note)
	}
	if _, err := os.Stat(b.dir + "/hoppers-probe"); err == nil {
		t.Error("the probe on hopper's PATH ran")
	}
}

// A test command the car removes isn't there: 127, as bash says, so the tests fail with it, and the car is bumped.
func TestAssembleCommandNotFound(t *testing.T) {
	b := newAssemble(t)
	b.onMain("tools/check", "#!/bin/sh\nexit 0\n")
	b.car(301, "a.txt", "a\n")
	b.git("git/app", "switch", "-q", "-c", "car-303", "main")
	b.git("git/app", "rm", "-q", "tools/check")
	b.git("git/app", "commit", "-q", "-m", "gone")
	head := b.git("git/app", "rev-parse", "HEAD")
	b.git("git/app", "push", "-q", "origin", "car-303")
	b.git("git/app", "switch", "-q", "main")
	b.pull(303, fields{"headRefOid": head, "headRefName": "car-303", "files": filesOf("tools/check"), "commits": ciOf(head, ran("test", "SUCCESS"))})
	b.item(304, "In review")
	b.review("hopper-app-304", head)
	b.answers()
	b.write("settings", strings.Replace(b.read("settings"), `"tests": [["true"]]`, `"tests": [["./tools/check"]]`, 1))
	o := b.assemble(run.OK)
	if field(o, "cars") != `["o/app#301"]` || field(o, "bumped") != `[{"pr":"o/app#303","reason":"The train's tests failed with it."}]` {
		t.Errorf("%s: %s", jsontext.Compact(o), &b.stderr)
	}
	if !strings.Contains(b.board[0], "hopper: ./tools/check: no such file or directory") {
		t.Errorf("the bump is %s", b.board[0])
	}
}
