package queue

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/holtonma/hopper/cli/internal/jsontext"
	"github.com/holtonma/hopper/cli/internal/lanes"
	"github.com/holtonma/hopper/cli/internal/refs"
	"github.com/holtonma/hopper/cli/internal/run"
)

// RunAdd is hopper add. New items get Status Todo. Items already there keep their Status and their
// place in the queue; --priority goes to both, since it was asked for. A message that can't be written
// is no failed add (#231).
func RunAdd(ctx context.Context, args []string, env run.Env) int {
	return edit(ctx, env, func(ctx context.Context, e *editor) error {
		e.unsaidFine = true
		return e.add(ctx, args)
	})
}

// RunAddQuiet is RunAdd without its answers and events, for a train's follow-ups.
func RunAddQuiet(ctx context.Context, args []string, env run.Env) int {
	return edit(ctx, env, func(ctx context.Context, e *editor) error {
		e.quiet, e.silent = true, true
		return e.add(ctx, args)
	})
}

func (e *editor) add(ctx context.Context, args []string) error {
	var p, repo string
	var open, dependabot bool
	var texts []string
	for len(args) > 0 {
		arg := args[0]
		args = args[1:]
		switch {
		case arg == "--priority" || arg == "--repo":
			if len(args) == 0 {
				return usage("%s needs %s.", arg, map[string]string{"--priority": "a value", "--repo": "owner/repo"}[arg])
			}
			value := args[0]
			args = args[1:]
			if arg == "--repo" {
				if !refs.ValidRepo(value) {
					return usage("--repo takes owner/repo: %s", value)
				}
				repo = value
				continue
			}
			var err error
			if p, err = priority(value); err != nil {
				return err
			}
		case arg == "--open":
			open = true
		case arg == "--dependabot":
			dependabot = true
		case strings.HasPrefix(arg, "-"):
			return usage("unknown option for add: %s (see hopper add --help)", arg)
		default:
			texts = append(texts, arg)
		}
	}
	bulk := open || dependabot
	if (bulk || repo != "") && (!bulk || repo == "" || len(texts) > 0) {
		return usage("use either: hopper add REF... or: hopper add --repo owner/repo (--open | --dependabot)")
	}
	if !bulk && len(texts) == 0 {
		return usage("add needs at least one issue or PR ref (see hopper add --help)")
	}
	// Check every ref before changing anything.
	all, err := e.refs(ctx, texts)
	if err != nil {
		return err
	}
	if err := e.load(ctx); err != nil {
		return err
	}
	if bulk {
		return e.addAll(ctx, repo, p, open, dependabot)
	}
	for _, ref := range all {
		what, _, err := e.addOne(ctx, ref, p)
		if what != "" {
			e.queued(context.WithoutCancel(ctx), ref.Repo, ref.String(), what) // also after a signal
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// addAll adds the open issues of a repo, or Dependabot's open pull requests, or both, that aren't on
// the board.
func (e *editor) addAll(ctx context.Context, repo, p string, open, dependabot bool) error {
	var numbers []string
	if open {
		issues, err := e.client.OpenIssues(ctx, repo)
		if err != nil {
			return failed("can't list the open issues of %s.", repo)
		}
		numbers = issues
	}
	if dependabot {
		pulls, err := e.client.OpenDependabotPulls(ctx, repo)
		if err != nil {
			return failed("can't list the open pull requests of %s.", repo)
		}
		numbers = append(numbers, pulls...)
	}
	added := 0
	var stopped error
	for _, number := range numbers {
		ref, err := e.ref(ctx, repo+"#"+number)
		if err != nil {
			return err
		}
		if _, there := e.board.Find(ref); there {
			continue
		}
		_, isNew, err := e.addOne(ctx, ref, p)
		if isNew {
			added++
		}
		if err != nil {
			// It stops here, but what was added still gets its event (#223).
			stopped = &lanes.Failure{Code: lanes.Exit(ctx, e.env, err)}
			break
		}
	}
	done := fmt.Sprintf("%d added from %s", added, repo)
	if added > 0 {
		e.queued(context.WithoutCancel(ctx), repo, "", done) // also after a signal
	}
	e.say("%s.", done)
	return stopped
}

// addOne puts an item on the board. what is what it changed, for the event: "" when nothing. When it
// added the item and a later write failed, what and isNew are set beside the error (#229).
func (e *editor) addOne(ctx context.Context, ref refs.Ref, p string) (what string, isNew bool, err error) {
	fix := fmt.Sprintf("hopper set %s --priority %s", ref, p)
	item, there := e.board.Find(ref)
	if !there {
		content, err := e.client.ContentID(ctx, ref.Repo, strconv.Itoa(ref.Number))
		if err != nil {
			return "", false, failed("can't find issue or PR %s. Check the ref and that gh can see the repo.", ref)
		}
		if err := e.hasStatus("Todo"); err != nil {
			return "", false, err
		}
		if p != "" {
			if err := e.hasPriority(p); err != nil {
				return "", false, err
			}
		}
		// An item with no Status counts as Todo, so a lane could claim it before its first Status is
		// written, and lose it to that Todo. Hence the lane lock around both, for this item only.
		if err := e.locks.Lane(ctx, ref.Repo); err != nil {
			return "", false, err
		}
		id, status, err := e.client.AddItem(ctx, e.board.ProjectID, content)
		if err != nil {
			return "", false, failed("couldn't add %s to the project.", ref)
		}
		item.ItemID = id
		switch jsontext.Lower(status) {
		case "in progress", "needs you", "in review", "done":
			// Added by someone else since the board was read, and moved on: that Status stays.
		default:
			// It is on the board now, whatever fails.
			isNew, what = true, ref.String()+" added"
			if err := e.setStatus(ctx, id, "Todo"); err != nil {
				e.locks.ReleaseLane()
				left := statusLeft(ref, status)
				if p != "" {
					left += " Set its priority with: " + fix
				}
				return what, true, e.unfinished(ctx, err, "%s was added, %s", ref, left)
			}
		}
		e.locks.ReleaseLane()
	}
	with := ""
	if p != "" {
		if err := e.setPriority(ctx, item.ItemID, p); err != nil {
			if isNew {
				return what, true, e.unfinished(ctx, err, "%s was added, but without its priority. Set it with: %s", ref, fix)
			}
			return "", false, e.unfinished(ctx, err, "%s was on the board already, but its priority wasn't set. Set it with: %s", ref, fix)
		}
		with = " (priority " + p + ")"
	}
	switch {
	case isNew:
		e.say("added: %s%s", ref, with)
		return what + with, true, nil
	case item.Archived:
		e.say("already present, archived: %s%s. Unarchive it on the board to see it here.", ref, with)
	default:
		e.say("already present: %s%s", ref, with)
	}
	if p != "" {
		what = ref.String() + ": priority " + p
	}
	return what, false, nil
}

// statusLeft says where an added item stands whose Status couldn't be set. status is the one it had.
func statusLeft(ref refs.Ref, status string) string {
	switch jsontext.Lower(status) {
	case "":
		return "but without a Status, which counts as Todo."
	case "todo":
		return "and its Status was Todo already."
	}
	return fmt.Sprintf("but its Status is still %s. If nobody has taken it, set it with: hopper status %s todo.", status, ref)
}

// unfinished tells why a write failed, and then what is left to do. It does so at once, since after a
// signal the end of the command says nothing. The error it returns has only the exit code.
func (e *editor) unfinished(ctx context.Context, err error, format string, args ...any) error {
	code := lanes.Exit(ctx, e.env, err)
	e.env.Note(fmt.Sprintf(format, args...))
	return lanes.Fail(code, "")
}
