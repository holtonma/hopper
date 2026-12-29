package health

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/holtonma/hopper/cli/internal/jsontext"
	"github.com/holtonma/hopper/cli/internal/machine"
)

func f(v float64) *float64 { return &v }

// at is a sample at a time, with a load on 4 threads; the rest is fine.
func at(t int64, load float64) Sample {
	return Sample{At: t, Threads: 4, Load: f(load), IO: f(1)}
}

// steps runs samples through decide, one at a time, and returns the changes of each.
func steps(t *testing.T, l Limits, samples ...Sample) (State, [][]change) {
	t.Helper()
	var st State
	var all [][]change
	for _, s := range samples {
		var changes []change
		st, changes = decide(st, s, Processes{}, l, "box")
		all = append(all, changes)
	}
	return st, all
}

func kinds(changes []change) []string {
	var k []string
	for _, c := range changes {
		k = append(k, c.kind+" "+c.p.Measure)
	}
	return k
}

func every(from, to, step int64, value float64) []Sample {
	var s []Sample
	for t := from; t <= to; t += step {
		s = append(s, at(t, value))
	}
	return s
}

func TestLoadForTenMinutes(t *testing.T) {
	// Over 8 (2 × 4 threads) from 0 on, every minute: a problem at 600, not at 540.
	samples := every(0, 600, 60, 9)
	_, all := steps(t, Defaults, samples...)
	for i, changes := range all[:len(all)-1] {
		if len(changes) != 0 {
			t.Errorf("at %d: %v", samples[i].At, kinds(changes))
		}
	}
	last := all[len(all)-1]
	if !slices.Equal(kinds(last), []string{"health load"}) {
		t.Fatalf("at 600: %v", kinds(last))
	}
	want := "Load on box has been over 8 (2 × 4 threads) for 10 minutes: 9 now."
	if last[0].text != want {
		t.Errorf("text %q, want %q", last[0].text, want)
	}

	// Once, then the first sample under the limit ends it.
	samples = append(samples, at(660, 9), at(720, 12), at(780, 7.9), at(840, 9))
	st, all := steps(t, Defaults, samples...)
	for i, want := range [][]string{nil, nil, {"health-cleared load"}, nil} {
		if got := kinds(all[11+i]); !slices.Equal(got, want) {
			t.Errorf("at %d: %v, want %v", samples[11+i].At, got, want)
		}
	}
	if c := all[13][0]; c.text != "Load on box is back under 8: 7.9 now, after 3m." {
		t.Errorf("cleared: %q", c.text)
	}
	if len(st.Open) != 0 {
		t.Errorf("open: %+v", st.Open)
	}
}

func TestOneSpikeIsNothing(t *testing.T) {
	_, all := steps(t, Defaults, at(0, 1), at(60, 100), at(120, 1))
	for _, changes := range all {
		if len(changes) != 0 {
			t.Errorf("%v", kinds(changes))
		}
	}
}

func TestAMissedCheckStartsTheCountAgain(t *testing.T) {
	samples := append(every(0, 300, 60, 9), every(500, 1100, 60, 9)...) // 300 to 500: no check
	_, all := steps(t, Defaults, samples...)
	for i, changes := range all {
		want := []string(nil)
		if samples[i].At == 1100 {
			want = []string{"health load"}
		}
		if !slices.Equal(kinds(changes), want) {
			t.Errorf("at %d: %v, want %v", samples[i].At, kinds(changes), want)
		}
	}
}

func TestATimerALittleLate(t *testing.T) {
	// 595 seconds from the first sample is close enough to 10 minutes; 589 isn't.
	_, all := steps(t, Defaults, append(every(0, 540, 60, 9), at(589, 9))...)
	if last := all[len(all)-1]; len(last) != 0 {
		t.Errorf("at 589: %v", kinds(last))
	}
	_, all = steps(t, Defaults, append(every(0, 540, 60, 9), at(595, 9))...)
	if last := all[len(all)-1]; len(last) != 1 {
		t.Errorf("at 595: %v", kinds(last))
	}
}

