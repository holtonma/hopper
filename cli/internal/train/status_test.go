package train

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	"github.com/holtonma/hopper/cli/internal/jsontext"
	"github.com/holtonma/hopper/cli/internal/run"
)

// In a box's home it is 2027-01-06 10:00 UTC, a Wednesday.
const (
	app  = trains + "/o/app"
	open = `"trains":{"per_day":10},"windows":{"timezone":"UTC","open":[{"days":["wed"],"from":"09:00","to":"11:00"}]}`
)

// status returns one field of a repo's status.
func (b *box) status(env run.Env, key string) string {
	b.t.Helper()
	if code := RunStatus(b.t.Context(), []string{"O/App"}, env); code != run.OK {
		b.t.Fatalf("train-status = %d: %s", code, &b.stderr)
	}
	o := parseObject([]byte(b.stdout.String()))
	if o == nil || !o.Has(key) {
		b.t.Fatalf("no %s in %s", key, &b.stdout)
	}
	return jsontext.Compact(o.Get(key))
}

func (b *box) state(id, text string) { b.write(app+"/runs/"+id+"/state.json", text) }

func TestStatusUsage(t *testing.T) {
	b := newBox(t)
	_, env := b.home()
	for _, tt := range []struct{ args, want string }{
		{"status --x", "unknown option for train status: --x"},
		{"status o/app o/web", "train status takes one owner/repo."},
		{"status app", "train status takes owner/repo: app"},
		{"budget --x", "unknown option for train budget: --x"},
		{"budget", budgetUsage},
		{"budget app 1", budgetUsage},
		{"budget o/app 1 2", budgetUsage},
		{"budget o/app 1 --clear", "use either N or --clear."},
		{"budget o/app", "the budget is a number of trains: missing"},
		{"budget o/app 1.5", "the budget is a number of trains: 1.5"},
		{"report", "usage: hopper train report OWNER/REPO [ID]"},
		{"report o/app 1 2", "usage: hopper train report OWNER/REPO [ID]"},
		{"report app", "train report takes owner/repo: app"},
		{"report o/app ../x", "a train ID looks like 20261210-1: ../x"},
	} {
		b.does(env(), run.Usage, "", "hopper: "+tt.want+"\n", strings.Fields(tt.args)...)
	}
	e := env()
	if code := RunStatus(t.Context(), []string{"app"}, e); code != run.Usage {
		t.Errorf("train-status app = %d", code)
	}
}

func TestNoPlaceForState(t *testing.T) {
	b := newBox(t)
	const want = "hopper: neither XDG_STATE_HOME nor HOME is set, so there is no place for hopper's state; set HOME.\n"
	for _, args := range []string{"status o/app", "budget o/app 1", "report o/app"} {
		b.want(run.Error, "", want, strings.Fields(args)...)
	}
	if code := RunStatus(t.Context(), []string{"o/app"}, b.env()); code != run.Error {
		t.Errorf("train-status = %d", code)
	}
}

func TestStatusOfAll(t *testing.T) {
	b := newBox(t)
	_, env := b.home()
	b.does(env(), run.OK, "[]\n", "", "status", "--all", "--json")
	for _, repo := range []string{"o/web", "o/app", "o-x/app", ".o/app", "o/.app"} {
		b.write(trains+"/"+repo+"/enabled", "main\n")
	}
	b.write(trains+"/o/off/stop", "")
	b.write(trains+"/a-file", "")
	b.does(env(), run.OK, "o-x/app: running\no/app: running\no/web: running\n", "", "status")
	b.does(env(), run.OK, "o/off: not enabled\n", "", "status", "O/Off")
	if out, err := exec.CommandContext(t.Context(), "git", "init", "-q", ".").CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	b.does(env(), run.OK, "o-x/app: running\no/app: running\no/web: running\n", "", "status")
	if out, err := exec.CommandContext(t.Context(), "git", "remote", "add", "origin", "git@github.com:O/Web.git").CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	b.does(env(), run.OK, "o/web: running\n", "", "status")

	// A damaged repo doesn't hide the others.
	dir := os.Getenv("PWD")
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		dir = real
	}
	b.state("20270101-1", "nope")
	damaged := "hopper: can't read the train state of o/app in " + dir + "/" + app + "; look for a damaged state.json under its runs folder.\n"
	b.does(env(), run.Error, "o-x/app: running\no/web: running\n", damaged, "status", "--all")
	b.does(env(), run.Error, "", damaged, "status", "--all", "--json")
	if code := RunStatus(t.Context(), []string{"o/app"}, env()); code != run.Error || b.stderr.String() != damaged {
		t.Errorf("train-status = %d: %s", code, &b.stderr)
	}
	e := env()
	e.Stdout = brokenPipe{}
	if code := Run(t.Context(), []string{"status", "o/web"}, e); code != run.Error {
		t.Errorf("status without an output = %d", code)
	}
}

