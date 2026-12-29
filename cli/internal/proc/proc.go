// Package proc starts other programs. It is the only package that may: always with an argument
// list, never a shell's text, and always with a time limit, but for Exec and Become, which end this process,
// and Start, whose program goes on alone.
package proc

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"
)

// Cmd is a program to run.
type Cmd struct {
	Name string
	// Path is where the program is, for one that isn't found on PATH by its Name: only for Start and
	// Become. It is absolute and ends in /Name, so the Name that a reader sees is the file that runs.
	Path string
	Args []string
	// Stdin is what the program reads; nothing when nil.
	Stdin io.Reader
	// Stderr gets what the program says on stderr; nobody does when nil.
	Stderr io.Writer
	// Env are settings (NAME=value) on top of this process's own.
	Env []string
	// Unset are names of this process's settings that the program doesn't get.
	Unset []string
	// Dir is the folder it runs in; this process's own when "".
	Dir string
	// Stdout gets what it prints, instead of Run's answer, when it isn't nil.
	Stdout io.Writer
	// Timeout is how long it may take. It must be set.
	Timeout time.Duration
	// Stop is how long it gets to clean up when it is stopped: it gets a TERM, and a KILL only after
	// that. When 0 it gets a KILL at once. What it started itself is left alone in both cases.
	Stop time.Duration
	// Self runs this program again, the one that is running now; Name then only names it in messages.
	Self bool
	// Group gives the program a process group of its own. When it is stopped, and again when it has ended, the whole
	// group gets a KILL, so that nothing it started can keep its output open or go on (gh_until did that with perl).
	// Stop doesn't count then.
	Group bool
}

// executable is this program's path. Tests replace it.
var executable = os.Executable

// ErrTimeout says that a program was stopped because it took too long.
var ErrTimeout = errors.New("the program took too long")

// grace is how long a program's own children may keep its output open after it ended.
const grace = 2 * time.Second

// Find says whether a program is on PATH.
func Find(name string) bool {
	_, err := Path(name)
	return err == nil
}

// Path returns the absolute path of a program that is on PATH, with the links in it. Like a shell, and
// unlike Go, this package also uses folders that PATH names relative to the one we are in.
func Path(name string) (string, error) {
	path, err := exec.LookPath(name)
	if err != nil && !errors.Is(err, exec.ErrDot) {
		return "", err
	}
	return filepath.Abs(path)
}

// Run runs a program to its end and returns what it wrote to stdout, also when it fails. Its exit
// code decides: a child that it leaves behind, and that keeps stdout open, doesn't make it a failure,
// but what that child writes after a short grace is lost.
func Run(ctx context.Context, c Cmd) ([]byte, error) {
	if c.Timeout <= 0 {
		return nil, fmt.Errorf("%s was given no time limit", c.Name)
	}
	if c.Path != "" {
		return nil, fmt.Errorf("%s was given a path, which only Start and Become take", c.Name)
	}
	ctx, cancel := context.WithTimeoutCause(ctx, c.Timeout, ErrTimeout)
	defer cancel()
	var stdout bytes.Buffer
	name := c.Name
	if c.Self {
		path, err := executable()
		if err != nil {
			return nil, fmt.Errorf("couldn't find this program to run %s: %w", c.Name, err)
		}
		name = path
	}
	cmd := exec.CommandContext(ctx, name, c.Args...)
	if errors.Is(cmd.Err, exec.ErrDot) { // see Path
		cmd.Err = nil
	}
	cmd.Stdin, cmd.Stdout, cmd.Stderr, cmd.Dir = c.Stdin, &stdout, c.Stderr, c.Dir
	if c.Stdout != nil {
		cmd.Stdout = c.Stdout
	}
	cmd.WaitDelay = grace
	if len(c.Env) > 0 || len(c.Unset) > 0 {
		cmd.Env = append(Without(os.Environ(), c.Unset...), c.Env...)
	}
	switch {
	case c.Group:
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		cmd.Cancel = func() error { return killGroup(cmd.Process.Pid) }
	case c.Stop > 0:
		cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
		cmd.WaitDelay = c.Stop
	}
	err := cmd.Run()
	if c.Group && cmd.Process != nil {
		_ = killGroup(cmd.Process.Pid) // what it left running
	}
	if errors.Is(err, exec.ErrWaitDelay) { // only when the program itself succeeded
		return stdout.Bytes(), nil
	}
	if err != nil && ctx.Err() != nil {
		if cause := context.Cause(ctx); !errors.Is(cause, ErrTimeout) {
			return stdout.Bytes(), cause
		}
		return stdout.Bytes(), fmt.Errorf("%s didn't finish in %s: %w", c.Name, c.Timeout, ErrTimeout)
	}
	if err != nil {
		return stdout.Bytes(), fmt.Errorf("%s: %w", c.Name, err)
	}
	return stdout.Bytes(), nil
}

