package train

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/holtonma/hopper/cli/internal/clock"
	"github.com/holtonma/hopper/cli/internal/gh"
	"github.com/holtonma/hopper/cli/internal/jsontext"
	"github.com/holtonma/hopper/cli/internal/lanes"
	"github.com/holtonma/hopper/cli/internal/run"
)

// What GitHub says besides assemble's answers, for depart: the release PR's state (merged once it is), and the merge.
const departRoutes = `  *'query HopperPullState('*) answer=pullstate; [ ! -e merged ] || answer=pullstate-merged ;;
  'pr merge'*) echo "$*" >>merged; [ ! -e merge.err ] || { cat merge.err >&2; rm -f merged; exit 1; }; echo merged it; exit 0 ;;
`

// departBox is an assemble box with an assembled train of one car, which depart can take up to the merge.
type departBox struct {
	*assembleBox
	id, release string // the train and its release head
}

func newDepart(t *testing.T) *departBox {
	t.Helper()
	b := &departBox{assembleBox: newAssemble(t)}
	b.car(301, "a.txt", "car\n")
	b.assemble(run.OK)
	b.id = "20270106-1"
	st := b.state(b.id)
	b.release = text(jsontext.Child(st, "release"), "head")
	gh := b.read("bin/gh")
	b.write("bin/gh", strings.Replace(gh, "case \"$*\" in\n", "case \"$*\" in\n"+departRoutes, 1))
	b.green(b.release)
	b.write("pullstate-merged", `{"state": "MERGED", "mergeCommit": {"oid": "`+strings.Repeat("c", 40)+`"}}`)
	b.write("head", text(st, "base")+"\n")
	b.review("train-o-app-"+b.id, b.release)
	for _, name := range []string{"round-1", "diff-1"} {
		b.write(reviews+"train-o-app-"+b.id+"/"+name+".review.md", "VERDICT: SHIP\n")
	}
	b.clock(1799229600, 0) // 2027-01-06 10:00 UTC, as the box's own clock
	return b
}

// green says the release PR is open at head, with its checks green.
func (b *departBox) green(head string) {
	b.write("pullstate", b.json(fields{"state": "OPEN", "headRefOid": head, "commits": ciOf(head, ran("test", "SUCCESS"))}))
}

// departEnv is the box's env, whose sleeps are real: the watch on the depart process pauses between its looks.
func (b *departBox) departEnv() run.Env {
	e := b.assembleEnv()
	e.Clock.Sleep = clock.Real().Sleep
	return e
}

func (b *departBox) depart(code int) {
	b.t.Helper()
	if got := departToMerge(b.t.Context(), "o/app", b.id, b.departEnv()); got != code {
		b.t.Fatalf("depart up to the merge = %d, want %d:\n%s%s", got, code, &b.stdout, &b.stderr)
	}
}

// departToMerge is hopper train depart up to the merge, for a train that the box assembled: what #345's
// train-depart-merge did, with the train lock taken.
func departToMerge(ctx context.Context, repo, id string, env run.Env) int {
	ctx, stop := lanes.Guard(ctx)
	defer stop()
	h, err := holdRepo(ctx, env, repo, "depart")
	if err != nil {
		return lanes.Exit(ctx, env, err)
	}
	shellEnv := env
	shellEnv.Clock = pathClock()
	h.client = gh.New(shellEnv)
	d := &departure{trainOps: h.trainOps, lock: h.lock, wait: shellEnv.Clock}
	d.at(id)
	st, err := d.stateOf(id)
	if err != nil {
		return lanes.Exit(ctx, env, d.fail("no train "+id+" for "+repo+"."))
	}
	d.te = newTrainEnv(env, jsontext.Child(st, "settings"))
	d.busy = &busy{env: env, repo: repo, dir: d.dir, lock: d.lock, doing: "depart"}
	err = d.toMerge()
	d.end()
	return lanes.Exit(ctx, env, err)
}

func TestDepartMerges(t *testing.T) {
	b := newDepart(t)
	b.depart(run.OK)
	if got, want := b.stdout.String(), "merged train "+b.id+" into main as "+strings.Repeat("c", 7)+"\n"; got != want {
		t.Errorf("stdout %q, want %q; stderr %s", got, want, &b.stderr)
	}
	st := b.state(b.id)
	for key, want := range map[string]string{"merge": `"` + strings.Repeat("c", 40) + `"`, "phase": `"merge"`, "merge_announced": "true"} {
		if got := field(st, key); got != want {
			t.Errorf("%s = %s, want %s", key, got, want)
		}
	}
	if got := field(st, "push_check"); !strings.Contains(got, `"result":"ok"`) {
		t.Errorf("push_check %s", got)
	}
	if got := b.read("merged"); got != "pr merge 900 -R o/app --merge --match-head-commit "+b.release+"\n" {
		t.Errorf("merged with %q", got)
	}
	// Again: it has merged, so it does nothing more.
	b.depart(run.OK)
	if b.stdout.Len() > 0 {
		t.Errorf("a second run says %s", &b.stdout)
	}
}

// clock puts a date and a sleep on PATH, as the bats tests' fake_clock does: date says now, and moves on by step
// seconds each time it is asked; sleep only notes how long it was asked to.
func (b *departBox) clock(now, step int64) {
	b.write("now", strconv.FormatInt(now, 10))
	b.write("step", strconv.FormatInt(step, 10))
	b.write("bin/date", `#!/bin/sh
n=$(cat "`+b.dir+`/now"); echo "$n"; echo $((n + $(cat "`+b.dir+`/step"))) >"`+b.dir+`/now"
`)
	b.write("bin/sleep", "#!/bin/sh\necho \"$*\" >>\""+b.dir+"/slept\"\n")
}

