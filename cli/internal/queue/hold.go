package queue

import (
	"context"
	"slices"
	"strings"

	"github.com/holtonma/hopper/cli/internal/board"
	"github.com/holtonma/hopper/cli/internal/run"
)

// RunHold is hopper hold. An item waits through GitHub's "blocked by" links: see board.Item.Status.
// Items are compared by the IDs of their issues, so the case of a ref never matters.
func RunHold(ctx context.Context, args []string, env run.Env) int {
	return edit(ctx, env, func(ctx context.Context, e *editor) error {
		var text string
		var deps []string
		until, clearing := false, false
		for _, arg := range args {
			switch {
			case arg == "--until":
				until = true
			case arg == "--clear":
				clearing = true
			case strings.HasPrefix(arg, "-"):
				return usage("unknown option for hold: %s (see hopper hold --help)", arg)
			case until:
				deps = append(deps, arg)
			case text != "":
				return usage("hold takes one issue ref before --until.")
			default:
				text = arg
			}
		}
		if text == "" || until == clearing || until && len(deps) == 0 {
			return usage("usage: hopper hold REF (--until REF2 [REF3...] | --clear)")
		}
		others, err := e.refs(ctx, deps)
		if err != nil {
			return err
		}
		ref, err := e.ref(ctx, text)
		if err != nil {
			return err
		}
		if clearing {
			if err := e.load(ctx); err != nil {
				return err
			}
			item, err := e.need(ref)
			if err != nil {
				return err
			}
			return e.holdClear(ctx, item)
		}
		item, err := e.lockItem(ctx, ref) // it can set Todo
		if err != nil {
			return err
		}

		// Check everything before the first write.
		if item.Kind == "pr" {
			return failed("%s is a pull request, and GitHub can only link issues; hold the issue it closes.", item.Ref)
		}
		if is(item.Status, "done") {
			return failed("%s is already done, so it can't wait.", item.Ref)
		}
		if err := e.hasStatus("Todo"); err != nil {
			return err
		}
		open := item.OpenBlockers()
		var links []board.Blocker // the new ones
		for _, other := range others {
			dep, err := e.need(other)
			if err != nil {
				return err
			}
			switch {
			case dep.ContentID == item.ContentID:
				return usage("%s can't wait for itself.", item.Ref)
			case dep.Kind == "pr":
				return failed("%s is a pull request, and GitHub can only link issues; wait for the issue it closes.", dep.Ref)
			case is(dep.Status, "done"):
				return failed("%s is already done, so there is nothing to wait for.", dep.Ref)
			case e.reaches(dep.ContentID, item.ContentID):
				return failed("%[1]s can't wait for %[2]s: %[2]s already waits for %[1]s (directly or through others).", item.Ref, dep.Ref)
			}
			same := func(b board.Blocker) bool { return b.ID == dep.ContentID }
			if !slices.ContainsFunc(open, same) && !slices.ContainsFunc(links, same) {
				links = append(links, board.Blocker{ID: dep.ContentID, State: "OPEN", Ref: dep.Ref})
			}
		}

		for _, link := range links {
			if err := e.client.Block(ctx, item.ContentID, link.ID); err != nil {
				return failed("couldn't link %s to %s on GitHub, so its Status wasn't changed. Run hopper hold again to finish.", item.Ref, link.Ref)
			}
		}
		if !is(item.BoardStatus, "todo") {
			if err := e.setStatus(ctx, item.ItemID, "Todo"); err != nil {
				return err
			}
		}
		e.records.Clear(item.Ref)
		e.locks.ReleaseLane()
		e.say("%s: Waiting for %s (back to Todo by itself after that)", item.Ref, shortRefs(item.Repo, append(open, links...)))
		return nil
	})
}

// reaches says whether one issue waits for another, through any number of open links. Links made on
// GitHub's own page can go round in a loop.
func (e *editor) reaches(from, to string) bool {
	next := map[string][]board.Blocker{}
	for _, item := range e.board.Items {
		next[item.ContentID] = item.OpenBlockers()
	}
	seen := map[string]bool{from: true}
	for look := []string{from}; len(look) > 0; look = look[1:] {
		if look[0] == to {
			return true
		}
		for _, b := range next[look[0]] {
			if !seen[b.ID] {
				seen[b.ID] = true
				look = append(look, b.ID)
			}
		}
	}
	return false
}

func (e *editor) holdClear(ctx context.Context, item board.Item) error {
	open := item.OpenBlockers()
	if len(open) == 0 {
		e.say("%s isn't waiting for anything.", item.Ref)
		return nil
	}
	for _, b := range open {
		if err := e.client.Unblock(ctx, item.ContentID, b.ID); err != nil {
			return failed("couldn't remove the link from %[1]s to %[2]s on GitHub. Run hopper hold %[1]s --clear again to finish.", item.Ref, b.Ref)
		}
	}
	e.say("%s: no longer waiting (%s)", item.Ref, or(item.BoardStatus, "Todo"))
	return nil
}