func TestNotMeasuredIsNotOver(t *testing.T) {
	none := func(t int64) Sample { return Sample{At: t, Threads: 4} }
	_, all := steps(t, Defaults, none(0), none(300), none(600))
	for _, changes := range all {
		if len(changes) != 0 {
			t.Errorf("%v", kinds(changes))
		}
	}
	// An open problem stays open while it isn't measured.
	st, _ := steps(t, Defaults, every(0, 600, 60, 9)...)
	st, changes := decide(st, none(660), Processes{}, Defaults, "box")
	if len(changes) != 0 || len(st.Open) != 1 {
		t.Errorf("not measured: %v, %+v", kinds(changes), st.Open)
	}
}

func TestOldSamplesAreDropped(t *testing.T) {
	st, _ := steps(t, Defaults, every(0, 5000, 60, 1)...)
	if first := st.Samples[0].At; first < st.Checked()-keep || first > st.Checked()-keep+60 {
		t.Errorf("kept a sample from %d", first)
	}
	// Two checks in one second: the later one is kept.
	st, _ = steps(t, Defaults, at(10, 1), at(10, 2))
	if len(st.Samples) != 1 || *st.Samples[0].Load != 2 {
		t.Errorf("samples: %+v", st.Samples)
	}
	if st.Checked() != 10 || (State{}).Checked() != 0 {
		t.Errorf("Checked = %d", st.Checked())
	}
}

func TestWaitingOnTheDisk(t *testing.T) {
	io := func(t int64, v float64) Sample { s := at(t, 1); s.IO = f(v); return s }
	samples := []Sample{io(0, 50), io(60, 60), io(120, 45), io(180, 41), io(240, 40), io(300, 70), io(360, 39)}
	_, all := steps(t, Defaults, samples...)
	if got := kinds(all[5]); !slices.Equal(got, []string{"health io"}) {
		t.Fatalf("at 300: %v", got)
	}
	if want := "box has waited on its disk 70% of the time for 5 minutes (limit 40%)."; all[5][0].text != want {
		t.Errorf("text %q", all[5][0].text)
	}
	if got := kinds(all[6]); !slices.Equal(got, []string{"health-cleared io"}) {
		t.Fatalf("at 360: %v", got)
	}
	if want := "box waits on its disk 39% of the time now, under 40%, after 1m."; all[6][0].text != want {
		t.Errorf("text %q", all[6][0].text)
	}
}

func TestFreeSpace(t *testing.T) {
	disk := func(t int64, free float64) Sample {
		s := at(t, 1)
		s.Disks = []machine.Disk{{Path: "/home", Free: free, Found: true}, {Path: "/gone"}}
		return s
	}
	samples := []Sample{disk(0, 20), disk(60, 12), disk(120, 11), disk(180, 4), disk(240, 3), disk(300, 10), disk(360, 16)}
	st, all := steps(t, Defaults, samples...)
	want := [][]string{nil, {"health disk"}, nil, {"health disk"}, nil, nil, {"health-cleared disk"}}
	for i := range samples {
		if got := kinds(all[i]); !slices.Equal(got, want[i]) {
			t.Errorf("at %d: %v, want %v", samples[i].At, got, want[i])
		}
	}
	texts := []string{all[1][0].text, all[3][0].text, all[6][0].text}
	wantTexts := []string{
		"box has 12% free on the disk of /home (warn under 15%).",
		"box has 4% free on the disk of /home (urgent under 5%).",
		"box has 16% free again on the disk of /home, after 5m.",
	}
	if !slices.Equal(texts, wantTexts) {
		t.Errorf("texts:\n%q\nwant\n%q", texts, wantTexts)
	}
	if len(st.Open) != 0 {
		t.Errorf("open: %+v", st.Open)
	}
	// Going back and forth across the urgent limit says it once, and it stays urgent.
	st, all = steps(t, Defaults, disk(0, 4), disk(60, 10), disk(120, 4), disk(180, 10))
	if got := [][]string{kinds(all[0]), kinds(all[1]), kinds(all[2]), kinds(all[3])}; !reflect.DeepEqual(got,
		[][]string{{"health disk"}, nil, nil, nil}) {
		t.Errorf("back and forth: %v", got)
	}
	if len(st.Open) != 1 || st.Open[0].Level != "urgent" || st.Open[0].Limit != 5 {
		t.Errorf("open: %+v", st.Open)
	}
	// Urgent at once, then the path isn't watched any more.
	st, all = steps(t, Defaults, disk(0, 1))
	if all[0][0].p.Level != "urgent" || all[0][0].p.Limit != 5 {
		t.Errorf("urgent at once: %+v", all[0][0].p)
	}
	st, changes := decide(st, at(60, 1), Processes{}, Defaults, "box")
	if !slices.Equal(kinds(changes), []string{"health-cleared disk"}) || len(st.Open) != 0 {
		t.Fatalf("no longer watched: %v, %+v", kinds(changes), st.Open)
	}
	if changes[0].text != "box no longer watches the disk of /home, so its problem there is closed." {
		t.Errorf("text %q", changes[0].text)
	}
}

