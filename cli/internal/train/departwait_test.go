package train

import (
	"bytes"
	"context"
	"errors"
	"github.com/holtonma/hopper/cli/internal/lanes"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/holtonma/hopper/cli/internal/gh"
	"github.com/holtonma/hopper/cli/internal/jsontext"
	"github.com/holtonma/hopper/cli/internal/run"
)

// These were bats tests that sourced lib/hopper/cmd_depart.sh until #346. Each names the one it replaces.

// fileClock is a departure whose clock is a file, as with_file_clock in test/integration/train_depart.bats had it:
// date prints it, sleep N moves it on by N seconds, and gh is the script given, which can call pass N to do the same.
type fileClock struct {
	t      *testing.T
	dir    string
	stderr bytes.Buffer
	d      *departure
}

func newFileClock(t *testing.T, ghScript string) *fileClock {
	t.Helper()
	f := &fileClock{t: t, dir: t.TempDir()}
	clock := f.dir + "/clock"
	pass := "pass() { echo $(($(cat \"" + clock + "\") + $1)) >\"" + clock + "\"; }\n"
	f.write("clock", "1000\n")
	f.write("bin/date", "#!/bin/bash\ncat \""+clock+"\"\n")
	f.write("bin/sleep", "#!/bin/bash\n"+pass+"pass \"$1\"\n")
	f.write("bin/gh", "#!/bin/bash\n"+pass+ghScript+"\n")
	t.Setenv("PATH", f.dir+"/bin:"+os.Getenv("PATH"))
	vars := map[string]string{"HOPPER_POLL_SECONDS": "30", "HOPPER_RETRY_SECONDS": "2"}
	env := run.Env{Getenv: func(k string) string { return vars[k] }, Stdout: &bytes.Buffer{}, Stderr: &f.stderr}
	shellEnv := env
	shellEnv.Clock = pathClock()
	f.d = &departure{trainOps: &trainOps{ctx: t.Context(), env: env, client: gh.New(shellEnv), repo: "o/app", dir: f.dir},
		wait: shellEnv.Clock, log: f.dir + "/log"}
	f.d.te = newTrainEnv(env, nil)
	return f
}

func (f *fileClock) write(name, text string) {
	f.t.Helper()
	path := filepath.Join(f.dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o777); err != nil {
		f.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o777); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fileClock) now() int64 { return f.d.now() }

func (f *fileClock) pass(seconds int64) {
	f.write("clock", strconv.FormatInt(f.now()+seconds, 10)+"\n")
}

func (f *fileClock) log() string {
	text, _ := os.ReadFile(f.dir + "/log")
	return string(text)
}

// "wait_tick: the pause doubles up to 4 times while there is no answer, then goes back (#36)"
func TestWaiterDoubles(t *testing.T) {
	f := newFileClock(t, "exit 1")
	w := f.d.startWait()
	var pauses []string
	for _, unread := range []bool{true, true, true, true, false, true} {
		before := f.now()
		if err := w.tick(unread); err != nil {
			t.Fatal(err)
		}
		pauses = append(pauses, strconv.FormatInt(f.now()-before, 10))
	}
	if got := strings.Join(pauses, " ") + " = " + strconv.FormatInt(w.waited, 10); got != "30 60 120 120 30 30 = 390" {
		t.Errorf("got %s", got)
	}
}

// "wait_tick: the time a poll spends on reads and retries counts (#149)"
func TestWaiterCountsSlowReads(t *testing.T) {
	// Each try of gh takes 20 seconds and fails as if the network was down: 3 tries and 2 pauses are 66 seconds.
	f := newFileClock(t, `pass 20; echo "net/http: TLS handshake timeout" >&2; exit 1`)
	w := f.d.startWait()
	var first int64
	for i := 1; i <= 10; i++ {
		if _, err := f.d.client.WorkflowRuns(t.Context(), "o/app", "d.yml", "0123456", io.Discard); err == nil {
			t.Fatal("gh answered")
		}
		if err := w.tick(false); err != nil {
			t.Fatal(err)
		}
		if i == 1 {
			first = w.waited
		}
	}
	if first != 96 || w.waited != 960 || f.now() != 1960 || f.log() != "" {
		t.Errorf("waited %d then %d, at %d; log %q", first, w.waited, f.now(), f.log())
	}
}