// says checks that depart ends with this code and its stderr has each of these.
func (b *departBox) says(code int, wants ...string) {
	b.t.Helper()
	b.depart(code)
	for _, want := range wants {
		if !strings.Contains(b.stderr.String(), want) {
			b.t.Errorf("stderr doesn't say %q:\n%s", want, &b.stderr)
		}
	}
	if _, err := os.Stat("merged"); err == nil && code != run.OK {
		b.t.Errorf("it merged: %s", b.read("merged"))
	}
}

func (b *departBox) events() string {
	b.t.Helper()
	text, err := os.ReadFile(b.dir + "/state/hopper/events.jsonl")
	if err != nil && !os.IsNotExist(err) {
		b.t.Fatal(err)
	}
	return string(text)
}

func (b *departBox) status() string { return text(b.state(b.id), "status") }

func TestDepartUsage(t *testing.T) {
	b := newBox(t)
	for args, want := range map[string]string{
		"--revert --redeploy o/app":   departOneRecover,
		"--train":                     "--train needs a train ID.",
		"--train 1 o/app":             "--train takes a train ID like 20261210-1: 1",
		"-x":                          "unknown option for train depart: -x",
		"o/app o/web":                 "train depart takes one owner/repo.",
		"o":                           "train depart takes owner/repo: o",
		"--revert o/app":              "--revert needs the train: --train ID.",
		"--redeploy --redeploy o/app": "--redeploy needs the train: --train ID.",
	} {
		b.stderr.Reset()
		if code := departCommand(t.Context(), strings.Fields(args), b.env()); code != run.Usage || b.stderr.String() != "hopper: "+want+"\n" {
			t.Errorf("%q = %d, %s", args, code, &b.stderr)
		}
	}
}

func TestDepartAfterACrash(t *testing.T) {
	b := newDepart(t)
	b.write("pullstate.err", "HTTP 502\n")
	edit := func(change func(*jsontext.Object)) {
		st := b.state(b.id)
		change(st)
		b.write(app+"/runs/"+b.id+"/state.json", jsontext.Indent(st))
	}
	edit(func(st *jsontext.Object) { st.Set("phase", "merge") })
	b.says(run.Error, "HTTP 502", "hopper: can't read the release PR of train "+b.id+".\n")
	b.remove("pullstate.err")
	// GitHub merged it before depart noted it: it is noted now, and not merged again.
	b.write("merged", "")
	b.depart(run.OK)
	st := b.state(b.id)
	if field(st, "merge") != `"`+strings.Repeat("c", 40)+`"` || field(st, "merged_day") != `"2027-01-06"` || b.read("merged") != "" || b.stdout.Len() > 0 {
		t.Errorf("merge %s on %s; merged %q; %s", field(st, "merge"), field(st, "merged_day"), b.read("merged"), &b.stdout)
	}
}

func TestDepartGate(t *testing.T) {
	b := newDepart(t)
	b.moved = func() bool { return true } // Saturday
	b.says(run.Error, "hopper: train "+b.id+" can't depart: the deploy window is closed (", "). It stays open.\n")
	b.moved = func() bool { return false }
	if b.status() != "open" || !strings.Contains(b.events(), `"kind":"stop"`) {
		t.Errorf("status %s, events %s", b.status(), b.events())
	}

	// Two trains have merged today.
	for _, id := range []string{"20270106-8", "20270106-9"} {
		b.write(app+"/runs/"+id+"/state.json", `{"status": "shipped", "merged_day": "2027-01-06"}`)
	}
	b.says(run.Error, "hopper: train "+b.id+" can't depart: today's budget of 2 trains is spent. It stays open.\n")
	b.clock(1799229600+86400, 0) // the next day
	b.remove(app + "/enabled")
	b.says(run.Error, "hopper: train "+b.id+" can't depart: not enabled: the owner runs hopper train enable o/app. It stays open.\n")
	b.write(app+"/enabled", "main\n")

	b.write("bin/uname", "#!/bin/sh\necho Darwin\n")
	b.write("bin/pmset", "#!/bin/sh\necho \"Now drawing from 'Battery Power'\"\n")
	b.says(run.Error, "can't depart: this Mac is on battery power and could sleep while the train is out; plug it in. It stays open.\n")
	b.remove("bin/uname")
	// On a Mac the real uname says Darwin too: from here on the fake pmset says the power is on.
	b.write("bin/pmset", "#!/bin/sh\necho \"Now drawing from 'AC Power'\"\n")
	b.write("settings.err", "HTTP 500\n")
	b.says(run.Error, "train "+b.id+" can't depart: settings: ")
	b.remove("settings.err")
	if b.status() != "open" {
		t.Errorf("status %s", b.status())
	}

	// A car that moved abandons the train.
	b.pulls[0]["headRefOid"] = b.base
	b.answers()
	b.says(run.Error, "hopper: train "+b.id+" abandoned: o/app#301 moved to "+b.base[:7]+". Assemble a new one.\n")
	if b.status() != "abandoned" {
		t.Errorf("status %s", b.status())
	}
}

func TestStaleCars(t *testing.T) {
	st := jsontext.ParseObject([]byte(`{"cars": [{"pr": "o/app#1", "head": "h"}, {"pr": "o/app#3", "head": "h"}, {"pr": "o/app#5", "head": "h"}]}`))
	ready := &car{pull: gh.TrainPull{Number: 3, Head: "h"}, repo: "o/app"}
	waits := &car{pull: gh.TrainPull{Number: 5, Head: "h"}, repo: "o/app", reasons: []string{"CI is red", "conflicts"}}
	if got, ok := staleCars(st, []*car{ready, waits}); !ok || got != "o/app#1 is no longer a car; o/app#5 is no longer ready: CI is red; conflicts" {
		t.Errorf("stale %q, %v", got, ok)
	}
	// What jq's .cars[] couldn't read (codex's diff audit 1 of #345).
	for _, text := range []string{`{}`, `{"cars": null}`, `{"cars": {}}`, `{"cars": [7]}`} {
		if _, ok := staleCars(jsontext.ParseObject([]byte(text)), nil); ok {
			t.Errorf("%s is read", text)
		}
	}
}

