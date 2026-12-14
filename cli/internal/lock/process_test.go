package lock

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/holtonma/hopper/cli/internal/clock"
)

// With this set to a folder, the test binary takes that lock, says so, and holds it until its
// stdin ends.
const holderOf = "LOCK_TEST_HOLDER"

func TestMain(m *testing.M) {
	if dir := os.Getenv(holderOf); dir != "" {
		os.Exit(hold(dir))
	}
	os.Exit(m.Run())
}

func hold(dir string) int {
	l, err := Take(context.Background(), clock.Real(), dir, 30*time.Second)
	if err != nil {
		fmt.Println(err)
		return 1
	}
	fmt.Println("held")
	_, _ = io.Copy(io.Discard, os.Stdin)
	if err := l.Drop(); err != nil {
		return 1
	}
	return 0
}

// The shell's holder, as hopper's shell commands take the same lock.
const shellHolder = `. ../../../lib/hopper/common.sh
lock_take "$1" 150 && echo held && read -r _
lock_drop "$1"`

// holders are the two kinds of process that take a lock.
func holders(dir string) map[string]func() *exec.Cmd {
	return map[string]func() *exec.Cmd{
		"go": func() *exec.Cmd {
			cmd := exec.Command(os.Args[0])
			cmd.Env = append(os.Environ(), holderOf+"="+dir)
			return cmd
		},
		"shell": func() *exec.Cmd { return exec.Command("/bin/bash", "-c", shellHolder, "_", dir) },
	}
}

// start runs a holder until it has the lock. release ends its stdin.
func start(t *testing.T, cmd *exec.Cmd) (release func()) {
	t.Helper()
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill() })
	if line, err := bufio.NewReader(stdout).ReadString('\n'); line != "held\n" {
		t.Fatalf("the holder said %q, %v", line, err)
	}
	return func() { _ = stdin.Close() }
}

func TestTwoProcesses(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "l")
	for name, holder := range holders(dir) {
		t.Run(name+" lets go", func(t *testing.T) {
			cmd := holder()
			release := start(t, cmd)
			if _, err := Take(t.Context(), clock.Real(), dir, 100*time.Millisecond); !errors.Is(err, ErrHeld) {
				t.Fatalf("while it is held, Take = %v", err)
			}
			release()
			l, err := Take(t.Context(), clock.Real(), dir, 30*time.Second)
			held(t, l, err)
			if err := cmd.Wait(); err != nil {
				t.Errorf("the holder: %v", err)
			}
		})
		t.Run(name+" is killed", func(t *testing.T) {
			cmd := holder()
			start(t, cmd)
			if err := cmd.Process.Kill(); err != nil {
				t.Fatal(err)
			}
			_ = cmd.Wait() // killed; until this its pid still counts as alive
			if got := marks(t, dir); len(got) != 1 {
				t.Fatalf("a killed holder leaves its mark: %q", got)
			}
			l, err := Take(t.Context(), clock.Real(), dir, 30*time.Second)
			held(t, l, err)
		})
	}
}

// The other way round: the shell waits for a lock that Go holds.
func TestTheShellWaitsForUs(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "l")
	l, err := Take(t.Context(), clock.Real(), dir, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	const try = `. ../../../lib/hopper/common.sh; lock_take "$1" 1; echo $?`
	if out, err := exec.Command("/bin/bash", "-c", try, "_", dir).Output(); err != nil || string(out) != "1\n" {
		t.Errorf("the shell's lock_take gave %q, %v; want 1, still held", out, err)
	}
	held(t, l, nil)
}