type brokenPipe struct{}

func (brokenPipe) Write([]byte) (int, error) { return 0, errors.New("broken pipe") }

func TestStatusText(t *testing.T) {
	b := newBox(t)
	_, env := b.home()
	b.write(app+"/enabled", "main\n")
	b.write(app+"/settings.json", "{"+open+"}")
	b.write(app+"/last-check.json", `{"ready": 2, "checked_at": 5}`)
	b.state("20270101-1", `{"id":"20270101-1","status":"shipped","merged_day":"2027-01-06","settings":{"deploy":{"none":true}}}`)
	b.state("20270101-2", `{"id":"20270101-2","status":"open","phase":"verify"}`)
	b.does(env(), run.OK, "o/app: running, window open, 2 ready, train 20270101-2 verify: don't merge by hand now, last 20270101-1 merged, 1/10 today\n", "", "status", "o/app")
	b.state("20270101-3", `{"id":"20270101-3","status":"reverted"}`)
	b.write(app+"/stop", "a reason\n")
	b.write(app+"/settings.json", `{"windows":{"timezone":"UTC"}}`)
	b.does(env(), run.OK, "o/app: STOPPED (a reason), window closed, 2 ready, train 20270101-2 verify: don't merge by hand now, last 20270101-3 reverted, 1/null today\n", "", "status", "o/app")
}

func TestStopped(t *testing.T) {
	b := newBox(t)
	_, env := b.home()
	wants := func(want string) {
		t.Helper()
		if got := b.status(env(), "stopped"); got != want {
			t.Errorf("stopped is %s, want %s", got, want)
		}
	}
	wants("null")
	b.write(app+"/stop", "why\nT1\nmore\n")
	wants(`{"scope":"repo","reason":"why","since":"T1"}`)
	b.write(app+"/stop", "")
	wants(`{"scope":"repo","reason":"stopped","since":null}`)
	b.write(trains+"/stop-all", "\n")
	wants(`{"scope":"all","reason":"","since":null}`)
}

func TestTrainsInStatus(t *testing.T) {
	b := newBox(t)
	_, env := b.home()
	wants := func(key, want string) {
		t.Helper()
		if got := b.status(env(), key); got != want {
			t.Errorf("%s is %s, want %s", key, got, want)
		}
	}
	wants("open_train", "null")
	wants("last_train", "null")
	b.state("20270101-9", `{"id":"a","status":"shipped","merge":"abc","cars":[{"number":5},7,{"number":6}],"merged_at":"M","shipped_at":"S","updated":"U"}`)
	wants("last_train", `{"id":"a","status":"shipped","merge":"abc","cars":[5,6],"when":"S","merge_only":false,"cause":null}`)
	b.state("20270101-10", `{"id":"b","status":"abandoned","abandoned_for":"review","updated":"U"}`)
	wants("last_train", `{"id":"b","status":"abandoned","merge":null,"cars":[],"when":"U","merge_only":false,"cause":"review"}`)
	b.write(app+"/runs/20270102-1/x", "") // no state yet
	b.state("20270101-9", "[]")           // an older one that is damaged
	wants("last_train", `{"id":"b","status":"abandoned","merge":null,"cars":[],"when":"U","merge_only":false,"cause":"review"}`)
	for phase, hold := range map[string]string{"assembled": "false", "ci": "false", "merge": "true", "checks": "true", "revert": "true"} {
		b.state("20270103-1", `{"id":"c","status":"open","phase":"`+phase+`","release":{"pr":9}}`)
		wants("open_train", `{"id":"c","phase":"`+phase+`","release_pr":9,"hold":`+hold+`,"merge_only":false}`)
	}
	b.state("20270104-1", `{"id":"d","status":"open"}`) // the first open one counts
	b.state("20270103-1", `{"id":"c","status":"open","phase":"checks","unchecked":"why","settings":{"deploy":{"none":true}}}`)
	wants("open_train", `{"id":"c","phase":"checks","release_pr":null,"hold":false,"merge_only":true}`)
}