func TestDepartPushCheck(t *testing.T) {
	b := newDepart(t)
	b.write("hooks/pre-push", "#!/bin/sh\necho the hook says no >&2\nexit 1\n")
	b.git("git/app-train", "config", "core.hooksPath", b.dir+"/hooks")
	for range 2 {
		b.says(run.Error, "hopper: the last lines of ", "  the hook says no\n",
			"hopper: train "+b.id+" can't depart: its revert couldn't be pushed from this session. It stays open. Fix the hook, key or tool it names, "+
				"then run hopper train depart o/app. If the fix is a commit on main (the settings' env, say), run hopper train abandon o/app "+b.id+
				" and assemble a new train instead.\n")
	}
	check := jsontext.Child(b.state(b.id), "push_check")
	if field(check, "refusals") != "2" || field(check, "announced") != `"refused"` || strings.Count(b.events(), `"kind":"push-refused"`) != 1 {
		t.Errorf("push_check %s; events %s", jsontext.Compact(check), b.events())
	}
	if got := b.git("git/app-train", "branch", "--list", "revert/*"); got != "" {
		t.Errorf("left %q", got)
	}
	b.remove("hooks/pre-push")

	// Origin can't be reached: tried 4 times, with longer pauses.
	b.vars["HOPPER_POLL_SECONDS"] = "1"
	b.git("git/app-train", "remote", "set-url", "origin", b.dir+"/nowhere.git")
	b.says(run.Error, "git couldn't reach origin to check that its revert could be pushed. It stays open. Check the network and this session's access "+
		"to origin, then run hopper train depart o/app.")
	if got := b.read("slept"); got != "1\n2\n3\n" {
		t.Errorf("slept %q", got)
	}
	check = jsontext.Child(b.state(b.id), "push_check")
	// An outage that follows a refusal keeps it announced, with no new event, as the shell did.
	if field(check, "result") != `"unreachable"` || field(check, "refusals") != "2" || field(check, "announced") != `"refused"` ||
		field(check, "at") != "1799229600" || strings.Count(b.events(), `"kind":"push-refused"`) != 1 {
		t.Errorf("push_check %s; events %s", jsontext.Compact(check), b.events())
	}
}

// An outage first is announced as one.
func TestDepartPushCheckUnreachable(t *testing.T) {
	b := newDepart(t)
	b.git("git/app-train", "remote", "set-url", "origin", b.dir+"/nowhere.git")
	b.says(run.Error, "git couldn't reach origin")
	check := jsontext.Child(b.state(b.id), "push_check")
	if field(check, "announced") != `"unreachable"` || field(check, "refusals") != "0" || strings.Count(b.events(), `"kind":"push-refused"`) != 1 {
		t.Errorf("push_check %s; events %s", jsontext.Compact(check), b.events())
	}
}

// Without a mark of this session the train waits, and no old check counts (#99; it was a bats test until #345).
func TestDepartPushCheckMark(t *testing.T) {
	b := newDepart(t)
	mark := markOf
	t.Cleanup(func() { markOf = mark })
	// Without a mark of this session the train waits, its state as it was, and an old check made without one doesn't
	// count (#99).
	st := b.state(b.id)
	st.Set("push_check", jsontext.ParseObject([]byte(`{"result": "ok", "head": "`+b.release+`", "session": "", "refusals": 0}`)))
	b.write(app+"/runs/"+b.id+"/state.json", jsontext.Indent(st))
	markOf = func() string { return "" }
	d := b.departure()
	before := b.read(app + "/runs/" + b.id + "/state.json")
	if err := d.pushCheck(); err == nil || err.Error() != "train "+b.id+" can't depart: couldn't tell this session from another (see above). It stays open; run hopper train depart o/app again." {
		t.Errorf("no mark: %v", err)
	}
	if got := b.read(app + "/runs/" + b.id + "/state.json"); got != before {
		t.Errorf("state changed:\n%s", got)
	}
	b.says(run.Error, "hopper: train "+b.id+" can't depart: couldn't tell this session from another (see above). It stays open; run hopper train depart o/app again.\n")
	markOf = func() string { return "one" }
	b.write("merge.err", "no\n")
	b.says(run.Error, "GitHub refused")
	b.remove(app + "/runs/" + b.id + "/push-check.log")
	b.says(run.Error, "GitHub refused") // the same session and head: no new check
	if _, err := os.Stat(app + "/runs/" + b.id + "/push-check.log"); err == nil {
		t.Error("checked again")
	}
	markOf = func() string { return "two" }
	b.says(run.Error, "GitHub refused")
	if got := field(jsontext.Child(b.state(b.id), "push_check"), "session"); got != `"two"` {
		t.Errorf("session %s", got)
	}
}

