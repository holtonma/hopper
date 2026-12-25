package train

import (
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/holtonma/hopper/cli/internal/jsontext"
	"github.com/holtonma/hopper/cli/internal/run"
	"github.com/holtonma/hopper/cli/internal/trainstate"
)

// Two cars that each move db/schema.rb's version: the second is merged by the rails-schema rule.
func TestAssembleMergesByRule(t *testing.T) {
	b := newAssemble(t)
	b.write("settings", strings.Replace(b.read("settings"), `"cars_per_train": 3`,
		`"cars_per_train": 3, "merge_rules": {"db/schema.rb": "rails-schema"}`, 1))
	b.onMain("db/schema.rb", schemaFile("2026_01_01_000000", ""))
	b.car(301, "db/schema.rb", schemaFile("2026_01_02_000000", ""))
	b.car(303, "db/schema.rb", schemaFile("2026_01_03_000000", ""))
	o := b.assemble(run.OK)
	if got := field(o, "merged_by_rule"); !strings.Contains(got, `"o/app#303"`) || !strings.Contains(got, `"db/schema.rb"`) {
		t.Errorf("merged_by_rule %s", got)
	}
	if field(o, "cars") != `["o/app#301","o/app#303"]` ||
		!strings.Contains(b.stderr.String(), `merged by rule: o/app#303 in "db/schema.rb" (rails-schema)`) {
		t.Errorf("%s: %s", jsontext.Compact(o), &b.stderr)
	}
	if got := b.git(".", "-C", "origin.git", "show", "release/2027-01-06-1:db/schema.rb"); got+"\n" != schemaFile("2026_01_03_000000", "") {
		t.Errorf("the schema is %q", got)
	}
	if msg := b.git(".", "-C", "origin.git", "log", "-1", "--format=%B", "release/2027-01-06-1"); !strings.Contains(msg, "Merged by rule: db/schema.rb (rails-schema)") {
		t.Errorf("the message is %q", msg)
	}
	plan := b.read(b.dir + "/.claude/plans/train-o-app-20270106-1.md")
	if !strings.Contains(plan, "db/schema.rb") {
		t.Errorf("the plan doesn't name the file merged by rule:\n%s", plan)
	}
}

func TestRunRulesFinish(t *testing.T) {
	b := newGate(t)
	run3 := func(args ...string) int { return RunRulesFinish(t.Context(), args, b.env()) }
	if code := run3("a", "b"); code != run.Usage {
		t.Errorf("two arguments: %d", code)
	}
	if code := run3("git/app", "[", "m"); code != run.Error || !strings.Contains(b.stderr.String(), "can't read the rules") {
		t.Errorf("bad rules: %d, %s", code, &b.stderr)
	}
	rules := `{"db/schema.rb": "rails-schema"}`
	if code := run3("git/app", rules, "m"); code != run.Error { // not in a merge
		t.Errorf("no merge: %d", code)
	}
	// A merge that stopped at the schema.
	b.git("git/app", "switch", "-q", "main")
	b.commit("db/schema.rb", schemaFile("2026_01_01_000000", ""))
	b.git("git/app", "switch", "-q", "-c", "theirs")
	b.commit("db/schema.rb", schemaFile("2026_01_03_000000", ""))
	b.git("git/app", "switch", "-q", "main")
	b.commit("db/schema.rb", schemaFile("2026_01_02_000000", ""))
	cmd := exec.CommandContext(t.Context(), "git", "merge", "-q", "theirs")
	cmd.Dir = "git/app"
	if cmd.Run() == nil {
		t.Fatal("the merge didn't stop")
	}
	if code := run3("git/app", rules, "Merged"); code != run.OK ||
		b.stdout.String() != `[{"path":"db/schema.rb","rule":"rails-schema"}]`+"\n" {
		t.Errorf("got %d, %s%s", code, &b.stdout, &b.stderr)
	}
	if got, err := os.ReadFile("git/app/db/schema.rb"); err != nil || string(got) != schemaFile("2026_01_03_000000", "") {
		t.Errorf("the schema is %q, %v", got, err)
	}
}

