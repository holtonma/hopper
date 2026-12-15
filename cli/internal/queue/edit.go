package queue

import (
	"cmp"
	"context"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/holtonma/hopper/cli/internal/board"
	"github.com/holtonma/hopper/cli/internal/events"
	"github.com/holtonma/hopper/cli/internal/gh"
	"github.com/holtonma/hopper/cli/internal/jsontext"
	"github.com/holtonma/hopper/cli/internal/lanes"
	"github.com/holtonma/hopper/cli/internal/refs"
	"github.com/holtonma/hopper/cli/internal/run"
)

// editor is one run of a command that changes the board.
type editor struct {
	env     run.Env
	client  *gh.Client
	locks   *lanes.Locks
	records lanes.Records
	board   *board.Board
	current string   // the repo we are in, once asked
	notes   []string // what was done, for the closing message
	quiet   bool     // no queued events: the caller isn't a queue command
	silent  bool     // print no answers
	unsaid  int      // the exit code of an answer that couldn't be printed

	unsaidFine bool // an answer that can't be printed doesn't fail the command
}

// edit runs do for a command that changes the board, lets go of its locks, also after a signal, and
// returns the exit code.
func edit(ctx context.Context, env run.Env, do func(context.Context, *editor) error) int {
	if !gh.Installed() {
		return env.Fail(run.Error, noGH)
	}
	ctx, stop := lanes.Guard(ctx)
	defer stop()
	e := &editor{env: env, client: gh.New(env), locks: lanes.New(env), records: lanes.NewRecords(env)}
	err := do(ctx, e)
	if err == nil && e.unsaid != run.OK {
		err = lanes.Fail(e.unsaid, "") // say has told why
	}
	e.locks.Release()
	return lanes.Exit(ctx, env, err)
}

func usage(format string, args ...any) error {
	return lanes.Fail(run.Usage, fmt.Sprintf(format, args...))
}

func failed(format string, args ...any) error {
	return lanes.Fail(run.Error, fmt.Sprintf(format, args...))
}

// say prints a line of the answer. When it can't, the command still does the rest of its work, and
// fails at the end. With unsaidFine it doesn't fail, and later answers are still tried.
func (e *editor) say(format string, args ...any) {
	if e.silent || e.unsaid != run.OK {
		return
	}
	if code := say(e.env, fmt.Sprintf(format, args...)+"\n"); !e.unsaidFine {
		e.unsaid = code
	}
}

func (e *editor) note(text string) { e.notes = append(e.notes, text) }

// noted is the notes in brackets, for the end of a message.
func (e *editor) noted() string {
	if len(e.notes) == 0 {
		return ""
	}
	return " (" + strings.Join(e.notes, ", ") + ")"
}

// ref reads a ref. The repo we are in is asked for once.
func (e *editor) ref(ctx context.Context, text string) (refs.Ref, error) {
	ref, err := refs.Parse(text, func() (string, error) {
		if e.current == "" {
			var err error
			if e.current, err = e.client.CurrentRepo(ctx); err != nil {
				return "", err
			}
		}
		return e.current, nil
	})
	if err != nil {
		return ref, lanes.Fail(run.Usage, err.Error())
	}
	return ref, nil
}

func (e *editor) refs(ctx context.Context, texts []string) ([]refs.Ref, error) {
	var all []refs.Ref
	for _, text := range texts {
		ref, err := e.ref(ctx, text)
		if err != nil {
			return nil, err
		}
		all = append(all, ref)
	}
	return all, nil
}

// load reads the board, again when it was read before.
func (e *editor) load(ctx context.Context) (err error) {
	e.board, err = load(ctx, e.env, e.client)
	return err
}

// lockBoard takes the board lock and reads the board inside it.
func (e *editor) lockBoard(ctx context.Context) error {
	if err := e.locks.Board(ctx); err != nil {
		return err
	}
	return e.load(ctx)
}

// need returns the item of a ref that must be on the board.
func (e *editor) need(ref refs.Ref) (board.Item, error) {
	item, ok := e.board.Find(ref)
	if !ok {
		return item, failed("%[1]s is not in the Hopper project. Add it: hopper add %[1]s", ref)
	}
	return item, nil
}

// ---- the fields

