// Package run is what every command shares: where it reads and writes, its exit codes and how it
// reports a problem.
package run

import (
	"errors"
	"fmt"
	"io"

	"github.com/holtonma/hopper/cli/internal/clock"
)

// hopper's exit codes.
const (
	OK      = 0
	Error   = 1
	Usage   = 2
	Nothing = 3
	Later   = 4 // try again in a few minutes; only lane next has a use for it
)

// Env is what a command gets from outside.
type Env struct {
	Getenv         func(string) string
	Stdin          io.Reader
	Stdout, Stderr io.Writer
	Clock          clock.Clock
}

// Note tells the user something on stderr.
func (e Env) Note(message string) {
	// There is nowhere left to say that this failed.
	_, _ = fmt.Fprintf(e.Stderr, "hopper: %s\n", message)
}

// Fail tells the user what is wrong and returns the exit code.
func (e Env) Fail(code int, message string) int {
	e.Note(message)
	return code
}

// StateDir returns the folder of hopper's own state.
func (e Env) StateDir() (string, error) {
	base := e.Getenv("XDG_STATE_HOME")
	if base == "" {
		home := e.Getenv("HOME")
		if home == "" {
			return "", errors.New("neither XDG_STATE_HOME nor HOME is set, so there is no place for hopper's state; set HOME")
		}
		base = home + "/.local/state"
	}
	// Not filepath.Join, which takes a .. after a link for the wrong folder: the shell commands must
	// find what is written there.
	return base + "/hopper", nil
}