func TestRunHoldRule(t *testing.T) {
	env := func(stdin string) (run.Env, *strings.Builder) {
		var out strings.Builder
		return run.Env{Getenv: func(string) string { return "" }, Stdin: strings.NewReader(stdin), Stdout: &out, Stderr: &out}, &out
	}
	e, out := env("")
	if code := RunHoldRule(t.Context(), []string{"x"}, e); code != run.Usage {
		t.Errorf("an argument: %d, %s", code, out)
	}
	e, out = env("[")
	if code := RunHoldRule(t.Context(), nil, e); code != run.Error || !strings.Contains(out.String(), "can't read the settings on stdin") {
		t.Errorf("bad settings: %d, %s", code, out)
	}
	e, out = env(gateSettings)
	if code := RunHoldRule(t.Context(), nil, e); code != run.OK || out.String() == "" {
		t.Errorf("the rule: %d, %s", code, out)
	}
}

func TestHeldText(t *testing.T) {
	for note, want := range map[string]string{
		"":                                       "another hopper command is working on a train of o/app; try again in a minute.",
		`{"pid": 5, "doing": "bump"}`:            "a train of o/app is having a car bumped by process 5; wait until it ends.",
		`{"pid": 5, "doing": "x", "train": "t"}`: "train t of o/app is held by process 5; wait until it ends.",
		`{"pid": 5, "doing": "abandon", "train": null}`: "a train of o/app is being abandoned by process 5; wait until it ends.",
	} {
		if got := heldText("o/app", jsontext.ParseObject([]byte(note))); got != want {
			t.Errorf("%s: %q", note, got)
		}
	}
}

// Another live process holds the train lock: assemble says which, and waits for nothing.
func TestAssembleLockHeld(t *testing.T) {
	b := newAssemble(t)
	b.car(301, "a.txt", "a\n")
	parent := fmt.Sprint(os.Getppid())
	proc := trainstate.ProcID(t.Context(), parent)
	if proc == "" {
		t.Skip("this system can't tell a process's identity")
	}
	b.write(app+"/train.lock/pid."+parent, b.json(fields{"pid": os.Getppid(), "proc": proc, "doing": "depart", "train": "20270106-1"}))
	b.assemble(run.Error)
	if want := "train 20270106-1 of o/app is departing in process " + parent + "; wait until it ends."; !strings.Contains(b.stderr.String(), want) {
		t.Errorf("stderr %s", &b.stderr)
	}
}

func TestBusyRecords(t *testing.T) {
	dir := t.TempDir()
	parent := fmt.Sprint(os.Getppid())
	write := func(name, text string) string {
		t.Helper()
		f := dir + "/" + name
		if err := os.WriteFile(f, []byte(text), 0o666); err != nil {
			t.Fatal(err)
		}
		return f
	}
	started := trainstate.ProcessStarted(t.Context(), parent)
	for text, want := range map[string]bool{
		"x":                                  false,
		`{"pid": "5"}`:                       false,
		`{"pid": 999999999, "started": "s"}`: false,
		`{"pid": ` + parent + `, "started": "not then"}`:        false,
		`{"pid": ` + parent + `, "started": "` + started + `"}`: started != "",
	} {
		if got := alive(t.Context(), write("busy.1.json", text)); got != want {
			t.Errorf("%s: %v", text, got)
		}
	}
}

