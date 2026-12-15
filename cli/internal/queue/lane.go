package queue

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"github.com/holtonma/hopper/cli/internal/board"
	"github.com/holtonma/hopper/cli/internal/gh"
	"github.com/holtonma/hopper/cli/internal/jsontext"
	"github.com/holtonma/hopper/cli/internal/lanes"
	"github.com/holtonma/hopper/cli/internal/refs"
	"github.com/holtonma/hopper/cli/internal/run"
)

// Release-train lanes are rex-pair sessions that keep going: lane next picks the next item for one, and
// claims it under the lane lock, so that two lanes never take the same. See docs/conductor.md.

// holds are the labels that keep an item from the lanes.
var holds = []string{"owner-task", "needs-owner", "store-release", "wontfix"}

// laneItem is an item that a lane may take, and what lane next says about it.
type laneItem struct {
	board.Item
	said
	why  string
	pull *gh.Pull // an issue's open pull request
}

// RunLane is hopper lane next. bin/hopper has the help, and the error for another subcommand.
func RunLane(ctx context.Context, args []string, env run.Env) int {
	return edit(ctx, env, func(ctx context.Context, e *editor) error {
		if len(args) == 0 || args[0] != "next" {
			return usage("unknown lane command: %s (see hopper lane --help)", strings.Join(args, " "))
		}
		args = args[1:]
		var repo, lane string
		claim, asJSON := false, false
		for ; len(args) > 0; args = args[1:] {
			switch arg := args[0]; {
			case arg == "--claim":
				claim = true
			case arg == "--json":
				asJSON = true
			case arg == "--lane":
				if len(args) < 2 {
					return usage("--lane needs a name.")
				}
				lane = args[1]
				if !lanes.ValidName(lane) {
					return usage("--lane takes 1 to 64 letters, digits, dots, colons, - or _: %s", lane)
				}
				args = args[1:]
			case strings.HasPrefix(arg, "-"):
				return usage("unknown option for lane next: %s (see hopper lane --help)", arg)
			case repo != "":
				return usage("lane next takes one owner/repo.")
			default:
				repo = arg
			}
		}
		if repo == "" {
			return usage("usage: hopper lane next OWNER/REPO [--claim [--lane NAME]] [--json]")
		}
		if lane != "" && !claim {
			return usage("--lane only goes with --claim.")
		}
		if !refs.ValidRepo(repo) {
			return usage("lane next takes owner/repo: %s", repo)
		}
		// A lane needn't stop for what can work in a few minutes.
		e.locks.HeldCode = run.Later
		trace := func(string) {}
		if claim {
			if err := e.locks.Lane(ctx, repo); err != nil {
				return err
			}
			trace = e.locks.Trace
		}
		// Read the board only now, inside the lock: an earlier lane's claim is already on it.
		trace("board-read")
		if err := e.load(ctx); errors.Is(err, gh.ErrUnreachable) {
			return lanes.Fail(run.Later, err.Error())
		} else if err != nil {
			return err
		}
		trace("board-loaded")
		item, err := e.forLane(ctx, repo)
		if err != nil {
			return err
		}
		if claim {
			if _, err := e.claim(ctx, item.Item, lanes.Name(lane, env.Getenv)); err != nil {
				return err
			}
			trace("claimed")
			item.Status = new("In progress")
			e.locks.ReleaseLane()
		}
		if asJSON {
			e.say("%s", jsontext.Indent(item.public(claim)))
		} else {
			e.say("%s", item.line(claim))
		}
		return nil
	})
}

// forLane returns the item that a lane takes next in repo, from the loaded board and the items' comments.
func (e *editor) forLane(ctx context.Context, repo string) (laneItem, error) {
	items := laneTodo(e.board, repo)
	var ids []string
	for _, item := range items {
		if item.ContentID != "" {
			ids = append(ids, item.ContentID)
		}
	}
	if len(ids) == 0 {
		return laneItem{}, lanes.Fail(run.Nothing, "no item for a lane in "+repo+": nothing in Todo that a lane may take.")
	}
	about, err := e.client.LaneItems(ctx, ids)
	switch {
	case err == nil:
		return laneOrder(repo, items, about)[0], nil
	case errors.Is(err, gh.ErrUnreachable):
		return laneItem{}, lanes.Fail(run.Later, "can't reach GitHub to read the comments of "+repo+"'s candidates; try again in a few minutes.")
	case errors.Is(err, gh.ErrNoNodes):
		return laneItem{}, failed("GitHub's answer about the comments of %s's candidates isn't what hopper expects; try again, and report it if it stays.", repo)
	case errors.Is(err, gh.ErrOddNode):
		return laneItem{}, failed("can't order the items of %s, as GitHub's answer about them isn't what hopper expects; try again, and report it if it stays.", repo)
	}
	return laneItem{}, failed("can't read the comments of %s's candidates; check gh auth status and try again.", repo)
}

