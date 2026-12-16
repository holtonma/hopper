package train

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/holtonma/hopper/cli/internal/clock"
	"github.com/holtonma/hopper/cli/internal/run"
)

// home makes the box a home: its state, its config and its time are fixed.
func (b *box) home() (dir string, env func() run.Env) {
	b.t.Helper()
	dir, err := filepath.EvalSymlinks(os.Getenv("PWD"))
	if err != nil {
		b.t.Fatal(err)
	}
	at := time.Date(2027, 1, 6, 11, 0, 0, 0, time.FixedZone("", 3600))
	return dir, func() run.Env {
		e := b.env()
		e.Getenv = func(name string) string {
			return map[string]string{"HOME": dir, "XDG_STATE_HOME": dir + "/state"}[name]
		}
		e.Clock = clock.Clock{Now: func() time.Time { return at }, Sleep: clock.Real().Sleep}
		return e
	}
}

// does runs hopper train in an env and checks all that it says.
func (b *box) does(env run.Env, code int, stdout, stderr string, args ...string) {
	b.t.Helper()
	got := Run(b.t.Context(), args, env)
	if got != code || b.stdout.String() != stdout || b.stderr.String() != stderr {
		b.t.Errorf("train %q = %d\n%s%s, want %d\n%s%s", args, got, &b.stdout, &b.stderr, code, stdout, stderr)
	}
}

// holds checks a file; "-" means that there is none.
func (b *box) holds(name, want string) {
	b.t.Helper()
	text, err := os.ReadFile(name)
	if got := string(text); want == "-" && !os.IsNotExist(err) || want != "-" && (err != nil || got != want) {
		b.t.Errorf("%s has %q (%v), want %q", name, got, err, want)
	}
}

const trains = "state/hopper/trains"

func TestTargetUsage(t *testing.T) {
	b := newBox(t)
	_, env := b.home()
	const stopUsage = "usage: hopper train stop (OWNER/REPO | --all) [--reason TEXT]"
	for _, tt := range []struct{ args, want string }{
		{"enable", "usage: hopper train enable OWNER/REPO"},
		{"enable --all", "usage: hopper train enable OWNER/REPO"},
		{"enable o/app --reason x", "usage: hopper train enable OWNER/REPO"},
		{"disable o/app --all", "usage: hopper train disable OWNER/REPO"},
		{"disable o/app o/web", "train disable takes one owner/repo."},
		{"stop", stopUsage},
		{"stop --reason x", stopUsage},
		{"stop o/app --reason", "--reason needs text."},
		{"stop o/app --all", "use either OWNER/REPO or --all."},
		{"stop app", "train stop takes owner/repo: app"},
		{"stop -x", "unknown option for train stop: -x"},
		{"start", "usage: hopper train start (OWNER/REPO | --all)"},
		{"start --all --reason x", "usage: hopper train start (OWNER/REPO | --all)"},
		{"start o/app --all", "use either OWNER/REPO or --all."},
	} {
		b.does(env(), run.Usage, "", "hopper: "+tt.want+"\n", strings.Fields(tt.args)...)
	}
	b.holds("state", "-")
	b.does(b.env(), run.Error, "", "hopper: neither XDG_STATE_HOME nor HOME is set, so there is no place for hopper's state; set HOME.\n", "stop", "--all")
}

func TestStopAndStart(t *testing.T) {
	b := newBox(t)
	t.Setenv("PATH", "") // neither needs gh
	_, env := b.home()
	const at = "2027-01-06T10:00:00Z\n"
	b.does(env(), run.OK, "stopped O/App: db\nwork\n", "", "stop", "O/App", "--reason", "db\nwork")
	b.holds(trains+"/o/app/stop", "db\nwork\n"+at)
	b.does(env(), run.OK, "stopped all repos\n", "", "stop", "--all", "--reason", "")
	b.holds(trains+"/stop-all", "stopped\n"+at)
	b.does(env(), run.OK, "started O/App (departures may resume)\n", "", "start", "O/App")
	b.holds(trains+"/o/app/stop", "-")
	b.holds(trains+"/stop-all", "stopped\n"+at)
	b.does(env(), run.Nothing, "", "hopper: o/app wasn't stopped.\n", "start", "o/app")
	b.does(env(), run.OK, "started all repos (departures may resume)\n", "", "start", "--all")
	b.does(env(), run.Nothing, "", "hopper: all repos wasn't stopped.\n", "start", "--all")
	const line = `{"time":"2027-01-06T10:00:00Z","kind":`
	b.holds("state/hopper/events.jsonl",
		line+`"stopped","repo":"o/app","ref":null,"text":"departures stopped for O/App: db\nwork","train":null,"reason":"manual"}`+"\n"+
			line+`"stopped","repo":null,"ref":null,"text":"departures stopped for all repos: stopped","train":null,"reason":"manual"}`+"\n"+
			line+`"started","repo":"o/app","ref":null,"text":"departures may resume for O/App","train":null,"notify":false}`+"\n"+
			line+`"started","repo":null,"ref":null,"text":"departures may resume for all repos","train":null,"notify":false}`+"\n")
}