func TestWindowInStatus(t *testing.T) {
	const asItWas = `{"open":true,"reason":"as it was"}`
	outside := `{"open":false,"reason":"outside the deploy windows (wed 10:00 UTC)"}`
	for _, tt := range []struct{ name, settings, check, window, budget string }{
		{"no check", "", "", "null", "null"},
		{"a damaged check", "", "nope", "null", "null"},
		{"no settings", "", `{"window":` + asItWas + `}`, asItWas, "null"},
		{"damaged settings", "nope", `{"window":` + asItWas + `}`, asItWas, "null"},
		{"no zone", `{"windows":{}}`, `{"window":` + asItWas + `}`, asItWas, "null"},
		{"an unknown zone", `{"windows":{"timezone":"No/Where"}}`, `{"window":` + asItWas + `}`, `{"open":false,"reason":"couldn't work out the deploy window"}`, "null"},
		{"an unknown zone in broken settings", `{"windows":{"timezone":"No/Where"}}`, `{"window":` + asItWas + `,"settings_errors":["x"]}`, asItWas, "null"},
		{"open", "{" + open + "}", `{"window":` + asItWas + `,"settings_errors":[]}`, `{"open":true,"reason":null}`, "10"},
		{"a newer hopper's key", `{"newer":1,` + open + "}", "", `{"open":true,"reason":null}`, "10"},
		{"outside", `{"windows":{"timezone":"UTC"},"trains":{"per_day":3}}`, "", outside, "3"},
		{"broken settings", "{" + open + "}", `{"window":` + asItWas + `,"settings_errors":["x"]}`, asItWas, "10"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			b := newBox(t)
			_, env := b.home()
			if tt.settings != "" {
				b.write(app+"/settings.json", tt.settings)
			}
			if tt.check != "" {
				b.write(app+"/last-check.json", tt.check)
			}
			if got := b.status(env(), "window"); got != tt.window {
				t.Errorf("window is %s, want %s", got, tt.window)
			}
			if got := b.status(env(), "budget"); got != tt.budget {
				t.Errorf("budget is %s, want %s", got, tt.budget)
			}
		})
	}
}

