package train

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/holtonma/hopper/cli/internal/gh"
	"github.com/holtonma/hopper/cli/internal/refs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/holtonma/hopper/cli/internal/jsontext"
	"github.com/holtonma/hopper/cli/internal/run"
	"github.com/holtonma/hopper/cli/internal/trainstate"
)

// routes is a gh that answers each question from a file of its own, and fails when there is a NAME.err.
const routes = `#!/bin/sh
case "$*" in
  *'query HopperCars('*) answer=cars ;;
  *'query HopperProject('*) answer=board ;;
  *'query HopperBranchHead('*) answer=head ;;
  *'query HopperBranchChecks('*) answer=history ;;
  *'query HopperCommitChecks('*) answer=commit ;;
  *'query HopperDefaultBranch('*) answer=branch ;;
  *contents/.hopper/*) answer=settings ;;
  *'/files?per_page'*) answer=renames ;;
  *rules/branches/*) answer=rules ;;
  *branches/*) answer=classic ;;
  pr*diff*) answer=diff ;;
  repo*) answer=repo ;;
  *) echo "no route for $*" >&2; exit 9 ;;
esac
[ ! -e $answer.err ] || { cat $answer.err >&2; exit 1; }
cat $answer
`

const gateSettings = `{"version": 1, "lanes": {"count": 1, "reviewers": ["codex"]},
  "trains": {"cars_per_train": 3, "every_hours": 2, "per_day": 2},
  "windows": {"timezone": "UTC", "open": [{"days": ["wed", "thu"], "from": "09:00", "to": "11:00"}]},
  "tests": [["true"]], "ci": {"required": ["test"]},
  "deploy": {"command": ["bin/deploy"], "verify": {"version_url": "https://x.example/v", "health_url": "https://x.example/h"}},
  "exclusions": {"paths": ["app/auth/*"], "labels": ["needs-owner"], "markers": ["ASK_FIRST"],
    "migrations": {"paths": ["db/migrate/*"], "forbid": ["DROP "]}}}`

// gateBox is a box with an enabled repo, o/app, that has a checkout, git/app, and a clean gate. It is Wednesday
// 2027-01-06, 10:00 UTC.
type gateBox struct {
	*box
	dir   string
	env   func() run.Env
	head  string // of the branch fix, which the pull requests are of
	base  string // of main
	pulls []fields
	items []string
}

type fields = map[string]any

func newGate(t *testing.T) *gateBox {
	t.Helper()
	b := &gateBox{box: newBox(t)}
	b.dir, b.env = b.home()
	for _, name := range []string{"GIT_AUTHOR_NAME", "GIT_COMMITTER_NAME", "GIT_AUTHOR_EMAIL", "GIT_COMMITTER_EMAIL"} {
		t.Setenv(name, "t@example.com")
	}
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	b.write("bin/gh", routes)
	b.write("settings", gateSettings)
	b.write("head", "")
	b.write("rules", `[{"type": "required_status_checks", "parameters": {"required_status_checks": [{"context": "test"}]}}]`)
	b.write("classic", `{"protection": {"enabled": false}}`)
	b.write(".config/hopper/config", "owner=o\nproject=1\ncheckout.o/app="+b.dir+"/git/app\n")
	b.write(app+"/enabled", "main\n")
	b.git(".", "init", "-q", "-b", "main", "git/app")
	b.base = b.commit("a.txt", "1\n")
	b.git("git/app", "switch", "-q", "-c", "fix")
	b.head = b.commit("a.txt", "2\n")
	b.git(".", "clone", "-q", "--bare", "git/app", "origin.git")
	b.git("git/app", "remote", "add", "origin", "https://github.com/O/App.git")
	b.git("git/app", "config", "url."+b.dir+"/origin.git.insteadOf", "https://github.com/O/App.git")
	b.git("git/app", "fetch", "-q", "origin")
	return b
}