// pr is a process with an age in seconds and CPU ticks, on a machine up for uptime seconds.
func pr(pid, parent int, comm string, age float64, own uint64, args ...string) machine.Proc {
	return machine.Proc{Pid: pid, Parent: parent, Comm: comm, Start: uint64((uptime - age) * machine.TicksPerSecond),
		Own: own, Args: args, Command: strings.Join(append([]string{comm}, args...), " ")}
}

const uptime = 100000.0

func TestAgentsAndJobs(t *testing.T) {
	for _, c := range []struct {
		p    machine.Proc
		more []string
		want bool
	}{
		{pr(1, 0, "claude", 0, 0), nil, true},
		{pr(1, 0, "MainThread", 0, 0, "/usr/local/bin/codex", "exec"), nil, true},
		{pr(1, 0, "node", 0, 0, "node", "/opt/lib/node_modules/.bin/gemini"), nil, true},
		{pr(1, 0, "python3.12", 0, 0, "/usr/bin/python3.12", "/opt/agents/agy"), nil, true},
		{pr(1, 0, "node", 0, 0, "node", "--no-warnings", "/usr/local/bin/codex"), nil, true},
		{pr(1, 0, "python3", 0, 0, "python3", "-u", "/opt/agents/agy", "--fast"), nil, true},
		{pr(1, 0, "node", 0, 0, "node", "--no-warnings"), nil, false},
		{pr(1, 0, "node", 0, 0, "node", "server.js"), nil, false},
		{pr(1, 0, "node", 0, 0, "node"), nil, false},
		{pr(1, 0, "aider", 0, 0), []string{"aider"}, true},
		{pr(1, 0, "zsh", 0, 0, "zsh", "-c", "claude"), nil, false},
	} {
		if got := isAgent(c.p, c.more); got != c.want {
			t.Errorf("isAgent(%s %v) = %v", c.p.Comm, c.p.Args, got)
		}
	}

	procs := []machine.Proc{
		pr(1, 0, "systemd", uptime, 0),
		pr(10, 1, "claude", 9000, 0),
		pr(20, 10, "zsh", 8000, 0),     // a job
		pr(21, 20, "cargo", 8000, 0),   // in it
		pr(22, 21, "rustc", 10, 0),     // in it
		pr(30, 10, "htop", 9000, 0),    // a job too
		pr(40, 20, "claude", 100, 0),   // a subagent: not in the job
		pr(41, 40, "make", 50, 0),      // the subagent's own job
		pr(50, 1, "postgres", 9000, 0), // outside every job
		pr(60, 60, "odd", 9000, 0),     // its own parent
	}
	jobs, outside := group(procs, nil)
	got := map[int][]int{}
	for _, j := range jobs {
		for _, m := range j.members {
			got[j.root.Pid] = append(got[j.root.Pid], m.Pid)
		}
		slices.Sort(got[j.root.Pid])
	}
	want := map[int][]int{20: {20, 21, 22}, 30: {30}, 41: {41}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("jobs %v, want %v", got, want)
	}
	var out []int
	for _, p := range outside {
		out = append(out, p.Pid)
	}
	if !slices.Equal(out, []int{1, 10, 40, 50, 60}) {
		t.Errorf("outside: %v", out)
	}
}

