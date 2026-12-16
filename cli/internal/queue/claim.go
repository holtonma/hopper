package queue

import (
	"context"
	"strings"

	"github.com/holtonma/hopper/cli/internal/board"
	"github.com/holtonma/hopper/cli/internal/lanes"
	"github.com/holtonma/hopper/cli/internal/refs"
	"github.com/holtonma/hopper/cli/internal/run"
)

// RunClaim is hopper claim: an item In progress and assigned to the user, with a record of the lane that
// has it. One that another lane has In progress is refused without --force.
func RunClaim(ctx context.Context, args []string, env run.Env) int {
	return edit(ctx, env, func(ctx context.Context, e *editor) error {
		const one = "claim takes one issue ref (see hopper claim --help)"
		var text, lane string
		force := false
		for len(args) > 0 {
			switch arg := args[0]; {
			case arg == "--lane":
				if len(args) < 2 {
					return usage("--lane needs a name.")
				}
				lane = args[1]
				if !lanes.ValidName(lane) {
					return usage("--lane takes 1 to 64 letters, digits, dots, colons, - or _: %s", lane)
				}
				args = args[1:]
			case arg == "--force":
				force = true
			case strings.HasPrefix(arg, "-"):
				return usage("unknown option for claim: %s (see hopper claim --help)", arg)
			case text != "":
				return usage(one)
			default:
				text = arg
			}
			args = args[1:]
		}
		if text == "" {
			return usage(one)
		}
		ref, err := e.ref(ctx, text)
		if err != nil {
			return err
		}
		lane = lanes.Name(lane, env.Getenv)
		item, err := e.lockItem(ctx, ref)
		if err != nil {
			return err
		}
		// Status, not BoardStatus: a closed issue is Done, whatever column it was left in.
		if has := e.records.Lane(ref.String()); !force && has != "" && has != lane && is(item.Status, "in progress") {
			return failed("%[1]s is In progress for %[2]s; pick another item, or take it over with hopper claim %[1]s --force.", ref, has)
		}
		if ref, err = e.claim(ctx, item, lane); err != nil {
			return err
		}
		e.locks.ReleaseLane()
		e.say("%s: In progress, assigned to you%s", ref, e.noted())
		return nil
	})
}

// claim makes an item In progress and assigns it to the user, and records which lane has it ("" for none),
// with an event. Call it with the lane lock held, for an item that was read inside it. It returns the
// ref as the board writes it.
func (e *editor) claim(ctx context.Context, item board.Item, lane string) (refs.Ref, error) {
	ref := refs.Ref{Repo: item.Repo, Number: item.Number}
	if err := e.hasStatus("In progress"); err != nil {
		return ref, err
	}
	if item.Kind != "pr" {
		if err := e.reopenIfClosed(ctx, ref, item); err != nil {
			return ref, err
		}
	}
	if err := e.setStatus(ctx, item.ItemID, "In progress"); err != nil {
		return ref, err
	}
	if err := e.client.AssignMe(ctx, item.Kind, ref.Repo, number(ref)); err != nil {
		return ref, failed("set %s to In progress, but couldn't assign it to you.", ref)
	}
	e.records.Set(ctx, ref.String(), lane)
	by := ""
	if lane != "" {
		by = " by " + lane
	}
	e.event(ctx, "claimed", ref.Repo, ref.String(), ref.String()+" claimed"+by, new(false))
	return ref, nil
}

// lockItem takes the lane lock of a ref's repo, reads the board inside it, and returns the ref's item. A
// claim then sees all of a change that another command makes, or none of it.
func (e *editor) lockItem(ctx context.Context, ref refs.Ref) (board.Item, error) {
	if err := e.locks.Lane(ctx, ref.Repo); err != nil {
		return board.Item{}, err
	}
	if err := e.load(ctx); err != nil {
		return board.Item{}, err
	}
	return e.need(ref)
}
