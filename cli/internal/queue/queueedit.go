package queue

import (
	"context"
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/holtonma/hopper/cli/internal/board"
	"github.com/holtonma/hopper/cli/internal/gh"
	"github.com/holtonma/hopper/cli/internal/refs"
	"github.com/holtonma/hopper/cli/internal/run"
)

// RunQueue is hopper queue: it shows the queue, or changes it with add, rm and clear.
func RunQueue(ctx context.Context, args []string, env run.Env) int {
	if len(args) == 0 || args[0] == "" || args[0] == "--json" {
		return showQueue(ctx, args, env)
	}
	rest := args[1:]
	switch args[0] {
	case "add":
		return edit(ctx, env, func(ctx context.Context, e *editor) error { return e.queueAdd(ctx, rest) })
	case "rm":
		return edit(ctx, env, func(ctx context.Context, e *editor) error { return e.queueRemove(ctx, rest) })
	case "clear":
		return edit(ctx, env, func(ctx context.Context, e *editor) error { return e.queueClear(ctx, rest) })
	}
	if !gh.Installed() {
		return env.Fail(run.Error, noGH)
	}
	return env.Fail(run.Usage, "unknown queue command: "+args[0]+" (show, add, rm, clear)")
}

// RunQueueAddQuiet is hopper queue add without its answers and events, for a car that a train bumps:
// the train has an event of its own.
func RunQueueAddQuiet(ctx context.Context, args []string, env run.Env) int {
	return edit(ctx, env, func(ctx context.Context, e *editor) error {
		e.quiet, e.silent = true, true
		return e.queueAdd(ctx, args)
	})
}

// needAll reads the board inside its lock, and returns the items of refs that must all be there.
func (e *editor) needAll(ctx context.Context, texts []string) ([]refs.Ref, []board.Item, error) {
	all, err := e.refs(ctx, texts)
	if err != nil {
		return nil, nil, err
	}
	if err := e.lockBoard(ctx); err != nil {
		return nil, nil, err
	}
	var items []board.Item
	for _, ref := range all {
		item, err := e.need(ref)
		if err != nil {
			return nil, nil, err
		}
		items = append(items, item)
	}
	return all, items, nil
}

func (e *editor) queueAdd(ctx context.Context, args []string) error {
	front := len(args) > 0 && args[0] == "--front"
	if front {
		args = args[1:]
	}
	if len(args) == 0 {
		return usage("queue add needs at least one issue ref.")
	}
	all, items, err := e.needAll(ctx, args)
	if err != nil {
		return err
	}
	if front {
		return e.queueFront(ctx, all, items)
	}
	next := int64(0)
	if queued := board.ByQueue(e.board.Items); len(queued) > 0 {
		next = int64(math.Floor(*queued[len(queued)-1].Queue))
	}
	places := map[string]string{} // of the items queued here, by item ID
	for i, item := range items {
		ref := all[i]
		at, queued := places[item.ItemID]
		if item.Queue != nil {
			at, queued = place(*item.Queue), true
		}
		if queued {
			if err := e.say("already queued: %s (at %s)", ref, at); err != nil {
				return err
			}
			continue
		}
		next++
		if err := e.setQueueAt(ctx, item.ItemID, next); err != nil {
			return err
		}
		places[item.ItemID] = fmt.Sprint(next)
		e.queued(ctx, ref.Repo, ref.String(), fmt.Sprintf("%s queued (at %d)", ref, next))
		if err := e.say("queued: %s (at %d)", ref, next); err != nil {
			return err
		}
	}
	return nil
}

// queueFront puts items at the front of the queue, in the order given, moving any that are queued. The
// rest comes after them in its order. Only what changes is written.
func (e *editor) queueFront(ctx context.Context, all []refs.Ref, items []board.Item) error {
	var order []board.Item
	first := map[string]bool{}
	for _, item := range items {
		if !first[item.ItemID] {
			first[item.ItemID] = true
			order = append(order, item)
		}
	}
	for _, item := range board.ByQueue(e.board.Items) {
		if !first[item.ItemID] {
			order = append(order, item)
		}
	}
	err := e.renumber(ctx, order, func(item board.Item, at int64) {
		if first[item.ItemID] {
			e.queued(ctx, item.Repo, item.Ref, fmt.Sprintf("%s queued (at %d)", item.Ref, at))
		}
	})
	for _, ref := range all {
		if err == nil {
			err = e.say("queued first: %s", ref)
		}
	}
	return err
}

// renumber gives items the places from 1 on, writing only what changes. wrote is called after each.
func (e *editor) renumber(ctx context.Context, items []board.Item, wrote func(item board.Item, at int64)) error {
	for i, item := range items {
		at := int64(i) + 1
		if item.Queue != nil && *item.Queue == float64(at) {
			continue
		}
		if err := e.setQueueAt(ctx, item.ItemID, at); err != nil {
			return err
		}
		wrote(item, at)
	}
	return nil
}

func (e *editor) queueRemove(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return usage("queue rm needs at least one issue ref.")
	}
	all, items, err := e.needAll(ctx, args)
	if err != nil {
		return err
	}
	var gone []board.Item
	var names []string
	for i, item := range items {
		names = append(names, all[i].String())
		if item.Queue != nil {
			gone = append(gone, item)
		} else if err := e.say("not queued: %s", all[i]); err != nil {
			return err
		}
	}
	if len(gone) == 0 {
		return nil
	}
	if err := e.unqueue(ctx, gone...); err != nil {
		return err
	}
	return e.say("removed from the queue: %s", strings.Join(names, " "))
}

// unqueue takes queued items off the queue and renumbers the rest.
func (e *editor) unqueue(ctx context.Context, gone ...board.Item) error {
	for _, item := range gone {
		if err := e.clearQueue(ctx, item.ItemID); err != nil {
			return err
		}
		e.queued(ctx, item.Repo, item.Ref, item.Ref+" taken off the queue")
	}
	rest := slices.DeleteFunc(board.ByQueue(e.board.Items), func(item board.Item) bool {
		return slices.ContainsFunc(gone, func(g board.Item) bool { return g.ItemID == item.ItemID })
	})
	return e.renumber(ctx, rest, func(board.Item, int64) {})
}

func (e *editor) queueClear(ctx context.Context, args []string) error {
	if len(args) > 0 {
		return usage("queue clear takes no arguments.")
	}
	if err := e.lockBoard(ctx); err != nil {
		return err
	}
	queued := board.ByQueue(e.board.Items)
	for _, item := range queued {
		if err := e.clearQueue(ctx, item.ItemID); err != nil {
			return err
		}
	}
	if len(queued) > 0 {
		e.queued(ctx, "", "", fmt.Sprintf("queue cleared (%d items)", len(queued)))
	}
	return e.say("queue cleared")
}