// "wait_tick: time asleep doesn't count, beyond 5 minutes of one poll (#149)"
func TestWaiterAsleep(t *testing.T) {
	f := newFileClock(t, "exit 1")
	logged := func() int { return strings.Count(f.log(), "probably slept") }
	var got []string
	for _, step := range []struct {
		what   string
		passed int64
	}{{"whole poll", 300}, {"asleep in the poll", 3600}, {"clock set back", -500}} {
		w := f.d.startWait()
		f.pass(step.passed)
		if err := w.tick(false); err != nil {
			t.Fatal(err)
		}
		got = append(got, step.what+" "+strconv.FormatInt(w.waited, 10)+" "+strconv.Itoa(logged()))
	}
	f.write("bin/sleep", "#!/bin/bash\necho $(($(cat \""+f.dir+"/clock\") + $1 + 3600)) >\""+f.dir+"/clock\"\n")
	w := f.d.startWait()
	f.pass(66)
	if err := w.tick(false); err != nil {
		t.Fatal(err)
	}
	got = append(got, "asleep in the pause "+strconv.FormatInt(w.waited, 10)+" "+strconv.Itoa(logged()))
	want := "whole poll 330 0\nasleep in the poll 330 1\nclock set back 30 1\nasleep in the pause 96 2"
	if strings.Join(got, "\n") != want {
		t.Errorf("got\n%s", strings.Join(got, "\n"))
	}
}

// "wait_count: counts slow work in full, but not a machine that slept or a clock set back (#110)"
func TestWaiterCount(t *testing.T) {
	f := newFileClock(t, "exit 1")
	w := f.d.startWait()
	var got []string
	for _, at := range []int64{1100, 9000, 8000, 8010} {
		f.write("clock", strconv.FormatInt(at, 10)+"\n")
		w.count(120)
		got = append(got, strconv.FormatInt(w.waited, 10))
	}
	if strings.Join(got, " ") != "100 220 220 230" {
		t.Errorf("got %q", got)
	}
}

// "wait_workflow: a run has 5 minutes to appear from the first answer without it (#149)"
func TestWithinSlowReadsWorkflow(t *testing.T) {
	for appears, want := range map[int64]string{1540: "true 240 ", 99999: "false 300 no deploy.yml run started for 0123456"} {
		// The first answer takes 5 minutes.
		f := newFileClock(t, `[ "$(date)" -gt 1000 ] || pass 300
[ "$(date)" -lt `+strconv.FormatInt(appears, 10)+` ] || { echo '[{"status": "completed", "conclusion": "success"}]'; exit 0; }
echo '[]'`)
		ok, err := f.d.waitWorkflow("deploy.yml", "0123456789", 30, "")
		if err != nil {
			t.Fatal(err)
		}
		if got := strconv.FormatBool(ok) + " " + strconv.FormatInt(f.now()-1300, 10) + " " + f.d.whyFailed; got != want {
			t.Errorf("appears at %d: %q, want %q", appears, got, want)
		}
	}
}

