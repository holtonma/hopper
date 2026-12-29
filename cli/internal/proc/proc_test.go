package proc

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

const long = time.Minute

func TestRun(t *testing.T) {
	var stderr strings.Builder
	// The arguments reach the program as they are: no shell of ours reads them.
	out, err := Run(t.Context(), Cmd{
		Name: "sh", Args: []string{"-c", `cat; printf '%s|' "$@"; echo problem >&2`, "_", "a b", "$HOME", "`id`"},
		Stdin: strings.NewReader("in:"), Stderr: &stderr, Timeout: long,
	})
	if err != nil || string(out) != "in:a b|$HOME|`id`|" || stderr.String() != "problem\n" {
		t.Errorf("got %q, %v and %q on stderr", out, err, &stderr)
	}
}

func TestAFailureKeepsTheOutput(t *testing.T) {
	out, err := Run(t.Context(), Cmd{Name: "sh", Args: []string{"-c", "echo half; exit 3"}, Timeout: long})
	if err == nil || string(out) != "half\n" || errors.Is(err, ErrTimeout) {
		t.Errorf("got %q, %v", out, err)
	}
	if _, err := Run(t.Context(), Cmd{Name: "hopper-no-such-program", Timeout: long}); err == nil {
		t.Error("a program that isn't there must be an error")
	}
}

func TestATimeLimitIsNeeded(t *testing.T) {
	if _, err := Run(t.Context(), Cmd{Name: "true"}); err == nil || !strings.Contains(err.Error(), "no time limit") {
		t.Errorf("without a limit: %v", err)
	}
}

func TestStopsAtTheLimit(t *testing.T) {
	// The child keeps stdout open, which must not keep us waiting for it.
	out, err := Run(t.Context(), Cmd{Name: "sh", Args: []string{"-c", "echo start; sleep 60 & wait"}, Timeout: 500 * time.Millisecond})
	if !errors.Is(err, ErrTimeout) || !strings.Contains(err.Error(), "sh didn't finish in 500ms") || string(out) != "start\n" {
		t.Errorf("got %q, %v", out, err)
	}
}

func TestAChildLeftBehind(t *testing.T) {
	for script, ok := range map[string]bool{"sleep 60 & echo $!": true, "sleep 60 & echo $!; exit 3": false} {
		out, err := Run(t.Context(), Cmd{Name: "sh", Args: []string{"-c", script}, Timeout: long})
		pid, notANumber := strconv.Atoi(strings.TrimSpace(string(out)))
		if (err == nil) != ok || notANumber != nil {
			t.Errorf("%s: got %q, %v", script, out, err)
			continue
		}
		if err := syscall.Kill(pid, syscall.SIGKILL); err != nil {
			t.Errorf("the child must still be there: %v", err)
		}
	}
}

func TestStopsWithItsContext(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Run(ctx, Cmd{Name: "sleep", Args: []string{"60"}, Timeout: long}); !errors.Is(err, context.Canceled) {
		t.Errorf("got %v", err)
	}
}

func TestFind(t *testing.T) {
	if !Find("sh") || Find("hopper-no-such-program") {
		t.Error("sh is on PATH, and the other is not")
	}
}

// A shell runs a program from a folder that PATH names relative to this one, and so does hopper.
func TestARelativeFolderInPath(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.Mkdir("bin", 0o777); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("bin/hopper-odd", []byte("#!/bin/sh\necho ran\n"), 0o777); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", "./bin:"+os.Getenv("PATH"))
	want := filepath.Join(os.Getenv("PWD"), "bin", "hopper-odd")
	if path, err := Path("hopper-odd"); path != want || err != nil || !Find("hopper-odd") {
		t.Errorf("Path = %q, %v, want %q", path, err, want)
	}
	if out, err := Run(t.Context(), Cmd{Name: "hopper-odd", Timeout: long}); string(out) != "ran\n" || err != nil {
		t.Errorf("Run = %q, %v", out, err)
	}
	if path, err := Path("hopper-none"); err == nil || Find("hopper-none") {
		t.Errorf("a program that isn't there: %q", path)
	}
}

func TestSettingsOnTopOfOurOwn(t *testing.T) {
	t.Setenv("PROC_OURS", "ours")
	t.Setenv("PROC_BOTH", "ours")
	out, err := Run(t.Context(), Cmd{Name: "sh", Args: []string{"-c", `echo "$PROC_OURS $PROC_BOTH"`},
		Env: []string{"PROC_BOTH=theirs"}, Timeout: long})
	if err != nil || string(out) != "ours theirs\n" {
		t.Errorf("got %q, %v", out, err)
	}
}