func (e *editor) setOption(ctx context.Context, itemID, field, name string) error {
	fieldID, err := e.board.FieldID(field)
	if err != nil {
		return err
	}
	optionID, err := e.board.OptionID(field, name)
	if err != nil {
		return err
	}
	if err := e.client.SetOption(ctx, e.board.ProjectID, itemID, fieldID, optionID); err != nil {
		return failed("couldn't set %s to %s.", field, name)
	}
	return nil
}

func (e *editor) setStatus(ctx context.Context, itemID, name string) error {
	return e.setOption(ctx, itemID, "Status", name)
}

func (e *editor) setPriority(ctx context.Context, itemID, priority string) error {
	return e.setOption(ctx, itemID, "Priority", priority)
}

// hasStatus fails when the board has no such Status, for before the first write.
func (e *editor) hasStatus(name string) error {
	_, err := e.board.OptionID("Status", name)
	return err
}

// hasPriority fails when the board has no such priority, for before the first write.
func (e *editor) hasPriority(priority string) error {
	if _, err := e.board.FieldID("Priority"); err != nil {
		return err
	}
	_, err := e.board.OptionID("Priority", priority)
	return err
}

// setQueueAt gives an item its place in the queue.
func (e *editor) setQueueAt(ctx context.Context, itemID string, at int64) error {
	field, err := e.board.FieldID("Queue")
	if err != nil {
		return err
	}
	if err := e.client.SetNumber(ctx, e.board.ProjectID, itemID, field, strconv.FormatInt(at, 10)); err != nil {
		return failed("couldn't set Queue.")
	}
	return nil
}

// clearQueue takes an item off the queue, and leaves the others where they are.
func (e *editor) clearQueue(ctx context.Context, itemID string) error {
	field, err := e.board.FieldID("Queue")
	if err != nil {
		return err
	}
	if err := e.client.ClearField(ctx, e.board.ProjectID, itemID, field); err != nil {
		return failed("couldn't clear Queue.")
	}
	return nil
}

// queued is the event for the map that the queue or the order changed. It is never pushed.
func (e *editor) queued(ctx context.Context, repo, ref, text string) {
	if !e.quiet {
		e.event(ctx, "queued", repo, ref, text, new(false))
	}
}

func (e *editor) event(ctx context.Context, kind, repo, ref, text string, notify *bool) {
	e.eventMore(ctx, kind, repo, ref, text, notify, nil)
}

// eventMore is event with the fields that only some events have.
func (e *editor) eventMore(ctx context.Context, kind, repo, ref, text string, notify *bool, more *jsontext.Object) {
	events.Append(ctx, e.env, events.Event{Kind: kind, Repo: jsontext.Lower(repo), Ref: ref, Text: text, Notify: notify, More: more})
}

// ---- arguments

// priority returns P0 to P3 in upper case.
func priority(text string) (string, error) {
	switch p := strings.ToUpper(strings.TrimRight(text, "\n")); p {
	case "P0", "P1", "P2", "P3":
		return p, nil
	}
	return "", usage("priority must be P0, P1, P2 or P3: %s", text)
}

// is says whether a field has a value, in any case.
func is(value *string, name string) bool { return value != nil && strings.EqualFold(*value, name) }

// shortRefs lists refs, without the repo when it is repo.
func shortRefs(repo string, blockers []board.Blocker) string {
	var short []string
	for _, b := range blockers {
		ref := b.Ref
		if r, number, _ := strings.Cut(ref, "#"); jsontext.Lower(r) == jsontext.Lower(repo) {
			ref = "#" + number
		}
		short = append(short, ref)
	}
	return strings.Join(short, ", ")
}

// place is a place in the queue as text, rounded down.
func place(queue float64) string { return strconv.FormatFloat(math.Floor(queue), 'f', -1, 64) }

// ---- set and move