// killGroup sends KILL to the process group of pid, which Group made pid's own.
func killGroup(pid int) error { return syscall.Kill(-pid, syscall.SIGKILL) }

// program returns the file that a Cmd for Start or Become runs.
func (c Cmd) program() (string, error) {
	switch {
	case c.Self && c.Path != "":
		return "", fmt.Errorf("%s was given both Self and a path", c.Name)
	case c.Self:
		path, err := executable()
		if err != nil {
			return "", fmt.Errorf("couldn't find this program to run %s: %w", c.Name, err)
		}
		return path, nil
	case c.Path == "":
		return Path(c.Name)
	case !filepath.IsAbs(c.Path) || filepath.Base(c.Path) != c.Name:
		return "", fmt.Errorf("%s isn't the absolute path of %s", c.Path, c.Name)
	}
	return c.Path, nil
}

// environ is this process's environment, without the Cmd's Unset and with its settings on top.
func (c Cmd) environ() []string { return append(Without(os.Environ(), c.Unset...), c.Env...) }

// Start starts a program that goes on by itself: it reads nothing, its output goes nowhere, and nobody
// waits for it. It isn't stopped with this process.
func Start(c Cmd) error {
	program, err := c.program()
	if err != nil {
		return err
	}
	cmd := exec.Command(program, c.Args...)
	cmd.Env = c.environ()
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("%s: %w", c.Name, err)
	}
	return cmd.Process.Release()
}

// Become is Exec for a Cmd: this process runs its program in its own place, with the same pid, stdin, stdout and
// stderr, so whoever started us sees the program and how it ends. It returns only when that fails.
func Become(c Cmd) error {
	program, err := c.program()
	if err != nil {
		return err
	}
	if err := Exec(program, append([]string{program}, c.Args...), c.environ()); err != nil {
		return fmt.Errorf("%s: %w", c.Name, err)
	}
	return nil
}

// HopperOnly are the settings hopper gives its own program alone (cli_exec in lib/hopper/go.sh). Shell never
// exported them, so no program that hopper ran saw them: not gh, nor a train's tests, nor a git hook or filter (#355).
var HopperOnly = []string{"HOPPER_HOME"}

// Without returns settings (NAME=value) without those of the names given.
func Without(settings []string, names ...string) []string {
	kept := make([]string, 0, len(settings))
	for _, setting := range settings {
		name, _, _ := strings.Cut(setting, "=")
		if !slices.Contains(names, name) {
			kept = append(kept, setting)
		}
	}
	return kept
}

// LookIn finds a program as a shell would with PATH set to path: a name with a / in it is taken as it is, and the
// folders of path are tried in order, relative ones from dir. It returns "" when there is none.
func LookIn(path, dir, name string) string {
	if name == "" {
		return ""
	}
	if strings.Contains(name, "/") {
		return name
	}
	for _, folder := range filepath.SplitList(path) {
		if folder == "" {
			folder = "."
		}
		file := filepath.Join(folder, name)
		if !filepath.IsAbs(file) {
			file = filepath.Join(dir, file)
		}
		if info, err := os.Stat(file); err == nil && info.Mode().IsRegular() && info.Mode()&0o111 != 0 {
			return file
		}
	}
	return ""
}

// execve is syscall.Exec, which tests replace.
var execve = syscall.Exec

// Exec turns this process into the program in file, with the arguments argv (the first is its name) and exactly the
// settings given: it keeps its pid, and returns only when that fails. A file that the system can't start (an
// executable text without a #! line) is run by bash instead, as a shell would. That has no time limit: the program is
// no longer ours to stop.
func Exec(file string, argv, settings []string) error {
	err := execve(file, argv, settings)
	if errors.Is(err, syscall.ENOEXEC) {
		return execve("/bin/bash", append([]string{"/bin/bash", file}, argv[1:]...), settings)
	}
	return err
}

// ExitCode is the exit code of a program that Run ran and that failed, as a shell has it: 128 and the signal for one
// that a signal ended. ok is false when err doesn't say how a program ended (it couldn't start, or Run stopped it).
func ExitCode(err error) (code int, ok bool) {
	var exit *exec.ExitError
	if !errors.As(err, &exit) {
		return 0, false
	}
	if status, isWait := exit.Sys().(syscall.WaitStatus); isWait && status.Signaled() {
		return 128 + int(status.Signal()), true
	}
	return exit.ExitCode(), true
}
