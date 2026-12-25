package health

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/holtonma/hopper/cli/internal/clock"
	"github.com/holtonma/hopper/cli/internal/jsontext"
	"github.com/holtonma/hopper/cli/internal/machine"
	"github.com/holtonma/hopper/cli/internal/run"
)

// box is a HOME of its own, with a /proc and filesystems of its own, and a time set by HOPPER_NOW.
type box struct {
	dir  string
	proc string
	set  map[string]string
	free map[string]machine.Space
}

func newBox(t *testing.T) *box {
	t.Helper()
	dir := t.TempDir()
	b := &box{dir: dir, proc: dir + "/proc", set: map[string]string{
		"HOME": dir + "/h", "XDG_STATE_HOME": dir + "/state", "XDG_CONFIG_HOME": dir + "/config",
		"TMPDIR": dir + "/tmp", "HOPPER_NOW": "1000000", "HOPPER_HOME": "/opt/hopper", "PATH": dir + "/bin",
	}, free: map[string]machine.Space{
		dir + "/h":   {Free: 50, Total: 100, Dev: 1},
		dir + "/tmp": {Free: 50, Total: 100, Dev: 1},
	}}
	for _, d := range []string{"h", "tmp", "bin", "proc"} {
		if err := os.MkdirAll(dir+"/"+d, 0o777); err != nil {
			t.Fatal(err)
		}
	}
	b.write(t, "proc/loadavg", "1.00 1.00 1.00 1/100 1\n")
	b.write(t, "proc/uptime", "100000.00 1.00\n")
	b.write(t, "proc/pressure/io", "some avg10=0.00 avg60=2.00 avg300=0.00 total=0\n")
	reader = func() machine.Reader {
		return machine.Reader{Proc: b.proc, Threads: 4, Statfs: func(path string) (machine.Space, error) {
			if s, ok := b.free[path]; ok {
				return s, nil
			}
			return machine.Space{}, fs.ErrNotExist
		}}
	}
	hostname = func() (string, error) { return "box.example.com", nil }
	onMac = func(context.Context) bool { return false }
	t.Cleanup(func() { reader, hostname, onMac = machine.Real, os.Hostname, launchdOnMac })
	return b
}

var launchdOnMac = onMac

func (b *box) write(t *testing.T, name, text string) {
	t.Helper()
	path := filepath.Join(b.dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o777); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o666); err != nil {
		t.Fatal(err)
	}
}

func (b *box) config(t *testing.T, text string) { b.write(t, "config/hopper/config", text) }

// process puts a process in the box's /proc: its name, parent, age in seconds and CPU ticks.
func (b *box) process(t *testing.T, pid, parent int, comm string, age float64, ticks int, env string) {
	t.Helper()
	start := int((100000 - age) * machine.TicksPerSecond)
	fields := []string{strconv.Itoa(pid), "(" + comm + ")", "S", strconv.Itoa(parent)}
	for len(fields) < 13 {
		fields = append(fields, "0")
	}
	fields = append(fields, strconv.Itoa(ticks), "0", "0", "0", "0", "0", "0", "0", strconv.Itoa(start), "0")
	dir := "proc/" + strconv.Itoa(pid)
	b.write(t, dir+"/stat", strings.Join(fields, " ")+"\n")
	b.write(t, dir+"/cmdline", comm+"\x00")
	b.write(t, dir+"/environ", env)
}

func (b *box) at(seconds int64) {
	b.set["HOPPER_NOW"] = strconv.FormatInt(1000000+seconds, 10)
}

func (b *box) env(stdout, stderr *strings.Builder) run.Env {
	return run.Env{Getenv: func(name string) string { return b.set[name] }, Stdin: strings.NewReader(""),
		Stdout: stdout, Stderr: stderr, Clock: instant()}
}

// instant is a clock whose waits end at once.
func instant() clock.Clock {
	return clock.Clock{Now: func() time.Time { return time.Unix(1000000, 0) }, Sleep: func(ctx context.Context, _ time.Duration) error {
		return ctx.Err()
	}}
}

func (b *box) run(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	var stdout, stderr strings.Builder
	code := Run(context.Background(), args, b.env(&stdout, &stderr))
	return code, stdout.String(), stderr.String()
}