func TestTimeToCleanUp(t *testing.T) {
	started := time.Now()
	// The program cleans up at the TERM. Its child, which keeps stdout open, doesn't keep us waiting.
	out, err := Run(t.Context(), Cmd{Name: "sh", Args: []string{"-c", "trap 'echo cleaned; exit 1' TERM; echo start; sleep 60 & wait"},
		Timeout: time.Second, Stop: 2 * time.Second})
	if !errors.Is(err, ErrTimeout) || string(out) != "start\ncleaned\n" {
		t.Errorf("got %q, %v", out, err)
	}
	// One that doesn't listen is killed after Stop.
	out, err = Run(t.Context(), Cmd{Name: "sh", Args: []string{"-c", "trap '' TERM; echo start; while :; do sleep 0.1; done"},
		Timeout: time.Second, Stop: 500 * time.Millisecond})
	if !errors.Is(err, ErrTimeout) || string(out) != "start\n" {
		t.Errorf("got %q, %v", out, err)
	}
	if took := time.Since(started); took > 40*time.Second {
		t.Errorf("both took %s", took)
	}
}

func TestStart(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(dir+"/mark", []byte("#!/bin/sh\necho \"$1 $HOPPER_X\" >\"$0.out\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := Start(Cmd{Name: "mark", Path: dir + "/mark", Args: []string{"ran"}, Env: []string{"HOPPER_X=set"}}); err != nil {
		t.Fatal(err)
	}
	for range 600 { // it goes on by itself; nobody waits for it
		if text, _ := os.ReadFile(dir + "/mark.out"); string(text) == "ran set\n" {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if text, _ := os.ReadFile(dir + "/mark.out"); string(text) != "ran set\n" {
		t.Errorf("it wrote %q", text)
	}
	for _, c := range []Cmd{
		{Name: "mark", Path: "mark"},         // not absolute
		{Name: "mark", Path: dir + "/other"}, // not the file the name says
		{Name: "no-such-program-here"},       // not on PATH
		{Name: "mark", Self: true, Path: dir + "/mark"},
	} {
		if Start(c) == nil || Become(c) == nil {
			t.Errorf("%+v must be refused", c)
		}
	}
	if err := os.WriteFile(dir+"/broken", []byte("not a program"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Start(Cmd{Name: "broken", Path: dir + "/broken"}); err == nil {
		t.Error("a file that can't run must fail")
	}
	if _, err := Run(t.Context(), Cmd{Name: "mark", Path: dir + "/mark", Timeout: long}); err == nil {
		t.Error("Run must refuse a Path")
	}
}

// TestBecome runs this test binary again, which then becomes sh through Exec.
func TestBecome(t *testing.T) {
	if os.Getenv("HOPPER_EXEC_TEST") == "1" {
		err := Become(Cmd{Name: "sh", Args: []string{"-c", `echo "became $HOPPER_Y"`}, Env: []string{"HOPPER_Y=sh"}})
		t.Fatalf("Exec returned: %v", err)
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", filepath.Dir(self)+":"+os.Getenv("PATH"))
	out, err := Run(t.Context(), Cmd{Name: filepath.Base(self), Args: []string{"-test.run=^TestBecome$"},
		Env: []string{"HOPPER_EXEC_TEST=1"}, Timeout: long})
	if err != nil || string(out) != "became sh\n" {
		t.Errorf("got %q, %v", out, err)
	}
}

// Self starts this program again, here the test binary, which runs no test with -test.run=^$; and when it
// can't be found, neither Start nor Become runs anything.
func TestStartSelf(t *testing.T) {
	if err := Start(Cmd{Name: "hopper", Self: true, Args: []string{"-test.run=^$"}}); err != nil {
		t.Errorf("Start = %v", err)
	}
	executable = func() (string, error) { return "", errors.New("gone") }
	t.Cleanup(func() { executable = os.Executable })
	for _, err := range []error{Start(Cmd{Name: "hopper", Self: true}), Become(Cmd{Name: "hopper", Self: true})} {
		if err == nil || err.Error() != "couldn't find this program to run hopper: gone" {
			t.Errorf("got %v", err)
		}
	}
}

func TestFolderOutputAndUnset(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PROC_GONE", "x")
	var out strings.Builder
	got, err := Run(t.Context(), Cmd{Name: "sh", Args: []string{"-c", `pwd; echo "${PROC_GONE:-unset} $PROC_SET"`}, Dir: dir,
		Stdout: &out, Unset: []string{"PROC_GONE"}, Env: []string{"PROC_SET=y"}, Timeout: time.Minute})
	real, _ := filepath.EvalSymlinks(dir)
	if err != nil || len(got) != 0 || out.String() != real+"\nunset y\n" {
		t.Errorf("got %q, %q, %v", got, out.String(), err)
	}
}

func TestWithout(t *testing.T) {
	got := Without([]string{"A=1", "B=2", "AB=3", "C"}, "A", "C")
	if strings.Join(got, " ") != "B=2 AB=3" {
		t.Errorf("got %q", got)
	}
}

func TestLookIn(t *testing.T) {
	dir := t.TempDir()
	for _, f := range []string{"bin/run", "rel/run2", "bin/plain"} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, f)), 0o777); err != nil {
			t.Fatal(err)
		}
		mode := os.FileMode(0o777)
		if f == "bin/plain" {
			mode = 0o666
		}
		if err := os.WriteFile(filepath.Join(dir, f), nil, mode); err != nil {
			t.Fatal(err)
		}
	}
	path := dir + "/bin::rel"
	for name, want := range map[string]string{
		"run": dir + "/bin/run", "run2": dir + "/rel/run2", "plain": "", "nope": "", "": "", "./x/y": "./x/y",
	} {
		if got := LookIn(path, dir, name); got != want {
			t.Errorf("LookIn(%q) = %q, want %q", name, got, want)
		}
	}
	// An empty entry is the folder itself.
	if got := LookIn(":", dir+"/bin", "run"); got != dir+"/bin/run" {
		t.Errorf("an empty entry: %q", got)
	}
}

// Self runs this program again: here the test binary, which runs no test with -test.run=^$.
func TestSelf(t *testing.T) {
	if _, err := Run(t.Context(), Cmd{Name: "hopper", Self: true, Args: []string{"-test.run=^$"}, Timeout: time.Minute}); err != nil {
		t.Errorf("Run = %v", err)
	}
	executable = func() (string, error) { return "", errors.New("gone") }
	t.Cleanup(func() { executable = os.Executable })
	if _, err := Run(t.Context(), Cmd{Name: "hopper", Self: true, Timeout: time.Minute}); err == nil ||
		err.Error() != "couldn't find this program to run hopper: gone" {
		t.Errorf("Run = %v", err)
	}
}

func TestExec(t *testing.T) {
	var calls [][]string
	execve = func(file string, argv, env []string) error {
		calls = append(calls, append([]string{file}, argv...))
		if file == "/bin/bash" {
			return errors.New("no bash")
		}
		return syscall.ENOEXEC
	}
	t.Cleanup(func() { execve = syscall.Exec })
	if err := Exec("/x/script", []string{"script", "a"}, []string{"A=1"}); err == nil || err.Error() != "no bash" {
		t.Errorf("got %v", err)
	}
	if len(calls) != 2 || strings.Join(calls[0], " ") != "/x/script script a" || strings.Join(calls[1], " ") != "/bin/bash /bin/bash /x/script a" {
		t.Errorf("calls %q", calls)
	}
	execve = func(string, []string, []string) error { return syscall.EACCES }
	if err := Exec("/x/y", []string{"y"}, nil); !errors.Is(err, syscall.EACCES) {
		t.Errorf("got %v", err)
	}
}

func TestExitCode(t *testing.T) {
	_, err := Run(t.Context(), Cmd{Name: "sh", Args: []string{"-c", "exit 7"}, Timeout: long})
	if code, ok := ExitCode(err); code != 7 || !ok {
		t.Errorf("an exit: got %d, %v", code, ok)
	}
	_, err = Run(t.Context(), Cmd{Name: "sh", Args: []string{"-c", "kill -TERM $$"}, Timeout: long})
	if code, ok := ExitCode(err); code != 143 || !ok {
		t.Errorf("a signal: got %d, %v", code, ok)
	}
	_, err = Run(t.Context(), Cmd{Name: "hopper-no-such-program", Timeout: long})
	if code, ok := ExitCode(err); code != 0 || ok {
		t.Errorf("no program: got %d, %v", code, ok)
	}
	if code, ok := ExitCode(nil); code != 0 || ok {
		t.Errorf("no error: got %d, %v", code, ok)
	}
}

// gone says whether pid has ended within a few seconds.
func gone(pid int) bool {
	for range 100 {
		if syscall.Kill(pid, 0) != nil {
			return true
		}
		time.Sleep(50 * time.Millisecond)
	}
	return false
}

func TestAGroupEndsWithItsProgram(t *testing.T) {
	for script, timeout := range map[string]time.Duration{
		"sleep 60 & echo $!":           long,                   // it ended, and left a child
		"sleep 60 & echo $!; wait":     500 * time.Millisecond, // it was stopped, with a child that holds stdout open
		"sleep 60 & echo $! >&2; wait": 500 * time.Millisecond,
	} {
		var said strings.Builder
		out, err := Run(t.Context(), Cmd{Name: "sh", Args: []string{"-c", script}, Stderr: &said, Timeout: timeout, Group: true})
		if timeout != long && !errors.Is(err, ErrTimeout) {
			t.Errorf("%s: got %v", script, err)
		}
		pid, notANumber := strconv.Atoi(strings.TrimSpace(string(out) + said.String()))
		if notANumber != nil {
			t.Errorf("%s: got %q and %q", script, out, &said)
			continue
		}
		if !gone(pid) {
			_ = syscall.Kill(pid, syscall.SIGKILL)
			t.Errorf("%s: the child must have been stopped with its group", script)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Run(ctx, Cmd{Name: "sleep", Args: []string{"60"}, Timeout: long, Group: true}); !errors.Is(err, context.Canceled) {
		t.Errorf("a cancelled group: %v", err)
	}
}
