package lanes

import (
	"cmp"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/holtonma/hopper/cli/internal/clock"
	"github.com/holtonma/hopper/cli/internal/run"
)

// env is a run.Env with a state folder and vars, and stderr to read.
func env(t *testing.T, vars map[string]string) (run.Env, *strings.Builder, string) {
	t.Helper()
	state := filepath.Join(t.TempDir(), "[state]") // nothing may read it as a pattern
	if err := os.Mkdir(state, 0o777); err != nil {
		t.Fatal(err)
	}
	all := map[string]string{"XDG_STATE_HOME": state}
	for k, v := range vars {
		all[k] = v
	}
	var stderr strings.Builder
	c := clock.Clock{
		Now: func() time.Time { return time.Date(2026, 12, 14, 15, 4, 5, 0, time.UTC) },
		Sleep: func(ctx context.Context, _ time.Duration) error {
			return ctx.Err()
		},
	}
	return run.Env{Getenv: func(k string) string { return all[k] }, Stdout: &strings.Builder{}, Stderr: &stderr, Clock: c}, &stderr, state
}

func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

func failure(t *testing.T, err error, code int, message string) {
	t.Helper()
	f, ok := errors.AsType[*Failure](err)
	if !ok || f.Code != code || !strings.Contains(f.Message, message) {
		t.Errorf("error = %#v, want code %d with %q", err, code, message)
	}
}

func TestTheLaneLockAndItsOldFolder(t *testing.T) {
	trace := filepath.Join(t.TempDir(), "trace")
	e, _, state := env(t, map[string]string{"HOPPER_LANE_TRACE": trace})
	l := New(e)
	if err := l.Lane(t.Context(), "O/App"); err != nil {
		t.Fatal(err)
	}
	pid := "pid." + strconv.Itoa(os.Getpid())
	for _, dir := range []string{"hopper/lane-locks/o/app.lock", "hopper/lanes/o/app.lock"} {
		if !exists(filepath.Join(state, dir, pid)) {
			t.Errorf("no mark in %s", dir)
		}
	}
	if err := l.Board(t.Context()); err != nil {
		t.Fatal(err)
	}
	if !exists(filepath.Join(state, "hopper/board.lock", pid)) {
		t.Error("no board lock")
	}
	l.Release()
	for _, dir := range []string{"hopper/lane-locks/o/app.lock", "hopper/lanes/o/app.lock", "hopper/board.lock"} {
		if exists(filepath.Join(state, dir)) {
			t.Errorf("%s is left", dir)
		}
	}
	l.Release() // twice is nothing
	text, err := os.ReadFile(trace)
	if err != nil {
		t.Fatal(err)
	}
	var events []string
	for _, line := range strings.Split(strings.TrimSpace(string(text)), "\n") {
		fields := strings.SplitN(line, " ", 3)
		if len(fields) != 3 || fields[1] != strconv.Itoa(os.Getpid()) {
			t.Errorf("trace line %q", line)
			continue
		}
		events = append(events, fields[2])
	}
	if want := []string{"lock fresh", "release"}; !slices.Equal(events, want) {
		t.Errorf("trace = %q, want %q", events, want)
	}
}

func TestTheBoardLockFirstIsRefused(t *testing.T) {
	e, _, _ := env(t, nil)
	l := New(e)
	defer l.Release()
	if err := l.Board(t.Context()); err != nil {
		t.Fatal(err)
	}
	failure(t, l.Lane(t.Context(), "o/app"), run.Error, "took the board lock before the lane lock")
	l.Release()
	if err := l.Lane(t.Context(), "o/app"); err != nil {
		t.Errorf("after the board lock is let go: %v", err)
	}
}

func TestReleaseOfLocksNeverAskedFor(t *testing.T) {
	e, stderr, state := env(t, nil)
	New(e).Release()
	if exists(filepath.Join(state, "hopper")) || stderr.Len() > 0 {
		t.Errorf("it made something, or said %q", stderr)
	}
}