// machineAt is the processes at a check, seconds after the first.
func machineAt(seconds float64, procs ...machine.Proc) Processes {
	moved := make([]machine.Proc, len(procs))
	for i, p := range procs {
		moved[i] = p
		moved[i].Start = p.Start // started at the same moment: only the machine is older
	}
	return Processes{List: moved, Uptime: uptime + seconds, OK: true}
}

func TestLongRunningJobs(t *testing.T) {
	l := Defaults
	agent := pr(10, 1, "claude", 9000, 0)
	idle := pr(30, 10, "htop", 9000, 500)
	root := pr(20, 10, "zsh", 7300, 100)
	root.Lane, root.Dir = "lane-2", "/work/app"
	busy := func(ticks uint64) machine.Proc {
		p := pr(21, 20, "cargo", 7300, ticks, "mutants")
		p.Lane, p.Dir = "lane-2", "/work/app/sub"
		return p
	}
	var st State
	check := func(at int64, ps Processes) []change {
		var changes []change
		st, changes = decide(st, Sample{At: at, Threads: 4}, ps, l, "box")
		return changes
	}
	// The first check has nothing to compare with.
	if c := check(1000, machineAt(0, agent, idle, root, busy(1000))); len(c) != 0 {
		t.Fatalf("first check: %v", kinds(c))
	}
	// A minute later cargo used 30 of 60 seconds: busy, and over 2 hours old. htop is as old, but idle.
	c := check(1060, machineAt(60, agent, idle, root, busy(4000)))
	if !slices.Equal(kinds(c), []string{"health long"}) {
		t.Fatalf("busy: %v", kinds(c))
	}
	want := "lane-2's job on box has run for 2h02m and is still busy: cargo mutants in /work/app/sub (job pid 20)."
	if c[0].text != want {
		t.Errorf("text %q, want %q", c[0].text, want)
	}
	if got := jsontext.Compact(c[0].more("box")); got != `{"machine":"box","measure":"long","level":"warn","value":122,"limit":120,`+
		`"lane":"lane-2","pid":20,"command":"cargo mutants","dir":"/work/app/sub"}` {
		t.Errorf("more: %s", got)
	}
	// Once only, busy or not.
	if c := check(1120, machineAt(120, agent, idle, root, busy(9000))); len(c) != 0 {
		t.Errorf("again: %v", kinds(c))
	}
	if c := check(1180, machineAt(180, agent, idle, root, busy(9000))); len(c) != 0 {
		t.Errorf("idle now: %v", kinds(c))
	}
	// Without processes measured it stays open.
	if c := check(1200, Processes{}); len(c) != 0 || len(st.Open) != 1 {
		t.Errorf("not measured: %v", kinds(c))
	}
	// Its agent ends, and the job goes on as init's child: still open.
	orphan := root
	orphan.Parent = 1
	if c := check(1210, machineAt(210, idle, orphan, busy(9000))); len(c) != 0 || len(st.Open) != 1 {
		t.Errorf("orphaned: %v", kinds(c))
	}
	st.Procs = nil
	// It ends with its job.
	c = check(1240, machineAt(240, agent, idle))
	if !slices.Equal(kinds(c), []string{"health-cleared long"}) || len(st.Open) != 0 {
		t.Fatalf("ended: %v", kinds(c))
	}
	if want := "lane-2's job on box has ended, 2h05m after it started: cargo mutants (job pid 20)."; c[0].text != want {
		t.Errorf("text %q", c[0].text)
	}
}