// 10:00 on the 6th in UTC is already the 7th in Kiritimati (UTC+14).
func TestBudget(t *testing.T) {
	b := newBox(t)
	dir, env := b.home()
	b.does(env(), run.Error, "", "hopper: no settings known for o/app yet; run hopper train check o/app first.\n", "budget", "o/app", "1")
	const unreadable = "hopper: the settings kept for o/app can't be read; run hopper train check o/app first.\n"
	for _, text := range []string{"nope", `{"windows":{"timezone":"UTC"}}`} {
		b.write(app+"/settings.json", text)
		b.does(env(), run.Error, "", unreadable, "budget", "o/app", "1")
	}
	b.write(app+"/settings.json", `{"trains":{"per_day":10},"windows":{"timezone":"Pacific/Kiritimati"}}`)
	b.state("20270101-1", `{"status":"shipped","merged_day":"2027-01-07"}`)
	b.state("20270101-2", `{"status":"shipped","merged_day":"2027-01-06"}`)
	wants := func(key, want string) {
		t.Helper()
		if got := b.status(env(), key); got != want {
			t.Errorf("%s is %s, want %s", key, got, want)
		}
	}
	wants("today", "1")
	wants("budget", "10")
	for _, n := range []string{"11", "99999999999999999999"} {
		b.does(env(), run.Error, "", "hopper: the budget can only go down: o/app's settings allow 10 trains a day.\n", "budget", "o/app", n)
	}
	b.holds(app+"/budget", "-")
	b.does(env(), run.OK, "o/app: at most 03 trains today (until local midnight)\n", "", "budget", "O/App", "03")
	b.holds(app+"/budget", "03 2027-01-07\n")
	wants("budget", "3")
	for _, text := range []string{"3 2027-01-06\n", "x 2027-01-07\n", "3\n", "", "3 2027-01-07 more\n", "12 2027-01-07\n", "99999999999999999999 2027-01-07"} {
		b.write(app+"/budget", text)
		wants("budget", "10")
	}
	b.does(env(), run.OK, "o/app: today's budget is back to the settings' per_day\n", "", "budget", "--clear", "o/app")
	b.does(env(), run.Nothing, "", "hopper: o/app has no budget override.\n", "budget", "o/app", "--clear")
	b.write(app+"/budget/x", "")
	b.does(env(), run.Error, "", "hopper: can't write "+dir+"/"+app+"/budget\n", "budget", "o/app", "1")
}

func TestUnreadableFiles(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root can read and write everything")
	}
	b := newBox(t)
	dir, env := b.home()
	b.write(app+"/settings.json", "{"+open+"}")
	b.write(app+"/budget", "1 2027-01-06\n")
	b.write(app+"/runs/20270101-1/report.md", "x")
	for _, name := range []string{"/settings.json", "/runs/20270101-1/report.md"} {
		if err := os.Chmod(app+name, 0); err != nil {
			t.Fatal(err)
		}
	}
	b.does(env(), run.Error, "", "hopper: the settings kept for o/app can't be read; run hopper train check o/app first.\n", "budget", "o/app", "1")
	b.does(env(), run.Error, "", "hopper: can't read "+dir+"/"+app+"/runs/20270101-1/report.md; check its permissions.\n", "report", "o/app")
	if err := os.Chmod(app, 0o500); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := os.Chmod(app, 0o700); err != nil {
			t.Error(err)
		}
	}()
	b.does(env(), run.Error, "", "hopper: can't remove "+dir+"/"+app+"/budget\n", "budget", "o/app", "--clear")
}

func TestReport(t *testing.T) {
	b := newBox(t)
	_, env := b.home()
	b.does(env(), run.Nothing, "", "hopper: o/app has no train reports yet.\n", "report", "o/app")
	b.write(app+"/runs/20270101-9/report.md", "nine\xff\n\n")
	b.write(app+"/runs/20270101-10/report.md", "ten")
	b.write(app+"/runs/20270102-1/state.json", "{}")
	b.does(env(), run.OK, "ten", "", "report", "O/App")
	b.does(env(), run.OK, "ten", "", "report", "o/app", "")
	b.does(env(), run.OK, "nine\xff\n\n", "", "report", "o/app", "20270101-9")
	b.does(env(), run.Nothing, "", "hopper: no report for train 20270102-1 of o/app.\n", "report", "o/app", "20270102-1")
	e := env()
	e.Stdout = brokenPipe{}
	if code := Run(t.Context(), []string{"report", "o/app"}, e); code != run.Error {
		t.Errorf("report without an output = %d", code)
	}
}

