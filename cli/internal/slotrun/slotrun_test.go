package slotrun

import (
	"context"
	"os"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/holtonma/hopper/cli/internal/clock"
	"github.com/holtonma/hopper/cli/internal/jsontext"
	"github.com/holtonma/hopper/cli/internal/run"
	"github.com/holtonma/hopper/cli/internal/slots"
)

// hopper slot run starts each command with this program: here, the test binary.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == "slot-exec" {
		os.Exit(RunExec(context.Background(), os.Args[2:], run.Env{Getenv: os.Getenv, Stdout: os.Stdout, Stderr: os.Stderr}))
	}
	os.Exit(m.Run())
}

// box is a state and config folder of its own, with settings of its own: never the developer's, and never a
// HOPPER_BUILD_SLOT of a make check that runs in a slot.
type box struct {
	dir string
	mu  sync.Mutex
	set map[string]string
}

func newBox(t *testing.T) *box {
	t.Helper()
	dir := t.TempDir()
	return &box{dir: dir, set: map[string]string{
		"HOME": dir, "XDG_STATE_HOME": dir + "/state", "XDG_CONFIG_HOME": dir + "/config", "PATH": os.Getenv("PATH"),
	}}
}

func (b *box) setenv(name, value string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.set[name] = value
}

func (b *box) getenv(name string) string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.set[name]
}

func (b *box) config(t *testing.T, text string) {
	t.Helper()
	if err := os.MkdirAll(b.dir+"/config/hopper", 0o777); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(b.dir+"/config/hopper/config", []byte(text), 0o666); err != nil {
		t.Fatal(err)
	}
}

func (b *box) env(stdin string, stdout, stderr *syncBuilder) run.Env {
	return run.Env{Getenv: b.getenv, Stdin: strings.NewReader(stdin), Stdout: stdout, Stderr: stderr, Clock: fastClock()}
}

// fastClock waits a millisecond for each wait.
func fastClock() clock.Clock {
	c := clock.Real()
	c.Sleep = func(ctx context.Context, d time.Duration) error {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Millisecond):
			return nil
		}
	}
	return c
}

// syncBuilder is a strings.Builder that two goroutines may use, and that says when a text has been written.
type syncBuilder struct {
	mu   sync.Mutex
	b    strings.Builder
	want string
	seen chan struct{}
}

func watching(want string) *syncBuilder { return &syncBuilder{want: want, seen: make(chan struct{})} }

func (s *syncBuilder) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	n, err := s.b.Write(p)
	if s.want != "" && strings.Contains(s.b.String(), s.want) {
		close(s.seen)
		s.want = ""
	}
	return n, err
}

func (s *syncBuilder) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func (b *box) run(t *testing.T, stdin string, args ...string) (int, string, string) {
	t.Helper()
	var stdout, stderr syncBuilder
	code := Run(t.Context(), args, b.env(stdin, &stdout, &stderr))
	return code, stdout.String(), stderr.String()
}

func TestUsage(t *testing.T) {
	b := newBox(t)
	for _, args := range [][]string{{}, {"nope"}, {"run"}, {"run", "make"}, {"run", "--"}, {"status", "--x"}} {
		code, out, errs := b.run(t, "", args...)
		if code != run.Usage || out != "" || !strings.Contains(errs, "usage: hopper slot") {
			t.Errorf("%q: got %d, %q, %q", args, code, out, errs)
		}
	}
	var stderr syncBuilder
	if code := RunExec(t.Context(), []string{"sh"}, run.Env{Stderr: &stderr}); code != run.Usage || !strings.Contains(stderr.String(), "slot-exec takes") {
		t.Errorf("slot-exec: got %d, %q", code, stderr.String())
	}
}