func TestDepartReview(t *testing.T) {
	b := newDepart(t)
	if err := os.RemoveAll(reviews + "train-o-app-" + b.id); err != nil {
		t.Fatal(err)
	}
	b.says(run.Error, "hopper: review train "+b.id+" first (rex-pair review ID train-o-app-"+b.id+"): no review found.\n")
	b.review("train-o-app-"+b.id, b.base)
	b.says(run.Error, "hopper: review train "+b.id+" first (rex-pair review ID train-o-app-"+b.id+"): diff audit was of "+b.base[:7])
	b.review("train-o-app-"+b.id, b.release)
	b.write(reviews+"train-o-app-"+b.id+"/diff-1.review.md", "## Findings\n\n1. **Medium** — `a.txt:1`: the car's text is wrong.\n\nVERDICT: SHIP\n")
	b.depart(run.OK)
	if got := field(b.state(b.id), "findings"); !strings.Contains(got, "the car's text is wrong") {
		t.Errorf("findings %s", got)
	}
}

// A review that can't be looked up or checked isn't skipped (#199; it was a bats test until #345).
func TestDepartReviewUnread(t *testing.T) {
	b := newDepart(t)
	d := b.departure()
	unread := "couldn't read whether train " + b.id + " needs a review; run hopper train depart o/app again."
	file := app + "/runs/" + b.id + "/state.json"
	st := b.read(file)
	for _, text := range []string{"", "{", st + st} {
		b.write(file, text)
		if err := d.review(); err == nil || !strings.Contains(err.Error(), unread) {
			t.Errorf("%q: %v", text, err)
		}
	}
	b.remove(file)
	if err := d.review(); err == nil || !strings.Contains(err.Error(), unread) {
		t.Errorf("no state: %v", err)
	}
	// A review folder whose checkout is gone.
	o := jsontext.ParseObject([]byte(st))
	o.Set("worktree", "")
	b.write(file, jsontext.Indent(o))
	if err := d.review(); err == nil || !strings.Contains(err.Error(), "): no local checkout of o/app.") {
		t.Errorf("no checkout: %v", err)
	}
	// A review that can't be checked isn't skipped (#199): the error is a note, and the train waits.
	problem := problemOf
	t.Cleanup(func() { problemOf = problem })
	problemOf = func(context.Context, string, reviewed) (string, error) {
		return "", errors.New("git didn't answer in a folder; check that folder and try again")
	}
	stderr := b.stderr.Len()
	err := d.review()
	problemOf = problem
	if err == nil || !strings.Contains(err.Error(), "review train "+b.id+" first (rex-pair review ID "+text(o, "review_id")+"): couldn't check the review.") ||
		!strings.Contains(b.stderr.String()[stderr:], "git didn't answer in a folder; check that folder and try again.") {
		t.Errorf("unchecked: %v, %s", err, b.stderr.String()[stderr:])
	}
	// No review ID: no review.
	o.Delete("review_id")
	b.write(file, jsontext.Indent(o))
	if err := d.review(); err != nil {
		t.Errorf("no review ID: %v", err)
	}
}

// departure is the one depart makes, for a step on its own.
func (b *departBox) departure() *departure {
	env := b.departEnv()
	dir := b.dir + "/" + app
	d := &departure{trainOps: &trainOps{ctx: b.t.Context(), env: env, client: gh.New(env), repo: "o/app", dir: dir}, wait: env.Clock}
	d.at(b.id)
	d.te = newTrainEnv(env, jsontext.Child(b.state(b.id), "settings"))
	return d
}

func TestDepartCI(t *testing.T) {
	b := newDepart(t)
	b.write("pullstate", b.json(fields{"state": "OPEN", "headRefOid": b.release, "commits": ciOf(b.release, ran("test", "FAILURE"))}))
	b.says(run.Error, "hopper: train "+b.id+" abandoned: CI test failure.\n")
	if b.status() != "abandoned" || b.read(app+"/failures") != "o/app#301 1\n" {
		t.Errorf("status %s, failures %q", b.status(), b.read(app+"/failures"))
	}

	// The second failed train of a car bumps it.
	b = newDepart(t)
	b.write(app+"/failures", "o/app#7 1\no/app#301 1\n")
	b.write("pullstate", b.json(fields{"state": "OPEN", "headRefOid": "other", "commits": ciOf(b.release, ran("test", "SUCCESS"))}))
	b.says(run.Error, "hopper: train "+b.id+" abandoned: the PR's head moved.\n")
	b = newDepart(t)
	b.write(app+"/failures", "o/app#7 1\no/app#301 1\n")
	b.write("pullstate", b.json(fields{"state": "OPEN", "headRefOid": b.release, "commits": ciOf(b.release, ran("test", "TIMED_OUT"))}))
	b.says(run.Error, "abandoned: CI test timed_out.\n")
	if b.read(app+"/failures") != "o/app#7 1\n" || !strings.Contains(b.events(), "was in 2 trains whose CI failed (last: CI test timed_out)") {
		t.Errorf("failures %q, events %s", b.read(app+"/failures"), b.events())
	}
}

// A bump that is stopped while it waits for the board stops the train, not only that step (#179; it was a bats test
// of bump_car until #345).
func TestDepartBumpStops(t *testing.T) {
	failing := func(call string, code int) *departBox {
		b := newDepart(t)
		b.write(app+"/failures", "o/app#301 1\n")
		b.write("pullstate", b.json(fields{"state": "OPEN", "headRefOid": b.release, "commits": ciOf(b.release, ran("test", "FAILURE"))}))
		b.code[call] = code
		return b
	}
	// Ctrl-C while the queue or the status change waits for its lock stops the train, not only that step (#179).
	for _, call := range []string{"front", "status"} {
		for _, code := range []int{130, 143} {
			b := failing(call, code)
			b.says(code)
			if strings.Contains(b.stderr.String(), "first in the queue") || b.status() == "abandoned" ||
				strings.Contains(b.events(), `"kind":"bumped"`) {
				t.Errorf("%s %d: %s, %s", call, code, b.status(), &b.stderr)
			}
		}
	}
	// Any other failure is a note, and the train is abandoned.
	b := failing("front", 1)
	b.says(run.Error, "hopper: couldn't put o/app#302 first in the queue.\n", "abandoned: CI test failure.\n")
	if !strings.Contains(b.events(), `"kind":"bumped"`) {
		t.Errorf("events %s", b.events())
	}
	b = failing("status", 1)
	b.says(run.Error, "hopper: couldn't ", "abandoned: CI test failure.\n")
	if !strings.Contains(b.events(), `"kind":"bumped"`) || b.status() != "abandoned" {
		t.Errorf("status %s, events %s", b.status(), b.events())
	}
}

