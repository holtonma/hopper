package trainstate

import (
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/holtonma/hopper/cli/internal/jsontext"
)

func TestStopped(t *testing.T) {
	b := newBox(t)
	env := b.env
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
	env := b.env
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
			env := b.env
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

func TestWorking(t *testing.T) {
	b := newBox(t)
	const lock = "locked/train.lock"
	wants := func(want string) {
		t.Helper()
		if got := jsontext.Compact(Working(t.Context(), "locked")); got != want {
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
	b.gone(lock + "/pid." + one)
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
	here, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", here+"/bin:"+os.Getenv("PATH"))
	b.write("bin/ps", "#!/bin/sh\n[ \"$*\" = '-o lstart= -p 7' ] && [ \"$LC_ALL$TZ\" = CUTC ] || exit 1\nprintf 'Wed Jan  6 10:00:00 2027    \\n'\n")
	if got, want := ProcIDOn(t.Context(), "darwin", "7"), "ps Wed Jan 6 10:00:00 2027 "; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	// This machine's way: on macOS the ps above, which only knows pid 7.
	if got, want := ProcID(t.Context(), strconv.Itoa(os.Getpid())), procID(t.Context(), runtime.GOOS, strconv.Itoa(os.Getpid())); got != want {
		t.Errorf("this process is %q, want %q", got, want)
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
	env := b.env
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

func TestTrainIDs(t *testing.T) {
	b := newBox(t)
	want := []string{"20261209-11", "20261210", "20261210-x", "20261210-2", "20261210-10", "20261210-10b", "20261211-1"}
	for _, id := range want {
		b.write("repo-dir/runs/"+id+"/x", "")
	}
	b.write("repo-dir/runs/20270101-1", "a file")
	if got := IDs("repo-dir"); !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
	if got := IDs("nowhere"); got != nil {
		t.Errorf("without trains: %q", got)
	}
}

// Holder is train_holder: the live process with a mark, hopper before the command it runs; a mark whose process is
// another of the same kind now is cleared, and one of another kind is left.
func TestHolder(t *testing.T) {
	b := newBox(t)
	const lock = "held/train.lock"
	holds := func(want string) {
		t.Helper()
		got := "null"
		if note := Holder(t.Context(), lock, "1"); note != nil {
			got = jsontext.Compact(note.Get("pid"))
		}
		if got != want {
			t.Errorf("the holder is %s, want %s", got, want)
		}
	}
	holds("null") // no folder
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
	one, two := pids[0], pids[1]
	id := func(pid string) string { return procID(t.Context(), runtime.GOOS, pid) }
	if id(one) == "" {
		t.Fatal("this machine can't tell one process from another")
	}
	note := func(pid, proc, more string) {
		b.write(lock+"/pid."+pid, `{"pid":`+pid+`,"proc":"`+proc+`"`+more+`}`)
	}
	// Nothing that counts: not a mark, its own, a dead process, no note, no proc.
	b.write(lock+"/other", "")
	b.write(lock+"/pid.1", `{"pid":1,"proc":"x"}`)
	b.write(lock+"/pid.999999999", `{"pid":999999999,"proc":"x"}`)
	b.write(lock+"/pid."+one, "")
	b.write(lock+"/pid."+two, `{"pid":`+two+`}`)
	holds("null")
	// The command counts alone; hopper comes first.
	note(one, id(one), `,"command":true`)
	holds(one)
	note(two, id(two), `,"command":false`)
	holds(two)
	// Another process of the same kind has one's pid now: its mark goes. One of another kind stays, and doesn't hold.
	note(one, id(one)+"1", "")
	note(two, "other kind", "")
	holds("null")
	if _, err := os.Stat(lock + "/pid." + one); !os.IsNotExist(err) {
		t.Errorf("the mark of a process that is gone is there: %v", err)
	}
	if _, err := os.Stat(lock + "/pid." + two); err != nil {
		t.Errorf("the mark of another kind went: %v", err)
	}
}

// Running: the record's pid lives and started when the record says; anything else is a record of a process that is gone.
func TestRunning(t *testing.T) {
	parent := strconv.Itoa(os.Getppid())
	started := ProcessStarted(t.Context(), parent)
	for text, want := range map[string]bool{
		`{}`:                                 false,
		`{"pid": "5"}`:                       false,
		`{"pid": 0, "started": "s"}`:         false,
		`{"pid": 999999999, "started": "s"}`: false,
		`{"pid": ` + parent + `}`:            false,
		`{"pid": ` + parent + `, "started": "not then"}`:        false,
		`{"pid": ` + parent + `, "started": "` + started + `"}`: started != "",
	} {
		record := jsontext.ParseObject([]byte(text))
		if record == nil {
			t.Fatalf("%s doesn't parse", text)
		}
		if got := Running(t.Context(), record); got != want {
			t.Errorf("%s: %v", text, got)
		}
	}
}
