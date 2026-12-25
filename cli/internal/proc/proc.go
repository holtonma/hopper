// Package proc starts other programs. It is the only package that may: always with an argument
// list, never a shell's text, and always with a time limit, but for Exec, which ends this process, and
// Start, whose program goes on alone.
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
	"syscall"
	"time"
)

// Cmd is a program to run.
type Cmd struct {
	Name string
	// Path is where the program is, for one that isn't found on PATH by its Name: only for Start and
	// Exec. It is absolute and ends in /Name, so the Name that a reader sees is the file that runs.
	Path string
	Args []string
	// Stdin is what the program reads; nothing when nil.
	Stdin io.Reader
	// Stderr gets what the program says on stderr; nobody does when nil.
	Stderr io.Writer
	// Env are settings (NAME=value) on top of this process's own.
	Env []string
	// Timeout is how long it may take. It must be set.
	Timeout time.Duration
	// Stop is how long it gets to clean up when it is stopped: it gets a TERM, and a KILL only after
	// that. When 0 it gets a KILL at once. What it started itself is left alone in both cases.
	Stop time.Duration
}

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
		return nil, fmt.Errorf("%s was given a path, which only Start and Exec take", c.Name)
	}
	ctx, cancel := context.WithTimeoutCause(ctx, c.Timeout, ErrTimeout)
	defer cancel()
	var stdout bytes.Buffer
	cmd := exec.CommandContext(ctx, c.Name, c.Args...)
	if errors.Is(cmd.Err, exec.ErrDot) { // see Path
		cmd.Err = nil
	}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = c.Stdin, &stdout, c.Stderr
	cmd.WaitDelay = grace
	if len(c.Env) > 0 {
		cmd.Env = append(os.Environ(), c.Env...)
	}
	if c.Stop > 0 {
		cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
		cmd.WaitDelay = c.Stop
	}
	err := cmd.Run()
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

// program returns the file that a Cmd for Start or Exec runs.
func (c Cmd) program() (string, error) {
	if c.Path == "" {
		return Path(c.Name)
	}
	if !filepath.IsAbs(c.Path) || filepath.Base(c.Path) != c.Name {
		return "", fmt.Errorf("%s isn't the absolute path of %s", c.Path, c.Name)
	}
	return c.Path, nil
}

// environ is this process's environment with the Cmd's settings on top.
func (c Cmd) environ() []string { return append(os.Environ(), c.Env...) }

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

// Exec becomes the program: this process runs it in its own place, with the same pid, stdin, stdout and
// stderr, so whoever started us sees the program and how it ends. It returns only when that fails.
func Exec(c Cmd) error {
	program, err := c.program()
	if err != nil {
		return err
	}
	return fmt.Errorf("%s: %w", c.Name, syscall.Exec(program, append([]string{program}, c.Args...), c.environ()))
}