func TestDepartWaitsForCI(t *testing.T) {
	b := newDepart(t)
	b.clock(1799229600, 1000) // each poll takes 1,000 seconds, as if the machine slept
	b.write("pullstate", b.json(fields{"state": "OPEN", "headRefOid": b.release,
		"commits": ciOf(b.release, fields{"__typename": "CheckRun", "name": "test", "status": "IN_PROGRESS"})}))
	b.says(run.Error, "abandoned: CI didn't finish within 60 minutes.\n")
	if log := b.read(app + "/runs/" + b.id + "/train.log"); !strings.Contains(log, "hopper: a check took 1000 seconds; this machine probably slept, so only 300 of them count\n") ||
		!strings.Contains(log, "hopper: the pause between two checks took 1000 seconds") {
		t.Errorf("train.log %s", log)
	}
	// Unread answers double the pause, up to 4 times.
	b = newDepart(t)
	b.vars["HOPPER_POLL_SECONDS"] = "1000"
	b.write("pullstate.err", "HTTP 502\n")
	b.says(run.Error, "abandoned: CI didn't finish within 60 minutes.\n")
	// Each read is tried 3 times first, as gh_read did.
	if got := b.read("slept"); got != "2\n4\n1000\n2\n4\n2000\n2\n4\n4000\n2\n4\n" {
		t.Errorf("slept %q", got)
	}
}

func TestDepartReusesCI(t *testing.T) {
	b := newDepart(t)
	b.write("rules", "[]")
	b.write("merge.err", "no\n")
	b.says(run.Error, "GitHub refused to merge train")
	if got := b.stdout.String(); got != "train "+b.id+" doesn't wait for the checks of its PR; reused the car's checks: same tree as o/app#301 at "+
		short(b.pulls[0]["headRefOid"].(string))+"\n" {
		t.Errorf("stdout %q", got)
	}
	if got := field(b.state(b.id), "checks_reused"); !strings.Contains(got, `"ci":true,"ci_refused":true`) || strings.Count(b.events(), `"kind":"reused"`) != 1 {
		t.Errorf("checks_reused %s; events %s", got, b.events())
	}
	// GitHub wanted the PR's own checks: now they are waited for.
	b.remove("merge.err")
	b.depart(run.OK)
	if !strings.Contains(b.stderr.String(), "GitHub refused to merge it without them") || !strings.HasPrefix(b.stdout.String(), "merged train") ||
		!strings.Contains(field(b.state(b.id), "checks_reused"), `"ci":false`) || strings.Count(b.events(), `"kind":"reused"`) != 1 {
		t.Errorf("%s%s; %s", &b.stdout, &b.stderr, field(b.state(b.id), "checks_reused"))
	}
}

func TestDepartMerge(t *testing.T) {
	b := newDepart(t)
	b.write("head.err", "HTTP 502\n")
	b.says(run.Error, "HTTP 502", "hopper: can't read o/app's default branch head; train "+b.id+" stays open.\n")
	b.remove("head.err")
	b.write("merge.err", "not mergeable\n")
	b.says(run.Error, "hopper: GitHub refused to merge train "+b.id+"'s PR; see "+b.dir+"/"+app+"/runs/"+b.id+"/train.log. The train stays open.\n")
	if st := b.state(b.id); text(st, "phase") != "ci" || !strings.Contains(b.read(app+"/runs/"+b.id+"/train.log"), "not mergeable") ||
		strings.Count(b.events(), `"kind":"merging"`) != 1 {
		t.Errorf("phase %s; events %s", text(st, "phase"), b.events())
	}
	b.remove("merge.err")
	b.write("pullstate-merged", `{"state": "MERGED"}`)
	b.depart(run.Error) // GitHub merged it
	if !strings.HasSuffix(b.stderr.String(), "\nhopper: merged train "+b.id+", but couldn't read its merge commit; run hopper train depart o/app again.\n") ||
		strings.Count(b.events(), `"kind":"merging"`) != 1 {
		t.Errorf("stderr %s; events %s", &b.stderr, b.events())
	}

	// The default branch moved.
	b = newDepart(t)
	b.write("head", "moved\n")
	b.says(run.Error, "hopper: train "+b.id+" abandoned: the default branch moved since it was assembled. Assemble a new one.\n")
	if b.status() != "abandoned" {
		t.Errorf("status %s", b.status())
	}
}