func TestFailedNames(t *testing.T) {
	if failedList(nil) != " " || keptLine("") != "" {
		t.Error("without names")
	}
	var names []string
	for i := range 32 {
		names = append(names, fmt.Sprintf("t/%d", i))
	}
	list := failedList(names)
	if !strings.HasPrefix(list, "\nThe tests that failed:\n- t/0\n") || !strings.HasSuffix(list, "- t/29\n- and 2 more\n") {
		t.Errorf("the list is %q", list)
	}
	var stderr strings.Builder
	a := &assembly{env: run.Env{Stderr: &stderr}}
	a.tellFailed(names)
	if got := stderr.String(); !strings.HasPrefix(got, "hopper: the tests that failed:\n  t/0\n") || !strings.HasSuffix(got, "  t/29\n  and 2 more\n") {
		t.Errorf("stderr %q", got)
	}
	stderr.Reset()
	a.tellFailed(nil)
	if stderr.Len() != 0 {
		t.Errorf("no names: %q", &stderr)
	}
}

func TestReleaseFolderMore(t *testing.T) {
	b := newAssemble(t)
	wt := b.dir + "/git/app-train"
	want := func(code int, stdout, stderr string, args ...string) {
		t.Helper()
		got := Run(t.Context(), append([]string{"worktree"}, args...), b.assembleEnv())
		if got != code || b.stdout.String() != stdout || !strings.Contains(b.stderr.String(), stderr) {
			t.Errorf("worktree %q = %d, %s%s", args, got, &b.stdout, &b.stderr)
		}
	}
	remove := func(path string) {
		t.Helper()
		if err := os.RemoveAll(path); err != nil {
			t.Fatal(err)
		}
	}
	// The repo of the folder we are in.
	b.write("git/app/repo", "O/App\n") // the fake gh answers from the folder it runs in
	t.Chdir("git/app")
	want(run.OK, wt+"\n", "")
	t.Chdir(b.dir)
	remove("git/app/repo")
	b.write("repo.err", "no")
	want(run.Usage, "", "not in a GitHub checkout; use hopper train worktree owner/repo")
	remove("repo.err")
	remove(wt)
	// The checkout's own settings and ignore rules go with it.
	b.git("git/app", "config", "user.name", "Someone")
	b.write("git/app/.git/info/attributes", "*.bin binary\n")
	b.write("git/app/.git/config", b.read("git/app/.git/config")+"[commit]\n\tgpgsign\n")
	want(run.OK, wt+"\n", "", "o/app")
	if got := b.git("git/app-train", "config", "user.name"); got != "Someone" {
		t.Errorf("user.name %q", got)
	}
	if got := b.git("git/app-train", "config", "--bool", "commit.gpgsign"); got != "true" {
		t.Errorf("commit.gpgsign %q", got)
	}
	if got := b.read(wt + "/.git/info/attributes"); got != "*.bin binary\n" {
		t.Errorf("attributes %q", got)
	}
	// Broken, while a train is open in it.
	b.write(app+"/runs/20270106-1/state.json", `{"id": "20270106-1", "status": "open", "phase": "open"}`)
	remove(wt + "/.git/HEAD")
	want(run.Error, "", "the release folder "+wt+" is broken, and train 20270106-1 is open in it; abandon it first (hopper train abandon o/app 20270106-1).", "o/app")
	remove(app + "/runs")
	remove(wt)
	// A worktree of another repo.
	b.git(".", "init", "-q", "-b", "main", "other")
	b.git("other", "commit", "-q", "--allow-empty", "-m", "x")
	b.git("other", "worktree", "add", "-q", "--detach", wt)
	want(run.Error, "", wt+" exists and isn't a worktree of "+b.dir+"/git/app; move it away.", "o/app")
	remove(wt)
	b.git("other", "worktree", "prune")
	// A worktree with submodules.
	b.git("git/app", "worktree", "add", "-q", "--detach", wt, "main")
	gitDir := b.git("git/app-train", "rev-parse", "--absolute-git-dir")
	b.write(gitDir+"/modules/x", "")
	want(run.Error, "", "is a worktree with submodules", "o/app")
	remove(wt)
	b.git("git/app", "worktree", "prune")
	// No origin to clone.
	b.git("git/app", "remote", "remove", "origin")
	want(run.Error, "", "git couldn't clone the release folder "+wt+": "+b.dir+"/git/app has no origin", "o/app")
	b.git("git/app", "remote", "add", "origin", b.dir+"/nowhere.git")
	want(run.Error, "", "git couldn't clone the release folder "+wt+": fatal:", "o/app")
	if exists(wt) {
		t.Error("a half-made folder is left")
	}
}