func TestStatusline(t *testing.T) {
	b := newBox(t)
	dir, env := b.home()
	for _, args := range [][]string{{"init", "-q", "co"}, {"-C", "co", "remote", "add", "origin", "https://github.com/O/App"}} {
		if out, err := exec.CommandContext(t.Context(), "git", args...).CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	}
	in := `{"workspace":{"current_dir":"` + dir + `/co"}}`
	says := func(want string) {
		t.Helper()
		e := env()
		e.Stdin = strings.NewReader(in)
		if want != "" {
			want += "\n"
		}
		b.does(e, run.OK, want, "", "statusline")
	}
	says("") // not enabled
	b.write(app+"/enabled", "main\n")
	says("trains o/app: ? ready")
	in = `{"workspace":{},"cwd":"` + dir + `/co"}`
	says("trains o/app: ? ready")
	for _, in = range []string{`{"cwd":"` + dir + `"}`, `{"cwd":"/nowhere"}`, "nope", "", `{"cwd":5}`} {
		says("") // the folder we are in isn't a checkout
	}
	in = `{"cwd":"` + dir + `/co"}`
	b.write(app+"/last-check.json", `{"ready":2}`)
	b.write(app+"/next.json", `{"until":1799231400}`) // 10:30
	says("trains o/app: 2 ready · next 10:30")
	b.write(app+"/settings.json", `{"trains":{"per_day":4},"windows":{"timezone":"Asia/Kolkata"}}`)
	says("trains o/app: 2 ready · next 16:00 · 0/4 today")
	for _, text := range []string{`{"until":1799229600}`, `{"until":null}`, `{"until":"x"}`, "nope"} { // now is too late
		b.write(app+"/next.json", text)
		says("trains o/app: 2 ready · 0/4 today")
	}
	for _, tt := range []struct{ status, when, want string }{
		{"shipped", "2027-01-06T09:00:00Z", "✓ 14:30"}, {"abandoned", "2027-01-06T09:00:00Z", "– 14:30"}, {"reverted", "then", "✗"},
	} {
		b.state("20270101-1", `{"status":"`+tt.status+`","updated":"`+tt.when+`"}`)
		says("trains o/app: 2 ready · last " + tt.want + " · 0/4 today")
	}
	b.write(app+"/stop", "why\n")
	b.state("20270101-2", `{"id":"20270101-2","status":"open","phase":"ci"}`)
	event := `{"time":"2027-01-05T10:00:00Z","kind":"in-review","repo":"o/app"}` + "\n"
	b.write("state/hopper/events.jsonl", strings.Repeat(event, 5)+strings.Replace(event, "T10", "T09", 1))
	says("trains o/app: STOPPED · train 20270101-2 ci · last ✗ · 0/4 today · lanes 0.2/h")
	b.state("20270101-3", "nope")
	says("")

	e := env()
	e.Stdin = iotest.ErrReader(errors.New("gone"))
	b.does(e, run.OK, "", "", "statusline")
	e = b.env() // no place for its state
	e.Stdin = strings.NewReader(in)
	b.does(e, run.OK, "", "", "statusline")
}