func (b *gateBox) git(dir string, args ...string) string {
	b.t.Helper()
	cmd := exec.CommandContext(b.t.Context(), "git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		b.t.Fatalf("git %q: %v: %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func (b *gateBox) commit(file, text string) string {
	b.t.Helper()
	b.write("git/app/"+file, text)
	b.git("git/app", "add", "-A")
	b.git("git/app", "commit", "-q", "-m", file)
	return b.git("git/app", "rev-parse", "HEAD")
}

func ran(name, conclusion string) fields {
	return fields{"__typename": "CheckRun", "name": name, "status": "COMPLETED", "conclusion": conclusion}
}

func ciOf(oid string, checks ...fields) fields {
	return fields{"nodes": []any{fields{"commit": fields{"oid": oid, "statusCheckRollup": fields{"contexts": fields{"nodes": checks}}}}}}
}

func filesOf(files ...string) fields { // PATH or PATH:CHANGE
	nodes := []any{}
	for _, file := range files {
		path, change, ok := strings.Cut(file, ":")
		if !ok {
			change = "MODIFIED"
		}
		nodes = append(nodes, fields{"path": path, "changeType": change})
	}
	return fields{"totalCount": len(nodes), "nodes": nodes}
}

func closing(issues ...int) fields {
	nodes := []any{}
	for _, n := range issues {
		nodes = append(nodes, fields{"number": n, "body": "", "repository": fields{"nameWithOwner": "O/App"}})
	}
	return fields{"nodes": nodes}
}

// pull adds an open pull request with green CI that closes the issue with the next number.
func (b *gateBox) pull(number int, more fields) {
	p := fields{
		"number": number, "title": fmt.Sprintf("PR %d", number), "url": fmt.Sprintf("https://x/%d", number), "isDraft": false,
		"mergeable": "MERGEABLE", "headRefOid": b.head, "headRefName": "fix", "baseRefName": "main", "isCrossRepository": false,
		"body": "", "author": fields{"login": "someone"}, "labels": fields{"nodes": []any{}},
		"closingIssuesReferences": closing(number + 1), "files": filesOf("a.txt"), "commits": ciOf(b.head, ran("test", "SUCCESS")),
	}
	maps.Copy(p, more)
	b.pulls = append(b.pulls, p)
}

func (b *gateBox) item(number int, status string) {
	b.items = append(b.items, fmt.Sprintf(`{"id": "I%[1]d", "isArchived": false, "content": {"__typename": "Issue", "id": "C%[1]d", "number": %[1]d,
      "title": "T", "url": "u", "state": "OPEN", "repository": {"nameWithOwner": "O/App"}, "labels": {"totalCount": 0, "nodes": []},
      "blockedBy": {"nodes": []}}, "priority": null, "queue": null, "status": {"name": %[2]q}}`, number, status))
}

func (b *gateBox) json(v any) string {
	b.t.Helper()
	text, err := json.Marshal(v)
	if err != nil {
		b.t.Fatal(err)
	}
	return string(text)
}

// answers writes what GitHub says about the pulls and the items.
func (b *gateBox) answers() {
	b.t.Helper()
	pulls := b.pulls
	if pulls == nil {
		pulls = []fields{}
	}
	b.write("cars", b.json(fields{"data": fields{"repository": fields{
		"defaultBranchRef": fields{"name": "main"}, "pullRequests": fields{"nodes": pulls}}}}))
	b.write("board", `{"data": {"repositoryOwner": {"projectV2": {"id": "PROJ", "title": "H", "url": "u", "fields": {"nodes": []},
      "items": {"pageInfo": {"hasNextPage": false, "endCursor": null}, "nodes": [`+strings.Join(b.items, ",")+`]}}}}}`)
}

const reviews = ".claude/plans/rex-pair-reviews/abc/runs/"

// review writes the records of a review that shows a SHIP of everything up to head.
func (b *gateBox) review(id, head string) {
	b.write(reviews+id+"/round-1.status.json", `{"outcome": "ok", "verdict": "SHIP", "plan_sha": "p"}`)
	b.write(reviews+id+"/diff-1.status.json", b.json(fields{
		"outcome": "ok", "verdict": "SHIP", "plan_sha": "p", "head": head, "dirty": false, "base_commit": b.base}))
}

// readyCar is PR 300 for issue 301, which a train can take unless more says otherwise. It is the only one.
func (b *gateBox) readyCar(more fields) {
	b.pulls, b.items = nil, nil
	b.pull(300, more)
	b.item(301, "In review")
	b.review("hopper-app-301", b.head)
	b.answers()
}

// look runs train check and returns its JSON.
func (b *gateBox) look(code int) *jsontext.Object {
	b.t.Helper()
	if got := Run(b.t.Context(), []string{"check", "--json", "o/app"}, b.env()); got != code {
		b.t.Errorf("train check = %d, want %d: %s%s", got, code, &b.stdout, &b.stderr)
	}
	o := jsontext.ParseObject([]byte(b.stdout.String()))
	if o == nil {
		b.t.Fatalf("train check gave no JSON: %s", &b.stderr)
	}
	return o
}

// reasons returns why each car isn't ready.
func (b *gateBox) reasons(code int) string {
	b.t.Helper()
	var all []string
	cars, _ := b.look(code).Get("cars").([]any)
	for _, v := range cars {
		all = append(all, jsontext.Compact(v.(*jsontext.Object).Get("reasons")))
	}
	return strings.Join(all, " ")
}

// notReady checks why the only car isn't ready; it is when there is no reason.
func (b *gateBox) notReady(reasons ...string) {
	b.t.Helper()
	code := run.Nothing
	if len(reasons) == 0 {
		code = run.OK
	}
	if got, want := b.reasons(code), jsontext.Compact(list(reasons)); got != want {
		b.t.Errorf("reasons are %s, want %s", got, want)
	}
}

func (b *gateBox) remove(name string) {
	b.t.Helper()
	if err := os.Remove(name); err != nil {
		b.t.Fatal(err)
	}
}

func TestCheck(t *testing.T) {
	b := newGate(t)
	b.readyCar(nil)
	want := `{"repo":"o/app","default_branch":"main","ok":true,"problems":[],"settings_errors":[],"stopped":null,"window":{"open":true,"reason":null},` +
		`"cars":[{"pr":"o/app#300","url":"https://x/300","title":"PR 300","head":"` + b.head + `","kind":"issue","item":"o/app#301","reasons":[],` +
		`"review":"hopper-app-301","ready":true}],"ready":1,"warnings":[]}`
	if got := jsontext.Compact(b.look(run.OK)); got != want || b.stderr.Len() > 0 {
		t.Errorf("got  %s%s\nwant %s", got, &b.stderr, want)
	}
	b.holds(app+"/block", "bin/deploy\n")
	b.holds(app+"/settings.json", gateSettings+"\n")
	last := trainstate.ReadObject(app + "/last-check.json")
	if jsontext.Compact(last.Get("checked_at")) != "1799229600" || last.Has("warnings") {
		t.Errorf("last-check.json has %s", jsontext.Compact(last))
	}
	b.look(run.OK) // the same number isn't news
	log, err := os.ReadFile("state/hopper/events.jsonl")
	if err != nil || strings.Count(string(log), "\n") != 1 || !strings.Contains(string(log), `"1 car ready"`) {
		t.Errorf("events (%v): %s", err, log)
	}
	b.does(b.env(), run.OK, "o/app: ok to depart; 1 of 1 cars ready\nready      o/app#300 (closes o/app#301)  PR 300\n", "", "check", "o/app")

	b.pulls[0]["isDraft"] = true
	b.answers()
	const text = "o/app: ok to depart; 0 of 1 cars ready\nnot ready  o/app#300 (closes o/app#301)  PR 300: draft\n"
	b.does(b.env(), run.Nothing, text, "", "check", "o/app")
	b.does(b.env(), run.Nothing, text, "", "check")
	b.write("rules", "[]")
	b.write(app+"/stop", "enough\n")
	b.does(b.env(), run.Error, "o/app: not ok to depart: stopped: enough\n"+
		"warning: GitHub doesn't require test on main, so a PR can be merged without it; add it to the branch protection of main\n"+
		"not ready  o/app#300 (closes o/app#301)  PR 300: draft\n", "", "check", "o/app")
	e := b.env()
	e.Stdout = brokenPipe{}
	if code := Run(t.Context(), []string{"check", "o/app"}, e); code != run.Error {
		t.Errorf("check without an output = %d", code)
	}
}

func TestCheckUsage(t *testing.T) {
	b := newGate(t)
	for _, tt := range []struct{ args, want string }{
		{"check --x", "unknown option for train check: --x"},
		{"check o/app o/web", "train check takes one owner/repo."},
		{"check app", "train check takes owner/repo: app"},
		{"next --x", "unknown option for train next: --x"},
		{"next o/app o/web", "train next takes one owner/repo."},
		{"next app", "train next takes owner/repo: app"},
	} {
		b.does(b.env(), run.Usage, "", "hopper: "+tt.want+"\n", strings.Fields(tt.args)...)
	}
	b.write("repo.err", "no")
	b.does(b.env(), run.Usage, "", "hopper: not in a GitHub checkout; use hopper train check owner/repo\n", "check")
	b.does(b.env(), run.Usage, "", "hopper: not in a GitHub checkout; use hopper train next owner/repo\n", "next")
	for name, command := range map[string]func() int{
		"train-gate":        func() int { return runGateCommand(t.Context(), []string{"app"}, b.env()) },
		"train-doctor":      func() int { return RunDoctor(t.Context(), nil, b.env()) },
		"train-rules-solve": func() int { return RunRulesSolve(t.Context(), []string{"x"}, b.env()) },
	} {
		if code := command(); code != run.Usage || !strings.HasPrefix(b.stderr.String(), "hopper: "+name+" takes ") {
			t.Errorf("%s = %d, %s", name, code, &b.stderr)
		}
	}
	for _, command := range []string{"check", "next"} {
		if code := Run(t.Context(), []string{command, "o/app"}, b.box.env()); code != run.Error || !strings.Contains(b.stderr.String(), "HOME") {
			t.Errorf("%s without HOME = %d, %s", command, code, &b.stderr)
		}
	}
	t.Setenv("PATH", "")
	for _, command := range []string{"check", "next"} {
		b.does(b.env(), run.Error, "", "hopper: "+noGH+"\n", command, "o/app")
	}
	if code := runGateCommand(t.Context(), []string{"o/app"}, b.env()); code != run.Error {
		t.Errorf("train-gate without gh = %d", code)
	}
}

func TestWhatTheGateCantRead(t *testing.T) {
	b := newGate(t)
	b.readyCar(nil)
	fails := func(name, text, want string) {
		t.Helper()
		b.write(name, text)
		if code := Run(t.Context(), []string{"check", "o/app"}, b.env()); code != run.Error || b.stdout.Len() > 0 || !strings.Contains(b.stderr.String(), want) {
			t.Errorf("%s: %d, %s%s, want %s", name, code, &b.stdout, &b.stderr, want)
		}
		b.remove(name)
		b.answers()
	}
	fails("cars.err", "gh says why\n", "gh says why\nhopper: can't read o/app's pull requests. Check the repo and gh auth status.\n")
	fails("cars", `{"data": {"repository": {"defaultBranchRef": null, "pullRequests": {"nodes": []}}}}`, "hopper: can't read o/app's default branch.\n")
	fails("board.err", "no\n", "project 1 of o")
	// Not all of the board: which pull requests are cars isn't known.
	fails("board", `{"errors": [{"message": "Something"}], "data": {}}`, "project 1 of o")
	b.write(".config/hopper/config", "")
	if code := runGateCommand(t.Context(), []string{"o/app"}, b.env()); code != run.Error || b.stdout.Len() > 0 || !strings.Contains(b.stderr.String(), "hopper init") {
		t.Errorf("train-gate = %d, %s%s", code, &b.stdout, &b.stderr)
	}
	b.remove(app + "/block")
	b.write(app+"/block/x", "")
	b.does(b.env(), run.Error, "", "hopper: can't write "+b.dir+"/"+app+"/block\n", "check", "o/app")
}

func TestSettingsThatStopTrains(t *testing.T) {
	b := newGate(t)
	b.readyCar(nil)
	problems := func(want string) {
		t.Helper()
		o := b.look(run.Error)
		if got := jsontext.Compact(o.Get("problems")) + jsontext.Compact(o.Get("settings_errors")); got != want {
			t.Errorf("got %s, want %s", got, want)
		}
	}
	b.write(app+"/block", "old\n")
	b.write("settings", `{"a": 1}`)
	if got := jsontext.Compact(b.look(run.Error).Get("window")); got != `{"open":false,"reason":"settings not read"}` {
		t.Errorf("the window is %s", got)
	}
	if got := b.reasons(run.Error); got != `["settings missing or invalid; CI and exclusions not checked"]` {
		t.Errorf("reasons are %s", got)
	}
	b.holds(app+"/block", "old\n")
	b.write("settings.err", "gh: Not Found (HTTP 404)\n")
	problems(`["settings: no .hopper/conductor.json on main"]["no .hopper/conductor.json on main"]`)
	b.write("settings.err", "reset\n")
	problems(`["settings: couldn't read .hopper/conductor.json from GitHub"]["couldn't read .hopper/conductor.json from GitHub"]`)
	b.remove("settings.err")

	b.write("settings", strings.Replace(gateSettings, `"wed", `, "", 1))
	problems(`["window closed: outside the deploy windows (wed 10:00 UTC)"][]`)
	b.write("settings", gateSettings)
	b.remove(app + "/enabled")
	problems(`["not enabled: the owner runs hopper train enable o/app"][]`)
}

// The guard's list never goes down to nothing.
func TestTheBlockList(t *testing.T) {
	b := newGate(t)
	b.answers()
	b.write("settings", mergeOnly)
	b.write("history", `{"data": {"repository": {"defaultBranchRef": {"target": {"history": {"pageInfo": {"hasNextPage": false}, "nodes": []}}}}}}`)
	b.write(app+"/block", "old\n")
	b.look(run.Error)
	b.holds(app+"/block", "old\n")
	b.write(app+"/block", "")
	b.look(run.Error)
	b.holds(app+"/block", "")
}

func TestPerl(t *testing.T) {
	b := newGate(t)
	b.readyCar(nil)
	b.write("settings", strings.Replace(gateSettings, `"deploy": {`, `"deploy": {"on_merge": "d.yml", "rerun_failed_ci": true, `, 1))
	b.look(run.OK)
	for _, name := range []string{"git", "sh", "cat"} { // all but perl
		path, err := exec.LookPath(name)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(path, "bin/"+name); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", b.dir+"/bin")
	const want = "perl is missing, and deploy.rerun_failed_ci needs it; install perl (apt install perl), or turn the setting off"
	if got := jsontext.Compact(b.look(run.Error).Get("problems")); got != `["`+want+`"]` {
		t.Errorf("problems are %s", got)
	}
	if code := RunDoctor(t.Context(), []string{"o/app"}, b.env()); code != run.OK ||
		b.stdout.String() != "ok       o/app: GitHub requires its CI checks on main\nwarning  o/app: "+want+"\n" {
		t.Errorf("train-doctor = %d, %s", code, &b.stdout)
	}
}

func TestDoctor(t *testing.T) {
	b := newGate(t)
	says := func(want string) {
		t.Helper()
		if code := RunDoctor(t.Context(), []string{"o/app"}, b.env()); code != run.OK || b.stdout.String() != want || b.stderr.Len() > 0 {
			t.Errorf("train-doctor = %d, %s%s, want %s", code, &b.stdout, &b.stderr, want)
		}
	}
	says("ok       o/app: GitHub requires its CI checks on main\n")
	b.write("rules", "{}")
	says("warning  o/app: couldn't read all of GitHub's rules for main, so not checked whether it requires test\n")
	b.write("settings", strings.Replace(gateSettings, `["test"]`, `["test", "lint", "docs"]`, 1))
	b.write("rules", `[]`)
	b.write("classic", `{"protection": {"enabled": true, "required_status_checks": {"contexts": ["lint"]}}}`)
	says("warning  o/app: GitHub doesn't require test, docs on main, so a PR can be merged without them; add them to the branch protection of main\n")
	const unread = "warning  o/app: couldn't read its train settings, so not checked whether GitHub requires its CI checks. Run: hopper train check o/app\n"
	b.write("settings", "{}")
	says(unread)
	b.write("settings.err", "no\n")
	says(unread)
	b.write("branch.err", "no\n")
	says(unread)
}

func TestCheckouts(t *testing.T) {
	b := newGate(t)
	b.readyCar(fields{"headRefName": "gone"})
	b.look(run.OK)
	// What was fetched before is used.
	if want := "hopper: couldn't fetch from o/app; using what " + b.dir + "/git/app already has.\n"; b.stderr.String() != want {
		t.Errorf("stderr is %q, want %q", &b.stderr, want)
	}
	b.readyCar(nil)
	b.write(".config/hopper/config", "owner=o\nproject=1\nroot="+b.dir+"/nowhere\n")
	b.notReady("review: no local checkout of o/app (hopper-app-301)")

	const couldnt = `["review: couldn't look for the local checkout"]`
	b.write(".config/hopper/config", "owner=o\nproject=1\ncheckout.o/app="+b.dir+"/nowhere\n")
	if got := b.reasons(run.Error); got != couldnt {
		t.Errorf("reasons are %s", got)
	}
	if b.stderr.Len() == 0 || strings.Contains(b.stdout.String(), b.dir) {
		t.Errorf("a problem can end up on GitHub: %s%s", &b.stdout, &b.stderr)
	}
	b.git("git/app", "config", "--unset", "url."+b.dir+"/origin.git.insteadOf")
	if err := os.Rename("git/app", "git/a\npp"); err != nil {
		t.Fatal(err)
	}
	b.write(".config/hopper/config", "owner=o\nproject=1\nroot="+b.dir+"/git\n")
	if got := b.reasons(run.Error); got != couldnt || !strings.Contains(b.stderr.String(), "has a line end in its path") {
		t.Errorf("reasons are %s, %s", got, &b.stderr)
	}
}

func TestRunGate(t *testing.T) {
	b := newGate(t)
	b.readyCar(fields{"files": filesOf("new.txt:RENAMED", "a.txt")})
	b.write("renames", `{"path": "new.txt", "previous": "old.txt"}`)
	b.pull(310, fields{"commits": ciOf(b.head, ran("test", "FAILURE")), "mergeable": "CONFLICTING"})
	b.item(311, "In review")
	b.pull(320, fields{"labels": fields{"nodes": []any{fields{"name": "needs-owner"}}}})
	b.item(321, "In review")
	b.review("hopper-app-321", b.head)
	b.answers()
	if code := runGateCommand(t.Context(), []string{"o/app"}, b.env()); code != run.OK {
		t.Fatalf("train-gate = %d, %s", code, &b.stderr)
	}
	o := jsontext.ParseObject([]byte(b.stdout.String()))
	for key, want := range map[string]string{
		"hard": "[]", "default_branch": `"main"`, "checkout": jsontext.Compact(filepath.Join(b.dir, "git/app")), "settings": jsontext.Compact(gateSettings),
		"excluded": `[{"item":"o/app#321","prs":["o/app#320"],"cars":[{"pr":"o/app#320","why":["label needs-owner"]}]}]`,
	} {
		if got := jsontext.Compact(o.Get(key)); got != want {
			t.Errorf("%s is %s, want %s", key, got, want)
		}
	}
	cars := o.Get("cars").([]any)
	if got, want := jsontext.Compact(cars[0]), `{"pr":"o/app#300","number":300,"url":"https://x/300","title":"PR 300","head":"`+b.head+`","head_branch":"fix","kind":"issue",`+
		`"item":"o/app#301","item_number":301,"files":[{"path":"new.txt","change":"RENAMED","previous":"old.txt"},{"path":"a.txt","change":"MODIFIED"}],`+
		`"file_count":2,"reasons":[],"exclusions":[],"review":"hopper-app-301","ready":true}`; got != want {
		t.Errorf("the car is %s\nwant %s", got, want)
	}
	back := o.Get("send_back").([]any)
	if len(back) != 1 {
		t.Fatalf("send_back is %s", jsontext.Compact(back))
	}
	if c := back[0].(*jsontext.Object); c.Get("pr") != "o/app#310" || c.Get("conflict") != true || jsontext.Compact(c.Get("ci_failures")) != `["CI: test failure"]` {
		t.Errorf("send_back is %s", jsontext.Compact(back))
	}
	if board := jsontext.Child(o, "board"); board.Get("project_id") != "PROJ" || len(board.Get("items").([]any)) != 3 {
		t.Errorf("the board is %s", jsontext.Compact(board))
	}
}

func TestCars(t *testing.T) {
	b := newGate(t)
	for _, tt := range []struct {
		name string
		more fields
		want []string
	}{
		// Long names that are also in its reasons count once (#137).
		{"long and excluded", fields{"files": filesOf("app/auth/" + strings.Repeat("x", maxCar/2))}, []string{"touches app/auth/" + strings.Repeat("x", maxCar/2)}},
		{"draft", fields{"isDraft": true}, []string{draft}},
		{"fork", fields{"isCrossRepository": true}, []string{fromAFork}},
		{"conflict", fields{"mergeable": "CONFLICTING"}, []string{conflicting}},
		{"unknown", fields{"mergeable": "UNKNOWN"}, []string{merging}},
		{"big", fields{"files": fields{"totalCount": 101, "nodes": filesOf("a.txt:RENAMED")["nodes"]}}, []string{tooMany}},
		{"names", fields{"files": fields{"totalCount": 2, "nodes": filesOf("a.txt")["nodes"]}}, []string{"couldn't read its file names"}},
		{"long", fields{"files": filesOf(strings.Repeat("x", maxCar))}, []string{"its file names are too long to check (over 100 KB)"}},
		// The checks are of an older commit than the head, green or not (#99).
		{"behind", fields{"commits": ciOf(b.base, ran("test", "SUCCESS"))}, []string{behind}},
		{"behind and red", fields{"commits": ciOf(b.base, ran("test", "FAILURE"))}, []string{behind}},
		{"no checks", fields{"commits": ciOf(b.head)}, []string{"CI: test has not run"}},
		{"red", fields{"commits": ciOf(b.head, ran("test", "FAILURE"), ran("test", "SUCCESS"), ran("other", "TIMED_OUT"), ran("skip", "SKIPPED"))},
			[]string{"CI: other timed_out", "CI: test failure", "CI: test is failure/success"}},
		{"label", fields{"labels": fields{"nodes": []any{fields{"name": "x"}, fields{"name": "needs-owner"}}}}, []string{"label needs-owner"}},
		{"marker", fields{"body": "please ask_first"}, []string{"marker ASK_FIRST"}},
		{"marker in the issue", fields{"closingIssuesReferences": fields{"nodes": []any{
			fields{"number": 301, "body": "Ask_First!", "repository": fields{"nameWithOwner": "o/app"}}}}}, []string{"marker ASK_FIRST"}},
		{"paths", fields{"files": filesOf("app/auth/a/b.rb", ".hopper/conductor.json", "b.txt")},
			[]string{"touches app/auth/a/b.rb", "touches .hopper/conductor.json"}},
		{"migration", fields{"files": filesOf("db/migrate/1.rb")}, []string{"changes an existing migration db/migrate/1.rb"}},
		{"major", fields{"author": fields{"login": "dependabot[bot]"}, "title": "Bump x from 1.2 to 2.0"},
			[]string{"Dependabot major version bump (or a title hopper cannot read)"}},
		{"minor", fields{"author": fields{"login": "dependabot"}, "title": "Bump x from v1.2 to v1.3"}, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			b.t = t
			b.readyCar(tt.more)
			b.notReady(tt.want...)
		})
	}
}

// With dependabot_major off, a major bump is a car like any other.
func TestMajorBumpsAllowed(t *testing.T) {
	b := newGate(t)
	b.readyCar(fields{"author": fields{"login": "dependabot[bot]"}, "title": "Bump x from 1 to 2"})
	b.write("settings", strings.Replace(gateSettings, `"exclusions": {`, `"exclusions": {"dependabot_major": false, `, 1))
	b.notReady()
}

func TestItemsOfCars(t *testing.T) {
	b := newGate(t)
	b.readyCar(fields{"closingIssuesReferences": closing(301, 302)})
	b.item(302, "In review")
	b.pull(310, nil)                             // its issue isn't on the board: not a car
	b.pull(320, fields{"baseRefName": "other"})  // of another branch: not a car
	b.pull(330, fields{"title": "on the board"}) // itself on the board
	b.item(330, "In progress")
	b.item(331, "In review")
	b.answers()
	if got, want := b.reasons(run.Nothing), `["closes several hopper issues"] ["hopper item is In progress, not In review","review: no rex-pair review found for hopper-app-330"]`; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
	cars := b.look(run.Nothing).Get("cars").([]any)
	if c := cars[0].(*jsontext.Object); c.Get("item") != nil {
		t.Errorf("the item is %v", c.Get("item"))
	}
	if c := cars[1].(*jsontext.Object); c.Get("kind") != "pr" || c.Get("item") != "o/app#330" {
		t.Errorf("the car is %s", jsontext.Compact(c))
	}
	b.does(b.env(), run.Nothing, "o/app: ok to depart; 0 of 2 cars ready\nnot ready  o/app#300  PR 300: closes several hopper issues\n"+
		"not ready  o/app#330  on the board: hopper item is In progress, not In review; review: no rex-pair review found for hopper-app-330\n", "", "check", "o/app")
	b.items[0] = strings.Replace(b.items[0], `"status": {"name": "In review"}`, `"status": null`, 1)
	b.pulls[0]["closingIssuesReferences"] = closing(301)
	b.answers()
	if got := b.reasons(run.Nothing); !strings.HasPrefix(got, `["hopper item is Todo, not In review"]`) {
		t.Errorf("got %s", got)
	}
}

func TestRenamesAndMigrations(t *testing.T) {
	b := newGate(t)
	b.readyCar(fields{"files": filesOf("new.txt:RENAMED", "db/migrate/2.rb:ADDED")})
	b.write("diff", "+++ b/a.txt\n+drop everything\n+++ b/db/migrate/2.rb\n-drop x\n+add_column\n")
	b.write("renames", `{"path": "new.txt", "previous": "old.txt"}`)
	b.notReady()
	b.write("diff", "+++ b/db/migrate/2.rb\n+Drop x\n+drop y\n+++ /dev/null\n+drop z\n")
	b.notReady("migration db/migrate/2.rb adds drop ")
	b.write("diff.err", "no\n")
	b.notReady("couldn't read the diff to check migrations")
	b.remove("diff.err")
	b.write("diff", "")
	b.write("renames", `{"path": "new.txt", "previous": "db/migrate/1.rb"}`)
	b.notReady("migration db/migrate/1.rb was renamed")
	b.write("renames", `{"path": "new.txt", "previous": "app/auth/x"}`)
	b.notReady("touches app/auth/x")
	b.write("renames", "")
	b.notReady("couldn't read the old name of new.txt")
	b.write("renames.err", "no\n")
	b.notReady("couldn't read the renamed files")
	// A look that fails keeps the car back, and it is nobody's decision to make (#199).
	if code := runGateCommand(t.Context(), []string{"o/app"}, b.env()); code != run.OK || !strings.Contains(b.stdout.String(), `"excluded":[]`) {
		t.Errorf("train-gate = %d, %s", code, &b.stdout)
	}
	b.readyCar(fields{"files": filesOf("db/migrate/a\nb:ADDED")})
	b.notReady("changes an existing migration db/migrate/a\nb")
}

// A check of ci.optional_when_skipped that GitHub reports as skipped counts as passing, and nothing else does (#330).
func TestOptionalWhenSkipped(t *testing.T) {
	b := newGate(t)
	b.write("settings", strings.Replace(gateSettings, `"ci": {"required": ["test"]}`,
		`"ci": {"required": ["test", "android", "ios"], "optional_when_skipped": ["android"]}`, 1))
	for _, tt := range []struct {
		name    string
		cut     bool
		android []string // the results of android
		ios     string
		other   string // the result of a check that isn't required
		want    []string
	}{
		{"skipped", false, []string{"SKIPPED"}, "SUCCESS", "SUCCESS", nil},
		{"another skipped", false, []string{"SKIPPED"}, "SUCCESS", "SKIPPED", nil},
		{"skipped and run", false, []string{"SKIPPED", "SUCCESS"}, "SUCCESS", "SUCCESS", nil},
		{"green", true, []string{"SUCCESS"}, "SUCCESS", "SUCCESS", nil},
		{"not listed", false, []string{"SUCCESS"}, "SKIPPED", "SUCCESS", []string{"CI: ios is skipped"}},
		{"failed", false, []string{"FAILURE"}, "SUCCESS", "SUCCESS", []string{"CI: android failure", "CI: android is failure"}},
		{"cancelled", false, []string{"CANCELLED"}, "SUCCESS", "SUCCESS", []string{"CI: android cancelled", "CI: android is cancelled"}},
		{"neutral", false, []string{"NEUTRAL"}, "SUCCESS", "SUCCESS", []string{"CI: android is neutral"}},
		{"skipped and neutral", false, []string{"SKIPPED", "NEUTRAL"}, "SUCCESS", "SUCCESS", []string{"CI: android is neutral/success"}},
		{"pending", false, []string{""}, "SUCCESS", "SUCCESS", []string{"CI: android is pending"}},
		{"skipped and pending", false, []string{"SKIPPED", ""}, "SUCCESS", "SUCCESS", []string{"CI: android is pending"}},
		{"missing", false, nil, "SUCCESS", "SUCCESS", []string{"CI: android has not run" + pathsTrap}},
		// What it needs may have failed, run again, or be among the checks that weren't read.
		{"another failed", false, []string{"SKIPPED"}, "SUCCESS", "FAILURE", []string{"CI: other failure"}},
		{"another runs", false, []string{"SKIPPED"}, "SUCCESS", "", []string{"CI: android is pending"}},
		{"over 100 checks", true, []string{"SKIPPED"}, "SUCCESS", "SUCCESS", []string{"CI: android is skipped"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			b.t = t
			checks := []fields{ran("test", "SUCCESS"), ran("ios", tt.ios), ran("other", tt.other)}
			for _, result := range tt.android {
				checks = append(checks, ran("android", result))
			}
			b.readyCar(fields{"commits": fields{"nodes": []any{fields{"commit": fields{"oid": b.head, "statusCheckRollup": fields{
				"contexts": fields{"pageInfo": fields{"hasNextPage": tt.cut}, "nodes": checks}}}}}}})
			b.notReady(tt.want...)
		})
	}
}

func TestWhatWaits(t *testing.T) {
	item := "o/app#1"
	c := func(reasons ...string) *car { return &car{repo: "o/app", item: item, reasons: reasons} }
	for _, tt := range []struct {
		reasons             []string
		back, pending, park int
	}{
		{[]string{"CI: test failure"}, 1, 0, 0},
		{[]string{"CI: test is failure/success"}, 0, 0, 0},
		{[]string{"CI: test is pending/failure"}, 1, 0, 0},
		{[]string{conflicting}, 1, 0, 0},
		{[]string{conflicting, behind}, 0, 0, 0},
		{[]string{conflicting, draft}, 0, 0, 0},
		{[]string{conflicting, otherStatus + "Todo, not In review"}, 0, 0, 0},
		{[]string{behind}, 0, 1, 0},
		{[]string{merging, "CI: test is pending", "CI: lint has not run"}, 0, 1, 0},
		{[]string{"CI: lint has not run"}, 0, 0, 0},
		{[]string{"CI: test is pending", "CI: lint has not run" + pathsTrap}, 0, 1, 0},
		{[]string{"CI: lint has not run" + pathsTrap}, 0, 0, 0},
		{[]string{"CI: test is pending/success", draft}, 0, 0, 0},
		{nil, 0, 0, 0},
	} {
		cars := []*car{c(tt.reasons...)}
		if back, pending := len(sendBack(cars)), len(pendingCI(cars)); back != tt.back || pending != tt.pending || len(excluded(cars)) != 0 {
			t.Errorf("%q: %d sent back, %d pending", tt.reasons, back, pending)
		}
	}
	owner := c(fromAFork, "label x", tooMany)
	owner.exclusions = []string{"label x"}
	if len(excluded([]*car{owner})) != 1 || len(excluded([]*car{owner, c()})) != 0 {
		t.Error("an item is parked only when all its pull requests need the owner")
	}
	item = ""
	if none := []*car{c(conflicting, "CI: a is pending")}; len(sendBack(none))+len(pendingCI(none))+len(excluded(none)) != 0 {
		t.Error("a car without an item has nobody to send it to")
	}
}

func TestGateStopped(t *testing.T) {
	b := newGate(t)
	b.readyCar(nil)
	e := b.env()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	getenv := e.Getenv
	e.Getenv = func(name string) string {
		if name == "REX_PAIR_PLANS" { // asked for while the cars are looked at
			cancel()
		}
		return getenv(name)
	}
	if g, err := runGate(ctx, e, "o/app"); err == nil || ctx.Err() == nil {
		t.Errorf("a gate that was cut off gave an answer: %v, %v", g, err)
	}
}

func TestLists(t *testing.T) {
	if got := orNull("x"); got != "x" {
		t.Errorf("got %v", got)
	}
	if !slices.Equal(list([]string{"a", "b"}), []any{"a", "b"}) {
		t.Error("list lost something")
	}
}

func (b *gateBox) contains(name string, wants ...string) {
	b.t.Helper()
	text, err := os.ReadFile(name)
	if err != nil {
		b.t.Fatal(err)
	}
	for _, want := range wants {
		if !strings.Contains(string(text), want) {
			b.t.Errorf("%s has no %s:\n%s", name, want, text)
		}
	}
}

// git writes a file name with a space or a character beyond ASCII in its own way, and an added line can look like a
// file's header (#326).
func TestMigrationNamesInDiffs(t *testing.T) {
	b := newGate(t)
	check := func(path, diff string, reasons ...string) {
		t.Helper()
		b.readyCar(fields{"files": filesOf(path + ":ADDED")})
		b.write("diff", diff)
		b.notReady(reasons...)
	}
	const cafe, spaced, both = "db/migrate/2_café.rb", "db/migrate/2 a.rb", `db/migrate/2 "é".rb`
	check(cafe, `+++ "b/db/migrate/2_caf\303\251.rb"`+"\n@@ -0,0 +1 @@\n+drop x\n", "migration "+cafe+" adds drop ")
	check(spaced, "+++ b/db/migrate/2 a.rb\t\n@@ -0,0 +1 @@\n+drop x\n", "migration "+spaced+" adds drop ")
	check(both, `+++ "b/db/migrate/2 \"\303\251\".rb"`+"\t\n@@ -0,0 +1 @@\n+drop x\n", "migration "+both+" adds drop ")
	check(cafe, `+++ "b/db/migrate/2_caf\q.rb"`+"\n@@ -0,0 +1 @@\n+x\n", "couldn't read the diff to check migrations")

	const plain = "db/migrate/2.rb"
	const adds = "migration " + plain + " adds drop "
	check(plain, "+++ b/"+plain+"\n@@ -0,0 +1,2 @@\n+x\n+++ drop x\n", adds)
	check(plain, "+++ b/"+plain+"\n@@ -0,0 +1,2 @@\n+++ b/other\n+drop x\n", adds)
	// The next file is told from the last line of a hunk, also after removed lines and one without a line end.
	check(plain, "+++ b/a\n@@ -1,3 +1,2 @@ drop\n c\n-drop y\n-z\n+drop x\n\\ No newline at end of file\n"+
		"diff --git a/"+plain+" b/"+plain+"\n--- /dev/null\n+++ b/"+plain+"\n@@ -0,0 +1 @@\n+drop x\n", adds)
	check(plain, "+++ b/"+plain+"\n@@ -0,0 +1 @@\n+x\ndiff --git a/a b/a\n--- a/a\n+++ b/a\n@@ -1 +1 @@\n-x\n+drop x\n")

	// The same from git itself.
	for _, path := range []string{cafe, spaced, both} {
		b.git("git/app", "switch", "-q", "--detach", b.base)
		b.commit(path, "x\n++ y\ndrop x\n")
		check(path, b.git("git/app", "diff", b.base, "HEAD")+"\n", "migration "+path+" adds drop ")
	}
}

func TestNearMissReview(t *testing.T) {
	b := newGate(t)
	b.readyCar(nil)
	if err := os.RemoveAll(reviews + "hopper-app-301"); err != nil {
		t.Fatal(err)
	}
	b.review("hopper-app-301-1", b.head)
	b.notReady("review: no rex-pair review found for hopper-app-301; there is a hopper-app-301-1, but the first review's ID has no suffix")
}

// runGateCommand is what train-gate printed for the shell's assemble and depart: all that the gate found, as one JSON
// object. Its tests stay, as a check of the gate.
func runGateCommand(ctx context.Context, args []string, env run.Env) int {
	if len(args) != 1 || !refs.ValidRepo(args[0]) {
		return env.Fail(run.Usage, "train-gate takes one owner/repo.")
	}
	if !gh.Installed() {
		return env.Fail(run.Error, noGH)
	}
	g, err := runGate(ctx, env, args[0])
	if err != nil {
		return env.Fail(run.Error, err.Error())
	}
	text, err := json.Marshal(g.board)
	if err != nil {
		return env.Fail(run.Error, fmt.Sprintf("can't pass the project on: %v.", err))
	}
	cars := []any{}
	for _, c := range g.cars {
		cars = append(cars, c.whole())
	}
	var o jsontext.Object
	o.Set("gate", g.answer())
	o.Set("cars", cars)
	o.Set("hard", list(g.hard))
	o.Set("default_branch", g.branch)
	o.Set("checkout", g.checkout)
	o.Set("settings", g.text)
	o.Set("send_back", sendBack(g.cars))
	o.Set("excluded", excluded(g.cars))
	o.Set("board", jsontext.ParseObject(text))
	return say(env, jsontext.Compact(&o))
}