func TestRunPassesThrough(t *testing.T) {
	b := newBox(t)
	t.Setenv("HOPPER_HOME", "/hopper/itself")
	code, out, errs := b.run(t, "in\n", "run", "--", "sh", "-c", `cat; echo "$HOPPER_BUILD_SLOT ${HOPPER_HOME-none}"; echo oops >&2; exit 7`)
	if code != 7 || out != "in\n1 none\n" || errs != "oops\n" {
		t.Errorf("got %d, %q, %q", code, out, errs)
	}
	if code, _, _ := b.run(t, "", "run", "--", "true"); code != run.OK {
		t.Errorf("true: got %d", code)
	}
	if code, _, _ := b.run(t, "", "run", "--", "sh", "-c", "kill -TERM $$"); code != 143 {
		t.Errorf("a signal: got %d", code)
	}
	if code, _, errs := b.run(t, "", "run", "--", "hopper-no-such-program"); code != 127 || !strings.Contains(errs, "command not found") {
		t.Errorf("no program: got %d, %q", code, errs)
	}
	if code, _, _ := b.run(t, "", "run", "--", b.dir+"/none/here"); code != 127 {
		t.Errorf("no file: got %d", code)
	}
	if err := os.WriteFile(b.dir+"/plain", []byte("echo hi\n"), 0o666); err != nil {
		t.Fatal(err)
	}
	if code, _, _ := b.run(t, "", "run", "--", b.dir+"/plain"); code != 126 {
		t.Errorf("a file that can't run: got %d", code)
	}
	// Nothing is left held.
	if s, err := slots.Read(b.env("", nil, nil)); err != nil || s.InUse() != 0 {
		t.Errorf("after: %+v, %v", s, err)
	}
}