// One car that is up to date with main: the train's tree is the car's, so only the setup runs.
func TestAssembleReusesTheCarsChecks(t *testing.T) {
	b := newAssemble(t)
	h := b.car(301, "a.txt", "a\n")
	b.write("settings", strings.Replace(b.read("settings"), `"tests": [["true"]]`, `"setup": [["true"]], "tests": [["false"]]`, 1))
	o := b.assemble(run.OK)
	if got := field(o, "checks_reused"); !strings.Contains(got, `"pr":"o/app#301"`) || !strings.Contains(got, `"tests":true`) {
		t.Errorf("checks_reused %s", got)
	}
	if want := "hopper: skipping the tests; reused the car's checks: same tree as o/app#301 at " + h[:7] + "."; !strings.Contains(b.stderr.String(), want) {
		t.Errorf("stderr %s", &b.stderr)
	}
	if events := b.read(b.dir + "/state/hopper/events.jsonl"); !strings.Contains(events, `"kind":"reused"`) {
		t.Errorf("events %s", events)
	}
}

// The tests fail with the third car: it is bumped, and the fourth takes its place.
func TestAssembleFillsTheTrain(t *testing.T) {
	b := newAssemble(t)
	b.car(301, "a.txt", "a\n")
	b.car(303, "b.txt", "b\n")
	b.car(305, "c.txt", "c\n")
	b.car(307, "d.txt", "d\n")
	b.tests(`[["sh", "-c", "[ ! -e c.txt ]"]]`)
	o := b.assemble(run.OK)
	if field(o, "cars") != `["o/app#301","o/app#303","o/app#307"]` || !strings.Contains(field(o, "bumped"), `"o/app#305"`) {
		t.Errorf("%s", jsontext.Compact(o))
	}
}

// main moves each time the tests run: after the third time there is no train.
func TestAssembleMainKeepsMoving(t *testing.T) {
	b := newAssemble(t)
	b.car(301, "a.txt", "a\n")
	b.write("bin/check", fmt.Sprintf("#!/bin/sh\nd=%s/git/app\necho x >>$d/moves.txt\ngit -C $d switch -q main\ngit -C $d add -A\ngit -C $d commit -q -m move\ngit -C $d push -q origin main\n", b.dir))
	b.tests(`[["check"]]`)
	b.vars["PATH"] = b.dir + "/bin:" + os.Getenv("PATH")
	t.Setenv("PATH", b.vars["PATH"])
	b.assemble(run.Nothing)
	if !strings.Contains(b.stderr.String(), "no train for o/app: main kept moving while the train was tested; run hopper train assemble o/app again") {
		t.Errorf("stderr %s", &b.stderr)
	}
}

// A trains.review that isn't true or false never reaches assemble: the gate refuses it, so there is no train rather
// than one without a review. The shell had a bats test for a jq that failed to read it (#199).
func TestReviewMustBeBoolean(t *testing.T) {
	b := newAssemble(t)
	b.car(301, "a.txt", "a\n")
	b.write("settings", strings.Replace(b.read("settings"), `"cars_per_train": 3`, `"cars_per_train": 3, "review": "no"`, 1))
	b.assemble(run.Error)
	if !strings.Contains(b.stderr.String(), "trains.review must be true or false") {
		t.Errorf("stderr %s", &b.stderr)
	}
	if _, err := os.Stat("created"); err == nil {
		t.Error("a PR was opened")
	}
	if _, err := os.Stat(app + "/runs"); err == nil {
		t.Error("a run was started")
	}
}