// The shell's depart opens such a path as it is written: the .. is the parent of where the link leads.
func TestStopWhereTheShellLooks(t *testing.T) {
	b := newBox(t)
	dir, env := b.home()
	b.write("far/away/x", "")
	if err := os.Symlink(dir+"/far/away", "link"); err != nil {
		t.Fatal(err)
	}
	e := env()
	e.Getenv = func(string) string { return dir + "/link/.." }
	b.does(e, run.OK, "stopped o/app\n", "", "stop", "o/app")
	b.holds("far/hopper/trains/o/app/stop", "stopped\n2027-01-06T10:00:00Z\n")
	if text, err := os.ReadFile("far/hopper/events.jsonl"); err != nil || !strings.Contains(string(text), `"stopped"`) {
		t.Errorf("the event isn't in the shell's log: %q, %v", text, err)
	}
	b.holds("hopper", "-")
}

func TestSwitchThatCannotWrite(t *testing.T) {
	b := newBox(t)
	dir, env := b.home()
	abs := dir + "/" + trains
	// A folder with something in it, where a file should be.
	b.write(trains+"/o/app/stop/x", "")
	b.does(env(), run.Error, "", "hopper: can't write "+abs+"/o/app/stop\n", "stop", "o/app")
	b.write(trains+"/o/web/block/x", "")
	b.does(env(), run.Error, "", "hopper: can't write "+abs+"/o/web/block\n", "enable", "o/web")
	b.holds(trains+"/o/web/enabled", "-") // never enabled without its block list
	b.write(trains+"/o/web/enabled", "main\n")
	b.does(env(), run.Error, "", "hopper: can't remove "+abs+"/o/web/block\n", "disable", "o/web")
	b.holds(trains+"/o/web/enabled", "-")
	b.write(trains+"/file", "")
	b.does(env(), run.Error, "", "hopper: can't create "+abs+"/file/app\n", "stop", "file/app")
	b.does(env(), run.Error, "", "hopper: can't create "+abs+"/file/app\n", "enable", "file/app")
	if os.Getuid() != 0 {
		b.write(trains+"/o/api/stop", "why\n")
		if err := os.Chmod(trains+"/o/api", 0o500); err != nil {
			t.Fatal(err)
		}
		b.does(env(), run.Error, "", "hopper: can't remove "+abs+"/o/api/stop\n", "start", "o/api")
		if err := os.Chmod(trains+"/o/api", 0o700); err != nil {
			t.Fatal(err)
		}
	}
	e := env()
	e.Stdout = closed{}
	if code := Run(t.Context(), []string{"enable", "o/new"}, e); code != run.Error {
		t.Errorf("enable without its stdout: %d", code)
	}
}