// ciState answers as ci_state's jq does: these answers are the shell's (#345).
func TestCIState(t *testing.T) {
	for _, tt := range []struct{ state, ci, want string }{
		{`{"commits":{"nodes":[{"commit":{"statusCheckRollup":{"contexts":{"pageInfo":{"hasNextPage":false},"nodes":[{"__typename":"CheckRun","name":"test","status":"COMPLETED","conclusion":"SUCCESS"}]}}}}]}}`, `{"required":["test"]}`, "green"},
		{`{"commits":{"nodes":[{"commit":{"statusCheckRollup":{"contexts":{"pageInfo":{"hasNextPage":false},"nodes":[{"__typename":"CheckRun","name":"test","status":"IN_PROGRESS"}]}}}}]}}`, `{"required":["test"]}`, "pending"},
		{`{"commits":{"nodes":[{"commit":{"statusCheckRollup":{"contexts":{"pageInfo":{"hasNextPage":false},"nodes":[{"__typename":"CheckRun","name":"test","status":"COMPLETED","conclusion":"FAILURE"},{"__typename":"StatusContext","context":"lint","state":"ERROR"}]}}}}]}}`, `{"required":["test"]}`, "failed: test failure, lint error"},
		{`{"commits":{"nodes":[{"commit":{"statusCheckRollup":{"contexts":{"pageInfo":{"hasNextPage":false},"nodes":[{"__typename":"CheckRun","name":"test","status":"COMPLETED","conclusion":"SKIPPED"}]}}}}]}}`, `{"required":["test"]}`, "failed: a required check was skipped"},
		{`{"commits":{"nodes":[{"commit":{"statusCheckRollup":{"contexts":{"pageInfo":{"hasNextPage":false},"nodes":[{"__typename":"CheckRun","name":"test","status":"COMPLETED","conclusion":"SKIPPED"}]}}}}]}}`, `{"required":["test"],"optional_when_skipped":["test"]}`, "green"},
		{`{"commits":{"nodes":[{"commit":{"statusCheckRollup":{"contexts":{"pageInfo":{"hasNextPage":true},"nodes":[{"__typename":"CheckRun","name":"test","status":"COMPLETED","conclusion":"SKIPPED"}]}}}}]}}`, `{"required":["test"],"optional_when_skipped":["test"]}`, "failed: a required check was skipped"},
		{`{"commits":{"nodes":[{"commit":{"statusCheckRollup":{"contexts":{"pageInfo":{"hasNextPage":false},"nodes":[{"__typename":"CheckRun","name":"test","status":"COMPLETED","conclusion":"SKIPPED"},{"__typename":"StatusContext","context":"ci/x"}]}}}}]}}`, `{"required":["test"],"optional_when_skipped":["test"]}`, "pending"},
		{`{"commits":{"nodes":[{"commit":{"statusCheckRollup":{"contexts":{"pageInfo":{"hasNextPage":false},"nodes":[{"__typename":"CheckRun","name":"test","status":"COMPLETED","conclusion":"NEUTRAL"}]}}}}]}}`, `{"required":["test"]}`, "failed: a required check was skipped"},
		{`{"commits":{"nodes":[{"commit":{"statusCheckRollup":{"contexts":{"pageInfo":{"hasNextPage":false},"nodes":[{"__typename":"CheckRun","name":"test","status":"COMPLETED","conclusion":"SUCCESS"},{"__typename":"CheckRun","name":"test","status":"COMPLETED","conclusion":"STALE"}]}}}}]}}`, `{"required":["test"]}`, "failed: a required check was skipped"},
		{`{"commits":{"nodes":[{"commit":{"statusCheckRollup":{"contexts":{"pageInfo":{"hasNextPage":false},"nodes":[]}}}}]}}`, `{"required":["test"]}`, "pending"},
		{`{"commits":{"nodes":[{"commit":{"statusCheckRollup":null}}]}}`, `{"required":[]}`, "green"},
		{`{}`, `{"required":["test"]}`, "pending"},
		{`{"commits":{"nodes":[{"commit":{"statusCheckRollup":{"contexts":{"pageInfo":{"hasNextPage":false},"nodes":[{"__typename":"CheckRun","name":"a","status":"COMPLETED","conclusion":"CANCELLED"},{"__typename":"CheckRun","name":"b","status":"COMPLETED","conclusion":"ACTION_REQUIRED"}]}}}}]}}`, `{"required":[]}`, "failed: a cancelled, b action_required"},
		{`{"commits":{"nodes":[{"commit":{"statusCheckRollup":{"contexts":{"pageInfo":{"hasNextPage":false},"nodes":[{"__typename":"CheckRun","name":"test","status":"COMPLETED","conclusion":"SUCCESS"},{"__typename":"StatusContext","context":"deploy","state":"EXPECTED"}]}}}}]}}`, `{"required":["test","deploy"]}`, "pending"},
	} {
		if got := ciState(jsontext.ParseObject([]byte(tt.state)), jsontext.ParseObject([]byte(tt.ci))); got != tt.want {
			t.Errorf("%s with %s is %q, want %q", tt.state, tt.ci, got, tt.want)
		}
	}
}

// A merge that is "" is none, as `jq -r '.merge // empty'` said: depart goes on to merge (codex's diff audit 1 of
// #345). A crash check whose answer has no commit notes "null", as jq -r .mergeCommit.oid did.
func TestDepartEmptyMerge(t *testing.T) {
	b := newDepart(t)
	edit := func(change func(*jsontext.Object)) {
		st := b.state(b.id)
		change(st)
		b.write(app+"/runs/"+b.id+"/state.json", jsontext.Indent(st))
	}
	edit(func(st *jsontext.Object) { st.Set("merge", "") })
	b.depart(run.OK)
	if !strings.HasPrefix(b.stdout.String(), "merged train") || b.read("merged") == "" {
		t.Errorf("stdout %q", &b.stdout)
	}
	b = newDepart(t)
	b.write("merged", "")
	b.write("pullstate-merged", `{"state": "MERGED"}`)
	edit(func(st *jsontext.Object) { st.Set("phase", "merge"); st.Set("merge", nil) })
	b.depart(run.OK)
	if got := field(b.state(b.id), "merge"); got != `"null"` || b.read("merged") != "" {
		t.Errorf("merge %s, merged %q", got, b.read("merged"))
	}
}

