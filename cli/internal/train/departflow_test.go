package train

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/holtonma/hopper/cli/internal/jsontext"
	"github.com/holtonma/hopper/cli/internal/run"
)

// Whole departures in Go, after the merge (#346): the deploy, its checks, the rollback and the revert, recovering
// a failed train, merge-only trains and finishing. test/integration/train_depart.bats has the same and more, through
// bin/hopper.

// siteCurl is a curl from PATH as the bats tests have it: site/version is what the version URL shows, site/health
// the health URL's status (200 without it), and 000 there means no connection. With site/down, the version URL
// doesn't answer.
func siteCurl(dir string) string {
	return `#!/bin/bash
url="" w=""
while [ $# -gt 0 ]; do
  case "$1" in
    -w | -o | --max-time) [ "$1" != -w ] || w="$2"; shift 2 ;;
    -*) shift ;;
    *) url="$1"; shift ;;
  esac
done
code=200 body=page
case "$url" in
  */version) body="$(cat "` + dir + `/site/version" 2>/dev/null)"; [ ! -e "` + dir + `/site/down" ] || code=000 ;;
  */health) code="$(cat "` + dir + `/site/health" 2>/dev/null || echo 200)"; body=ok ;;
esac
if [ "$code" = 000 ]; then [ -z "$w" ] || printf 000; exit 7; fi
if [ -n "$w" ]; then printf '%s' "$code"; exit 0; fi
case "$code" in 2*) printf '%s' "$body" ;; *) exit 22 ;; esac
`
}

// newFlow is a depart box whose deploy writes the commit it deploys to site/version, and whose curl serves it.
func newFlow(t *testing.T) *departBox {
	t.Helper()
	b := newDepart(t)
	b.write("bin/deploy", "#!/bin/sh\necho \"$1\" >\""+b.dir+"/site/version\"\necho \"$1\" >>\""+b.dir+"/site/deploys\"\n")
	b.write("bin/rollback", "#!/bin/sh\necho \"$1\" >>\""+b.dir+"/site/rollbacks\"\nexec \""+b.dir+"/bin/deploy\" \"$1\"\n")
	b.write("bin/curl", siteCurl(b.dir))
	b.write("site/version", b.base+"\n")
	b.settings(func(s *jsontext.Object) {
		s.Set("deploy", jsontext.ParseObject([]byte(`{"command": ["`+b.dir+`/bin/deploy", "{sha}"],
		  "rollback": ["`+b.dir+`/bin/rollback", "{sha}"], "timeout_minutes": 5,
		  "verify": {"version_url": "https://x.example/version", "health_url": "https://x.example/health", "grace_minutes": 1}}`)))
	})
	// As the bats tests' fake_clock: a sleep moves the time on, and each look at it adds a second.
	b.clock(1799229600, 1)
	b.write("bin/sleep", "#!/bin/sh\necho \"$*\" >>\""+b.dir+"/slept\"\necho $(($(cat \""+b.dir+"/now\") + ${1%s})) >\""+b.dir+"/now\"\n")
	// GitHub's merges are real ones, on origin, from a clone of its own: merge.sh BRANCH STATE-FILE merges the
	// branch into main and says so in the file that GitHub's answer about the PR comes from.
	b.git(".", "clone", "-q", b.dir+"/origin.git", "merger")
	release := text(jsontext.Child(b.state(b.id), "release"), "branch")
	b.write("merge.sh", `set -e
cd "`+b.dir+`/merger"
git fetch -q origin
git checkout -q -B work origin/main
git merge -q --no-ff -m "Merge $1" "origin/$1"
git push -q origin HEAD:main
oid=$(git rev-parse HEAD)
cd ..
echo "$oid" >head
printf '{"state": "MERGED", "mergeCommit": {"oid": "%s"}}' "$oid" >"$2"
[ ! -f after-merge ] || sh after-merge
`)
	// The revert PR is #901, on revert/ID: open with green checks at its branch's head until it merges.
	b.write("revert-state.sh", `[ ! -e pullstate-fails ] || exit 1
[ ! -e revertstate ] || { cat revertstate; exit 0; }
head=$(git -C "`+b.dir+`/origin.git" rev-parse "revert/`+b.id+`")
printf '{"state": "OPEN", "headRefOid": "%s", "commits": {"nodes": [{"commit": {"oid": "%s", "statusCheckRollup": {"contexts": {"nodes": [{"__typename": "CheckRun", "name": "test", "status": "COMPLETED", "conclusion": "SUCCESS"}]}}}}]}}' "$head" "$head"
`)
	b.write("pr-url", "https://github.com/O/App/pull/901\n")
	gh := b.read("bin/gh")
	gh = strings.Replace(gh, `echo merged it; exit 0 ;;`, `sh merge.sh `+release+` pullstate-merged >&2 || exit 1; echo merged it; exit 0 ;;`, 1)
	b.write("bin/gh", strings.Replace(gh, "case \"$*\" in\n", "case \"$*\" in\n"+`  *'query HopperPullState('*number=901*) sh revert-state.sh; exit 0 ;;
  'pr merge 901'*) echo "$*" >>merged-revert; sh merge.sh revert/`+b.id+` revertstate >&2 || exit 1; exit 0 ;;
  'pr list'*) [ ! -e pr-list-fails ] || exit 1; [ ! -e revert-pr ] || cat revert-pr; exit 0 ;;
  'pr create'*revert/*) cat >revert-body; echo "$*" >>created-revert
    printf '{"number": 901, "state": "OPEN", "url": "https://github.com/O/App/pull/901", "headRefOid": "%s"}' \
      "$(git -C "`+b.dir+`/origin.git" rev-parse "revert/`+b.id+`")" >revert-pr
    echo https://github.com/O/App/pull/901; exit 0 ;;
`+`  'run list'*) [ ! -f on-poll ] || sh on-poll; cat run-list; exit 0 ;;
  'run rerun'*) echo "$*" >>reruns; [ ! -f on-rerun ] || sh on-rerun; exit 0 ;;
  'run view'*) cat run-view; exit 0 ;;
  'run cancel'*) echo "$*" >>cancels; [ ! -f on-cancel ] || sh on-cancel; exit 0 ;;
  *rerun-failed-jobs*) echo "$*" >>ci-reruns; [ ! -f on-ci-rerun ] || sh on-ci-rerun; printf 'HTTP/2.0 201 Created\r\n\r\n{}\n'; exit 0 ;;
  *actions/runs/[0-9]*) for a in "$@"; do case "$a" in repos/*) id="${a##*/}" ;; esac; done; cat "run-$id"; exit 0 ;;
  *actions/runs*) n=$(cat runs-asked 2>/dev/null || echo 0); echo $((n + 1)) >runs-asked
    [ ! -f runs-later.sh ] || [ "$n" -lt 2 ] || { sh runs-later.sh "$n"; exit 0; }
    cat runs-since 2>/dev/null || echo '{"total": 0, "runs": []}'; exit 0 ;;
  *contents/.github/workflows/*) [ ! -f workflow-file ] || { cat workflow-file; exit 0; }; printf 'on:\n  push:\n    branches: [main]\n'; exit 0 ;;
`, 1))
	// commit-OID, when there is one, is GitHub's answer about that commit's checks.
	gh = b.read("bin/gh")
	b.write("bin/gh", strings.Replace(gh, "case \"$*\" in\n", `case "$*" in *'query HopperCommitChecks('*)
  for a; do case "$a" in oid=*) [ ! -f "commit-${a#oid=}" ] || { cat "commit-${a#oid=}"; exit 0; } ;; esac; done ;;
esac
`+"case \"$*\" in\n", 1))
	return b
}

// settings changes the settings both on GitHub and in the train's state, where depart reads them after the merge.
func (b *departBox) settings(change func(*jsontext.Object)) {
	b.t.Helper()
	s := jsontext.ParseObject([]byte(b.read("settings")))
	change(s)
	b.write("settings", jsontext.Indent(s))
	st := b.state(b.id)
	resolved := jsontext.ParseObject([]byte(jsontext.Compact(s)))
	stateSettings := jsontext.Child(st, "settings")
	for _, key := range resolved.Keys() {
		stateSettings.Set(key, resolved.Get(key))
	}
	b.write(app+"/runs/"+b.id+"/state.json", jsontext.Indent(st))
}

// departs runs hopper train depart with these arguments, and checks its exit code.
func (b *departBox) departs(code int, args ...string) {
	b.t.Helper()
	if got := departCommand(b.t.Context(), append(args, "o/app"), b.departEnv()); got != code {
		log, _ := os.ReadFile(app + "/runs/" + b.id + "/train.log")
		b.t.Fatalf("depart %q = %d, want %d:\n%s%s\ntrain.log:\n%s", args, got, code, &b.stdout, &b.stderr, log)
	}
}