// The release PR names 20 of the cars left out and counts the rest, so a long list stays under GitHub's 65,536
// characters (audit 2, #137).
func TestManifestNames20LeftOut(t *testing.T) {
	a := &assembly{repo: "o/app", id: "20261214-1", def: "main", base: "abcdef0123"}
	a.merged = []*jsontext.Object{jsontext.ParseObject([]byte(`{"pr": "o/app#99", "item": "o/app#9", "title": "t", "head": "0123456789"}`))}
	for i := range 50 {
		var o jsontext.Object
		o.Set("pr", fmt.Sprintf("o/app#%d", i))
		o.Set("reason", strings.Repeat("é", 1000))
		a.leftOut = append(a.leftOut, &o)
	}
	body := a.manifest()
	last, more := strings.Index(body, "- o/app#19 é"), strings.Index(body, "\n- and 30 more\n")
	if last < 0 || more < last || strings.Contains(body, "- o/app#20 ") {
		t.Errorf("the cars left out:\n%s", body)
	}
	if n := len([]rune(body)); n >= 60000 {
		t.Errorf("the body has %d characters", n)
	}
	if !strings.HasPrefix(body, "Release train 20261214-1 for o/app: 1 car(s) on main at abcdef0.") {
		t.Errorf("the body starts %q", body[:80])
	}
}

// When the rules resolve a conflict but the merge can't be committed, the car's conflict paths are those git found
// before the rules touched anything, and the merge is undone (audit, #66).
func TestMergeCarPathsFromGit(t *testing.T) {
	b := newGate(t)
	b.git("git/app", "switch", "-q", "main")
	b.commit("db/schema.rb", schemaFile("2026_01_01_000000", ""))
	b.git("git/app", "switch", "-q", "-c", "theirs")
	b.commit("db/schema.rb", schemaFile("2026_01_03_000000", ""))
	b.git("git/app", "switch", "-q", "main")
	b.commit("db/schema.rb", schemaFile("2026_01_02_000000", ""))
	// A commit that has to be signed by a program that always fails: the rules' commit is the one that fails.
	b.git("git/app", "config", "commit.gpgSign", "true")
	b.git("git/app", "config", "gpg.program", "false")
	var log strings.Builder
	a := &assembly{ctx: t.Context(), env: b.env(), te: newTrainEnv(b.env(), nil), log: &log}
	m := a.mergeCar(t.Context(), "git/app", "theirs", "Merged", map[string]string{"db/schema.rb": "rails-schema"})
	if m.ok || !slices.Equal(m.conflict, []string{"db/schema.rb"}) || m.paths() != "db/schema.rb" {
		t.Errorf("got %+v, %q", m, m.paths())
	}
	if !strings.Contains(log.String(), "gpg") {
		t.Errorf("the commit didn't fail at signing:\n%s", &log)
	}
	if got := b.git("git/app", "status", "--porcelain"); got != "" {
		t.Errorf("the merge is left: %q", got)
	}
}

// A car squash-merged by hand while the tests ran is found through GitHub, by its own number (#75).
func TestAssembleCarSquashedByHand(t *testing.T) {
	b := newAssemble(t)
	b.car(301, "a.txt", "a\n")
	b.car(303, "b.txt", "b\n")
	b.write("bin/gh", strings.Replace(b.read("bin/gh"), "*'query HopperPullState('*) answer=pullstate ;;",
		"*'query HopperPullState('*number=303*) answer=pullstate-303 ;;\n  *'query HopperPullState('*) answer=pullstate ;;", 1))
	b.write("pullstate-303", `{"state": "MERGED"}`)
	b.write("bin/check", fmt.Sprintf("#!/bin/sh\n[ -e %[1]s/moved ] && exit 0\ntouch %[1]s/moved\n"+
		"git -C %[1]s/git/app switch -q main\ngit -C %[1]s/git/app merge -q --squash origin/car-303\n"+
		"git -C %[1]s/git/app commit -q -m squashed\ngit -C %[1]s/git/app push -q origin main\n", b.dir))
	b.tests(`[["check"]]`)
	b.vars["PATH"] = b.dir + "/bin:" + os.Getenv("PATH")
	t.Setenv("PATH", b.vars["PATH"])
	o := b.assemble(run.OK)
	if field(o, "cars") != `["o/app#301"]` || field(o, "bumped") != "[]" ||
		!strings.Contains(b.stderr.String(), "o/app#303 is merged into main already; the train goes without it.") {
		t.Errorf("%s: %s", jsontext.Compact(o), &b.stderr)
	}
}