func TestHeldLocks(t *testing.T) {
	trace := filepath.Join(t.TempDir(), "trace")
	e, _, state := env(t, map[string]string{"HOPPER_LANE_LOCK_WAIT": "0", "HOPPER_LANE_TRACE": trace})
	live := "pid." + strconv.Itoa(os.Getppid())
	for _, dir := range []string{"hopper/lane-locks/o/app.lock", "hopper/board.lock", "hopper/lanes/o/web.lock"} {
		if err := os.MkdirAll(filepath.Join(state, dir), 0o777); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(state, dir, live), nil, 0o666); err != nil {
			t.Fatal(err)
		}
	}
	l := New(e)
	failure(t, l.Lane(t.Context(), "o/app"), run.Error, "another hopper command is holding the lock for o/app; try again in a minute.")
	failure(t, l.Board(t.Context()), run.Error, "another hopper command is changing the queue; try again in a minute.")
	l.HeldCode = run.Later
	failure(t, l.Board(t.Context()), run.Later, "another hopper command is changing the queue; try again in a minute.")
	// Only the old folder is held: what a hopper from before the move holds.
	failure(t, l.Lane(t.Context(), "o/web"), run.Later, "holding the lock for o/web")
	l.Release()
	if exists(filepath.Join(state, "hopper/lane-locks/o/web.lock")) {
		t.Error("the new lock of o/web is left")
	}
	text, _ := os.ReadFile(trace)
	var events []string
	for line := range strings.Lines(string(text)) {
		events = append(events, strings.Fields(line)[2])
	}
	if got := strings.Join(events, " "); got != "gave-up gave-up" { // it never had the whole lock
		t.Errorf("trace %q: want only 2 gave-up", text)
	}
}

func TestLocksThatCantBeMade(t *testing.T) {
	e, _, state := env(t, nil)
	file := filepath.Join(state, "hopper")
	if err := os.WriteFile(file, nil, 0o666); err != nil {
		t.Fatal(err)
	}
	l := New(e)
	failure(t, l.Lane(t.Context(), "o/app"), run.Error, "can't create "+filepath.Join(file, "lane-locks", "o"))
	failure(t, l.Board(t.Context()), run.Error, "can't create "+file)
	if os.Getuid() == 0 {
		return
	}
	e, _, state = env(t, nil)
	for _, dir := range []string{"hopper/lane-locks/o", "hopper/lanes"} {
		if err := os.MkdirAll(filepath.Join(state, dir), 0o777); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chmod(filepath.Join(state, "hopper/lane-locks/o"), 0o555); err != nil {
		t.Fatal(err)
	}
	failure(t, New(e).Lane(t.Context(), "o/app"), run.Error, "can't write in "+filepath.Join(state, "hopper/lane-locks/o/app.lock"))
	if err := os.Chmod(filepath.Join(state, "hopper/lane-locks/o"), 0o777); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(state, "hopper/lanes"), 0o555); err != nil {
		t.Fatal(err)
	}
	l = New(e)
	failure(t, l.Lane(t.Context(), "o/app"), run.Error, "can't write in "+filepath.Join(state, "hopper/lanes/o/app.lock"))
	l.Release()
	if err := os.Chmod(state, 0o555); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chmod(state, 0o777) }()
	if err := os.Remove(filepath.Join(state, "hopper", "board.lock")); err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(state, "hopper"), 0o555); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chmod(filepath.Join(state, "hopper"), 0o777) }()
	failure(t, New(e).Board(t.Context()), run.Error, "can't write in "+filepath.Join(state, "hopper/board.lock"))
}

func TestTheWait(t *testing.T) {
	for _, bad := range []string{"x", "-1", "1.5", " 1"} {
		e, _, _ := env(t, map[string]string{"HOPPER_LANE_LOCK_WAIT": bad})
		failure(t, New(e).Lane(t.Context(), "o/app"), run.Usage, "HOPPER_LANE_LOCK_WAIT takes whole seconds: "+bad)
		failure(t, New(e).Board(t.Context()), run.Usage, "HOPPER_LANE_LOCK_WAIT takes whole seconds")
	}
	e, _, _ := env(t, map[string]string{"HOME": ""})
	e.Getenv = func(string) string { return "" }
	failure(t, New(e).Lane(t.Context(), "o/app"), run.Error, "neither XDG_STATE_HOME nor HOME")
	failure(t, New(e).Board(t.Context()), run.Error, "neither XDG_STATE_HOME nor HOME")
}