func (b *box) events(t *testing.T) []string {
	t.Helper()
	text, err := os.ReadFile(b.dir + "/state/hopper/events.jsonl")
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSuffix(string(text), "\n"), "\n")
}

func TestCheckWritesEachEventOnce(t *testing.T) {
	b := newBox(t)
	b.config(t, "health.load_minutes=2\n")
	b.write(t, "proc/loadavg", "9.00 1.00 1.00 1/100 1\n") // over 8 on 4 threads
	for i := int64(0); i <= 4; i++ {
		b.at(i * 60)
		code, out, errs := b.run(t, "check")
		want := ""
		if i == 2 {
			want = "Load on box has been over 8 (2 × 4 threads) for 2 minutes: 9 now.\n"
		}
		if code != 0 || out != want || errs != "" {
			t.Fatalf("check %d: %d, %q, %q", i, code, out, errs)
		}
	}
	b.write(t, "proc/loadavg", "2.00 1.00 1.00 1/100 1\n")
	b.at(300)
	if code, out, _ := b.run(t, "check"); code != 0 || out != "Load on box is back under 8: 2 now, after 3m.\n" {
		t.Fatalf("cleared: %d, %q", code, out)
	}
	lines := b.events(t)
	if len(lines) != 2 {
		t.Fatalf("events: %q", lines)
	}
	first := jsontext.ParseObject([]byte(lines[0]))
	second := jsontext.ParseObject([]byte(lines[1]))
	if first.Get("kind") != "health" || second.Get("kind") != "health-cleared" || first.Get("machine") != "box" ||
		first.Get("time") != "1970-01-12T13:46:40Z" || second.Get("measure") != "load" {
		t.Errorf("events: %q", lines)
	}
}