// The busy record names the PRs under test by number (#111).
func TestAssembleBusyNumbers(t *testing.T) {
	b := newAssemble(t)
	b.car(301, "a.txt", "a\n")
	b.car(303, "b.txt", "b\n")
	b.write("bin/spy", fmt.Sprintf("#!/bin/sh\ncat %[1]s/%[2]s/busy.*.json >>%[1]s/records\n", b.dir, app))
	b.tests(`[["spy"]]`)
	b.vars["PATH"] = b.dir + "/bin:" + os.Getenv("PATH")
	t.Setenv("PATH", b.vars["PATH"])
	b.assemble(run.OK)
	if got := b.read("records"); !strings.Contains(got, `"testing":[301,303]`) {
		t.Errorf("the busy record is %s", got)
	}
}

// A train's review ID keeps the train ID whole and shortens only the repo, to rex-pair's 64 characters.
func TestTrainReviewID(t *testing.T) {
	id := trainReviewID("o/"+strings.Repeat("r", 60), "20261210-12")
	if len(id) > 64 || !strings.HasPrefix(id, "train-o-r") || !strings.HasSuffix(id, "r-20261210-12") {
		t.Errorf("got %q", id)
	}
	if got := trainReviewID("O/My.App", "20261210-1"); got != "train-o-my-app-20261210-1" {
		t.Errorf("got %q", got)
	}
	if got := trainReviewID("-/-", "20261210-1"); got != "train-repo-20261210-1" {
		t.Errorf("got %q", got)
	}
}

// A number that comes back after a train that wasn't made gets new log names: each assembly keeps its own log, and
// its bump names it (review round 2).
func TestAssembleLogsOfANumberThatCameBack(t *testing.T) {
	b := newAssemble(t)
	b.car(301, "x301.txt", "a\n")
	b.write("bin/check", "#!/bin/sh\nif [ -e x301.txt ] || [ -e x303.txt ]; then exit 1; fi\n")
	b.tests(`[["check"]]`)
	b.vars["PATH"] = b.dir + "/bin:" + os.Getenv("PATH")
	t.Setenv("PATH", b.vars["PATH"])
	b.assemble(run.Nothing) // every car bumped: no train, and its number is free again
	b.car(303, "x303.txt", "b\n")
	b.stdout.Reset()
	b.stderr.Reset()
	b.assemble(run.Nothing)
	logs, err := os.ReadDir(app + "/test-logs")
	if err != nil {
		t.Fatal(err)
	}
	marks := map[string]bool{}
	for _, l := range logs {
		parts := strings.Split(strings.TrimPrefix(l.Name(), "20270106-1-"), "-")
		if len(parts) != 2 || len(parts[0]) != 16 {
			t.Errorf("a log is named %s", l.Name())
			continue
		}
		marks[parts[0]] = true
	}
	if len(marks) != 2 {
		t.Errorf("the logs are %v", logs)
	}
	named := 0
	for _, call := range b.board {
		_, rest, found := strings.Cut(call, "as test-logs/")
		if !found {
			continue
		}
		named++
		name, _, _ := strings.Cut(rest, " ")
		if _, err := os.Stat(app + "/test-logs/" + name); err != nil {
			t.Errorf("a bump names %s, which isn't kept", name)
		}
	}
	if named < 2 {
		t.Errorf("the bumps named %d logs: %q\n%s", named, b.board, &b.stderr)
	}
}