// An empty answer about the release PR is none: the wait goes on, as wait_ci's [ -n "$s" ] did (codex's diff audit 1
// of #345).
func TestDepartEmptyCIAnswer(t *testing.T) {
	b := newDepart(t)
	b.write("bin/gh", strings.Replace(b.read("bin/gh"), "  *'query HopperPullState('*) answer=pullstate;",
		"  *'query HopperPullState('*) answer=pullstate; [ -e asked ] || { : >asked; exit 0; };", 1))
	b.depart(run.OK)
	if !strings.HasPrefix(b.stdout.String(), "merged train") || b.status() != "open" {
		t.Errorf("%s%s", &b.stdout, &b.stderr)
	}
}

// shellStates is found before any test leaves the package's folder.
var shellStates, _ = filepath.Abs("testdata/shellstate")

// A train that the old shell's depart stopped at a phase is finished by Go: merged once, with no stop or merging event
// twice, and no second push check for a head and session the shell checked. testdata/shellstate has what the shell
// wrote at each phase (a run of main at 6a6e0b9, cut off there), with the release head, the base and the session
// as placeholders (codex's diff audit 1 of #345).
func TestDepartResumesAShellState(t *testing.T) {
	mark := markOf
	t.Cleanup(func() { markOf = mark })
	markOf = func() string { return "a session" }
	for _, phase := range []string{"gate", "review", "ci", "merge"} {
		t.Run(phase, func(t *testing.T) {
			b := newDepart(t)
			text0, err := os.ReadFile(shellStates + "/" + phase + ".json")
			if err != nil {
				t.Fatal(err)
			}
			st := b.state(b.id)
			shell := jsontext.ParseObject([]byte(strings.NewReplacer("{{RELEASE}}", b.release, "{{BASE}}", text(st, "base"),
				"{{SESSION}}", markOf()).Replace(string(text0))))
			stops := jsontext.Child(shell, "stops")
			for _, key := range shell.Keys() {
				st.Set(key, shell.Get(key))
			}
			b.write(app+"/runs/"+b.id+"/state.json", jsontext.Indent(st))
			before := b.events()
			b.depart(run.OK)
			if b.read("merged") != "pr merge 900 -R o/app --merge --match-head-commit "+b.release+"\n" {
				t.Errorf("merged %q", b.read("merged"))
			}
			added := strings.TrimPrefix(b.events(), before)
			for _, p := range []string{"gate", "review", "ci", "merge"} {
				if n := strings.Count(added, `"text":"train `+b.id+` at `+p+`"`); n != map[bool]int{true: 0, false: 1}[stops.Has(p)] {
					t.Errorf("%d stop events at %s: %s", n, p, added)
				}
			}
			if n := strings.Count(added, `"kind":"merging"`); n != map[bool]int{true: 0, false: 1}[shell.Get("merge_announced") == true] {
				t.Errorf("%d merging events", n)
			}
			_, err = os.Stat(app + "/runs/" + b.id + "/push-check.log")
			if checked := err == nil; checked == shell.Has("push_check") {
				t.Errorf("push check ran: %v", checked)
			}
		})
	}
	// GitHub merged it before the shell noted that.
	b := newDepart(t)
	text0, err := os.ReadFile(shellStates + "/merge.json")
	if err != nil {
		t.Fatal(err)
	}
	st := b.state(b.id)
	shell := jsontext.ParseObject([]byte(strings.NewReplacer("{{RELEASE}}", b.release, "{{BASE}}", text(st, "base"), "{{SESSION}}", markOf()).Replace(string(text0))))
	for _, key := range shell.Keys() {
		st.Set(key, shell.Get(key))
	}
	b.write(app+"/runs/"+b.id+"/state.json", jsontext.Indent(st))
	b.write("merged", "")
	b.depart(run.OK)
	if got := field(b.state(b.id), "merge"); got != `"`+strings.Repeat("c", 40)+`"` || b.read("merged") != "" {
		t.Errorf("merge %s, merged %q", got, b.read("merged"))
	}
}

// `jq -r X` printed the string "true" as it printed true, and the shell compared that text: a train whose
// checks_reused.ci or merge_announced is "true" doesn't say again that it reused the checks, or that it is merging.
func TestDepartJQTrue(t *testing.T) {
	b := newDepart(t)
	b.write("rules", "[]")
	st := b.state(b.id)
	jsontext.Child(st, "checks_reused").Set("ci", "true")
	st.Set("merge_announced", "true")
	b.write(app+"/runs/"+b.id+"/state.json", jsontext.Indent(st))
	before := b.events()
	b.depart(run.OK)
	added := strings.TrimPrefix(b.events(), before)
	if strings.Contains(b.stdout.String(), "reused the car's checks") || strings.Contains(added, `"kind":"reused"`) ||
		strings.Contains(added, `"kind":"merging"`) || !strings.HasPrefix(b.stdout.String(), "merged train") {
		t.Errorf("stdout %s; events %s", &b.stdout, added)
	}
}