func TestCheckRunsNothingAndWritesOnlyItsOwn(t *testing.T) {
	b := newBox(t)
	t.Setenv("PATH", b.dir+"/bin") // what the program itself would search, not only its env
	// Every program it could run logs that it ran.
	for _, name := range []string{"uname", "launchctl", "systemctl", "ps", "kill", "df", "hopper", "go", "sh", "bash"} {
		b.write(t, "bin/"+name, "#!/bin/sh\necho "+name+" >>"+b.dir+"/ran\n")
		if err := os.Chmod(b.dir+"/bin/"+name, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	b.free[b.dir+"/h"] = machine.Space{Free: 1, Total: 100, Dev: 1} // a problem: an event is written
	before := tree(t, b.dir)
	for _, args := range [][]string{{"check"}, {}, {"--json"}} {
		if code, _, errs := b.run(t, args...); code != 0 {
			t.Fatalf("%v: %d %s", args, code, errs)
		}
	}
	if _, err := os.Stat(b.dir + "/ran"); err == nil {
		text, _ := os.ReadFile(b.dir + "/ran")
		t.Errorf("it ran: %s", text)
	}
	var changed []string
	for name, size := range tree(t, b.dir) {
		if old, was := before[name]; !was || old != size {
			changed = append(changed, name)
		}
	}
	slices.Sort(changed)
	if want := []string{"state/hopper/events.jsonl", "state/hopper/health/state.json"}; !slices.Equal(changed, want) {
		t.Errorf("changed %q, want %q", changed, want)
	}
}

// tree is the files under dir, with their sizes.
func tree(t *testing.T, dir string) map[string]int64 {
	t.Helper()
	all := map[string]int64{}
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, path)
		all[rel] = info.Size()
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return all
}

func TestStatus(t *testing.T) {
	b := newBox(t)
	b.config(t, "root="+b.dir+"/git\nhealth.disk="+b.dir+"/gone\nslots=2\n")
	code, out, errs := b.run(t)
	want := `Health of box:
  Load: 1 on 4 threads (a problem over 8 for 10 minutes)
  Waiting on the disk: 2% (a problem over 40% for 5 minutes); on CPU: not measured here; on memory: not measured here
  Free space: 50% ` + b.dir + `/h, ` + b.dir + `/gone not found (warn under 15%, urgent under 5%)
No problems are open.
The health check has never run here, so nothing tells the desk about problems; hopper health install runs it every minute.
Build slots: 0 of 2 in use, 0 waiting.
  slot 1  free
  slot 2  free
`
	if code != 0 || out != want || errs != "" {
		t.Fatalf("status: %d %q\n%s\nwant\n%s", code, errs, out, want)
	}

	// After checks: the problems, and who used the CPU since the last one.
	b.config(t, "slots=1\nhealth.long_minutes=1\n")
	b.process(t, 10, 1, "claude", 900, 0, "REX_PAIR_LANE=3\x00")
	b.process(t, 20, 10, "cargo", 900, 0, "REX_PAIR_LANE=3\x00")
	b.run(t, "check")
	b.at(60)
	b.process(t, 20, 10, "cargo", 900, 3000, "REX_PAIR_LANE=3\x00")
	if code, out, _ := b.run(t, "check"); code != 0 || !strings.Contains(out, "lane-3's job on box has run for 15m") {
		t.Fatalf("check: %d %q", code, out)
	}
	b.at(90)
	b.write(t, "proc/uptime", "100030.00 1.00\n")
	b.process(t, 20, 10, "cargo", 900, 4500, "REX_PAIR_LANE=3\x00") // the same process: it started at the same time
	_, out, _ = b.run(t)
	for _, line := range []string{
		"  Most CPU since the last check: lane-3: cargo (100%)\n",
		"Problems:\n  long, for 30s: lane-3's job on box has run for 15m and is still busy: cargo (job pid 20).\n",
		"Build slots: 0 of 1 in use, 0 waiting.\n",
	} {
		if !strings.Contains(out, line) {
			t.Errorf("no %q in\n%s", line, out)
		}
	}
	if strings.Contains(out, "health check") {
		t.Errorf("a recent check is called old:\n%s", out)
	}
	_, out, _ = b.run(t, "--json")
	o := jsontext.ParseObject([]byte(out))
	if o == nil || o.Get("machine") != "box" || o.Get("checked") == nil || jsontext.Compact(o.Get("problems")) == "[]" ||
		jsontext.Compact(o.Get("top")) != `[{"lane":"lane-3","pid":20,"command":"cargo","dir":"","share":100}]` {
		t.Fatalf("JSON:\n%s", out)
	}
	problem := jsontext.Compact(o.Get("problems"))
	if want := `[{"measure":"long","level":"warn","value":15,"limit":1,"lane":"lane-3","pid":20,"command":"cargo","dir":"","since":1000060}]`; problem != want {
		t.Errorf("problems %s, want %s", problem, want)
	}
	if got := jsontext.Compact(o.Get("pressure")); got != `{"io":2,"cpu":null,"memory":null}` {
		t.Errorf("pressure %s", got)
	}
	if got := jsontext.Compact(o.Get("slots")); !strings.HasPrefix(got, `{"limit":1,`) {
		t.Errorf("slots %s", got)
	}

	// A check long ago.
	b.at(600)
	if _, out, _ := b.run(t); !strings.Contains(out, "The health check last ran 9m ago; hopper health install runs it every minute.\n") {
		t.Errorf("old check:\n%s", out)
	}
}

func TestStatusWithBadSlots(t *testing.T) {
	b := newBox(t)
	b.config(t, "slots=many\n")
	reader = func() machine.Reader { return machine.Reader{Proc: b.dir + "/none", Threads: 2, Statfs: b.statfsNone} }
	code, out, _ := b.run(t)
	if code != 0 || !strings.Contains(out, "Load: not measured here on 2 threads") ||
		!strings.Contains(out, "Build slots: slots=many in") || !strings.Contains(out, "Free space:  (warn") {
		t.Errorf("%d\n%s", code, out)
	}
	_, out, _ = b.run(t, "--json")
	o := jsontext.ParseObject([]byte(out))
	if o.Get("slots") != nil || o.Get("load") != nil || o.Get("checked") != nil {
		t.Errorf("JSON:\n%s", out)
	}
}

func (b *box) statfsNone(string) (machine.Space, error) { return machine.Space{}, fs.ErrNotExist }

func TestBadLimits(t *testing.T) {
	for config, want := range map[string]string{
		"health.io=abc\n":                           "health.io=abc in %s must be a percentage above 0 and at most 100; fix it there.",
		"health.io=0\n":                             "health.io=0 in %s must be a percentage above 0 and at most 100",
		"health.load=-1\n":                          "health.load=-1 in %s must be a number above 0",
		"health.load=NaN\n":                         "health.load=NaN in %s must be",
		"health.disk_warn=101\n":                    "health.disk_warn=101 in %s must be a percentage from 0 to 100",
		"health.load_minutes=61\n":                  "health.load_minutes=61 in %s must be a whole number of minutes from 1 to 60",
		"health.io_minutes=0\n":                     "health.io_minutes=0 in %s must be a whole number",
		"health.long_minutes=1.5\n":                 "health.long_minutes=1.5 in %s must be a whole number of minutes from 1 to 10080",
		"health.disk_urgent=20\n":                   "health.disk_urgent (20) in %s must be below health.disk_warn (15); fix it there.",
		"health.disk_warn=4\nhealth.disk_urgent=\n": "health.disk_urgent (5) in %s must be below health.disk_warn (4)",
	} {
		b := newBox(t)
		b.config(t, config)
		for _, args := range [][]string{{"check"}, {}} {
			code, _, errs := b.run(t, args...)
			if code != 1 || !strings.Contains(errs, strings.Replace(want, "%s", b.dir+"/config/hopper/config", 1)) {
				t.Errorf("%q %v: %d %s", config, args, code, errs)
			}
		}
	}
}

func TestLimitsFromTheConfig(t *testing.T) {
	b := newBox(t)
	b.config(t, "health.load=1.5\nhealth.load_minutes=3\nhealth.io=25\nhealth.io_minutes=2\nhealth.disk_warn=30\n"+
		"health.disk_urgent=10\nhealth.long_minutes=600\nhealth.disk=~/data\nhealth.disk=/srv\nhealth.agent=aider\n")
	_, out, _ := b.run(t, "--json")
	limits := jsontext.Compact(jsontext.ParseObject([]byte(out)).Get("limits"))
	if want := `{"load":1.5,"load_minutes":3,"io":25,"io_minutes":2,"disk_warn":30,"disk_urgent":10,"long_minutes":600}`; limits != want {
		t.Errorf("limits %s", limits)
	}
	disks := jsontext.Compact(jsontext.ParseObject([]byte(out)).Get("disks"))
	if want := `[{"path":"` + b.dir + `/h","found":true,"free":50},{"path":"` + b.dir + `/h/data","found":false},{"path":"/srv","found":false}]`; disks != want {
		t.Errorf("disks %s", disks)
	}
}

func TestStateThatCantBeRead(t *testing.T) {
	b := newBox(t)
	b.write(t, "state/hopper/health/state.json", "{")
	code, _, errs := b.run(t, "check")
	if code != 0 || !strings.Contains(errs, "health/state.json, so the health check starts again from nothing.") {
		t.Errorf("%d %s", code, errs)
	}
	text, err := os.ReadFile(b.dir + "/state/hopper/health/state.json")
	if err != nil || !strings.HasPrefix(string(text), `{"samples":[`) {
		t.Errorf("state %s, %v", text, err)
	}
}

func TestCheckCantWrite(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root can write anywhere")
	}
	b := newBox(t)
	b.write(t, "state/hopper/health", "a file, not a folder")
	if code, _, errs := b.run(t, "check"); code != 1 || !strings.Contains(errs, "can't create "+b.dir+"/state/hopper/health") {
		t.Errorf("a file: %d %s", code, errs)
	}
	b = newBox(t)
	if err := os.MkdirAll(b.dir+"/state/hopper/health", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(b.dir+"/state/hopper/health", 0o555); err != nil {
		t.Fatal(err)
	}
	if code, _, errs := b.run(t, "check"); code != 1 || !strings.Contains(errs, "can't take the lock in") {
		t.Errorf("read-only: %d %s", code, errs)
	}
	if err := os.Chmod(b.dir+"/state/hopper/health", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(b.dir+"/state/hopper/health/state.json", 0o755); err != nil {
		t.Fatal(err)
	}
	if code, _, errs := b.run(t, "check"); code != 1 || !strings.Contains(errs, "can't write "+b.dir+"/state/hopper/health/state.json") {
		t.Errorf("a folder in the way: %d %s", code, errs)
	}
}

func TestAnotherCheckHoldsTheLock(t *testing.T) {
	b := newBox(t)
	b.write(t, "state/hopper/health/check.lock/pid."+strconv.Itoa(os.Getppid()), "")
	if code, _, errs := b.run(t, "check"); code != 1 || !strings.Contains(errs, "another hopper health check has run for over 30 seconds") {
		t.Errorf("%d %s", code, errs)
	}
}

func TestWithoutAHome(t *testing.T) {
	b := newBox(t)
	delete(b.set, "XDG_CONFIG_HOME")
	delete(b.set, "HOME")
	if code, _, errs := b.run(t, "check"); code != 1 || !strings.Contains(errs, "set HOME") {
		t.Errorf("no config: %d %s", code, errs)
	}
	b.set["XDG_CONFIG_HOME"] = b.dir + "/config"
	delete(b.set, "XDG_STATE_HOME")
	for _, args := range [][]string{{"check"}, {}, {"install"}, {"install", "--dry-run"}} {
		if code, _, errs := b.run(t, args...); code != 1 || errs == "" {
			t.Errorf("%v without a state folder: %d %s", args, code, errs)
		}
	}
	b.set["HOPPER_NOW"] = "soon"
	b.set["XDG_STATE_HOME"] = b.dir + "/state"
	if code, _, errs := b.run(t, "check"); code != 1 || !strings.Contains(errs, "HOPPER_NOW must be") {
		t.Errorf("a bad time: %d %s", code, errs)
	}
}

func TestHostname(t *testing.T) {
	newBox(t)
	if host() != "box" {
		t.Errorf("host = %s", host())
	}
	hostname = func() (string, error) { return "", errors.New("no name") }
	if host() != "this machine" {
		t.Errorf("host without a name = %s", host())
	}
}

func TestArguments(t *testing.T) {
	b := newBox(t)
	for _, args := range [][]string{{"--yaml"}, {"check", "now"}, {"install", "--now"}, {"uninstall", "x"}, {"--json", "x"}} {
		if code, _, errs := b.run(t, args...); code != 2 || !strings.Contains(errs, "usage") {
			t.Errorf("%v: %d %s", args, code, errs)
		}
	}
}

func TestInstall(t *testing.T) {
	b := newBox(t)
	b.set["TZ"] = "Europe/Oslo"
	code, out, _ := b.run(t, "install")
	for _, part := range []string{
		"ExecStart=\"/opt/hopper/bin/hopper\" health check\n",
		"Environment=\"PATH=/opt/hopper/bin:",
		"Environment=\"XDG_STATE_HOME=" + b.dir + "/state\"\n",
		"Environment=\"TZ=Europe/Oslo\"\n",
		"OnCalendar=*:*:00\nAccuracySec=1s\n",
		"systemctl --user enable --now hopper-health.timer",
		"WantedBy=timers.target\n",
	} {
		if code != 0 || !strings.Contains(out, part) {
			t.Errorf("no %q in\n%s", part, out)
		}
	}
	if code, _, errs := b.run(t, "uninstall"); code != 3 || !strings.Contains(errs, "systemctl --user disable --now hopper-health.timer") {
		t.Errorf("uninstall on Linux: %d %s", code, errs)
	}

	onMac = func(context.Context) bool { return true }
	code, out, _ = b.run(t, "install", "--dry-run")
	for _, part := range []string{
		"<key>Label</key><string>com.github.holtonma.hopper.health</string>",
		"<string>/opt/hopper/bin/hopper</string><string>health</string><string>check</string>",
		"<key>StartInterval</key><integer>60</integer>",
		"<key>XDG_CONFIG_HOME</key><string>" + b.dir + "/config</string>",
		"<key>StandardOutPath</key><string>" + b.dir + "/state/hopper/health.log</string>",
	} {
		if code != 0 || !strings.Contains(out, part) {
			t.Errorf("no %q in\n%s", part, out)
		}
	}
	if code, _, errs := b.run(t, "uninstall"); code != 3 || !strings.Contains(errs, "the health agent isn't installed.") {
		t.Errorf("uninstall on a Mac: %d %s", code, errs)
	}
	delete(b.set, "HOPPER_HOME")
	if code, _, errs := b.run(t, "install"); code != 1 || errs != "hopper: can't tell where hopper is installed; run this as hopper health install.\n" {
		t.Errorf("without HOPPER_HOME: %d %q", code, errs)
	}
}