// Only the newest logs are kept, and nothing else in the folder is touched.
func TestPruneLogs(t *testing.T) {
	dir := t.TempDir()
	start := time.Date(2027, 1, 6, 10, 0, 0, 0, time.UTC)
	for i := range keptLogs + 2 {
		name := fmt.Sprintf("%s/%02d.log", dir, i)
		if err := os.WriteFile(name, nil, 0o666); err != nil {
			t.Fatal(err)
		}
		at := start.Add(time.Duration(i) * time.Minute)
		if err := os.Chtimes(name, at, at); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(dir+"/notes.txt", nil, 0o666); err != nil {
		t.Fatal(err)
	}
	pruneLogs(dir)
	pruneLogs(dir + "/none") // no folder: nothing to do
	for _, name := range []string{"00.log", "01.log"} {
		if _, err := os.Stat(dir + "/" + name); err == nil {
			t.Errorf("%s is kept", name)
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != keptLogs+1 {
		t.Errorf("%d entries, %v", len(entries), err)
	}
}

// Without gh, assemble says so before anything else, also before its arguments, as need_basics did.
func TestAssembleNeedsGHFirst(t *testing.T) {
	b := newAssemble(t)
	t.Setenv("PATH", "")
	for _, args := range [][]string{{"assemble"}, {"assemble", "o/app"}, {"assemble", "--x"}} {
		b.stderr.Reset()
		if code := Run(t.Context(), args, b.assembleEnv()); code != run.Error || b.stderr.String() != "hopper: "+noGH+"\n" {
			t.Errorf("%q = %d, %s", args, code, &b.stderr)
		}
	}
}

// Names of failed tests are published, so the local paths in them are taken out (train 20261225-2's review).
func TestRedactPaths(t *testing.T) {
	roots := []string{"/build/box/trains/o/app/release", "/build/real/release"}
	const home = "/build/box"
	for in, want := range map[string]string{
		"/build/box/trains/o/app/release/t/one.bats: breaks": "t/one.bats: breaks",
		"/build/real/release/t/one.bats":                     "t/one.bats",
		"in /build/box/trains/o/app/release: a test":         "in .: a test",
		"/build/box/trains/o/app/release2/t/x.bats":          ".../x.bats",
		"/build/box/notes/t/two.bats: x":                     ".../two.bats: x",
		"/build/box: home itself":                            "~: home itself",
		"/build/boxes/t.bats":                                ".../t.bats",
		"~/work/t.bats and ~/x":                              ".../t.bats and .../x",
		"file:///srv/ci/t/three.go:12 fails":                 "file://.../three.go:12 fails",
		"(/srv/ci/a.py), '/srv/ci/b.py'":                     "(.../a.py), '.../b.py'",
		"t/four.bats: GET /api is 404":                       "t/four.bats: GET /api is 404",
		"https://example.com/a/b stays":                      "https://example.com/a/b stays",
		"a/b/c/d.bats: relative":                             "a/b/c/d.bats: relative",
	} {
		if got := redactPaths(in, roots, home); got != want {
			t.Errorf("redactPaths(%q) = %q, want %q", in, got, want)
		}
	}
	if got := redactPaths("/srv/ci/x", []string{"", "/"}, "/"); got != ".../x" {
		t.Errorf("no roots: %q", got)
	}
}

// A runner that names its failed tests by their paths on this machine publishes none of them: not in the bump's
// comment, and not in the flaky tests of the release PR (train 20261225-2's review).
func TestAssembleFailedNamesHaveNoLocalPaths(t *testing.T) {
	b := newAssemble(t)
	b.car(301, "x301.txt", "a\n")
	b.car(303, "x303.txt", "b\n")
	b.write("bin/check", "#!/bin/sh\n[ -n \"$HOPPER_RETRY_TESTS\" ] && { [ -e x303.txt ] && exit 1; exit 0; }\n"+
		"if [ -e x303.txt ]; then printf '%s/t/one.bats\\tbreaks\\n%s/side/t/two.bats\\tx\\n/srv/ci/t/three.bats\\ty\\n' \"$(pwd -P)\" '"+b.dir+"' >\"$HOPPER_FAILED_TESTS\"; exit 1; fi\n"+
		"printf '%s/t/a.bats\\tslow\\n' \"$(pwd -P)\" >\"$HOPPER_FAILED_TESTS\"\nexit 1\n")
	b.tests(`[["check"]]`)
	b.vars["PATH"] = b.dir + "/bin:" + os.Getenv("PATH")
	t.Setenv("PATH", b.vars["PATH"])
	o := b.assemble(run.OK)
	if got := field(o, "flaky_tests"); !strings.Contains(got, `"with":"o/app#301","tests":["t/a.bats: slow"]}`) || strings.Contains(got, b.dir) {
		t.Errorf("flaky %s", got)
	}
	comment := b.board[0]
	if want := "\nThe tests that failed:\n- t/one.bats: breaks\n- .../two.bats: x\n- .../three.bats: y\n"; !strings.Contains(comment, want) {
		t.Errorf("the bump has no %q: %s", want, comment)
	}
	if strings.Contains(comment, b.dir) || strings.Contains(comment, "/srv/ci") {
		t.Errorf("the bump names a path: %s", comment)
	}
}

// A log that can't be copied into test-logs stops assemble with an error, before the bump, and the log itself is
// still there; also when the tests fail without any car (train 20261225-2's review).
func TestAssembleKeepsTheLogItCantCopy(t *testing.T) {
	b := newAssemble(t)
	b.car(301, "a.txt", "a\n")
	b.write("bin/check", "#!/bin/sh\necho all of it\nexit 1\n")
	b.tests(`[["check"]]`)
	b.vars["PATH"] = b.dir + "/bin:" + os.Getenv("PATH")
	t.Setenv("PATH", b.vars["PATH"])
	b.write(app+"/test-logs", "a file, not a folder\n")
	b.assemble(run.Error)
	tlog := b.dir + "/" + app + "/runs/20270106-1/tests.log"
	if !strings.Contains(b.stderr.String(), "couldn't copy the tests' log "+tlog+" into "+b.dir+"/"+app+"/test-logs;") {
		t.Errorf("stderr %s", &b.stderr)
	}
	if got := b.read(tlog); !strings.Contains(got, "all of it") {
		t.Errorf("the log is %q", got)
	}
	for _, call := range b.board {
		if strings.Contains(call, "Train bump") {
			t.Errorf("a bump: %s", call)
		}
	}
}

func TestAssembleKeepsTheLogWithoutCarsItCantCopy(t *testing.T) {
	b := newAssemble(t)
	b.car(301, "x301.txt", "a\n")
	// The run with the car fails and its log is kept; then, without the car, test-logs can't be written.
	b.write("bin/check", "#!/bin/sh\nif [ -e x301.txt ]; then echo with the car; exit 1; fi\nrm -r '"+b.dir+"/"+app+"/test-logs' && echo x >'"+b.dir+"/"+app+"/test-logs'\necho without any car\nexit 1\n")
	b.tests(`[["check"]]`)
	b.vars["PATH"] = b.dir + "/bin:" + os.Getenv("PATH")
	t.Setenv("PATH", b.vars["PATH"])
	b.assemble(run.Error)
	tlog := b.dir + "/" + app + "/runs/20270106-1/tests.log"
	if !strings.Contains(b.stderr.String(), "couldn't copy the tests' log "+tlog) || strings.Contains(b.stderr.String(), "no train for") {
		t.Errorf("stderr %s", &b.stderr)
	}
	if got := b.read(tlog); !strings.Contains(got, "without any car") {
		t.Errorf("the log is %q", got)
	}
}

// The log to copy must be there.
func TestKeepLogWithoutTheLog(t *testing.T) {
	a := &assembly{dir: t.TempDir(), id: "20270106-1", mark: "0123456789abcdef"}
	if name, err := a.keepLog(a.dir + "/none.log"); name != "" || err == nil {
		t.Errorf("%q, %v", name, err)
	}
}
