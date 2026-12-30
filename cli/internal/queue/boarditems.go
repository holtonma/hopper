package queue

import (
	"context"
	"strconv"

	"github.com/holtonma/hopper/cli/internal/board"
	"github.com/holtonma/hopper/cli/internal/config"
	"github.com/holtonma/hopper/cli/internal/keptboard"
	"github.com/holtonma/hopper/cli/internal/run"
)

// RunBoardItems is hopper board-items: what hopper list --all --json prints, from the board that hopper map
// keeps (internal/keptboard), whatever its age. It never asks GitHub, so hopper board gets its items from
// the very board its snapshot used, at once. bin/hopper doesn't hand it over: the board runs it as this
// program.
func RunBoardItems(_ context.Context, args []string, env run.Env) int {
	if len(args) != 0 {
		return env.Fail(run.Usage, "board-items takes no arguments; it is for hopper board.")
	}
	cfg, err := config.Load(env)
	if err != nil {
		return env.Fail(run.Error, err.Error())
	}
	project, err := cfg.Project()
	if err != nil {
		return env.Fail(run.Error, err.Error())
	}
	b, _, err := keptboard.Kept(env, project)
	if err != nil {
		return env.Fail(run.Error, err.Error())
	}
	return say(env, ListJSON(b))
}

// ListJSON is what hopper list --all --json prints of a board. A board that was kept has no QueueText (it
// isn't kept), so the place in the queue is written from Queue: the same number.
func ListJSON(b *board.Board) string {
	f := filter{all: true, json: true}
	items := f.of(b, board.ByPriority)
	for i := range items {
		if items[i].Queue != nil && items[i].QueueText == "" {
			items[i].QueueText = strconv.FormatFloat(*items[i].Queue, 'f', -1, 64)
		}
	}
	return jsonList(items)
}