func TestAJobWithoutALane(t *testing.T) {
	agent := pr(10, 1, "claude", 9000, 0)
	root := pr(20, 10, "sleep", 9000, 0)
	var st State
	st, _ = decide(st, Sample{At: 0, Threads: 1}, machineAt(0, agent, root), Defaults, "box")
	root.Own = 600 // a tenth of a CPU: just busy
	_, c := decide(st, Sample{At: 60, Threads: 1}, machineAt(60, agent, root), Defaults, "box")
	if len(c) != 1 || c[0].text != "A job on box has run for 2h31m and is still busy: sleep (job pid 20)." {
		t.Errorf("%+v", c)
	}
}

func TestNoRateWithoutAGoodSnapshot(t *testing.T) {
	agent := pr(10, 1, "claude", 9000, 0)
	cargo := func(ticks uint64) machine.Proc { return pr(20, 10, "cargo", 9000, ticks) }
	for name, c := range map[string]struct {
		first, second int64
		up            float64
	}{
		"the same second":   {1000, 1000, 0},
		"after a gap":       {1000, 1240, 240},
		"after a reboot":    {1000, 1060, -5000},
		"a clock gone back": {1000, 990, 10},
	} {
		st, _ := decide(State{}, Sample{At: c.first}, machineAt(0, agent, cargo(0)), Defaults, "box")
		_, changes := decide(st, Sample{At: c.second}, machineAt(c.up, agent, cargo(100000)), Defaults, "box")
		if len(changes) != 0 {
			t.Errorf("%s: %v", name, kinds(changes))
		}
	}
}

func TestAnEndedChildIsNoSpike(t *testing.T) {
	agent := pr(10, 1, "claude", 9000, 0)
	parent := pr(20, 10, "zsh", 9000, 10)
	child := pr(21, 20, "cargo", 9000, 50000)
	st, _ := decide(State{}, Sample{At: 0}, machineAt(0, agent, parent, child), Defaults, "box")
	// The child ended, and its ticks moved into its parent's.
	parent.Reaped = 50000
	_, changes := decide(st, Sample{At: 60}, machineAt(60, agent, parent), Defaults, "box")
	if len(changes) != 0 {
		t.Errorf("a spike: %v", kinds(changes))
	}
}

func TestAPidGivenOutAgain(t *testing.T) {
	agent := pr(10, 1, "claude", 9000, 0)
	old := pr(20, 10, "cargo", 9000, 0)
	st, _ := decide(State{}, Sample{At: 0}, machineAt(0, agent, old), Defaults, "box")
	old.Own = 600
	st, changes := decide(st, Sample{At: 60}, machineAt(60, agent, old), Defaults, "box")
	if len(changes) != 1 {
		t.Fatalf("first: %v", kinds(changes))
	}
	// Pid 20 is now another process, started 30 seconds ago: a new job, too young for a problem.
	reused := pr(20, 10, "make", -30, 3000)
	_, changes = decide(st, Sample{At: 120}, machineAt(120, agent, reused), Defaults, "box")
	if !slices.Equal(kinds(changes), []string{"health-cleared long"}) {
		t.Errorf("reused: %v", kinds(changes))
	}
}

