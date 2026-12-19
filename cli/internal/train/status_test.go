package train

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"testing/iotest"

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
	o := jsontext.ParseObject([]byte(b.stdout.String()))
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