func TestWorking(t *testing.T) {
	b := newBox(t)
	const lock = "locked/train.lock"
	wants := func(want string) {
		t.Helper()
		if got := jsontext.Compact(working(t.Context(), "locked")); got != want {
			t.Errorf("working is %s, want %s", got, want)
		}
	}
	wants("null")
	var pids []string
	for range 2 {
		sleeper := exec.CommandContext(t.Context(), "sleep", "300")
		if err := sleeper.Start(); err != nil {
			t.Fatal(err)
		}
		defer func() {
			_ = sleeper.Process.Kill()
			_ = sleeper.Wait()
		}()
		pids = append(pids, strconv.Itoa(sleeper.Process.Pid))
	}
	slices.Sort(pids) // in the order of their marks
	one, two := pids[0], pids[1]
	note := func(pid, id, more string) {
		b.write(lock+"/pid."+pid, `{"pid":`+pid+`,"proc":"`+id+`"`+more+`}`)
	}
	id := func(pid string) string { return procID(t.Context(), runtime.GOOS, pid) }
	if id(one) == "" {
		t.Fatal("this machine can't tell one process from another")
	}
	for _, name := range []string{"pid.0", "pid.-1", "pid.x", "pid.01", "other"} {
		b.write(lock+"/"+name, "")
	}
	wants("null")
	b.write(lock+"/pid."+two, "")
	wants(`{"doing":null,"pid":` + two + `}`)
	note(two, "other kind", "")
	wants(`{"doing":null,"pid":` + two + `}`)
	// The command that hopper runs counts when it is alone, and hopper itself before it.
	note(one, id(one), `,"doing":"depart","command":true`)
	wants(`{"doing":"depart","pid":` + one + `}`)
	note(two, id(two), `,"doing":"bump","command":false`)
	wants(`{"doing":"bump","pid":` + two + `}`)
	note(one, id(one), `,"doing":"abandon","command":false`)
	note(two, id(two), `,"doing":"depart","command":true`)
	wants(`{"doing":"abandon","pid":` + one + `}`)
	// Their pids belong to others now.
	if err := os.RemoveAll(lock); err != nil {
		t.Fatal(err)
	}
	note(one, id(one)+"1", "")
	b.write(lock+"/pid."+two, "")
	wants(`{"doing":null,"pid":` + two + `}`)
	b.holds(lock+"/pid."+one, "-")
	note(two, id(two)+"1", "")
	wants("null")
	if _, err := os.Stat(lock); !os.IsNotExist(err) {
		t.Errorf("the empty lock is still there: %v", err)
	}
	// One that can't be cleared is held.
	if os.Getuid() != 0 {
		note(one, id(one)+"1", "")
		if err := os.Chmod(lock, 0o500); err != nil {
			t.Fatal(err)
		}
		wants(`{"doing":null,"pid":` + one + `}`)
		if err := os.Chmod(lock, 0o700); err != nil {
			t.Fatal(err)
		}
	}
}

func TestProcID(t *testing.T) {
	b := newBox(t)
	b.write("bin/ps", "#!/bin/sh\n[ \"$*\" = '-o lstart= -p 7' ] && [ \"$LC_ALL$TZ\" = CUTC ] || exit 1\nprintf 'Wed Jan  6 10:00:00 2027    \\n'\n")
	if got, want := procID(t.Context(), "darwin", "7"), "ps Wed Jan 6 10:00:00 2027 "; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	if got := procID(t.Context(), "darwin", "8"); got != "" {
		t.Errorf("a process that is gone has %q", got)
	}
	if got := procID(t.Context(), "linux", "none"); got != "" {
		t.Errorf("no process has %q", got)
	}
	stat := func(ticks string) string {
		return "7 (a ) (b) S" + strings.Repeat(" 1", 18) + " " + ticks + " 5 6\n"
	}
	for _, tt := range []struct{ boot, stat, want string }{
		{"B\n", stat("123"), "linux B 123"}, {"\n", stat("123"), ""}, {"B", stat("x"), ""}, {"B", "7 (a) S 1", ""}, {"B", "nope", ""},
	} {
		if got := linuxID(tt.boot, tt.stat); got != tt.want {
			t.Errorf("linuxID(%q, %q) = %q, want %q", tt.boot, tt.stat, got, tt.want)
		}
	}
}

// The day and the window follow the clock that the command was given.
func TestDayAtMidnight(t *testing.T) {
	b := newBox(t)
	_, env := b.home()
	b.write(app+"/settings.json", `{"trains":{"per_day":4},"windows":{"timezone":"America/New_York"}}`)
	b.state("20270101-1", `{"status":"shipped","merged_day":"2027-01-06"}`)
	for at, want := range map[string]string{"2027-01-06T04:59:59Z": "0", "2027-01-06T05:00:00Z": "1", "2027-01-07T04:59:59Z": "1", "2027-01-07T05:00:00Z": "0"} {
		e := env()
		now, err := time.Parse(time.RFC3339, at)
		if err != nil {
			t.Fatal(err)
		}
		e.Clock.Now = func() time.Time { return now }
		if got := b.status(e, "today"); got != want {
			t.Errorf("at %s today is %s, want %s", at, got, want)
		}
	}
}
