// Package proc starts other programs. It is the only package that may: always with an argument
// list, never a shell's text, and always with a time limit.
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