func TestWhoUsedTheMost(t *testing.T) {
	agent := pr(10, 1, "claude", 9000, 0)
	agent.Lane = "lane-1"
	root := pr(20, 10, "zsh", 9000, 0)
	root.Lane, root.Dir = "lane-2", "/w/app"
	worker := pr(21, 20, "cargo", 9000, 0, "test")
	worker.HasIO = true
	other := pr(50, 1, "postgres", 9000, 0)
	other.HasIO = true
	newer := pr(60, 1, "rg", -30, 600) // started after the snapshot: all its ticks count
	newer.HasIO, newer.IO = true, 1000
	before := machineAt(0, agent, root, worker, other)
	jobs, _ := group(before.List, nil)
	last := snapshot(0, before.Uptime, before.List, jobs)

	agent.Own, worker.Own, other.Own = 100, 2400, 300
	worker.IO = 9000
	other.IO = 0
	now := machineAt(60, agent, root, worker, other, newer)
	r, ok := since(last, 60, now.Uptime)
	if !ok {
		t.Fatal("no rate")
	}
	jobs, outside := group(now.List, nil)
	cpu := r.top(jobs, outside, false)
	want := []Who{
		{Lane: "lane-2", Pid: 20, Command: "cargo test", Dir: "/w/app", Share: 2400 * 100.0 / 3400},
		{Lane: "", Pid: 60, Command: "rg", Share: 600 * 100.0 / 3400},
		{Lane: "", Pid: 50, Command: "postgres", Share: 300 * 100.0 / 3400},
	}
	if !reflect.DeepEqual(cpu, want) {
		t.Errorf("CPU:\n%+v\nwant\n%+v", cpu, want)
	}
	io := r.top(jobs, outside, true)
	if len(io) != 2 || io[0].Pid != 20 || io[1].Pid != 60 || io[0].Share != 90 {
		t.Errorf("io: %+v", io)
	}
	if got := topText("Most CPU", cpu); got != " Most CPU: lane-2: cargo test in app (71%), pid 60: rg (18%), pid 50: postgres (9%)." {
		t.Errorf("text %q", got)
	}
	if topText("x", nil) != "" {
		t.Error("an empty top has a text")
	}
	// Nothing used: no top, and nothing divided by 0.
	if top := r.top(nil, []machine.Proc{pr(70, 1, "idle", 9000, 0)}, false); top != nil {
		t.Errorf("idle: %+v", top)
	}
}

func TestLoadEventNamesTheTop(t *testing.T) {
	agent := pr(10, 1, "claude", 9000, 0)
	worker := pr(20, 10, "cargo", 30, 0) // too young to be a long-running job
	l := Defaults
	l.LoadMinutes = 1
	st, _ := decide(State{}, at(0, 9), machineAt(0, agent, worker), l, "box")
	worker.Own = 6000
	_, changes := decide(st, at(60, 9), machineAt(60, agent, worker), l, "box")
	if len(changes) != 1 {
		t.Fatalf("%v", kinds(changes))
	}
	if want := "Load on box has been over 8 (2 × 4 threads) for 1 minute: 9 now. Most CPU: pid 20: cargo (100%)."; changes[0].text != want {
		t.Errorf("text %q", changes[0].text)
	}
	got := jsontext.Compact(changes[0].more("box"))
	if want := `{"machine":"box","measure":"load","level":"warn","value":9,"limit":8,"minutes":1,` +
		`"top":[{"lane":"","pid":20,"command":"cargo","dir":"","share":100}]}`; got != want {
		t.Errorf("more:\n%s\nwant\n%s", got, want)
	}
	cleared := change{kind: "health-cleared", p: Problem{Measure: "disk", Level: "warn", Value: 12, Limit: 15, Path: "/h"}, now: 30}
	if got := jsontext.Compact(cleared.more("box")); got != `{"machine":"box","measure":"disk","level":"warn","value":30,"limit":15,"path":"/h"}` {
		t.Errorf("cleared: %s", got)
	}
}

func TestNumbers(t *testing.T) {
	if one(41.25) != "41.3" || one(48) != "48" || whole(39.5) != "40" || number2(2.5) != "2.5" {
		t.Error("numbers")
	}
	if short("abcdef", 4) != "abc…" || short("abc", 4) != "abc" {
		t.Error("short")
	}
	if minutes(1) != "1 minute" || minutes(5) != "5 minutes" {
		t.Error("minutes")
	}
}
