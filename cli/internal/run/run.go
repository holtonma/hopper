// Package run is what every command shares: where it reads and writes, its exit codes and how it
// reports a problem.
package run

import (
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strconv"
	"strings"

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

// Unix is the time in seconds: the clock's, or HOPPER_NOW, for tests.
func (e Env) Unix() (int64, error) {
	set := e.Getenv("HOPPER_NOW")
	if set == "" {
		return e.Clock.Now().Unix(), nil
	}
	now, err := strconv.ParseInt(set, 10, 64)
	if err != nil {
		return 0, errors.New("HOPPER_NOW must be a time in seconds, not: " + set)
	}
	return now, nil
}

// PaneName is the name of a Rex block's files: each byte that could mean something in a path is a _.
func PaneName(block string) string {
	name := []byte(block)
	for i, c := range name {
		plain := c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '.' || c == '_' || c == '-'
		if !plain {
			name[i] = '_'
		}
	}
	return string(name)
}

// RefreshFile is where hopper wake keeps a pane's request for a fresh context. hopper events looks
// whether it is there, so that the waits of the old context end. Without a state folder it is "".
// It is joined as panes in internal/wake joins that folder, or the two could differ after a link; only
// this program reads requests.
func (e Env) RefreshFile(block string) string {
	state, err := e.StateDir()
	if err != nil {
		return ""
	}
	return filepath.Join(state, "wake", PaneName(block)+".refresh")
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

// OneLine is a text on one line, at most 200 characters.
func OneLine(text string) string {
	text = strings.NewReplacer("\n", " ", "\r", " ", "\t", " ").Replace(text)
	if r := []rune(text); len(r) > 200 {
		return string(r[:199]) + "…"
	}
	return text
}

// Basics returns what is missing of what hopper needs for init, doctor and map, or "": jq, then gh, as
// need_basics in lib/hopper/common.sh checks before the shell commands.
func Basics(find func(string) bool) string {
	if !find("jq") {
		return "jq is needed (brew install jq, or apt install jq)."
	}
	if !find("gh") {
		return "gh is needed (https://cli.github.com)."
	}
	return ""
}
