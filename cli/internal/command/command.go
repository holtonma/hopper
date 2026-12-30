// Package command names hopper's commands that have moved to Go, and runs them.
package command

import (
	"context"
	"fmt"

	"github.com/holtonma/hopper/cli/internal/desk"
	"github.com/holtonma/hopper/cli/internal/events"
	"github.com/holtonma/hopper/cli/internal/guard"
	"github.com/holtonma/hopper/cli/internal/health"
	"github.com/holtonma/hopper/cli/internal/livemap"
	"github.com/holtonma/hopper/cli/internal/overview"
	"github.com/holtonma/hopper/cli/internal/queue"
	"github.com/holtonma/hopper/cli/internal/run"
	"github.com/holtonma/hopper/cli/internal/setup"
	"github.com/holtonma/hopper/cli/internal/slotrun"
	"github.com/holtonma/hopper/cli/internal/train"
	"github.com/holtonma/hopper/cli/internal/up"
	"github.com/holtonma/hopper/cli/internal/wake"
	"github.com/holtonma/hopper/cli/internal/worktree"
)

// Env is what a command gets from outside.
type Env = run.Env

// commands are the moved ones. bin/hopper hands over only those that go_command in
// lib/hopper/go.sh names; the others are for hopper's own shell code.
var commands = map[string]func(context.Context, []string, Env) int{
	"desk":           desk.Run,
	"doctor":         doctor,
	"init":           setup.RunInit,
	"install-skill":  setup.RunSkill,
	"events":         events.Run,
	"events-append":  events.RunAppend,
	"list":           queue.RunList,
	"next":           queue.RunNext,
	"queue":          queue.RunQueue,
	"report":         events.RunReport,
	"slot":           slotrun.Run,
	"slot-exec":      slotrun.RunExec, // hopper slot run starts each command with it
	"health":         health.Run,
	"brief":          queue.RunBrief,
	"name":           queue.RunName,
	"where":          queue.RunWhere,
	"add":            queue.RunAdd,
	"set":            queue.RunSet,
	"move":           queue.RunMove,
	"claim":          queue.RunClaim,
	"status":         queue.RunStatus,
	"done":           queue.RunDone,
	"shipped":        queue.RunShipped,
	"hold":           queue.RunHold,
	"lane":           lane,
	"map":            livemap.Run,
	"board":          overview.Run,
	"checkout-state": worktree.RunState,
	"worktree":       worktree.Run,
	"up":             up.Run,
	// Hidden ones: what the trains and tests call, and train itself.
	"add-quiet":             queue.RunAddQuiet,
	"board-item":            overview.RunItem,    // hopper board runs it
	"board-items":           queue.RunBoardItems, // hopper board runs it
	"board-issues":          overview.RunIssues,  // hopper board runs it
	"board-pulls":           overview.RunPulls,   // hopper board runs it
	"map-open":              livemap.RunOpen,     // hopper map starts it, to open the browser
	"queue-add-quiet":       queue.RunQueueAddQuiet,
	"status-car":            queue.RunStatusCar,
	"shipped-car":           queue.RunShippedCar,
	"train":                 train.Run,
	"train-guard":           guard.Run,
	"train-exec":            train.RunTrainExec,
	"train-proc-id":         train.RunProcID,
	"train-hold-rule":       train.RunHoldRule,
	"train-rules-finish":    train.RunRulesFinish,
	"train-rules-solve":     train.RunRulesSolve,
	"train-settings-errors": train.RunErrors,
	"train-status":          train.RunStatus,
	"wake":                  wake.Run,
}

// doctor is hopper doctor, which asks the trains about each repo that has them.
func doctor(ctx context.Context, args []string, env Env) int {
	return setup.RunDoctor(ctx, args, env, trainDoctor)
}

// trainDoctor prints doctor's lines about one repo with release trains.
func trainDoctor(ctx context.Context, repo string, env Env) int {
	return train.RunDoctor(ctx, []string{repo}, env)
}

// lane is hopper lane: the report on collisions reads the events log, and next the board.
func lane(ctx context.Context, args []string, env Env) int {
	if len(args) > 0 && args[0] == "collisions" {
		return events.RunCollisions(ctx, args, env)
	}
	return queue.RunLane(ctx, args, env)
}

// Run runs the command that args name and returns its exit code.
func Run(ctx context.Context, args []string, env Env) int {
	// A train bumps and parks items on the board, which is internal/queue's.
	train.SetBoard(queue.RunStatusCar, queue.RunQueueAddQuiet, queue.RunAddQuiet, queue.RunQueue, queue.RunShippedCar)
	if len(args) > 0 {
		if command, ok := commands[args[0]]; ok {
			return command(ctx, args[1:], env)
		}
	}
	return env.Fail(run.Usage, fmt.Sprintf("this program has no such command: %q. Use hopper itself (see hopper --help).", args))
}