func TestRunWaitsForASlot(t *testing.T) {
	b := newBox(t)
	b.config(t, "slots=1\n")
	b.setenv("HOPPER_LANE", "lane-7")
	held, err := slots.Take(t.Context(), b.env("", nil, nil), slots.Request{Who: "other"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	stderr := watching("waiting for a build slot")
	var stdout syncBuilder
	done := make(chan int, 1)
	go func() { done <- Run(t.Context(), []string{"run", "--", "echo", "ran"}, b.env("", &stdout, stderr)) }()
	<-stderr.seen
	s, err := slots.Read(b.env("", nil, nil))
	if err != nil || len(s.Waiting) != 1 || s.Waiting[0].Who != "lane-7" || s.Waiting[0].Command != "echo ran" {
		t.Errorf("the line: %+v, %v", s, err)
	}
	if err := held.Release(); err != nil {
		t.Fatal(err)
	}
	code := <-done
	want := "hopper: waiting for a build slot: 1 of 1 in use, 0 ahead of you (hopper slot status shows who).\nhopper: got build slot 1.\n"
	if code != run.OK || stdout.String() != "ran\n" || stderr.String() != want {
		t.Errorf("got %d, %q, %q", code, &stdout, stderr)
	}
}

func TestASignalWhileWaiting(t *testing.T) {
	b := newBox(t)
	b.config(t, "slots=1\n")
	held, err := slots.Take(t.Context(), b.env("", nil, nil), slots.Request{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Release()
	stderr := watching("waiting for a build slot")
	done := make(chan int, 1)
	go func() { done <- Run(t.Context(), []string{"run", "--", "true"}, b.env("", &syncBuilder{}, stderr)) }()
	<-stderr.seen
	if err := syscall.Kill(os.Getpid(), syscall.SIGTERM); err != nil { // the command catches it while it waits
		t.Fatal(err)
	}
	if code := <-done; code != 143 {
		t.Errorf("got %d", code)
	}
	if s, err := slots.Read(b.env("", nil, nil)); err != nil || len(s.Waiting) != 0 {
		t.Errorf("the line after: %+v, %v", s, err)
	}
}

func TestABadConfig(t *testing.T) {
	b := newBox(t)
	b.config(t, "slots=many\n")
	for _, args := range [][]string{{"run", "--", "true"}, {"status"}} {
		code, out, errs := b.run(t, "", args...)
		if code != run.Error || out != "" || !strings.Contains(errs, "slots=many in "+b.dir+"/config/hopper/config must be a whole number from 1 to 64; fix it there.") {
			t.Errorf("%q: got %d, %q, %q", args, code, out, errs)
		}
	}
}

func TestStatus(t *testing.T) {
	b := newBox(t)
	b.config(t, "slots=3\n")
	b.setenv("HOPPER_NOW", "1000")
	env := b.env("", nil, nil)
	lane, err := slots.Take(t.Context(), env, slots.Request{Who: "lane-2", Command: "make test", Dir: "/w"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer lane.Release()
	train, err := slots.Take(t.Context(), env, slots.Request{Train: true, Who: "train o/app 1", Command: "the train's tests", Dir: "/r"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer train.Release()
	b.config(t, "slots=2\n")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	joined := make(chan struct{})
	go func() {
		_, _ = slots.Take(ctx, env, slots.Request{Command: "cargo test", Dir: "/x"}, func(slots.Status, int) { close(joined) })
	}()
	<-joined
	b.setenv("HOPPER_NOW", "3700")
	code, out, errs := b.run(t, "", "status")
	want := `Build slots: 2 of 2 in use, 1 waiting.
  slot 1  lane-2  45m  make test  (/w)
  slot 2  train o/app 1  45m  the train's tests  (/r)
Waiting:
  1. pid ` + strconv.Itoa(os.Getpid()) + `  45m  cargo test  (/x)
`
	if code != run.OK || out != want || errs != "" {
		t.Errorf("got %d, %q, %q", code, out, errs)
	}
	code, out, errs = b.run(t, "", "status", "--json")
	o := jsontext.ParseObject([]byte(out))
	if code != run.OK || errs != "" || o == nil {
		t.Fatalf("got %d, %q, %q", code, out, errs)
	}
	got := jsontext.Compact(o)
	pid := strconv.Itoa(os.Getpid())
	wantJSON := `{"limit":2,"in_use":2,"slots":[` +
		`{"slot":1,"free":false,"pid":` + pid + `,"who":"lane-2","train":false,"command":"make test","dir":"/w","since":1000,"seconds":2700},` +
		`{"slot":2,"free":false,"pid":` + pid + `,"who":"train o/app 1","train":true,"command":"the train's tests","dir":"/r","since":1000,"seconds":2700}],` +
		`"waiting":[{"place":1,"pid":` + pid + `,"who":"","train":false,"command":"cargo test","dir":"/x","since":1000,"seconds":2700}]}`
	if got != wantJSON {
		t.Errorf("got  %s\nwant %s", got, wantJSON)
	}
}

func TestStatusOfFreeSlots(t *testing.T) {
	b := newBox(t)
	b.config(t, "slots=2\n")
	if err := os.MkdirAll(b.dir+"/state/hopper/slots", 0o777); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(b.dir + "/state/hopper/slots/slot.2") // held, by a holder that hasn't written yet
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	code, out, _ := b.run(t, "", "status")
	if code != run.OK || out != "Build slots: 1 of 2 in use, 0 waiting.\n  slot 1  free\n  slot 2  held\n" {
		t.Errorf("got %d, %q", code, out)
	}
	code, out, _ = b.run(t, "", "status", "--json")
	if o := jsontext.ParseObject([]byte(out)); code != run.OK || o == nil ||
		jsontext.Compact(o) != `{"limit":2,"in_use":1,"slots":[{"slot":1,"free":true},{"slot":2,"free":false}],"waiting":[]}` {
		t.Errorf("got %d, %q", code, out)
	}
}

func TestTook(t *testing.T) {
	for seconds, want := range map[int64]string{0: "0s", 59: "59s", 60: "1m", 3599: "59m", 3600: "1h00m", 7500: "2h05m"} {
		if got := took(seconds); got != want {
			t.Errorf("%d: got %q", seconds, got)
		}
	}
}