// A git of the push check that doesn't finish in rehearseWithin, also one of its clean-up: nothing is recorded,
// nothing more is done in the release folder, where a hook may still be at work, and departures stop until the
// owner starts them again (codex's rounds 2 and 3 of review hopper-hopper-345-2). The shell waited for such a hook
// however long it took: the limit is 24 hours.
func TestDepartPushCheckTooSlow(t *testing.T) {
	if got := spoken(24 * time.Hour); got != "24 hours" {
		t.Errorf("spoken %q", got)
	}
	within := rehearseWithin
	t.Cleanup(func() { rehearseWithin = within })
	rehearseWithin = time.Second
	// Hooks that outlive git: /bin/sleep, not the box's sleep, which returns at once. post-checkout hangs only when
	// the clean-up switches back to the release branch, after a push check that went well.
	hooks := map[string]string{
		"pre-push":      "#!/bin/sh\ntrap '' TERM\n/bin/sleep 15\n",
		"post-checkout": "#!/bin/sh\ntrap '' TERM\n[ \"$(git symbolic-ref -q --short HEAD)\" = \"$BRANCH\" ] && /bin/sleep 15\nexit 0\n",
	}
	for hook, body := range hooks {
		b := newDepart(t)
		branch := text(jsontext.Child(b.state(b.id), "release"), "branch")
		b.write("hooks/"+hook, strings.Replace(body, "$BRANCH", branch, 1))
		if err := os.Chmod(b.dir+"/hooks/"+hook, 0o755); err != nil {
			t.Fatal(err)
		}
		b.git("git/app-train", "config", "core.hooksPath", b.dir+"/hooks")
		before := field(b.state(b.id), "push_check")
		why := "train " + b.id + "'s push check didn't finish within 1s, and a hook may still be at work in " + b.dir + "/git/app-train"
		b.says(run.Error, "hopper: "+why+" (see "+b.dir+"/"+app+"/runs/"+b.id+"/push-check.log). Departures for o/app are stopped. "+
			"When it has stopped, run hopper train start o/app and hopper train depart o/app. The train stays open.\n")
		if got := field(b.state(b.id), "push_check"); got != before || b.status() != "open" {
			t.Errorf("%s: push_check %s, status %s", hook, got, b.status())
		}
		if got := b.read(app + "/stop"); !strings.HasPrefix(got, why+"\n") {
			t.Errorf("%s: stop %q", hook, got)
		}
		if !strings.Contains(b.events(), `"kind":"stopped"`) || !strings.Contains(b.events(), `"reason":"push-check-slow"`) {
			t.Errorf("%s: events %s", hook, b.events())
		}
		// Nothing departs until the owner starts departures again.
		b.says(run.Error, "can't depart: stopped: "+why)
	}
}

// The clean-up's look at which branch is checked out, after a push check that went well, counts as a git of the push
// check too: when it doesn't finish, nothing more is done and departures stop (codex's round 4 of review
// hopper-hopper-345-2).
func TestDepartPushCheckHeadTooSlow(t *testing.T) {
	within := rehearseWithin
	t.Cleanup(func() { rehearseWithin = within })
	rehearseWithin = time.Second
	real, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	b := newDepart(t)
	// pre-push marks that the push went through; then the clean-up's symbolic-ref hangs, past SIGTERM.
	b.write("hooks/pre-push", "#!/bin/sh\ntouch '"+b.dir+"/pushed'\n")
	if err := os.Chmod(b.dir+"/hooks/pre-push", 0o755); err != nil {
		t.Fatal(err)
	}
	b.git("git/app-train", "config", "core.hooksPath", b.dir+"/hooks")
	b.write("bin/git", "#!/bin/sh\ncase \"$*\" in *'symbolic-ref -q --short HEAD'*) [ -e '"+b.dir+"/pushed' ] && { trap '' TERM; /bin/sleep 15; } ;; esac\n"+
		"exec '"+real+"' \"$@\"\n")
	if err := os.Chmod(b.dir+"/bin/git", 0o755); err != nil {
		t.Fatal(err)
	}
	before := field(b.state(b.id), "push_check")
	b.says(run.Error, "push check didn't finish within 1s", "Departures for o/app are stopped.")
	if got := field(b.state(b.id), "push_check"); got != before || b.status() != "open" {
		t.Errorf("push_check %s, status %s", got, b.status())
	}
	if !strings.Contains(b.events(), `"reason":"push-check-slow"`) {
		t.Errorf("events %s", b.events())
	}
	// Nothing after it: the rehearsal's branch is still there.
	if out, err := exec.Command(real, "-C", b.dir+"/git/app-train", "rev-parse", "--verify", "-q", "refs/heads/revert/"+b.id).Output(); err != nil || len(out) == 0 {
		t.Errorf("the clean-up went on: %v", err)
	}
}

// A board without its project's ID isn't one: depart refuses, as train_gate did with what the gate printed (codex's
// diff audit 2 of review hopper-hopper-345-2), and so does a --redeploy, which went through train_gate too (agy's
// diff audit 1 of review hopper-hopper-346).
func TestDepartBoardWithoutProject(t *testing.T) {
	for _, id := range []string{`"id": ""`, `"id": null`} {
		b := newDepart(t)
		board := b.read("board")
		b.write("board", strings.Replace(board, `"id": "PROJ"`, id, 1))
		if b.read("board") == board {
			t.Fatal("no project ID in the board")
		}
		b.says(run.Error, "hopper: couldn't read what the gate found for o/app; run hopper train check o/app.\n")
		if b.status() != "open" || field(b.state(b.id), "merge") != "null" && field(b.state(b.id), "merge") != `""` {
			t.Errorf("%s: status %s, merge %s", id, b.status(), field(b.state(b.id), "merge"))
		}
	}
	b := newFlow(t)
	b.revertFails()
	b.write("site/health", "200\n")
	b.remove(app + "/stop")
	board := b.read("board")
	b.write("board", strings.Replace(board, `"id": "PROJ"`, `"id": ""`, 1))
	b.departs(run.Error, "--redeploy", "--train", b.id)
	if !strings.HasSuffix(b.stderr.String(), "hopper: couldn't read what the gate found for o/app; run hopper train check o/app.\n") {
		t.Errorf("stderr %s", &b.stderr)
	}
	if st := b.state(b.id); text(st, "status") != "revert-failed" || strings.Count(b.read("site/deploys"), text(st, "merge")) != 1 {
		t.Errorf("state %s, deploys %q", jsontext.Compact(st), b.read("site/deploys"))
	}
}
