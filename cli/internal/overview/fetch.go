package overview

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/holtonma/hopper/cli/internal/proc"
	"github.com/holtonma/hopper/cli/internal/refs"
	"github.com/holtonma/hopper/cli/internal/screens"
)

// This file runs hopper's own read-only commands, as this same program, with the arguments allowed returns
// and no others (open.go is the only other one that starts a program: the browser). None of them changes
// GitHub, the queue, the trains or a session; hopper map --json keeps the board it read in hopper's state
// folder, as the map does, so that GitHub is asked at most once in BoardMaxAge, and board-items reads only
// that kept board.

// kind is a kind of data the board loads.
type kind int

const (
	snapshotKind kind = iota // hopper map --json --board-max-age AGE
	itemsKind                // hopper board-items: hopper list --all --json of the kept board
	pullsKind                // hopper board-pulls OWNER/REPO
	itemKind                 // hopper board-item OWNER/REPO NUMBER
	issuesKind               // hopper board-issues OWNER/REPO [CURSOR]: one page of a repo's open issues
)

// BoardMaxAge is how old, in seconds, the board in a snapshot may be: the map's own limit. KeptAge is the
// most the map takes, for the first snapshot: the kept board at once, whatever its age, when there is one.
const (
	BoardMaxAge = "55"
	KeptAge     = "999999"
)

// runCmd runs a program; the tests replace it to see what would run. A board takes it when it is made.
var runCmd = proc.Run

// runner is how a program is run.
type runner = func(context.Context, proc.Cmd) ([]byte, error)

// allowed is the argument list of each job: the only commands the board runs.
func allowed(j job) ([]string, error) {
	switch j.kind {
	case snapshotKind:
		if j.age != BoardMaxAge && j.age != KeptAge {
			return nil, errors.New("not an age the board asks for: " + j.age)
		}
		return []string{"map", "--json", "--board-max-age", j.age}, nil
	case itemsKind:
		return []string{"board-items"}, nil
	case pullsKind:
		if !validRepo(j.repo) {
			return nil, errors.New("not a repo: " + j.repo)
		}
		return []string{"board-pulls", j.repo}, nil
	case itemKind:
		if !validRepo(j.repo) || j.number < 1 || j.number > maxNumber {
			return nil, errors.New("not an item: " + j.repo + "#" + strconv.Itoa(j.number))
		}
		return []string{"board-item", j.repo, strconv.Itoa(j.number)}, nil
	case issuesKind:
		if !validRepo(j.repo) {
			return nil, errors.New("not a repo: " + j.repo)
		}
		if j.cursor == "" {
			return []string{"board-issues", j.repo}, nil
		}
		if !validCursor(j.cursor) {
			return nil, errors.New("not a page of issues: " + j.cursor)
		}
		return []string{"board-issues", j.repo, j.cursor}, nil
	}
	return nil, errors.New("the board has no such command")
}

// validRepo is an owner/repo that can't be taken for an option.
func validRepo(repo string) bool { return refs.ValidRepo(repo) && !strings.HasPrefix(repo, "-") }

// limit is how long a command may take.
func limit(k kind) time.Duration {
	switch k {
	case itemsKind:
		return 30 * time.Second
	case pullsKind, itemKind, issuesKind:
		return 60 * time.Second
	}
	return 90 * time.Second
}

// fetch runs the command of a job and returns what it printed. A failure is what the command said last.
func fetch(ctx context.Context, runs runner, j job) ([]byte, error) {
	args, err := allowed(j)
	if err != nil {
		return nil, err
	}
	var said strings.Builder
	out, err := runs(ctx, proc.Cmd{Name: "hopper", Self: true, Args: args, Stderr: &said, Timeout: limit(j.kind)})
	if err == nil {
		return out, nil
	}
	lines := strings.Split(strings.TrimSpace(said.String()), "\n")
	if last := screens.Clean(strings.TrimPrefix(lines[len(lines)-1], "hopper: ")); last != "" {
		return nil, errors.New(strings.TrimSuffix(last, "."))
	}
	return nil, errors.New(strings.TrimSuffix(screens.Clean(err.Error()), "."))
}
