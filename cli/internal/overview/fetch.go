package overview

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/holtonma/hopper/cli/internal/proc"
	"github.com/holtonma/hopper/cli/internal/refs"
	"github.com/holtonma/hopper/cli/internal/screens"
)

// This file is the only one of the board that runs anything: hopper's own read-only commands, as this same
// program, with the arguments allowed returns and no others. None of them changes GitHub, the queue, the
// trains or a session; hopper map --json keeps the board it read in hopper's state folder, as the map does,
// so that GitHub is asked at most once in BoardMaxAge.

// kind is a kind of data the board loads.
type kind int

const (
	snapshotKind kind = iota // hopper map --json
	itemsKind                // hopper list --all --json
	pullsKind                // hopper board-pulls OWNER/REPO
)

// BoardMaxAge is how old, in seconds, the board in a snapshot may be: the map's own limit.
const BoardMaxAge = "55"

// runCmd runs a program; the tests replace it to see what would run. A board takes it when it is made.
var runCmd = proc.Run

// runner is how a program is run.
type runner = func(context.Context, proc.Cmd) ([]byte, error)

// allowed is the argument list of each kind: the only commands the board runs.
func allowed(k kind, repo string) ([]string, error) {
	switch k {
	case snapshotKind:
		return []string{"map", "--json", "--board-max-age", BoardMaxAge}, nil
	case itemsKind:
		return []string{"list", "--all", "--json"}, nil
	case pullsKind:
		if !validRepo(repo) {
			return nil, errors.New("not a repo: " + repo)
		}
		return []string{"board-pulls", repo}, nil
	}
	return nil, errors.New("the board has no such command")
}

// validRepo is an owner/repo that can't be taken for an option.
func validRepo(repo string) bool { return refs.ValidRepo(repo) && !strings.HasPrefix(repo, "-") }

// limit is how long a command may take.
func limit(k kind) time.Duration {
	if k == pullsKind {
		return 60 * time.Second
	}
	return 90 * time.Second
}

// fetch runs the command of a kind and returns what it printed. A failure is what the command said last.
func fetch(ctx context.Context, runs runner, k kind, repo string) ([]byte, error) {
	args, err := allowed(k, repo)
	if err != nil {
		return nil, err
	}
	var said strings.Builder
	out, err := runs(ctx, proc.Cmd{Name: "hopper", Self: true, Args: args, Stderr: &said, Timeout: limit(k)})
	if err == nil {
		return out, nil
	}
	lines := strings.Split(strings.TrimSpace(said.String()), "\n")
	if last := screens.Clean(strings.TrimPrefix(lines[len(lines)-1], "hopper: ")); last != "" {
		return nil, errors.New(strings.TrimSuffix(last, "."))
	}
	return nil, errors.New(strings.TrimSuffix(screens.Clean(err.Error()), "."))
}