// RunSet is hopper set: the priority of an item.
func RunSet(ctx context.Context, args []string, env run.Env) int {
	return edit(ctx, env, func(ctx context.Context, e *editor) error {
		var text, p string
		for len(args) > 0 {
			switch arg := args[0]; {
			case arg == "--priority":
				if len(args) < 2 {
					return usage("--priority needs a value.")
				}
				var err error
				if p, err = priority(args[1]); err != nil {
					return err
				}
				args = args[1:]
			case strings.HasPrefix(arg, "-"):
				return usage("unknown option for set: %s (see hopper set --help)", arg)
			case text != "":
				return usage("set takes one issue ref.")
			default:
				text = arg
			}
			args = args[1:]
		}
		if text == "" || p == "" {
			return usage("usage: hopper set REF --priority P0..P3")
		}
		ref, err := e.ref(ctx, text)
		if err != nil {
			return err
		}
		if err := e.load(ctx); err != nil {
			return err
		}
		item, err := e.need(ref)
		if err != nil {
			return err
		}
		if err := e.setPriority(ctx, item.ItemID, p); err != nil {
			return err
		}
		done := ref.String() + ": priority " + p
		e.queued(ctx, ref.Repo, ref.String(), done)
		e.say("%s", done)
		return nil
	})
}

// RunMove is hopper move: an item in the board's own order. It gets the other item's priority, so that
// the order by priority and the one on the board agree. --top keeps its priority.
func RunMove(ctx context.Context, args []string, env run.Env) int {
	return edit(ctx, env, func(ctx context.Context, e *editor) error {
		var text, where, otherText string
		for len(args) > 0 {
			switch arg := args[0]; {
			case arg == "--before" || arg == "--after" || arg == "--top":
				if where != "" {
					return usage("use one of --before, --after or --top.")
				}
				where = strings.TrimPrefix(arg, "--")
				if arg == "--top" {
					break
				}
				if len(args) < 2 {
					return usage("%s needs an issue ref.", arg)
				}
				otherText = args[1]
				args = args[1:]
			case strings.HasPrefix(arg, "-"):
				return usage("unknown option for move: %s (see hopper move --help)", arg)
			case text != "":
				return usage("move takes one issue ref to move.")
			default:
				text = arg
			}
			args = args[1:]
		}
		if text == "" || where == "" {
			return usage("usage: hopper move REF (--before REF2 | --after REF2 | --top)")
		}
		ref, err := e.ref(ctx, text)
		if err != nil {
			return err
		}
		var other refs.Ref
		if where != "top" {
			if other, err = e.ref(ctx, otherText); err != nil {
				return err
			}
			if strings.EqualFold(ref.String(), other.String()) {
				return usage("can't move %s relative to itself.", ref)
			}
		}
		if err := e.lockBoard(ctx); err != nil {
			return err
		}
		item, err := e.need(ref)
		if err != nil {
			return err
		}
		if where == "top" {
			if err := e.client.Move(ctx, e.board.ProjectID, item.ItemID, ""); err != nil {
				return failed("couldn't move %s.", ref)
			}
			e.queued(ctx, ref.Repo, ref.String(), ref.String()+" moved to the top")
			e.say("moved %s to the top", ref)
			return nil
		}
		next, err := e.need(other)
		if err != nil {
			return err
		}
		after := next.ItemID
		if where == "before" {
			after = e.above(next, item)
		}
		if err := e.client.Move(ctx, e.board.ProjectID, item.ItemID, after); err != nil {
			return failed("couldn't move %s.", ref)
		}
		if p := or(next.Priority, ""); p != or(item.Priority, "") {
			if p != "" {
				err = e.setPriority(ctx, item.ItemID, p)
			} else if field, fieldErr := e.board.FieldID("Priority"); fieldErr != nil {
				err = fieldErr
			} else if e.client.ClearField(ctx, e.board.ProjectID, item.ItemID, field) != nil {
				err = failed("couldn't clear the priority of %s.", ref)
			}
			if err != nil {
				return err
			}
		}
		e.queued(ctx, ref.Repo, ref.String(), fmt.Sprintf("%s moved %s %s", ref, where, other))
		e.say("moved %s %s %s (priority %s)", ref, where, other, cmp.Or(or(next.Priority, ""), "-"))
		return nil
	})
}

// above returns the ID of the item just above one in the board's order, not counting moved; "" when it
// is the first.
func (e *editor) above(item, moved board.Item) string {
	order := slices.SortedFunc(slices.Values(e.board.Items), func(a, b board.Item) int { return cmp.Compare(a.Position, b.Position) })
	last := ""
	for _, i := range order {
		if i.ItemID == item.ItemID {
			break
		}
		if i.ItemID != moved.ItemID {
			last = i.ItemID
		}
	}
	return last
}