func TestEnableAndDisable(t *testing.T) {
	b := newBox(t)
	dir, env := b.home()
	config := dir + "/.config/hopper/config"
	const enabled = "enabled O/App (default branch main)\n"
	b.does(env(), run.OK, enabled+"no local checkout found: clone O/App, or set checkout.O/App=<dir> in "+config+", before its first train.\n", "", "enable", "O/App")
	b.holds(trains+"/o/app/enabled", "main\n")
	b.holds(trains+"/o/app/block", "bin/deploy\nkamal deploy\n")
	b.does(env(), run.OK, "disabled O/App\n", "", "disable", "O/App")
	b.holds(trains+"/o/app/enabled", "-")
	b.holds(trains+"/o/app/block", "-")
	b.does(env(), run.Nothing, "", "hopper: o/app isn't enabled.\n", "disable", "o/app")

	const wrong = "couldn't look for the local checkout: fix what hopper where O/App says, before its first train.\n"
	b.write(".config/hopper/config", "checkout.o/app="+dir+"/gone\n")
	b.does(env(), run.OK, enabled+wrong, "hopper: the checkout set for O/App in "+config+" doesn't exist: "+dir+"/gone\n", "enable", "O/App")
	b.write("git/app/x", "")
	b.write(".config/hopper/config", "checkout.o/app=~/git/app\n")
	found := enabled + "checkout: " + dir + "/git/app\nrelease folder: " + dir + "/git/app-train\n"
	b.does(env(), run.OK, found, "", "enable", "O/App")
	b.write("old-train/x", "")
	b.write(trains+"/o/app/runs/20261210-1/state.json", `{"worktree": "`+dir+`/old-train"}`)
	b.does(env(), run.OK, found, "hopper: o/app's last train, 20261210-1, was built in "+dir+"/old-train, but this would build in "+dir+
		"/git/app-train. Set checkout.o/app="+dir+"/old in "+config+", or rename the old folder to change it for good.\n", "enable", "O/App")
	b.write("two\nlines/x", "")
	if err := os.Symlink(dir+"/two\nlines", "link"); err != nil {
		t.Fatal(err)
	}
	b.write(".config/hopper/config", "checkout.o/app=~/link\n")
	b.does(env(), run.OK, enabled+wrong, "hopper: the checkout of O/App has a line end in its path, which hopper can't use; rename the folder.\n", "enable", "O/App")
	e := env()
	e.Getenv = func(name string) string { return map[string]string{"XDG_STATE_HOME": dir + "/state"}[name] }
	b.does(e, run.OK, enabled+wrong, "hopper: neither XDG_CONFIG_HOME nor HOME is set, so there is no place for hopper's config; set HOME\n", "enable", "O/App")

	// Only merged, with nothing for the guard to block.
	b.write("settings", mergeOnly)
	b.does(env(), run.OK, enabled+wrong, "hopper: the checkout of O/App has a line end in its path, which hopper can't use; rename the folder.\n", "enable", "O/App")
	b.holds(trains+"/o/app/block", "")
}

// mergeOnly are settings with nowhere to deploy and no guard.
const mergeOnly = `{"version": 1, "lanes": {"count": 1, "reviewers": ["codex"]}, "trains": {"cars_per_train": 5, "every_hours": 3, "per_day": 10},
  "windows": {"timezone": "UTC", "open": [{"days": ["mon"], "from": "09:00", "to": "17:00"}]},
  "tests": [["true"]], "ci": {"required": ["test"]}, "deploy": {"none": true}, "exclusions": {}}`

func TestEnableRefuses(t *testing.T) {
	b := newBox(t)
	_, env := b.home()
	refused := func(stderr string) {
		t.Helper()
		b.does(env(), run.Error, "", stderr, "enable", "o/app")
		b.holds("state", "-")
	}
	b.write("settings", `{"a": 1}`)
	if code := Run(t.Context(), []string{"enable", "o/app"}, env()); code != run.Error ||
		!strings.HasPrefix(b.stderr.String(), `hopper: o/app's .hopper/conductor.json on main isn't valid: settings: unknown key "a";settings: missing `) ||
		strings.Count(b.stderr.String(), "\n") != 1 {
		t.Errorf("got %d, %s", code, &b.stderr)
	}
	b.write("settings", "5")
	refused("hopper: o/app's .hopper/conductor.json on main isn't valid: the settings must be a JSON object\n")
	b.write("settings.err", "reset\n")
	refused("hopper: couldn't read .hopper/conductor.json from o/app. Check your network and gh auth status.\n")
	b.write("settings.err", "gh: Not Found (HTTP 404)\n")
	refused("hopper: o/app has no .hopper/conductor.json on main. Commit one first; see docs/conductor.md.\n")
	b.write("branch.err", "gh says why\n")
	refused("gh says why\nhopper: can't read o/app's default branch. Check the repo and gh auth status.\n")
	t.Setenv("PATH", "")
	refused("hopper: gh is needed (https://cli.github.com).\n")
}

func TestBlock(t *testing.T) {
	b := newBox(t)
	ask := func(stdin string, args ...string) int {
		env := b.env()
		env.Stdin = strings.NewReader(stdin)
		return RunBlock(t.Context(), args, env)
	}
	text, err := os.ReadFile("settings")
	if err != nil {
		t.Fatal(err)
	}
	if code := ask(string(text)); code != run.OK || b.stdout.String() != "bin/deploy\nkamal deploy\n" {
		t.Errorf("got %d, %q", code, &b.stdout)
	}
	// Nothing on stdout, and an exit code: the gate then keeps the list it has.
	if code := ask("nope"); code != run.Error || b.stdout.Len() > 0 {
		t.Errorf("without settings: %d, %q", code, &b.stdout)
	}
	if code := ask("", "x"); code != run.Usage {
		t.Errorf("with an argument: %d", code)
	}
}