// settles is settle_deploy with a one-minute grace, as the bats tests had it: gh lists the runs with runs (its branch
// read; the commit's read answers at once with none), and the version URL shows the commit from shows on the clock.
func settles(t *testing.T, shows int64, need, runs string) (string, int64) {
	t.Helper()
	f := newFileClock(t, `case "$*" in
  *head_sha=*) echo '{"total": 0, "runs": []}'; exit 0 ;;
esac
`+runs)
	f.write("bin/curl", `#!/bin/bash
[ "$(date)" -ge `+strconv.FormatInt(shows, 10)+` ] && echo 0123456789 || echo none
`)
	f.d.settleNeed = need
	s := jsontext.ParseObject([]byte(`{"deploy": {"timeout_minutes": 30, "verify": {"version_url": "https://app.test/v", "grace_minutes": 1}}}`))
	command := []any{"gh", "workflow", "run", "deploy.yml"}
	ok, err := f.d.settleDeploy(s, "0123456789", "0123456789", 1000, "main", "deploy", command, f.dir)
	if err != nil {
		t.Fatal(err)
	}
	if ok {
		return "settled", f.now()
	}
	return f.d.whyFailed, f.now()
}

// "settle_deploy: a slow read doesn't use up the grace after the deploy finished (#149)"
func TestWithinSlowReadsSettle(t *testing.T) {
	// Running at 1066, finished at 1162 (both reads take 66 seconds): the grace ends at 1222.
	runs := `pass 66; [ "$(date)" -lt 1100 ] && st=in_progress || st=completed
echo '{"total": 1, "runs": [{"id": 1, "event": "push", "path": "x.yml", "status": "'$st'", "conclusion": "success", "created_at": "1970-01-01T00:20:00Z"}]}'`
	if got, at := settles(t, 1200, "", runs); got != "settled" || at != 1258 {
		t.Errorf("shows at 1200: %s at %d", got, at)
	}
	if got, at := settles(t, 99999, "", runs); got != "https://app.test/v did not show 0123456 within 1 minutes of the deploy finishing" || at != 1258 {
		t.Errorf("never shows: %s at %d", got, at)
	}
}

// "settle_deploy: the command's run has 5 minutes to appear from the first answer without it (#149)"
func TestWithinSlowReadsSettleOwnRun(t *testing.T) {
	runs := func(appears int64) string {
		return `[ "$(date)" -gt 1000 ] || pass 300
[ "$(date)" -ge ` + strconv.FormatInt(appears, 10) + ` ] || { echo '{"total": 0, "runs": []}'; exit 0; }
echo '{"total": 1, "runs": [{"id": 1, "event": "workflow_dispatch", "path": "a/deploy.yml", "status": "completed", "conclusion": "success", "created_at": "1970-01-01T00:20:00Z"}]}'`
	}
	if got, _ := settles(t, 1500, "own", runs(1540)); got != "settled" {
		t.Errorf("appears: %s", got)
	}
	if got, at := settles(t, 99999, "own", runs(99999)); got != "no new deploy.yml run of 0123456 succeeded" || at != 1600 {
		t.Errorf("never appears: %s at %d", got, at)
	}
}

// "wait_ci: reads that keep failing slowly don't stretch the timeout (#149)"
func TestWithinSlowReadsCI(t *testing.T) {
	f := newFileClock(t, `pass 20; echo "net/http: TLS handshake timeout" >&2; exit 1`)
	why, err := f.d.waitCI("900", jsontext.ParseObject([]byte(`{}`)), 5, "")
	if err != nil {
		t.Fatal(err)
	}
	if why != "CI didn't finish within 5 minutes" {
		t.Errorf("why %q", why)
	}
	if took := f.now() - 1000; took < 300 || took >= 600 {
		t.Errorf("it took %d seconds", took)
	}
}