func TestASignalStopsTheWaitAndLetsGo(t *testing.T) {
	e, stderr, state := env(t, nil)
	live := "pid." + strconv.Itoa(os.Getppid())
	board := filepath.Join(state, "hopper/board.lock")
	if err := os.MkdirAll(board, 0o777); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(board, live), nil, 0o666); err != nil {
		t.Fatal(err)
	}
	ctx, stop := Guard(t.Context())
	defer stop()
	l := New(e)
	if err := l.Lane(ctx, "o/app"); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Kill(os.Getpid(), syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	<-ctx.Done()
	err := l.Board(ctx)
	l.Release()
	if code := Exit(ctx, e, err); code != 143 || stderr.String() != "" {
		t.Errorf("Exit = %d, %q; want 143 and nothing said", code, stderr)
	}
	if exists(filepath.Join(state, "hopper/lane-locks/o/app.lock")) || exists(filepath.Join(state, "hopper/lanes/o/app.lock")) {
		t.Error("the lane lock is left")
	}
	if code := Exit(ctx, e, nil); code != 143 {
		t.Errorf("Exit(nil) after a signal = %d, want 143", code)
	}
	// Ctrl-C while the lane lock waits.
	e, _, state = env(t, nil)
	lane := filepath.Join(state, "hopper/lane-locks/o/app.lock")
	if err := os.MkdirAll(lane, 0o777); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(lane, live), nil, 0o666); err != nil {
		t.Fatal(err)
	}
	ctx, stop = Guard(t.Context())
	defer stop()
	if err := syscall.Kill(os.Getpid(), syscall.SIGINT); err != nil {
		t.Fatal(err)
	}
	<-ctx.Done()
	failure(t, New(e).Lane(ctx, "o/app"), 130, "")
	// The old folder's wait too.
	e, _, state = env(t, nil)
	old := filepath.Join(state, "hopper/lanes/o/app.lock")
	if err := os.MkdirAll(old, 0o777); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(old, live), nil, 0o666); err != nil {
		t.Fatal(err)
	}
	l = New(e)
	failure(t, l.Lane(ctx, "o/app"), 130, "")
	l.Release()
}

func TestExit(t *testing.T) {
	e, stderr, _ := env(t, nil)
	if code := Exit(t.Context(), e, nil); code != run.OK {
		t.Errorf("Exit(nil) = %d", code)
	}
	if code := Exit(t.Context(), e, Fail(run.Usage, "bad")); code != run.Usage || stderr.String() != "hopper: bad\n" {
		t.Errorf("Exit(Fail) = %d, %q", code, stderr)
	}
	stderr.Reset()
	if code := Exit(t.Context(), e, errors.New("other")); code != run.Error || stderr.String() != "hopper: other\n" {
		t.Errorf("Exit(error) = %d, %q", code, stderr)
	}
	stderr.Reset()
	if code := Exit(t.Context(), e, Fail(run.Error, "")); code != run.Error || stderr.String() != "" {
		t.Errorf("Exit(silent) = %d, %q", code, stderr)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	failure(t, stoppedOr(ctx, context.Canceled), run.Error, "context canceled.")
	if (&Failure{Message: "m"}).Error() != "m" {
		t.Error("Failure.Error")
	}
}

func TestNames(t *testing.T) {
	vars := map[string]string{}
	get := func(k string) string { return vars[k] }
	for name, want := range map[string]bool{
		"lane-1": true, "a.b:c_d-e": true, strings.Repeat("x", 64): true,
		"": false, "-x": false, "a b": false, "é": false, strings.Repeat("x", 65): false,
	} {
		if ValidName(name) != want {
			t.Errorf("ValidName(%q) = %t", name, !want)
		}
	}
	if got := Name("", get); got != "" {
		t.Errorf("Name with nothing = %q", got)
	}
	vars["HOPPER_LANE"] = "h"
	vars["REX_BLOCK"] = "block:1"
	vars["REX_PAIR_LANE"] = "2"
	for flag, want := range map[string]string{"mine": "mine", "": "lane-2", "bad name": "lane-2"} {
		if got := Name(flag, get); got != want {
			t.Errorf("Name(%q) = %q, want %q", flag, got, want)
		}
	}
	vars["REX_PAIR_LANE"] = "x y"
	if got := Name("", get); got != "block:1" {
		t.Errorf("Name = %q, want the pane", got)
	}
	vars["REX_BLOCK"] = ""
	if got := Name("", get); got != "h" {
		t.Errorf("Name = %q, want HOPPER_LANE", got)
	}
}

func TestASignalLetsGoOfBothLocks(t *testing.T) {
	e, _, state := env(t, nil)
	ctx, stop := Guard(t.Context())
	defer stop()
	l := New(e)
	if err := cmp.Or(l.Lane(ctx, "o/app"), l.Board(ctx)); err != nil {
		t.Fatal(err)
	}
	locks := []string{"hopper/lane-locks/o/app.lock", "hopper/lanes/o/app.lock", "hopper/board.lock"}
	for _, lock := range locks {
		if !exists(filepath.Join(state, lock)) {
			t.Errorf("%s isn't held", lock)
		}
	}
	if err := syscall.Kill(os.Getpid(), syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	<-ctx.Done()
	l.Release()
	if code := Exit(ctx, e, nil); code != 143 {
		t.Errorf("Exit = %d, want 143", code)
	}
	for _, lock := range locks {
		if exists(filepath.Join(state, lock)) {
			t.Errorf("%s is left", lock)
		}
	}
}
