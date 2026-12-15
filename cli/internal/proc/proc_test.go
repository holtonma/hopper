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