// laneTodo are the items of a repo that a lane may take: those in Todo without a label that holds them
// back. LANE_JQ in lib/hopper/cmd_lane.sh has the same rule for the map and the desk brief.
func laneTodo(b *board.Board, repo string) []board.Item {
	var items []board.Item
	for _, item := range b.Items {
		if !item.Archived && !item.Done() && jsontext.Lower(item.Repo) == jsontext.Lower(repo) &&
			jsontext.Lower(or(item.Status, "Todo")) == "todo" && !slices.ContainsFunc(holds, func(hold string) bool { return labelled(item, hold) }) {
			items = append(items, item)
		}
	}
	return items
}

func labelled(item board.Item, label string) bool {
	return slices.ContainsFunc(item.Labels, func(has string) bool { return jsontext.Lower(has) == label })
}

// laneOrder puts items in the order that lanes take them: those that a train sent back, the queue, those
// labelled ready-for-claude, and the rest; by place in the queue, priority and the board's order in each.
// lane_order in lib/hopper/cmd_lane.sh is the same for the map and the desk brief, and
// test/integration/lane_order.bats compares them.
func laneOrder(repo string, items []board.Item, about map[string]gh.LaneItem) []laneItem {
	var order []laneItem
	for _, item := range board.ByPriority(items) {
		info := about[item.ContentID]
		next := laneItem{Item: item, said: listen(info.Comments, item), why: "priority"}
		if open := gh.OpenPulls(repo, info.Pulls); item.Kind == "issue" && len(open) > 0 {
			next.pull = &open[0]
		}
		switch {
		case next.bump != nil:
			next.why = "bump"
		case item.Queue != nil:
			next.why = "queue"
		case labelled(item, "ready-for-claude"):
			next.why = "ready-for-claude"
		}
		order = append(order, next)
	}
	ranks := []string{"bump", "queue", "ready-for-claude", "priority"}
	slices.SortStableFunc(order, func(a, b laneItem) int {
		if c := cmp.Compare(slices.Index(ranks, a.why), slices.Index(ranks, b.why)); c != 0 {
			return c
		}
		switch {
		case a.Queue != nil && b.Queue != nil:
			return cmp.Compare(*a.Queue, *b.Queue)
		case a.Queue != nil:
			return -1
		case b.Queue != nil:
			return 1
		}
		return 0
	})
	return order
}

// public is the item as --json prints it.
func (i laneItem) public(claimed bool) *jsontext.Object {
	var queue, pull any
	if i.Queue != nil {
		queue = json.Number(i.QueueText)
	}
	if i.pull != nil {
		pull = object("ref", i.pull.Ref(), "number", i.pull.Number, "url", value(i.pull.URL),
			"head_branch", value(i.pull.HeadRefName), "draft", i.pull.IsDraft)
	}
	return object("ref", i.Ref, "kind", i.Kind, "repo", i.Repo, "number", i.Number, "title", i.Title, "url", i.URL,
		"labels", list(i.Labels), "priority", value(i.Priority), "status", value(i.Status), "queue", queue, "why", i.why,
		"bump", i.bump.public(), "prep", i.prep.public(), "owner_answers", publicAll(i.answers), "pr", pull, "claimed", claimed)
}

// line is the item as text.
func (i laneItem) line(claimed bool) string {
	kind, more := "", ""
	if i.Kind == "pr" {
		kind = "PR "
	}
	if len(i.Labels) > 0 {
		more = "  [" + strings.Join(i.Labels, ", ") + "]"
	}
	more += "  (" + or(i.Status, "Todo") + "; " + i.why + ")"
	if i.pull != nil {
		more += "  PR " + i.pull.Ref()
	}
	if claimed {
		more += "  claimed"
	}
	return or(i.Priority, "-") + "  " + kind + i.Ref + "  " + i.Title + more
}

// object is a JSON object of keys and their values, in that order.
func object(pairs ...any) *jsontext.Object {
	var o jsontext.Object
	for pair := range slices.Chunk(pairs, 2) {
		o.Set(pair[0].(string), pair[1])
	}
	return &o
}
