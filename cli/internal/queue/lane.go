package queue

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"github.com/holtonma/hopper/cli/internal/candidates"
	"github.com/holtonma/hopper/cli/internal/gh"
	"github.com/holtonma/hopper/cli/internal/jsontext"
	"github.com/holtonma/hopper/cli/internal/lanes"
	"github.com/holtonma/hopper/cli/internal/refs"
	"github.com/holtonma/hopper/cli/internal/restart"
	"github.com/holtonma/hopper/cli/internal/run"
)

// Release-train lanes are rex-pair sessions that keep going: lane next picks the next item for one, and
// claims it under the lane lock, so that two lanes never take the same. See docs/conductor.md.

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
		// A rex-pair lane holds one item at a time. It is told to take the next one also when it was
		// opened again in the middle of one, after a restart (hopper up).
		rexLane := claim && lane == "" && env.Getenv("REX_PAIR_LANE") != ""
		if rexLane {
			if name := lanes.Name("", env.Getenv); name != "" {
				if held := e.heldBy(repo, name); held != "" {
					return lanes.Fail(run.Error, name+" already has "+held+" in progress, so it takes no other item; "+
						"stop here: the owner or hopper up tells it how to go on.")
				}
			}
		}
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
			if rexLane {
				if note := restart.Note(ctx, env, "lane", env.Getenv("REX_BLOCK"), jsontext.Lower(repo), item.Ref); note != "" {
					env.Note(note)
				}
			}
		}
		if asJSON {
			e.say("%s", jsontext.Indent(publicItem(item, claim)))
		} else {
			e.say("%s", itemLine(item, claim))
		}
		return nil
	})
}

// heldBy is the item of repo that lane has in progress, by its record and the board, or "".
func (e *editor) heldBy(repo, lane string) string {
	all, err := e.records.All()
	if err != nil {
		return ""
	}
	for _, r := range all {
		if r.Lane == nil || *r.Lane != lane || !strings.EqualFold(r.Repo, repo) {
			continue
		}
		for _, item := range e.board.Items {
			if strings.EqualFold(item.Ref, r.Ref) && item.Status != nil && strings.EqualFold(*item.Status, "In progress") {
				return r.Ref
			}
		}
	}
	return ""
}

// forLane returns the item that a lane takes next in repo, from the loaded board and the items' comments.
func (e *editor) forLane(ctx context.Context, repo string) (candidates.Item, error) {
	items := candidates.Todo(e.board, repo)
	var ids []string
	for _, item := range items {
		if item.ContentID != "" {
			ids = append(ids, item.ContentID)
		}
	}
	if len(ids) == 0 {
		return candidates.Item{}, lanes.Fail(run.Nothing, "no item for a lane in "+repo+": nothing in Todo that a lane may take.")
	}
	about, err := e.client.LaneItems(ctx, ids)
	switch {
	case err == nil:
		return candidates.Order(repo, items, about)[0], nil
	case errors.Is(err, gh.ErrUnreachable):
		return candidates.Item{}, lanes.Fail(run.Later, "can't reach GitHub to read the comments of "+repo+"'s candidates; try again in a few minutes.")
	case errors.Is(err, gh.ErrNoNodes):
		return candidates.Item{}, failed("GitHub's answer about the comments of %s's candidates isn't what hopper expects; try again, and report it if it stays.", repo)
	case errors.Is(err, gh.ErrOddNode):
		return candidates.Item{}, failed("can't order the items of %s, as GitHub's answer about them isn't what hopper expects; try again, and report it if it stays.", repo)
	}
	return candidates.Item{}, failed("can't read the comments of %s's candidates; check gh auth status and try again.", repo)
}

// object is a JSON object of keys and their values, in that order.
func object(pairs ...any) *jsontext.Object {
	var o jsontext.Object
	for pair := range slices.Chunk(pairs, 2) {
		o.Set(pair[0].(string), pair[1])
	}
	return &o
}

// publicItem is the item as --json prints it.
func publicItem(i candidates.Item, claimed bool) *jsontext.Object {
	var queue, pull any
	if i.Queue != nil {
		queue = json.Number(i.QueueText)
	}
	if i.Pull != nil {
		pull = object("ref", i.Pull.Ref(), "number", i.Pull.Number, "url", value(i.Pull.URL),
			"head_branch", value(i.Pull.HeadRefName), "draft", i.Pull.IsDraft)
	}
	return object("ref", i.Ref, "kind", i.Kind, "repo", i.Repo, "number", i.Number, "title", i.Title, "url", i.URL,
		"labels", list(i.Labels), "priority", value(i.Priority), "status", value(i.Status), "queue", queue, "why", i.Why,
		"bump", publicComment(i.Bump), "prep", publicPrep(i.Prep), "owner_answers", publicAll(i.Answers), "pr", pull, "claimed", claimed)
}

// itemLine is the item as text.
func itemLine(i candidates.Item, claimed bool) string {
	kind, more := "", ""
	if i.Kind == "pr" {
		kind = "PR "
	}
	if len(i.Labels) > 0 {
		more = "  [" + strings.Join(i.Labels, ", ") + "]"
	}
	more += "  (" + or(i.Status, "Todo") + "; " + i.Why + ")"
	if i.Pull != nil {
		more += "  PR " + i.Pull.Ref()
	}
	if claimed {
		more += "  claimed"
	}
	return or(i.Priority, "-") + "  " + kind + i.Ref + "  " + i.Title + more
}

func publicComment(c *candidates.Comment) any {
	if c == nil {
		return nil
	}
	return object("at", value(c.At), "body", c.Body)
}

func publicAll(comments []candidates.Comment) []any {
	all := []any{}
	for _, c := range comments {
		all = append(all, publicComment(&c))
	}
	return all
}

func publicPrep(p *candidates.Prep) any {
	if p == nil {
		return nil
	}
	return object("at", value(p.At), "verdict", orNull(p.Verdict), "planned_at", orNull(p.PlannedAt), "supersedes", orNull(p.Replaces))
}

func orNull(text string) any {
	if text == "" {
		return nil
	}
	return text
}