// "command_workflow: only a plain gh workflow run in this repo names its workflow (#36)" and "command_workflow: a
// name, an ID, or a run on another branch or repo can't be matched (#53)"
func TestCommandWorkflow(t *testing.T) {
	list := func(words ...string) []any {
		out := []any{}
		for _, w := range words {
			out = append(out, w)
		}
		return out
	}
	for _, c := range []struct {
		command []any
		want    string
	}{
		{list("gh", "workflow", "run", "d.yml"), "d.yml"},
		{list("gh", "workflow", "run", "d.yml", "-R", "O/App"), "d.yml"},
		{list("gh", "workflow", "run", "d.yml", "-R", "o/other"), ""},
		{list("bin/deploy", "{sha}"), ""},
		{list("gh", "workflow", "run"), ""},
	} {
		if got := commandWorkflow("o/app", c.command, "main"); got != c.want {
			t.Errorf("%q: %q, want %q", c.command, got, c.want)
		}
	}
	for words, want := range map[string]string{
		"d.yaml": "d.yaml", "d.yml --ref main": "d.yml", "d.yml -r main -f ref=x": "d.yml", "d.yml -Ro/app": "d.yml",
		"Deploy": "", "12345": "", "d.yml --ref other": "", "d.yml -r other": "", "d.yml --ref=other": "",
		"d.yml -rother": "", "d.yml -Ro/other": "",
	} {
		c := list(strings.Split("gh workflow run "+words, " ")...)
		if !commandDispatches(c) {
			t.Errorf("not a dispatch: %s", words)
		}
		if got := commandWorkflow("o/app", c, "main"); got != want {
			t.Errorf("%s: %q, want %q", words, got, want)
		}
	}
}

// "revert: Ctrl-C while the status change waits for its lock stops the train (#179)"
func TestRevertCarStops(t *testing.T) {
	t.Cleanup(func() { SetBoard(nil, nil, nil, nil, nil) })
	for _, kind := range []string{"issue", "pr"} {
		for _, rc := range []int{130, 143, 1} {
			SetBoard(func(_ context.Context, _ []string, _ run.Env) int { return rc }, nil, nil, nil, nil)
			f := newFileClock(t, "exit 1")
			c := jsontext.ParseObject([]byte(`{"item": "o/app#1", "pr": "o/app#301", "kind": "` + kind + `", "reasons": ["x"], "exclusions": ["x"]}`))
			done, err := f.d.revertCar("20261214-1", c, "")
			var failure *lanes.Failure
			switch {
			case rc != 1 && (!errors.As(err, &failure) || failure.Code != rc || f.stderr.Len() > 0):
				t.Errorf("%s, %d: %v, %q", kind, rc, err, &f.stderr)
			case rc == 1 && (err != nil || done || !strings.Contains(f.stderr.String(), "hopper: couldn't ")):
				t.Errorf("%s, 1: %v %v, %q", kind, done, err, &f.stderr)
			}
		}
	}
}

// A stop that cuts a wait's last poll short ends the run once the poll returns, as the shell's did, and isn't read as
// a no: verify would go on to a deploy or a revert (diff audit 1 of review hopper-hopper-346-2).
func TestAStopDuringTheLastPollEndsTheWait(t *testing.T) {
	f := newFileClock(t, "exit 1")
	f.write("bin/curl", "#!/bin/bash\nexit 7\n")
	ctx, stop := context.WithCancelCause(t.Context())
	cause := errors.New("stopped")
	stop(cause)
	f.d.ctx = ctx
	dir := t.TempDir()
	waits := map[string]func() error{
		"httpCodeWait": func() error { _, err := f.d.httpCodeWait("https://example.test/up", 0); return err },
		"waitVersion":  func() error { _, err := f.d.waitVersion("https://example.test/version", "abc1234", 0); return err },
		"waitLive": func() error {
			_, err := f.d.waitLive("https://example.test/version", "abc1234", 0, "main", dir)
			return err
		},
		"offCommit": func() error {
			_, err := f.d.offCommit("https://example.test/version", "abc1234", "main", dir, 1)
			return err
		},
		"waitRerun":    func() error { _, err := f.d.waitRerun("5", "deploy.yml", 0); return err },
		"waitRunsOver": func() error { _, err := f.d.waitRunsOver("main", 1000, "abc1234", 0); return err },
	}
	for name, wait := range waits {
		if err := wait(); !errors.Is(err, cause) {
			t.Errorf("%s = %v, want the stop", name, err)
		}
	}
}