func (b *departBox) has(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func TestDepartShips(t *testing.T) {
	b := newFlow(t)
	b.departs(run.OK)
	st := b.state(b.id)
	merge := text(st, "merge")
	if got := text(st, "status"); got != "shipped" {
		t.Fatalf("status %s:\n%s%s\n%s", got, &b.stdout, &b.stderr, b.read(app+"/runs/"+b.id+"/train.log"))
	}
	if deploys := b.read("site/deploys"); deploys != merge+"\n" {
		t.Errorf("deploys %q, want the merge %s", deploys, merge)
	}
	for _, want := range []string{"train " + b.id + " is live at " + short(merge), "train " + b.id + " shipped: o/app#301"} {
		if !strings.Contains(b.stdout.String(), want) {
			t.Errorf("stdout doesn't say %q:\n%s", want, &b.stdout)
		}
	}
	if !strings.Contains(strings.Join(b.board, "\n"), " o/app#302 --commit "+merge) || b.has(app+"/runs/"+b.id+"/shipped-board.json") {
		t.Errorf("board %q", b.board)
	}
	if ev := b.events(); !strings.Contains(ev, `"kind":"shipped","repo":"o/app","ref":"o/app#900","text":"train `+b.id+` shipped `+short(merge)+`: o/app#301"`) {
		t.Errorf("events %s", ev)
	}
	if !b.has(app + "/runs/" + b.id + "/report.md") {
		t.Error("no report")
	}
	// Again: nothing to do.
	b.departs(3)
}

func TestDepartRevertsWhatFailsItsChecks(t *testing.T) {
	b := newFlow(t)
	b.write("site/health", "500\n")
	b.departs(run.Error)
	st := b.state(b.id)
	if got := text(st, "status"); got != "reverted" {
		t.Fatalf("status %s:\n%s%s\n%s", got, &b.stdout, &b.stderr, b.read(app+"/runs/"+b.id+"/train.log"))
	}
	if rollbacks := b.read("site/rollbacks"); rollbacks != b.base+"\n" {
		t.Errorf("rolled back to %q, want %s", rollbacks, b.base)
	}
	if !b.has("merged-revert") || !strings.Contains(b.stderr.String(), "revert PR #901 merged. Departures for o/app are stopped.") {
		t.Errorf("stderr %s\nlog %s", &b.stderr, b.read(app+"/runs/"+b.id+"/train.log"))
	}
	if !b.has(app + "/stop") {
		t.Error("departures aren't stopped")
	}
	// The cars go back: the issue to Todo, for a new PR.
	if !strings.Contains(strings.Join(b.board, "\n"), "status --keep-taken o/app#302 todo --comment Train revert: "+b.id) {
		t.Errorf("board %q", b.board)
	}
	b.departs(3) // reverted, and nothing more to do
}

// onlyMerge makes the box's train one that only merges, whose checks on main decide: what commitChecks says of any
// commit, as GitHub's rollup has it.
func (b *departBox) onlyMerge(checks ...string) {
	b.t.Helper()
	b.settings(func(s *jsontext.Object) { s.Set("deploy", jsontext.ParseObject([]byte(`{"none": true}`))) })
	b.write("history", `{"data": {"repository": {"defaultBranchRef": {"target": {"history": {
	  "pageInfo": {"hasNextPage": false, "endCursor": "c"}, "nodes": [{"oid": "a", "parents": {"nodes": []},
	  "statusCheckRollup": {"contexts": {"pageInfo": {"hasNextPage": false}, "nodes": [
	    {"__typename": "StatusContext", "context": "test", "state": "SUCCESS"}]}}}]}}}}}}`)
	b.commitChecks(checks...)
	b.write("bin/deploy", "#!/bin/sh\necho \"$0\" >>\""+b.dir+"/forbidden\"\nexit 1\n")
}

// commitChecks is what GitHub says of every commit's checks: StatusContexts with these states, by name.
func (b *departBox) commitChecks(states ...string) { b.write("commit", checksAnswer(states...)) }

func checksAnswer(states ...string) string {
	nodes := []string{}
	for _, s := range states {
		name, state, _ := strings.Cut(s, "=")
		nodes = append(nodes, `{"__typename": "StatusContext", "context": "`+name+`", "state": "`+state+`"}`)
	}
	return `{"data": {"repository": {"object": {"oid": "x", "statusCheckRollup": {"contexts": {"totalCount": ` +
		itoa(len(nodes)) + `, "pageInfo": {"hasNextPage": false, "endCursor": null}, "nodes": [` + strings.Join(nodes, ", ") + `]}}}}}}`
}

func TestDepartMergeOnlyGreen(t *testing.T) {
	b := newFlow(t)
	b.onlyMerge("test=SUCCESS")
	b.departs(run.OK)
	st := b.state(b.id)
	if text(st, "status") != "shipped" || field(st, "verified") != "true" || b.has("forbidden") {
		t.Fatalf("state %s\n%s%s\n%s", jsontext.Compact(st), &b.stdout, &b.stderr, b.read(app+"/runs/"+b.id+"/train.log"))
	}
	if want := "train " + b.id + " merged in " + short(text(st, "merge")) + ", and its checks on main are green: o/app#301"; !strings.Contains(b.stdout.String(), want) {
		t.Errorf("stdout %s", &b.stdout)
	}
	if !strings.Contains(strings.Join(b.board, "\n"), " o/app#302 --commit "+text(st, "merge")+" --merged") {
		t.Errorf("board %q", b.board)
	}
}

func TestDepartMergeOnlyRed(t *testing.T) {
	b := newFlow(t)
	b.onlyMerge("test=FAILURE")
	b.departs(run.Error)
	st := b.state(b.id)
	if text(st, "status") != "reverted" || !b.has("merged-revert") || b.has("forbidden") {
		t.Fatalf("state %s\n%s%s\n%s", jsontext.Compact(st), &b.stdout, &b.stderr, b.read(app+"/runs/"+b.id+"/train.log"))
	}
}

func TestDepartMergeOnlyUnchecked(t *testing.T) {
	b := newFlow(t)
	b.onlyMerge()
	b.settings(func(s *jsontext.Object) { jsontext.Child(s, "ci").Set("timeout_minutes", json.Number("5")) })
	b.departs(run.Error)
	st := b.state(b.id)
	if text(st, "status") != "open" || text(st, "unchecked") == "" || !b.has(app+"/stop") {
		t.Fatalf("state %s\n%s%s\n%s", jsontext.Compact(st), &b.stdout, &b.stderr, b.read(app+"/runs/"+b.id+"/train.log"))
	}
	// Not for a redeploy: there is nothing to deploy. The owner asks for the revert.
	b.departs(run.Error, "--redeploy", "--train", b.id)
	if !strings.Contains(b.stderr.String(), "has nothing to deploy") {
		t.Errorf("redeploy: %s", &b.stderr)
	}
	b.departs(run.Error, "--revert", "--train", b.id)
	st = b.state(b.id)
	if text(st, "status") != "reverted" || text(st, "failure_reason") != "owner-revert" {
		t.Fatalf("state %s\n%s%s", jsontext.Compact(st), &b.stdout, &b.stderr)
	}
}

// onMerge makes the box's deploy the deploy.yml workflow that a push to main starts. GitHub lists its runs of a
// commit from run-list, and gives one run from run-N; on-poll runs at each look at the list, and on-rerun when its
// failed jobs are re-run.
func (b *departBox) onMerge(more string) {
	b.t.Helper()
	b.settings(func(s *jsontext.Object) {
		s.Set("deploy", jsontext.ParseObject([]byte(`{"command": ["true"], "on_merge": "deploy.yml", "timeout_minutes": 20`+more+`,
		  "rollback": ["`+b.dir+`/bin/rollback", "{sha}"],
		  "verify": {"version_url": "https://x.example/version", "health_url": "https://x.example/health", "grace_minutes": 1}}`)))
	})
	b.deployRun("completed", "success", 1)
	b.write("on-poll", "cat head >site/version\n") // the run deploys what is on main
}

// deployRun is run 10 of deploy.yml, as GitHub lists it and gives it.
func (b *departBox) deployRun(status, conclusion string, attempt int) {
	c := `"` + conclusion + `"`
	if conclusion == "" {
		c = "null"
	}
	b.write("run-list", `[{"databaseId": 10, "status": "`+status+`", "conclusion": `+c+`, "event": "push"}]`)
	b.write("run-10", `{"id": 10, "status": "`+status+`", "conclusion": `+c+`, "run_attempt": `+itoa(attempt)+
		`, "path": ".github/workflows/deploy.yml", "html_url": "https://github.com/o/app/actions/runs/10"}`)
}

func TestDepartOnMerge(t *testing.T) {
	b := newFlow(t)
	b.onMerge("")
	b.departs(run.OK)
	if st := b.state(b.id); text(st, "status") != "shipped" {
		t.Fatalf("state %s\n%s%s\n%s", jsontext.Compact(st), &b.stdout, &b.stderr, b.read(app+"/runs/"+b.id+"/train.log"))
	}
}

// A deploy run that fails has its failed jobs re-run once (#130), with CI re-runs on or off.
func TestDepartRetriesAFailedDeployRun(t *testing.T) {
	for _, more := range []string{"", `, "rerun_failed_ci": true`} {
		retriesAFailedDeployRun(t, more)
	}
}

func retriesAFailedDeployRun(t *testing.T, more string) {
	b := newFlow(t)
	b.onMerge(more)
	b.deployRun("completed", "failure", 1)
	b.remove("on-poll")
	b.write("run-view", `{"jobs": [{"name": "build", "conclusion": "success"}, {"name": "pages", "conclusion": "failure"}]}`)
	// The re-run passes, and deploys.
	b.write("on-rerun", `printf '[{"databaseId": 10, "status": "completed", "conclusion": "success", "event": "push"}]' >run-list
printf '{"id": 10, "status": "completed", "conclusion": "success", "run_attempt": 2, "path": ".github/workflows/deploy.yml", "html_url": "u"}' >run-10
cat head >site/version
`)
	b.departs(run.OK)
	st := b.state(b.id)
	if text(st, "status") != "shipped" || !strings.Contains(b.read("reruns"), "run rerun 10 --failed -R o/app") {
		t.Fatalf("state %s\n%s%s\n%s", jsontext.Compact(st), &b.stdout, &b.stderr, b.read(app+"/runs/"+b.id+"/train.log"))
	}
	if got := field(jsontext.Child(st, "deploy_retry"), "result"); got != `"success"` {
		t.Errorf("deploy_retry %s", jsontext.Compact(st.Get("deploy_retry")))
	}
}

// revertFails departs the box's train into revert-failed: its checks fail, its rollback leaves production as it is,
// and GitHub refuses the revert PR.
func (b *departBox) revertFails() {
	b.t.Helper()
	b.write("site/health", "500\n")
	b.write("bin/rollback", "#!/bin/sh\necho \"$1\" >>\""+b.dir+"/site/rollbacks\"\n")
	gh := b.read("bin/gh")
	b.write("bin/gh", strings.Replace(gh, "  'pr create'*revert/*)", "  'pr create'*revert/*) [ ! -e no-revert-pr ] || exit 1;", 1))
	b.write("no-revert-pr", "")
	b.departs(run.Error)
	if st := b.state(b.id); text(st, "status") != "revert-failed" {
		b.t.Fatalf("state %s\n%s%s\n%s", jsontext.Compact(st), &b.stdout, &b.stderr, b.read(app+"/runs/"+b.id+"/train.log"))
	}
	b.remove("no-revert-pr")
}

func TestDepartRecovers(t *testing.T) {
	// Production went back after all: a plain depart sees it, and then the owner asks for the revert.
	b := newFlow(t)
	b.revertFails()
	b.write("site/version", b.base+"\n")
	b.departs(run.OK)
	if st := b.state(b.id); text(st, "status") != "reverted" || !strings.Contains(b.stdout.String(), "production is back on "+short(b.base)) {
		t.Fatalf("check: state %s\n%s%s", jsontext.Compact(st), &b.stdout, &b.stderr)
	}
	b.departs(run.Error, "--revert", "--train", b.id)
	if st := b.state(b.id); text(st, "status") != "reverted" || !b.has("merged-revert") {
		t.Fatalf("revert: state %s\n%s%s", jsontext.Compact(st), &b.stdout, &b.stderr)
	}

	// Still on the train's commit: it stays revert-failed.
	b = newFlow(t)
	b.revertFails()
	b.departs(run.Error)
	if st := b.state(b.id); text(st, "status") != "revert-failed" {
		t.Fatalf("check again: state %s\n%s%s", jsontext.Compact(st), &b.stdout, &b.stderr)
	}

	// The owner fixed production and puts the train back: it is deployed again and ships.
	b = newFlow(t)
	b.revertFails()
	b.write("site/health", "200\n")
	b.departs(run.Error, "--redeploy", "--train", b.id) // departures are stopped
	b.remove(app + "/stop")
	b.departs(run.OK, "--redeploy", "--train", b.id)
	if st := b.state(b.id); text(st, "status") != "shipped" {
		t.Fatalf("redeploy: state %s\n%s%s\n%s", jsontext.Compact(st), &b.stdout, &b.stderr, b.read(app+"/runs/"+b.id+"/train.log"))
	}
	for _, args := range [][]string{{"--train", "20270106-9", "--revert"}, {"--train", b.id, "--revert", "o/app"}} {
		if code := departCommand(t.Context(), args, b.departEnv()); code == run.OK {
			t.Errorf("%q = %d", args, code)
		}
	}
}

// ciOnMain is what GitHub says of the merge commit's CI: ci.yml's run 11, whose check test is in this state.
func (b *departBox) ciOnMain(status, conclusion string) {
	c := `"` + conclusion + `"`
	if conclusion == "" {
		c = "null"
	}
	b.write("commit", `{"data": {"repository": {"object": {"oid": "x", "statusCheckRollup": {"contexts": {"totalCount": 1,
	  "pageInfo": {"hasNextPage": false, "endCursor": null}, "nodes": [{"__typename": "CheckRun", "name": "test", "status": "`+status+`",
	  "conclusion": `+c+`, "steps": {"totalCount": 3}, "checkSuite": {"app": {"slug": "github-actions"},
	  "workflowRun": {"databaseId": 11, "event": "push", "workflow": {"databaseId": 5}}}}]}}}}}}`)
	lower := strings.ToLower(conclusion)
	if conclusion == "" {
		lower = ""
	}
	cl := `"` + lower + `"`
	if lower == "" {
		cl = "null"
	}
	b.write("run-11", `{"id": 11, "status": "`+strings.ToLower(status)+`", "conclusion": `+cl+`, "run_attempt": 1,
	  "path": ".github/workflows/ci.yml", "html_url": "https://github.com/o/app/actions/runs/11"}`)
}

// CI that fails on the merge commit while the deploy waits for it is re-run once, and the train ships (#110).
func TestDepartRerunsFailedCI(t *testing.T) {
	b := newFlow(t)
	b.vars["HOPPER_CI_LOOK_SECONDS"] = "30" // one look at CI takes no more
	b.onMerge(`, "rerun_failed_ci": true`)
	b.deployRun("in_progress", "", 1)
	b.ciOnMain("COMPLETED", "FAILURE")
	b.remove("on-poll")
	b.write("on-ci-rerun", `printf '[{"databaseId": 10, "status": "completed", "conclusion": "success", "event": "push"}]' >run-list
cat head >site/version
`)
	b.departs(run.OK)
	st := b.state(b.id)
	if text(st, "status") != "shipped" || !b.has("ci-reruns") {
		t.Fatalf("state %s\n%s%s\n%s", jsontext.Compact(st), &b.stdout, &b.stderr, b.read(app+"/runs/"+b.id+"/train.log"))
	}
	if !strings.Contains(b.stdout.String(), "re-running the failed jobs of ci.yml once") || !strings.Contains(field(st, "ci_reruns"), `"started":true`) {
		t.Errorf("stdout %s; reruns %s", &b.stdout, field(st, "ci_reruns"))
	}
}

// A deploy that is given up on while re-run CI goes on is cancelled before the rollback (#233).
func TestDepartCancelsTheDeployItGaveUpOn(t *testing.T) {
	b := newFlow(t)
	b.onMerge(`, "rerun_failed_ci": true`)
	b.settings(func(s *jsontext.Object) {
		jsontext.Child(s, "deploy").Set("timeout_minutes", jsontext.ParseObject([]byte(`{"n": 3}`)).Get("n"))
	})
	b.deployRun("in_progress", "", 1)
	b.ciOnMain("COMPLETED", "FAILURE")
	b.remove("on-poll")
	b.write("on-ci-rerun", "") // it runs on and on
	b.write("on-cancel", `printf '[{"databaseId": 10, "status": "completed", "conclusion": "cancelled", "event": "push"}]' >run-list
`)
	b.departs(run.Error)
	st := b.state(b.id)
	if text(st, "status") != "reverted" || !b.has("cancels") {
		t.Fatalf("state %s\n%s%s\n%s", jsontext.Compact(st), &b.stdout, &b.stderr, b.read(app+"/runs/"+b.id+"/train.log"))
	}
	if !strings.Contains(b.stdout.String(), "cancelled the deploy.yml run of "+short(text(st, "merge"))+", so it can't deploy after the rollback") {
		t.Errorf("stdout %s", &b.stdout)
	}
	if got := field(reruns(st)[0], "deploy_cancel"); got != `"yes"` {
		t.Errorf("deploy_cancel %s", got)
	}
}

// departsCut departs, and stops it as a SIGTERM would once a script writes the file cut.
func (b *departBox) departsCut(args ...string) int {
	b.t.Helper()
	ctx, cancel := context.WithCancel(b.t.Context())
	defer cancel()
	done := make(chan struct{})
	defer close(done)
	go func() {
		for {
			select {
			case <-done:
				return
			case <-time.After(10 * time.Millisecond):
				if b.has(b.dir + "/cut") {
					cancel()
					return
				}
			}
		}
	}()
	code := departCommand(ctx, append(args, "o/app"), b.departEnv())
	b.remove("cut")
	return code
}

// A car that the board wouldn't take back after a revert goes back on the next run (#100).
func TestDepartReturnsLeftCars(t *testing.T) {
	b := newFlow(t)
	b.write("site/health", "500\n")
	b.answer["status"] = "false\n"
	b.departs(run.Error)
	st := b.state(b.id)
	if text(st, "status") != "reverted" || field(st, "unreturned") == "[]" || field(st, "cars_returned") != "false" {
		t.Fatalf("state %s\n%s%s", jsontext.Compact(st), &b.stdout, &b.stderr)
	}
	b.departs(run.Error) // the board still says no
	if !strings.Contains(b.stderr.String(), "couldn't send back from a reverted train: o/app#302 (train "+b.id+"). Run hopper train depart o/app again in a few minutes.") {
		t.Errorf("stderr %s", &b.stderr)
	}
	if st := b.state(b.id); field(jsontext.Child(st, "return_tries"), "n") != "1" {
		t.Errorf("return_tries %s", field(st, "return_tries"))
	}
	// With --train, what is still owed is said on stderr, and the recovery goes on.
	b.departs(3, "--revert", "--train", b.id)
	if !strings.Contains(b.stderr.String(), "hopper: couldn't send back from a reverted train: o/app#302 (train "+b.id+")") {
		t.Errorf("stderr %s", &b.stderr)
	}
	b.answer["status"] = "true\n"
	b.board = nil
	b.departs(run.OK)
	if !strings.HasSuffix(b.stdout.String(), "back from a reverted train: o/app#302 (train "+b.id+")\n") {
		t.Errorf("stdout %s", &b.stdout)
	}
	st = b.state(b.id)
	if field(st, "unreturned") != "[]" || field(st, "cars_returned") != "true" {
		t.Fatalf("state %s\n%s%s", jsontext.Compact(st), &b.stdout, &b.stderr)
	}
	if !strings.Contains(strings.Join(b.board, "\n"), "status --keep-taken o/app#302 todo") {
		t.Errorf("board %q", b.board)
	}
}

// A merge-only train whose checks hadn't finished is checked again by the next depart, and ships.
func TestDepartRechecks(t *testing.T) {
	b := newFlow(t)
	b.onlyMerge()
	b.settings(func(s *jsontext.Object) { jsontext.Child(s, "ci").Set("timeout_minutes", json.Number("5")) })
	b.departs(run.Error)
	if st := b.state(b.id); text(st, "unchecked") == "" {
		t.Fatalf("state %s\n%s%s", jsontext.Compact(st), &b.stdout, &b.stderr)
	}
	b.commitChecks("test=SUCCESS")
	b.remove(app + "/stop")
	b.departs(run.OK)
	if st := b.state(b.id); text(st, "status") != "shipped" {
		t.Fatalf("state %s\n%s%s", jsontext.Compact(st), &b.stdout, &b.stderr)
	}
}

// A merge-only train whose checks are red and whose revert GitHub refuses is revert-failed; once the revert PR can
// be opened, --revert merges it.
func TestDepartMergeOnlyRevertFails(t *testing.T) {
	b := newFlow(t)
	b.onlyMerge("test=FAILURE")
	gh := b.read("bin/gh")
	b.write("bin/gh", strings.Replace(gh, "  'pr create'*revert/*)", "  'pr create'*revert/*) [ ! -e no-revert-pr ] || exit 1;", 1))
	b.write("no-revert-pr", "")
	b.departs(run.Error)
	if st := b.state(b.id); text(st, "status") != "revert-failed" || !strings.Contains(b.stderr.String(), "could NOT be reverted") {
		t.Fatalf("state %s\n%s%s", jsontext.Compact(st), &b.stdout, &b.stderr)
	}
	b.departs(run.Error, "--redeploy", "--train", b.id)
	b.departs(run.Error) // a plain check: main still holds it
	b.remove("no-revert-pr")
	b.departs(run.Error, "--revert", "--train", b.id)
	if st := b.state(b.id); text(st, "status") != "reverted" || !b.has("merged-revert") {
		t.Fatalf("state %s\n%s%s", jsontext.Compact(st), &b.stdout, &b.stderr)
	}
}

// A revert PR that the owner closed without merging is forgotten, and --revert opens a new one.
func TestDepartRevertPRClosed(t *testing.T) {
	b := newFlow(t)
	b.revertFails()
	b.write("site/version", b.base+"\n")
	// GitHub lists none: the owner closed it, and a closed PR from another branch doesn't count.
	st := b.state(b.id)
	st.Set("revert_pr", json.Number("901"))
	b.write(app+"/runs/"+b.id+"/state.json", jsontext.Indent(st))
	b.departs(run.Error, "--revert", "--train", b.id)
	if st := b.state(b.id); text(st, "status") != "reverted" || !b.has("created-revert") {
		t.Fatalf("state %s\n%s%s", jsontext.Compact(st), &b.stdout, &b.stderr)
	}
}

// A deploy command that fails once runs again, and the train ships (#130).
func TestDepartRetriesTheDeployCommand(t *testing.T) {
	b := newFlow(t)
	b.write("broken", "1\n")
	b.write("bin/deploy", `#!/bin/sh
echo "$1" >>"`+b.dir+`/site/deploys"
n=$(cat "`+b.dir+`/broken")
if [ "$1" != "`+b.base+`" ] && [ "$n" -gt 0 ]; then echo $((n - 1)) >"`+b.dir+`/broken"; exit 1; fi
echo "$1" >"`+b.dir+`/site/version"
`)
	b.departs(run.OK)
	st := b.state(b.id)
	if text(st, "status") != "shipped" || text(jsontext.Child(st, "deploy_retry"), "result") != "success" {
		t.Fatalf("state %s\n%s%s", jsontext.Compact(st), &b.stdout, &b.stderr)
	}
	// Twice: not a third time.
	b = newFlow(t)
	b.write("broken", "2\n")
	b.write("bin/deploy", `#!/bin/sh
echo "$1" >>"`+b.dir+`/site/deploys"
n=$(cat "`+b.dir+`/broken")
if [ "$1" != "`+b.base+`" ] && [ "$n" -gt 0 ]; then echo $((n - 1)) >"`+b.dir+`/broken"; exit 1; fi
echo "$1" >"`+b.dir+`/site/version"
`)
	b.departs(run.Error)
	if st := b.state(b.id); text(st, "status") != "reverted" || strings.Count(b.read("site/deploys"), text(st, "merge")) != 2 {
		t.Fatalf("state %s\n%s%s", jsontext.Compact(st), &b.stdout, &b.stderr)
	}
}

// A depart that is stopped while GitHub re-runs a failed deploy waits for that re-run the next time, and ships.
func TestDepartResumesTheDeployRetry(t *testing.T) {
	b := newFlow(t)
	b.onMerge("")
	b.deployRun("completed", "failure", 1)
	b.remove("on-poll")
	b.write("run-view", `{"jobs": [{"name": "build", "conclusion": "success"}, {"name": "pages", "conclusion": "failure"}]}`)
	b.write("on-rerun", `printf '{"id": 10, "status": "in_progress", "conclusion": null, "run_attempt": 2, "path": ".github/workflows/deploy.yml", "html_url": "u"}' >run-10
: >cut
sleep 2
`)
	if code := b.departsCut(); code == run.OK {
		t.Fatalf("depart = %d\n%s%s", code, &b.stdout, &b.stderr)
	}
	st := b.state(b.id)
	if text(st, "status") != "open" || field(jsontext.Child(st, "deploy_retry"), "run") != "10" {
		t.Fatalf("state %s\n%s%s", jsontext.Compact(st), &b.stdout, &b.stderr)
	}
	b.remove("on-rerun")
	b.write("run-10", `{"id": 10, "status": "completed", "conclusion": "success", "run_attempt": 2, "path": ".github/workflows/deploy.yml", "html_url": "u"}`)
	b.write("run-list", `[{"databaseId": 10, "status": "completed", "conclusion": "success", "event": "push"}]`)
	b.write("site/version", b.read("head"))
	b.departs(run.OK)
	if st := b.state(b.id); text(st, "status") != "shipped" || text(jsontext.Child(st, "deploy_retry"), "result") != "success" {
		t.Fatalf("state %s\n%s%s", jsontext.Compact(st), &b.stdout, &b.stderr)
	}
}

// refuseRevertMerge has GitHub refuse to merge the revert PR while the file no-revert-merge is there.
func (b *departBox) refuseRevertMerge() {
	gh := b.read("bin/gh")
	b.write("bin/gh", strings.Replace(gh, "  'pr merge 901'*)", "  'pr merge 901'*) [ ! -e no-revert-merge ] || { echo refused >&2; exit 1; };", 1))
	b.write("no-revert-merge", "")
}

// mergeRevertByHand merges the revert PR as the owner would.
func (b *departBox) mergeRevertByHand() {
	b.t.Helper()
	cmd := exec.Command("sh", "merge.sh", "revert/"+b.id, "revertstate")
	cmd.Dir = b.dir
	if out, err := cmd.CombinedOutput(); err != nil {
		b.t.Fatalf("merge: %v %s", err, out)
	}
}

// A revert PR that GitHub won't merge waits for the owner; once they merge it, depart sees it.
func TestDepartRevertPRMergedByHand(t *testing.T) {
	b := newFlow(t)
	b.write("site/health", "500\n")
	b.refuseRevertMerge()
	b.departs(run.Error)
	st := b.state(b.id)
	if text(st, "status") != "reverted" || st.Has("revert_merge") ||
		!strings.Contains(b.stderr.String(), "the revert PR #901 needs the owner (not merged)") {
		t.Fatalf("state %s\n%s%s", jsontext.Compact(st), &b.stdout, &b.stderr)
	}
	b.departs(3) // a reverted train isn't open
	b.departs(run.Error, "--revert", "--train", b.id)
	if !strings.Contains(b.stderr.String(), "the revert PR #901 wasn't merged: GitHub refused the merge (see the train log).") {
		t.Errorf("--revert, refused: %s", &b.stderr)
	}
	b.mergeRevertByHand()
	b.departs(3, "--revert", "--train", b.id)
	if !strings.Contains(b.stdout.String()+b.stderr.String(), "the revert of train "+b.id+" is already merged.") {
		t.Errorf("--revert: %s%s", &b.stdout, &b.stderr)
	}
	b.departs(run.Error, "--redeploy", "--train", b.id)
	if !strings.Contains(b.stderr.String(), "no longer holds it; bring its changes back with new PRs.") {
		t.Errorf("--redeploy: %s", &b.stderr)
	}
}

// The same for a merge-only train: the revert is believed only while main doesn't hold the train again.
func TestDepartMergeOnlyRevertMergedByHand(t *testing.T) {
	b := newFlow(t)
	b.onlyMerge("test=FAILURE")
	b.refuseRevertMerge()
	b.departs(run.Error)
	st := b.state(b.id)
	if text(st, "status") != "revert-failed" || !strings.Contains(b.stderr.String(), "GitHub refused the merge") {
		t.Fatalf("state %s\n%s%s", jsontext.Compact(st), &b.stdout, &b.stderr)
	}
	b.mergeRevertByHand()
	b.departs(run.OK)
	if st := b.state(b.id); text(st, "status") != "reverted" {
		t.Fatalf("state %s\n%s%s", jsontext.Compact(st), &b.stdout, &b.stderr)
	}
}

// The post-deploy commands run after a ship, from a checkout of what is live; one that fails is an event, and the
// train still ships.
func TestDepartPostDeploy(t *testing.T) {
	b := newFlow(t)
	b.settings(func(s *jsontext.Object) {
		s.Set("post_deploy", jsontext.ParseObject([]byte(`{"c": [["sh", "-c", "git rev-parse HEAD >`+b.dir+`/post"], ["false"]]}`)).Get("c"))
	})
	b.departs(run.OK)
	st := b.state(b.id)
	if text(st, "status") != "shipped" || field(st, "post_deployed") != "true" || b.read("post") != text(st, "merge")+"\n" {
		t.Fatalf("state %s\n%s%s", jsontext.Compact(st), &b.stdout, &b.stderr)
	}
	if !strings.Contains(b.events(), `"kind":"post-deploy-failed"`) {
		t.Errorf("events %s", b.events())
	}
}

// A train put back with --redeploy that ships closes its revert PR, which wasn't merged.
func TestDepartRedeployClosesTheRevertPR(t *testing.T) {
	b := newFlow(t)
	b.write("site/health", "500\n")
	b.refuseRevertMerge()
	b.departs(run.Error)
	b.write("site/health", "200\n")
	b.remove(app + "/stop")
	gh := b.read("bin/gh")
	b.write("bin/gh", strings.Replace(gh, "case \"$*\" in\n", "case \"$*\" in\n  'pr close'*) echo \"$*\" >>closed; exit 0 ;;\n", 1))
	b.departs(run.OK, "--redeploy", "--train", b.id)
	if st := b.state(b.id); text(st, "status") != "shipped" || !strings.Contains(b.read("closed"), "pr close 901") {
		t.Fatalf("state %s\n%s%s", jsontext.Compact(st), &b.stdout, &b.stderr)
	}
}

// --train names a train that can be finished: not one that doesn't exist, nor one that is still open.
func TestDepartTrainArgument(t *testing.T) {
	b := newFlow(t)
	b.departs(run.Error, "--train", "20270106-9")
	if !strings.Contains(b.stderr.String(), "no train 20270106-9 for o/app.") {
		t.Errorf("stderr %s", &b.stderr)
	}
	b.departs(run.Error, "--revert", "--train", b.id)
	if !strings.Contains(b.stderr.String(), "train "+b.id+" is still open; finish it with hopper train depart o/app.") {
		t.Errorf("stderr %s", &b.stderr)
	}
	b.write("site/health", "500\n")
	b.departs(run.Error)
	b.departs(3, "--train", b.id)
	if !strings.Contains(b.stdout.String()+b.stderr.String(), "train "+b.id+" of o/app is reverted.") {
		t.Errorf("output %s%s", &b.stdout, &b.stderr)
	}
}

// A deploy that fails because main moved on deploys the newer head that contains the train (#130).
func TestDepartDeploysTheNewerHead(t *testing.T) {
	b := newFlow(t)
	b.write("bin/deploy", `#!/bin/sh
echo "$1" >>"`+b.dir+`/site/deploys"
if [ ! -e "`+b.dir+`/moved" ]; then
  cd "`+b.dir+`/merger" && git fetch -q origin && git checkout -q -B work origin/main &&
    echo more >more.txt && git add more.txt && git commit -q -m more && git push -q origin HEAD:main &&
    git rev-parse HEAD >"`+b.dir+`/moved" && cp "`+b.dir+`/moved" "`+b.dir+`/head"
  exit 1
fi
echo "$1" >"`+b.dir+`/site/version"
`)
	b.departs(run.OK)
	st := b.state(b.id)
	if text(st, "status") != "shipped" || !strings.Contains(b.stdout.String(), "has moved on to "+short(b.read("moved"))+"; deploying that") {
		t.Fatalf("state %s\n%s%s", jsontext.Compact(st), &b.stdout, &b.stderr)
	}
}

// cutAtShipped stops the depart in its first call to mark a car shipped, as a SIGTERM there would.
func (b *departBox) cutAtShipped() {
	board := func(name string) boardCommand {
		return func(ctx context.Context, args []string, env run.Env) int {
			b.mu.Lock()
			b.board = append(b.board, name+" "+strings.Join(args, " "))
			b.mu.Unlock()
			if name == "shipped" && !b.has(b.dir+"/was-cut") {
				b.write("was-cut", "")
				b.write("cut", "")
				<-ctx.Done()
				return 143
			}
			_, _ = io.WriteString(env.Stdout, b.answer[name])
			return b.code[name]
		}
	}
	SetBoard(board("status"), board("front"), board("add"), board("queue"), board("shipped"))
}

// handRevert reverts the train's merge on main by hand, as the owner might.
func (b *departBox) handRevert(merge string) {
	b.t.Helper()
	b.git("merger", "fetch", "-q", "origin")
	b.git("merger", "checkout", "-q", "-B", "work", "origin/main")
	b.git("merger", "revert", "-m", "1", "--no-edit", merge)
	b.git("merger", "push", "-q", "origin", "HEAD:main")
	b.write("head", strings.TrimSpace(b.git("merger", "rev-parse", "HEAD"))+"\n")
}

// A merge-only train stopped after its checks were green is checked again, and finishes; one that was reverted by
// hand meanwhile is reverted.
func TestDepartRechecksAfterACut(t *testing.T) {
	for _, byHand := range []bool{false, true} {
		b := newFlow(t)
		b.onlyMerge("test=SUCCESS")
		b.cutAtShipped()
		if code := b.departsCut(); code == run.OK {
			t.Fatalf("depart = %d\n%s%s", code, &b.stdout, &b.stderr)
		}
		st := b.state(b.id)
		if text(st, "status") != "open" || field(st, "verified") != "true" {
			t.Fatalf("state %s\n%s%s", jsontext.Compact(st), &b.stdout, &b.stderr)
		}
		if !byHand {
			b.departs(run.OK)
			if st := b.state(b.id); text(st, "status") != "shipped" {
				t.Fatalf("state %s\n%s%s", jsontext.Compact(st), &b.stdout, &b.stderr)
			}
			continue
		}
		b.handRevert(text(st, "merge"))
		b.departs(run.Error)
		if st := b.state(b.id); text(st, "status") != "reverted" || text(st, "failure_reason") != "by-hand" {
			t.Fatalf("state %s\n%s%s", jsontext.Compact(st), &b.stdout, &b.stderr)
		}
	}
}

// A depart stopped while the deploy command runs a second time looks at what came of it the next time (#130).
func TestDepartResumesTheDeployCommand(t *testing.T) {
	b := newFlow(t)
	b.write("bin/deploy", `#!/bin/sh
echo "$1" >>"`+b.dir+`/site/deploys"
[ "$1" = "`+b.base+`" ] && exit 0
if [ ! -e "`+b.dir+`/failed" ]; then : >"`+b.dir+`/failed"; exit 1; fi
echo "$1" >"`+b.dir+`/site/version"
: >"`+b.dir+`/cut"
/bin/sleep 1
: >"`+b.dir+`/deploy-ended"
`)
	if code := b.departsCut(); code == run.OK {
		t.Fatalf("depart = %d\n%s%s", code, &b.stdout, &b.stderr)
	}
	st := b.state(b.id)
	if text(st, "status") != "open" || !st.Has("deploy_retry") {
		t.Fatalf("state %s\n%s%s", jsontext.Compact(st), &b.stdout, &b.stderr)
	}
	if r := jsontext.Child(st, "deploy_retry"); r.Get("result") != nil {
		t.Fatalf("deploy_retry %s", jsontext.Compact(r))
	}
	// The deploy command outlives the depart, and holds the train lock until it ends.
	for !b.has(b.dir + "/deploy-ended") {
		time.Sleep(20 * time.Millisecond)
	}
	time.Sleep(200 * time.Millisecond)
	b.departs(run.OK)
	st = b.state(b.id)
	if text(st, "status") != "shipped" || strings.Count(b.read("site/deploys"), text(st, "merge")) != 2 {
		t.Fatalf("state %s\n%s%s", jsontext.Compact(st), &b.stdout, &b.stderr)
	}
}

// The same, when the second try was stopped before production showed the train: with production still on the
// commit from before and nothing running, that try counts as never run, so it runs again (resume_command's 2), fails,
// and the train is reverted.
func TestDepartResumesTheDeployCommandThatDidNothing(t *testing.T) {
	b := newFlow(t)
	b.write("bin/deploy", `#!/bin/sh
echo "$1" >>"`+b.dir+`/site/deploys"
[ "$1" = "`+b.base+`" ] && exit 0
if [ ! -e "`+b.dir+`/failed" ]; then : >"`+b.dir+`/failed"; exit 1; fi
: >"`+b.dir+`/cut"
/bin/sleep 1
: >"`+b.dir+`/deploy-ended"
exit 1
`)
	if code := b.departsCut(); code == run.OK {
		t.Fatalf("depart = %d\n%s%s", code, &b.stdout, &b.stderr)
	}
	for !b.has(b.dir + "/deploy-ended") {
		time.Sleep(20 * time.Millisecond)
	}
	time.Sleep(200 * time.Millisecond)
	b.departs(run.Error)
	st := b.state(b.id)
	if text(st, "status") != "reverted" || strings.Count(b.read("site/deploys"), text(st, "merge")) != 3 ||
		!strings.Contains(b.stdout.String(), "an interrupted depart ran the deploy command a second time; checking what came of it") {
		t.Fatalf("deploys %q, state %s\n%s%s", b.read("site/deploys"), jsontext.Compact(st), &b.stdout, &b.stderr)
	}
}

// A merge-only train whose merge commit is red while main has moved on to a commit with green checks ships: that
// commit contains it.
func TestDepartMergeOnlyNewerCommitGreen(t *testing.T) {
	b := newFlow(t)
	b.onlyMerge("test=FAILURE")
	b.write("after-merge", `cd merger && echo more >more.txt && git add more.txt && git commit -q -m more && git push -q origin HEAD:main &&
  git rev-parse HEAD >../head && git rev-parse HEAD >../newer
`)
	gh := b.read("bin/gh")
	// Its checks are green once it exists.
	b.write("bin/gh", strings.Replace(gh, "case \"$*\" in *'query HopperCommitChecks('*)\n",
		"[ ! -f newer ] || [ -f commit-$(cat newer) ] || cp green commit-$(cat newer)\ncase \"$*\" in *'query HopperCommitChecks('*)\n", 1))
	b.write("green", checksAnswer("test=SUCCESS"))
	b.departs(run.OK)
	st := b.state(b.id)
	newer := strings.TrimSpace(b.read("newer"))
	if text(st, "status") != "shipped" || text(st, "checked") != newer ||
		!strings.Contains(b.stdout.String(), "the checks of "+short(newer)+", a newer commit of main that contains "+short(text(st, "merge"))+", are green") {
		t.Fatalf("state %s\n%s%s", jsontext.Compact(st), &b.stdout, &b.stderr)
	}
}

// CI re-runs that GitHub refuses are noted as refused; the deploy that waits for that CI times out, and the train is
// reverted (#110).
func TestDepartCIRerunRefused(t *testing.T) {
	b := newFlow(t)
	b.onMerge(`, "rerun_failed_ci": true`)
	b.deployRun("in_progress", "", 1)
	b.ciOnMain("COMPLETED", "FAILURE")
	b.remove("on-poll")
	gh := b.read("bin/gh")
	b.write("bin/gh", strings.Replace(gh, `printf 'HTTP/2.0 201 Created\r\n\r\n{}\n'; exit 0 ;;`, `printf 'HTTP/2.0 403 Forbidden\r\n\r\n{}\n'; exit 0 ;;`, 1))
	b.write("on-cancel", `printf '[{"databaseId": 10, "status": "completed", "conclusion": "cancelled", "event": "push"}]' >run-list
`)
	b.departs(run.Error)
	st := b.state(b.id)
	if text(st, "status") != "reverted" || !strings.Contains(field(st, "ci_reruns"), `"refused"`) {
		t.Fatalf("reruns %s, state %s\n%s%s", field(st, "ci_reruns"), jsontext.Compact(st), &b.stdout, &b.stderr)
	}
}

func TestRollbackOf(t *testing.T) {
	for _, c := range []struct{ deploy, want string }{
		{`{"none": true, "rollback": ["r"]}`, `null false`},
		{`{"rollback": ["r", "{sha}"], "command": ["d", "{sha}"]}`, `[["r","{sha}"]] true`},
		{`{"rollback": false, "command": ["d", "{sha}"]}`, `[["d","{sha}"]] true`},
		{`{"command": ["d"]}`, `null false`},
		{`{"command": {}}`, `null false`},
		{`{"command": {"a": 1}}`, `[] true`},
		{`{"command": "d {sha}"}`, `[] true`},
		{`{"command": ["d", 1, "{sha}"]}`, `[] true`},
	} {
		s := jsontext.ParseObject([]byte(`{"deploy": ` + c.deploy + `}`))
		command, ok := rollbackOf(s)
		got, _ := json.Marshal(command)
		if string(got)+" "+map[bool]string{true: "true", false: "false"}[ok] != c.want {
			t.Errorf("%s: %s %v, want %s", c.deploy, got, ok, c.want)
		}
	}
}

// Without deploy.rollback, the deploy command rolls back when it takes {sha}.
func TestDepartRollsBackWithTheDeployCommand(t *testing.T) {
	b := newFlow(t)
	b.settings(func(s *jsontext.Object) { jsontext.Child(s, "deploy").Delete("rollback") })
	b.write("site/health", "500\n")
	b.departs(run.Error)
	st := b.state(b.id)
	if text(st, "status") != "reverted" || b.has("site/rollbacks") || !strings.HasSuffix(b.read("site/deploys"), b.base+"\n") {
		t.Fatalf("state %s\n%s%s", jsontext.Compact(st), &b.stdout, &b.stderr)
	}
}

// A deploy that never shows on production while main moves on deploys the newer head.
func TestDepartNeverLiveDeploysTheNewerHead(t *testing.T) {
	b := newFlow(t)
	b.write("bin/deploy", `#!/bin/sh
echo "$1" >>"`+b.dir+`/site/deploys"
if [ ! -e "`+b.dir+`/moved" ]; then
  cd "`+b.dir+`/merger" && git fetch -q origin && git checkout -q -B work origin/main &&
    echo more >more.txt && git add more.txt && git commit -q -m more && git push -q origin HEAD:main &&
    git rev-parse HEAD >"`+b.dir+`/moved" && cp "`+b.dir+`/moved" "`+b.dir+`/head"
  exit 0
fi
echo "$1" >"`+b.dir+`/site/version"
`)
	b.departs(run.OK)
	st := b.state(b.id)
	if text(st, "status") != "shipped" || !strings.Contains(b.stdout.String(), " never went live, but main has moved on to "+short(b.read("moved"))+"; deploying that") {
		t.Fatalf("state %s\n%s%s", jsontext.Compact(st), &b.stdout, &b.stderr)
	}
}

// The re-run of a failed deploy run that never starts, or never ends, isn't waited for past its time (#130).
func TestDepartDeployRerunThatDoesNothing(t *testing.T) {
	for _, c := range []struct{ run10, result string }{
		{`{"id": 10, "status": "completed", "conclusion": "failure", "run_attempt": 1, "path": ".github/workflows/deploy.yml", "html_url": "u"}`, "not-started"},
		{`{"id": 10, "status": "in_progress", "conclusion": null, "run_attempt": 2, "path": ".github/workflows/deploy.yml", "html_url": "u"}`, "failure"},
	} {
		b := newFlow(t)
		b.onMerge("")
		b.deployRun("completed", "failure", 1)
		b.remove("on-poll")
		b.write("run-view", `{"jobs": [{"name": "pages", "conclusion": "failure"}]}`)
		b.write("on-rerun", "printf '%s' '"+c.run10+"' >run-10\n")
		b.departs(run.Error)
		st := b.state(b.id)
		if text(st, "status") != "reverted" || text(jsontext.Child(st, "deploy_retry"), "result") != c.result {
			t.Errorf("deploy_retry %s, state %s\n%s%s", field(st, "deploy_retry"), jsontext.Compact(st), &b.stdout, &b.stderr)
		}
	}
}

// A rollback command that fails while production goes back all the same counts as a rollback.
func TestDepartRollbackCommandFails(t *testing.T) {
	b := newFlow(t)
	b.write("site/health", "500\n")
	b.write("bin/rollback", "#!/bin/sh\necho \"$1\" >\""+b.dir+"/site/version\"\nexit 1\n")
	b.departs(run.Error)
	if st := b.state(b.id); text(st, "status") != "reverted" || field(st, "rolled_back") != "true" {
		t.Fatalf("state %s\n%s%s", jsontext.Compact(st), &b.stdout, &b.stderr)
	}
}

// A merge-only train that someone reverts by hand right after its merge is reverted: no revert PR.
func TestDepartMergeOnlyRevertedByHand(t *testing.T) {
	b := newFlow(t)
	b.onlyMerge("test=FAILURE")
	b.write("after-merge", `cd merger && git revert -m 1 --no-edit HEAD >/dev/null && git push -q origin HEAD:main && git rev-parse HEAD >../head`)
	b.departs(run.Error)
	st := b.state(b.id)
	if text(st, "status") != "reverted" || text(st, "failure_reason") != "checks" || b.has("created-revert") || text(st, "revert_merge") == "" {
		t.Fatalf("state %s\n%s%s", jsontext.Compact(st), &b.stdout, &b.stderr)
	}
}

// A depart stopped right after GitHub merged the revert PR finds that merge the next time.
func TestDepartRevertMergedBeforeACut(t *testing.T) {
	for _, only := range []bool{false, true} {
		b := newFlow(t)
		if only {
			b.onlyMerge("test=FAILURE")
		} else {
			b.write("site/health", "500\n")
		}
		gh := b.read("bin/gh")
		b.write("bin/gh", strings.Replace(gh, "sh merge.sh revert/"+b.id+" revertstate >&2 || exit 1; exit 0 ;;",
			"sh merge.sh revert/"+b.id+" revertstate >&2 || exit 1; [ -e was-cut ] || { : >was-cut; : >cut; /bin/sleep 2; }; exit 0 ;;", 1))
		if code := b.departsCut(); code == run.OK {
			t.Fatalf("depart = %d\n%s%s", code, &b.stdout, &b.stderr)
		}
		st := b.state(b.id)
		if text(st, "status") != "open" || st.Has("revert_merge") || !b.has("revertstate") {
			t.Fatalf("state %s\n%s%s", jsontext.Compact(st), &b.stdout, &b.stderr)
		}
		b.departs(run.Error)
		st = b.state(b.id)
		if text(st, "status") != "reverted" || text(st, "revert_merge") == "" || strings.Count(b.read("merged-revert"), "\n") != 1 {
			t.Fatalf("state %s\n%s%s", jsontext.Compact(st), &b.stdout, &b.stderr)
		}
	}
}

// otherTrain writes the state of another train of the repo: the box's train's state, changed.
func (b *departBox) otherTrain(id string, change func(*jsontext.Object)) {
	b.t.Helper()
	st := b.state(b.id)
	st.Set("id", id)
	change(st)
	b.write(app+"/runs/"+id+"/state.json", jsontext.Indent(st))
}

// A car that an earlier train still owes and that ships in this one isn't owed any more.
func TestDepartShipsACarOwedByAnEarlierTrain(t *testing.T) {
	b := newFlow(t)
	b.otherTrain("20270105-1", func(st *jsontext.Object) {
		st.Set("status", "reverted")
		st.Set("merged_at", "2027-01-05T10:00:00Z")
		car := jsontext.ParseObject([]byte(`{"pr": "o/app#290", "number": 290, "item": "o/app#302", "kind": "issue"}`))
		st.Set("cars", []any{car})
		st.Set("unreturned", []any{jsontext.ParseObject([]byte(`{"number": 290, "told": "", "reopened": false}`))})
		st.Set("cars_returned", false)
	})
	b.answer["status"] = "false\n"
	b.departs(run.OK)
	if st := b.state("20270105-1"); field(st, "unreturned") != "[]" || field(st, "cars_returned") != "true" {
		t.Fatalf("earlier train %s\n%s%s", jsontext.Compact(st), &b.stdout, &b.stderr)
	}
	if st := b.state(b.id); text(st, "status") != "shipped" {
		t.Fatalf("state %s\n%s%s", jsontext.Compact(st), &b.stdout, &b.stderr)
	}
}

// Only the last train that left can be finished, and not while another is open.
func TestDepartRecoversOnlyTheLastTrain(t *testing.T) {
	b := newFlow(t)
	b.revertFails()
	b.otherTrain("20270106-2", func(st *jsontext.Object) { st.Set("status", "open"); st.Delete("merged_at") })
	b.departs(run.Error, "--revert", "--train", b.id)
	if !strings.Contains(b.stderr.String(), "train 20270106-2 of o/app is open; depart or abandon it first.") {
		t.Errorf("stderr %s", &b.stderr)
	}
	b.otherTrain("20270106-2", func(st *jsontext.Object) { st.Set("status", "shipped") })
	b.departs(run.Error, "--revert", "--train", b.id)
	if !strings.Contains(b.stderr.String(), "a later train of o/app has left since train "+b.id+"; it can't be finished any more.") {
		t.Errorf("stderr %s", &b.stderr)
	}
}

// A depart stopped after it asked GitHub to re-run CI notes what came of that re-run the next time (#110).
func TestDepartSettlesACIRerunAfterACut(t *testing.T) {
	b := newFlow(t)
	b.onMerge(`, "rerun_failed_ci": true`)
	b.deployRun("in_progress", "", 1)
	b.ciOnMain("COMPLETED", "FAILURE")
	b.remove("on-poll")
	b.write("on-ci-rerun", `printf '{"id": 11, "status": "in_progress", "conclusion": null, "run_attempt": 2, "path": ".github/workflows/ci.yml", "html_url": "u"}' >run-11
: >cut
`)
	if code := b.departsCut(); code == run.OK {
		t.Fatalf("depart = %d\n%s%s", code, &b.stdout, &b.stderr)
	}
	time.Sleep(100 * time.Millisecond)
	b.remove("on-ci-rerun")
	b.write("run-11", `{"id": 11, "status": "completed", "conclusion": "success", "run_attempt": 2, "path": ".github/workflows/ci.yml", "html_url": "u"}`)
	// The deploy still runs at the first look, and is done at the next.
	b.write("on-poll", `if [ -e polled ]; then
  printf '[{"databaseId": 10, "status": "completed", "conclusion": "success", "event": "push"}]' >run-list; cat head >site/version
fi
: >polled
`)
	b.departs(run.OK)
	st := b.state(b.id)
	if text(st, "status") != "shipped" || !strings.Contains(field(st, "ci_reruns"), `"result":"success"`) {
		t.Fatalf("reruns %s, state %s\n%s%s", field(st, "ci_reruns"), jsontext.Compact(st), &b.stdout, &b.stderr)
	}
}

// Recovering refuses, and changes nothing, while GitHub or git doesn't answer, or a workflow run still goes.
func TestDepartRecoverWithoutAnswers(t *testing.T) {
	b := newFlow(t)
	b.revertFails()
	b.write("site/version", b.base+"\n")
	b.write("pr-list-fails", "")
	b.departs(run.Error, "--revert", "--train", b.id)
	if !strings.Contains(b.stderr.String(), "can't tell whether train "+b.id+" has a revert PR; try again when GitHub answers.") {
		t.Errorf("pr list: %s", &b.stderr)
	}
	b.remove("pr-list-fails")
	b.remove(app + "/stop") // the owner ran hopper train start

	b.write("runs-since", `{"total": 1, "runs": [{"id": 5, "status": "in_progress", "event": "push", "name": "deploy", "path": ".github/workflows/deploy.yml"}]}`)
	b.departs(run.Error, "--redeploy", "--train", b.id)
	if !strings.Contains(b.stderr.String(), "hasn't finished (") || !strings.Contains(b.stderr.String(), "nothing was changed. Try again when it has.") {
		t.Errorf("runs: %s", &b.stderr)
	}
	b.write("runs-since", "not json")
	b.departs(run.Error, "--redeploy", "--train", b.id)
	if !strings.Contains(b.stderr.String(), "can't read o/app's workflow runs, so a deploy may still be going; nothing was changed. Try again.") {
		t.Errorf("runs unread: %s", &b.stderr)
	}
	b.remove("runs-since")

	if err := os.Rename(b.dir+"/origin.git", b.dir+"/origin.away"); err != nil {
		t.Fatal(err)
	}
	b.departs(run.Error, "--redeploy", "--train", b.id)
	if !strings.Contains(b.stderr.String(), "couldn't fetch o/app; check your network and try again.") {
		t.Errorf("fetch: %s", &b.stderr)
	}
	if err := os.Rename(b.dir+"/origin.away", b.dir+"/origin.git"); err != nil {
		t.Fatal(err)
	}

	st := b.state(b.id)
	st.Set("revert_pr", json.Number("901"))
	b.write(app+"/runs/"+b.id+"/state.json", jsontext.Indent(st))
	b.write("revert-pr", `{"number": 901, "state": "OPEN", "url": "https://github.com/O/App/pull/901", "headRefOid": "x"}`)
	b.write("pullstate-fails", "")
	b.departs(run.Error, "--revert", "--train", b.id)
	if !strings.Contains(b.stderr.String(), "can't read the revert PR #901; try again when GitHub answers.") {
		t.Errorf("pull state: %s", &b.stderr)
	}
	if st := b.state(b.id); text(st, "status") != "revert-failed" && text(st, "status") != "reverted" {
		t.Errorf("state %s", jsontext.Compact(st))
	}
}

// A deploy command that starts a workflow is judged by that workflow's run: one that fails is run once more (#130).
func TestDepartDeployCommandStartsAWorkflow(t *testing.T) {
	b := newFlow(t)
	b.settings(func(s *jsontext.Object) {
		jsontext.Child(s, "deploy").Set("command", []any{"gh", "workflow", "run", "deploy.yml"})
		jsontext.Child(s, "deploy").Delete("rollback")
	})
	gh := b.read("bin/gh")
	b.write("bin/gh", strings.Replace(gh, "case \"$*\" in\n", "case \"$*\" in\n"+`  'workflow run'*) cd "`+b.dir+`" && echo "$*" >>dispatched
    if [ "$(wc -l <dispatched)" -eq 1 ]; then
      printf '{"total": 1, "runs": [{"id": 20, "status": "completed", "conclusion": "failure", "event": "workflow_dispatch", "created_at": "2027-01-07T00:00:00Z", "name": "deploy", "path": ".github/workflows/deploy.yml"}]}' >runs-since
      exit 1
    fi
    printf '{"total": 2, "runs": [{"id": 21, "status": "completed", "conclusion": "success", "event": "workflow_dispatch", "created_at": "2027-01-07T00:00:01Z", "name": "deploy", "path": ".github/workflows/deploy.yml"}]}' >runs-since
    cat head >site/version
    exit 0 ;;
`, 1))
	b.departs(run.OK)
	st := b.state(b.id)
	if text(st, "status") != "shipped" || strings.Count(b.read("dispatched"), "\n") != 2 {
		t.Fatalf("dispatched %q, state %s\n%s%s", b.read("dispatched"), jsontext.Compact(st), &b.stdout, &b.stderr)
	}
}

// No CI is re-run when a finished CI run can start the deploy (workflow_run), nor when another depart's claim on
// that re-run is there without a note of it (#110).
func TestDepartCIRerunNotAsked(t *testing.T) {
	for _, why := range []string{"workflow_run", "claim"} {
		b := newFlow(t)
		b.onMerge(`, "rerun_failed_ci": true`)
		b.settings(func(s *jsontext.Object) { jsontext.Child(s, "deploy").Set("timeout_minutes", json.Number("3")) })
		b.deployRun("in_progress", "", 1)
		b.ciOnMain("COMPLETED", "FAILURE")
		b.write("on-cancel", `printf '[{"databaseId": 10, "status": "completed", "conclusion": "cancelled", "event": "push"}]' >run-list
`)
		if why == "workflow_run" {
			b.write("workflow-file", "on:\n  workflow_run:\n    workflows: [ci]\n")
			b.remove("on-poll")
		} else {
			b.write("on-poll", ": >"+b.dir+"/"+app+"/runs/"+b.id+"/rerun.$(cat head).ci.yml\n")
		}
		b.departs(run.Error)
		st := b.state(b.id)
		log := b.read(app + "/runs/" + b.id + "/train.log")
		want := map[string]string{"workflow_run": "mentions workflow_run, so no CI is re-run", "claim": "so it isn't known whether it asked"}[why]
		if text(st, "status") != "reverted" || b.has("ci-reruns") || !strings.Contains(log, want) {
			t.Errorf("%s: state %s\n%s%s\n%s", why, jsontext.Compact(st), &b.stdout, &b.stderr, log)
		}
	}
}

// A cancel that GitHub refuses at first is asked for again, until the run is over (#233).
func TestDepartCancelsAgain(t *testing.T) {
	b := newFlow(t)
	b.onMerge(`, "rerun_failed_ci": true`)
	b.settings(func(s *jsontext.Object) { jsontext.Child(s, "deploy").Set("timeout_minutes", json.Number("3")) })
	b.deployRun("in_progress", "", 1)
	b.ciOnMain("COMPLETED", "FAILURE")
	b.remove("on-poll")
	b.write("on-ci-rerun", "")
	gh := b.read("bin/gh")
	b.write("bin/gh", strings.Replace(gh, "  'run cancel'*) echo \"$*\" >>cancels;", "  'run cancel'*) echo \"$*\" >>cancels; [ \"$(wc -l <cancels)\" -gt 1 ] || exit 1;", 1))
	b.write("on-cancel", `printf '[{"databaseId": 10, "status": "completed", "conclusion": "cancelled", "event": "push"}]' >run-list
`)
	b.departs(run.Error)
	st := b.state(b.id)
	if text(st, "status") != "reverted" || strings.Count(b.read("cancels"), "\n") < 2 {
		t.Fatalf("cancels %q, state %s\n%s%s", b.read("cancels"), jsontext.Compact(st), &b.stdout, &b.stderr)
	}
}

// A redeploy whose deploy command starts a workflow that hopper can't match needs production off the train first:
// only a change of it would prove the new deploy.
func TestDepartRefusesARedeployItCantProve(t *testing.T) {
	b := newFlow(t)
	b.revertFails()
	b.remove(app + "/stop")
	b.settings(func(s *jsontext.Object) {
		jsontext.Child(s, "deploy").Set("command", []any{"gh", "workflow", "run", "deploy.yml", "-R", "o/other"})
	})
	b.departs(run.Error, "--redeploy", "--train", b.id)
	if !strings.Contains(b.stderr.String(), "production already shows it, and hopper can't match the runs of its deploy command") {
		t.Errorf("stderr %s", &b.stderr)
	}
	b.write("site/down", "")
	b.remove(app + "/stop") // the refusal stopped departures
	b.departs(run.Error, "--redeploy", "--train", b.id)
	if !strings.Contains(b.stderr.String(), "hopper can't tell what production is on from https://x.example/version, and can't match the runs of its deploy command") {
		t.Errorf("stderr %s", &b.stderr)
	}
	if st := b.state(b.id); text(st, "status") != "revert-failed" {
		t.Errorf("state %s", jsontext.Compact(st))
	}
}

// A car that someone reverted by hand on main goes back, and the rest of a merge-only train ships: a revert of its
// commit, or one that names its PR as GitHub's Revert button does.
func TestDepartMergeOnlyCarRevertedByHand(t *testing.T) {
	for _, message := range []string{"", "Revert car\n\nReverts o/app#301"} {
		carRevertedByHand(t, message)
	}
}

func carRevertedByHand(t *testing.T, message string) {
	b := newFlow(t)
	b.onlyMerge("test=SUCCESS")
	car := objects(b.state(b.id).Get("cars"))[0]
	amend := ""
	if message != "" {
		amend = ` && git commit -q --amend -m "$(printf '` + message + `')"`
	}
	b.write("after-merge", `cd merger && git revert --no-edit `+text(car, "head")+` >/dev/null`+amend+` && git push -q origin HEAD:main && git rev-parse HEAD >../head`)
	b.departs(run.OK)
	st := b.state(b.id)
	if text(st, "status") != "shipped" || !strings.Contains(field(st, "reverted_cars"), `"number":301`) ||
		!strings.Contains(strings.Join(b.board, "\n"), "was merged, and this car was reverted by hand in ") {
		t.Fatalf("board %q, state %s\n%s%s", b.board, jsontext.Compact(st), &b.stdout, &b.stderr)
	}
	if !strings.Contains(b.stdout.String(), "Reverted by hand, so not shipped: o/app#301") {
		t.Errorf("stdout %s", &b.stdout)
	}
}

// A merge-only train that the owner reverted on main by hand, while its revert PR waited, is reverted: that PR is
// closed.
func TestDepartMergeOnlyRevertedByHandClosesTheRevertPR(t *testing.T) {
	b := newFlow(t)
	b.onlyMerge("test=FAILURE")
	b.refuseRevertMerge()
	gh := b.read("bin/gh")
	b.write("bin/gh", strings.Replace(gh, "case \"$*\" in\n", "case \"$*\" in\n  'pr close'*) echo \"$*\" >>closed; exit 0 ;;\n", 1))
	b.departs(run.Error)
	st := b.state(b.id)
	if text(st, "status") != "revert-failed" || text(st, "revert_pr") != "901" {
		t.Fatalf("state %s\n%s%s", jsontext.Compact(st), &b.stdout, &b.stderr)
	}
	b.handRevert(text(st, "merge"))
	b.departs(run.OK)
	st = b.state(b.id)
	if text(st, "status") != "reverted" || st.Has("revert_pr") || !strings.Contains(b.read("closed"), "pr close 901") {
		t.Fatalf("state %s\n%s%s", jsontext.Compact(st), &b.stdout, &b.stderr)
	}
}

// A redeploy waits for a workflow run that started after the check of recovering, and gives up after its time.
func TestDepartRedeployWaitsForRuns(t *testing.T) {
	for _, ends := range []bool{true, false} {
		b := newFlow(t)
		b.revertFails()
		b.remove(app + "/stop")
		b.write("site/health", "200\n")
		b.write("runs-asked", "0\n") // the redeploy's own looks
		end := "100000"
		if ends {
			end = "6"
		}
		b.write("runs-later.sh", `if [ "$1" -lt `+end+` ]; then
  printf '{"total": 1, "runs": [{"id": 30, "status": "in_progress", "event": "push", "name": "other", "path": ".github/workflows/other.yml"}]}'
else
  printf '{"total": 1, "runs": [{"id": 30, "status": "completed", "conclusion": "success", "event": "push", "name": "other", "path": ".github/workflows/other.yml"}]}'
fi
`)
		if ends {
			b.departs(run.OK, "--redeploy", "--train", b.id)
			if st := b.state(b.id); text(st, "status") != "shipped" {
				t.Fatalf("state %s\n%s%s", jsontext.Compact(st), &b.stdout, &b.stderr)
			}
			continue
		}
		b.departs(run.Error, "--redeploy", "--train", b.id)
		if !strings.Contains(b.stderr.String(), "a workflow run of o/app hasn't finished, or its runs can't be read, so train "+b.id+" wasn't deployed again.") {
			t.Errorf("stderr %s", &b.stderr)
		}
	}
}

// Without a rollback, production gets back to a good state by deploying the merged revert.
func TestDepartDeploysTheRevert(t *testing.T) {
	b := newFlow(t)
	b.write("bin/deploy-head", "#!/bin/sh\ngit -C \""+b.dir+"/origin.git\" rev-parse main | tee -a \""+b.dir+"/site/deploys\" >\""+b.dir+"/site/version\"\n")
	b.settings(func(s *jsontext.Object) {
		jsontext.Child(s, "deploy").Set("command", []any{b.dir + "/bin/deploy-head"})
		jsontext.Child(s, "deploy").Delete("rollback")
	})
	b.write("site/health", "500\n")
	b.departs(run.Error)
	st := b.state(b.id)
	if text(st, "status") != "reverted" || strings.TrimSpace(b.read("site/version")) != text(st, "revert_merge") {
		t.Fatalf("version %s, state %s\n%s%s", b.read("site/version"), jsontext.Compact(st), &b.stdout, &b.stderr)
	}
}

// A revert goes on when departures can't be stopped, and says so.
func TestDepartRevertsWhenItCantStop(t *testing.T) {
	b := newFlow(t)
	b.write("site/health", "500\n")
	// The deploy leaves a folder where the stop file goes.
	b.write("bin/deploy", b.read("bin/deploy")+"mkdir -p \""+b.dir+"/"+app+"/stop/x\"\n")
	b.departs(run.Error)
	if st := b.state(b.id); text(st, "status") != "reverted" || !strings.Contains(b.stderr.String(), "couldn't stop o/app; run hopper train stop o/app.") {
		t.Fatalf("state %s\n%s%s", jsontext.Compact(st), &b.stdout, &b.stderr)
	}
}

// An issue that the board found reopened goes back with --reopened the next time.
func TestDepartReturnsAReopenedCar(t *testing.T) {
	b := newFlow(t)
	b.write("site/health", "500\n")
	b.answer["status"] = "reopened\n"
	b.departs(run.Error)
	st := b.state(b.id)
	if text(st, "status") != "reverted" || !strings.Contains(field(st, "unreturned"), `"reopened":true`) {
		t.Fatalf("state %s\n%s%s", jsontext.Compact(st), &b.stdout, &b.stderr)
	}
	b.answer["status"] = "true\n"
	b.board = nil
	b.departs(run.OK)
	if !strings.Contains(strings.Join(b.board, "\n"), "status --keep-taken --reopened o/app#302 todo") {
		t.Errorf("board %q", b.board)
	}
}

// The verify pages are looked at too, after the health URL.
func TestDepartVerifiesPages(t *testing.T) {
	b := newFlow(t)
	b.settings(func(s *jsontext.Object) {
		jsontext.Child(jsontext.Child(s, "deploy"), "verify").Set("pages", []any{"https://x.example/", "https://x.example/about"})
	})
	b.departs(run.OK)
	if st := b.state(b.id); text(st, "status") != "shipped" {
		t.Fatalf("state %s\n%s%s", jsontext.Compact(st), &b.stdout, &b.stderr)
	}
}

// A car the board won't mark shipped is said, and the train still ships. A health URL that doesn't answer is
// asked again for the grace time, then fails the train.
func TestDepartBoardAndSiteDontAnswer(t *testing.T) {
	b := newFlow(t)
	b.code["shipped"] = 1
	b.departs(run.OK)
	if !strings.Contains(b.stderr.String(), "couldn't mark o/app#302 shipped; run hopper shipped o/app#302 --commit ") {
		t.Errorf("stderr %s", &b.stderr)
	}

	b = newFlow(t)
	b.write("site/health", "000\n")
	b.departs(run.Error)
	if st := b.state(b.id); text(st, "status") != "reverted" || !strings.Contains(text(st, "failure"), "health") {
		t.Fatalf("state %s\n%s%s", jsontext.Compact(st), &b.stdout, &b.stderr)
	}
}

// ---- trains that the old shell left after the merge

// cutWhen has depart cut off, once, the first time it runs gh with arguments that contain WHAT: while that gh runs.
func (b *departBox) cutWhen(what string) {
	gh := b.read("bin/gh")
	b.write("cut-when", what)
	b.write("bin/gh", strings.Replace(gh, "case \"$*\" in\n", `if [ ! -e "`+b.dir+`/was-cut" ]; then case "$*" in *"$(cat "`+b.dir+`/cut-when")"*)
  : >"`+b.dir+`/was-cut"; : >"`+b.dir+`/cut"; /bin/sleep 0.3 ;; esac; fi
case "$*" in
`, 1))
}

// cutIn has depart cut off, once, while the command at PATH (under the box) runs.
func (b *departBox) cutIn(path string) {
	b.write(path+"-real", b.read(path))
	b.write(path, `#!/bin/sh
if [ ! -e "`+b.dir+`/was-cut" ]; then : >"`+b.dir+`/was-cut"; : >"`+b.dir+`/cut"; /bin/sleep 0.3; fi
exec sh "`+b.dir+`/`+path+`-real" "$@"
`)
}

// worldKeys are what a train has from its assembly and the steps before the merge, which this box's own world
// gives, and not the shell's.
var worldKeys = map[string]bool{"id": true, "repo": true, "created": true, "default_branch": true, "base": true,
	"release": true, "worktree": true, "review_id": true, "plan": true, "cars": true, "bumped": true, "left_out": true,
	"settings": true, "checks_reused": true, "stops": true, "findings": true, "push_check": true}

// likeTheShell makes the box's train what the old shell would have left at the same point: its state after the merge
// is replaced with testdata/shellstate/after-merge/NAME.json, as the shell (c960757) wrote it when a kill left it
// there. A value "{{GO}}" (a commit, a time, a run of this box's world) is taken from the box's own state at the
// same place; that the box has none there is a failure, since then Go doesn't write what the shell wrote.
func (b *departBox) likeTheShell(name string) {
	b.t.Helper()
	text0, err := os.ReadFile(shellStates + "/after-merge/" + name + ".json")
	if err != nil {
		b.t.Fatal(err)
	}
	shell, own := jsontext.ParseObject(text0), b.state(b.id)
	for _, key := range []string{"status", "phase", "reverting", "rolled_back", "revert_pr"} {
		if field(own, key) != field(shell, key) {
			b.t.Fatalf("Go stopped elsewhere: its %s is %s, the shell's %s\n%s", key, field(own, key), field(shell, key), jsontext.Compact(own))
		}
	}
	st := jsontext.ParseObject([]byte("{}"))
	for _, key := range own.Keys() {
		if worldKeys[key] {
			st.Set(key, own.Get(key))
		}
	}
	for _, key := range shell.Keys() {
		st.Set(key, b.fromGo(key, shell.Get(key), own.Get(key), own.Has(key)))
	}
	b.write(app+"/runs/"+b.id+"/state.json", jsontext.Indent(st))
}

func (b *departBox) fromGo(path string, shell, own any, has bool) any {
	b.t.Helper()
	switch v := shell.(type) {
	case string:
		if v != "{{GO}}" {
			return v
		}
		if !has {
			b.t.Fatalf("the shell wrote %s, and Go's state has none", path)
		}
		return own
	case *jsontext.Object:
		mine, _ := own.(*jsontext.Object)
		out := jsontext.ParseObject([]byte("{}"))
		for _, key := range v.Keys() {
			var got any
			if mine != nil {
				got = mine.Get(key)
			}
			out.Set(key, b.fromGo(path+"."+key, v.Get(key), got, mine != nil && mine.Has(key)))
		}
		return out
	case []any:
		mine, _ := own.([]any)
		out := make([]any, len(v))
		for i, x := range v {
			var got any
			if i < len(mine) {
				got = mine[i]
			}
			out[i] = b.fromGo(path+"["+itoa(i)+"]", x, got, i < len(mine))
		}
		return out
	}
	return shell
}

// A train that the old shell was killed in after the merge is finished by Go as the shell would have finished it: at
// each point of the kill trial, and from a train the shell left revert-failed (#346). Each starts in a world of the
// box's own, cut at the same point by Go, whose state is then made the shell's.
func TestDepartResumesAShellStateAfterMerge(t *testing.T) {
	deployed := func(b *departBox, want string, deploys int) {
		b.t.Helper()
		st := b.state(b.id)
		if text(st, "status") != want || strings.Count(b.read("site/deploys"), text(st, "merge")) != deploys {
			b.t.Fatalf("state %s, deploys %q\n%s%s", jsontext.Compact(st), b.read("site/deploys"), &b.stdout, &b.stderr)
		}
	}
	reverted := func(b *departBox) {
		b.t.Helper()
		st := b.state(b.id)
		if text(st, "status") != "reverted" || strings.Count(b.read("merged-revert"), "\n") != 1 || strings.Count(b.read("created-revert"), "\n") > 1 {
			b.t.Fatalf("state %s, revert merged %q, created %q\n%s%s", jsontext.Compact(st), b.read("merged-revert"),
				b.read("created-revert"), &b.stdout, &b.stderr)
		}
	}
	for _, c := range []struct {
		name   string
		cut    func(b *departBox)
		resume func(b *departBox)
	}{
		{"deploy", func(b *departBox) { b.cutIn("bin/deploy") }, func(b *departBox) {
			b.departs(run.OK)
			deployed(b, "shipped", 1)
		}},
		{"verify", func(b *departBox) { b.cutIn("bin/curl") }, func(b *departBox) {
			b.departs(run.OK)
			deployed(b, "shipped", 1)
		}},
		{"rollback", func(b *departBox) {
			b.write("site/health", "500\n")
			b.cutIn("bin/rollback")
		}, func(b *departBox) {
			b.departs(run.Error)
			reverted(b)
		}},
		{"revert-ci", func(b *departBox) {
			b.write("site/health", "500\n")
			b.cutWhen("number=901")
		}, func(b *departBox) {
			b.departs(run.Error)
			reverted(b)
		}},
		{"checks", func(b *departBox) {
			b.onlyMerge("test=SUCCESS")
			b.cutWhen("HopperCommitChecks")
		}, func(b *departBox) {
			b.departs(run.OK)
			if st := b.state(b.id); text(st, "status") != "shipped" || text(st, "checked") != text(st, "merge") {
				t.Fatalf("state %s\n%s%s", jsontext.Compact(st), &b.stdout, &b.stderr)
			}
		}},
		{"deploy-rerun", func(b *departBox) {
			b.onMerge("")
			b.deployRun("completed", "failure", 1)
			b.remove("on-poll")
			b.write("run-view", `{"jobs": [{"name": "build", "conclusion": "success"}, {"name": "pages", "conclusion": "failure"}]}`)
			b.write("on-rerun", `printf '{"id": 10, "status": "in_progress", "conclusion": null, "run_attempt": 2, "path": ".github/workflows/deploy.yml", "html_url": "u"}' >run-10
: >cut
sleep 2
`)
		}, func(b *departBox) {
			b.remove("on-rerun")
			b.write("run-10", `{"id": 10, "status": "completed", "conclusion": "success", "run_attempt": 2, "path": ".github/workflows/deploy.yml", "html_url": "u"}`)
			b.write("run-list", `[{"databaseId": 10, "status": "completed", "conclusion": "success", "event": "push"}]`)
			b.write("site/version", b.read("head"))
			b.departs(run.OK)
			if st := b.state(b.id); text(st, "status") != "shipped" || text(jsontext.Child(st, "deploy_retry"), "result") != "success" {
				t.Fatalf("state %s\n%s%s", jsontext.Compact(st), &b.stdout, &b.stderr)
			}
		}},
		{"ci-rerun", func(b *departBox) {
			b.onMerge(`, "rerun_failed_ci": true`)
			b.deployRun("in_progress", "", 1)
			b.ciOnMain("COMPLETED", "FAILURE")
			b.remove("on-poll")
			b.write("on-ci-rerun", `printf '{"id": 11, "status": "in_progress", "conclusion": null, "run_attempt": 2, "path": ".github/workflows/ci.yml", "html_url": "u"}' >run-11
: >cut
`)
		}, func(b *departBox) {
			time.Sleep(100 * time.Millisecond)
			b.remove("on-ci-rerun")
			b.write("run-11", `{"id": 11, "status": "completed", "conclusion": "success", "run_attempt": 2, "path": ".github/workflows/ci.yml", "html_url": "u"}`)
			b.write("on-poll", `if [ -e polled ]; then
  printf '[{"databaseId": 10, "status": "completed", "conclusion": "success", "event": "push"}]' >run-list; cat head >site/version
fi
: >polled
`)
			b.departs(run.OK)
			if st := b.state(b.id); text(st, "status") != "shipped" || !strings.Contains(field(st, "ci_reruns"), `"result":"success"`) {
				t.Fatalf("state %s\n%s%s", jsontext.Compact(st), &b.stdout, &b.stderr)
			}
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			b := newFlow(t)
			c.cut(b)
			if code := b.departsCut(); code == run.OK {
				t.Fatalf("depart = %d\n%s%s", code, &b.stdout, &b.stderr)
			}
			time.Sleep(500 * time.Millisecond) // what the cut-off depart started has ended
			b.likeTheShell(c.name)
			before := b.events()
			c.resume(b)
			if added := strings.TrimPrefix(b.events(), before); strings.Contains(added, `"kind":"merging"`) {
				t.Errorf("merging again: %s", added)
			}
		})
	}
	// Left revert-failed by the shell: a plain look stays so, and once production is back it is reverted.
	b := newFlow(t)
	b.revertFails()
	b.likeTheShell("revert-failed")
	b.departs(run.Error)
	if st := b.state(b.id); text(st, "status") != "revert-failed" {
		t.Fatalf("state %s\n%s%s", jsontext.Compact(st), &b.stdout, &b.stderr)
	}
	b.write("site/version", b.base+"\n")
	b.departs(run.OK)
	if st := b.state(b.id); text(st, "status") != "reverted" || !strings.Contains(b.stdout.String(), "production is back on "+short(b.base)) {
		t.Fatalf("state %s\n%s%s", jsontext.Compact(st), &b.stdout, &b.stderr)
	}
}

// saysWhatItIs has the box's gh say each call on its stderr ("gh-said: pr merge"), and note it in gh-calls.
func (b *departBox) saysWhatItIs() {
	first, rest, _ := strings.Cut(b.read("bin/gh"), "\n")
	b.write("bin/gh", first+"\n"+`echo "gh-said: $1 $2" >&2; echo "$1 $2" >>"`+b.dir+`/gh-calls"`+"\n"+rest)
}

// gh's own words go where cmd_depart.sh sent them, one of each kind (plan §2, agy's diff audit 1 of review
// hopper-hopper-346): to train.log (2>>"$DLOG", >>"$DLOG" 2>&1), nowhere (2>/dev/null), or the user's stderr.
func TestDepartGHStderrGoesWhereTheShellSentIt(t *testing.T) {
	// The on-merge workflow's run lists: 2>/dev/null in watch_workflow.
	b := newFlow(t)
	b.onMerge("")
	b.deployRun("completed", "success", 1)
	b.saysWhatItIs()
	b.write("site/version", b.read("head"))
	b.departs(run.OK)
	log := b.read(app + "/runs/" + b.id + "/train.log")
	if !strings.Contains(b.read("gh-calls"), "run list\n") || strings.Contains(log+b.stderr.String(), "gh-said: run list") {
		t.Errorf("run list: calls %q\nlog %s\nstderr %s", b.read("gh-calls"), log, &b.stderr)
	}
	if !strings.Contains(log, "gh-said: pr merge\n") { // >>"$DLOG" 2>&1
		t.Errorf("log %s", log)
	}
	// The revert: find_revert_pr's pr list (2>>"$DLOG") and pr create (>>"$DLOG" 2>&1) to train.log; the revert PR's
	// state in depart_recover (gh_pull_state, left alone) to the user.
	b = newFlow(t)
	b.revertFails()
	b.saysWhatItIs()
	b.stderr.Reset()
	b.departs(run.Error, "--revert", "--train", b.id)
	log = b.read(app + "/runs/" + b.id + "/train.log")
	for _, want := range []string{"gh-said: pr list\n", "gh-said: pr create\n", "gh-said: pr merge\n"} {
		if !strings.Contains(log, want) || strings.Contains(b.stderr.String(), want) {
			t.Errorf("%q: log %s\nstderr %s", want, log, &b.stderr)
		}
	}
	if !strings.Contains(b.stderr.String(), "gh-said: api graphql\n") {
		t.Errorf("stderr %s", &b.stderr)
	}
}
