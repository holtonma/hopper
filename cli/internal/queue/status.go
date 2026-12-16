package queue

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/holtonma/hopper/cli/internal/board"
	"github.com/holtonma/hopper/cli/internal/gh"
	"github.com/holtonma/hopper/cli/internal/jsontext"
	"github.com/holtonma/hopper/cli/internal/refs"
	"github.com/holtonma/hopper/cli/internal/run"
)

// An issue's open or closed state follows its Status: Done closes it, and Todo, In progress and Needs
// you reopen it. A reopen goes before the Status write, so that a project's "Item reopened" workflow
// doesn't get the last word; a close goes after it. hopper never closes or reopens a pull request:
// closing one of Dependabot's loses it.

func number(ref refs.Ref) string { return strconv.Itoa(ref.Number) }

func (e *editor) reopenIfClosed(ctx context.Context, ref refs.Ref, item board.Item) error {
	if item.State != "CLOSED" {
		return nil
	}
	if err := e.client.Reopen(ctx, ref.Repo, number(ref)); err != nil {
		return failed("couldn't reopen %s on GitHub; nothing was changed.", ref)
	}
	e.note("reopened")
	return nil
}

// closeIfOpen closes an issue as completed. A failed close that left it closed anyway (a workflow of
// the project got there first) is fine. done says what was done before, for the error.
func (e *editor) closeIfOpen(ctx context.Context, ref refs.Ref, state, done string) error {
	if state != "OPEN" {
		return nil
	}
	if said, err := e.client.Close(ctx, ref.Repo, number(ref)); err != nil {
		if now, _ := e.unheard().IssueState(ctx, ref.Repo, number(ref)); now != "CLOSED" {
			if said != "" {
				// There is nowhere left to say that this failed.
				_, _ = fmt.Fprintln(e.env.Stderr, said)
			}
			return failed("%s, but couldn't close the issue on GitHub.", done)
		}
	}
	e.note("closed")
	return nil
}

// unheard is a client whose gh says nothing to the user: the caller has a better sentence.
func (e *editor) unheard() *gh.Client {
	env := e.env
	env.Stderr = io.Discard
	return gh.New(env)
}

// parked is the event of an item that needs its owner, for the desk. reason is a code that
// docs/conductor.md lists, and duplicate the ref of the item that it repeats; both can be "".
func (e *editor) parked(ctx context.Context, ref refs.Ref, comment, reason, duplicate string) {
	if comment == "" {
		comment = ref.String() + " needs you"
	}
	var more jsontext.Object
	if duplicate != "" {
		more.Set("reason", "duplicate")
		more.Set("duplicate_of", duplicate)
	} else if reason != "" {
		more.Set("reason", reason)
	}
	e.eventMore(ctx, "parked", ref.Repo, ref.String(), oneLine(comment), nil, &more)
}

// oneLine is event_text in lib/hopper/events.sh: at most 200 characters, on one line.
func oneLine(text string) string {
	text = strings.NewReplacer("\n", " ", "\r", " ", "\t", " ").Replace(text)
	if utf8.RuneCountInString(text) > 200 {
		text = string([]rune(text)[:199]) + "…"
	}
	return text
}

// ---- status

// parkReasons are the codes that --reason takes. hopper itself has more: see docs/conductor.md.
var parkReasons = []string{"question", "audits", "limit", "owner-step", "not-ready"}

// RunStatus is hopper status.
func RunStatus(ctx context.Context, args []string, env run.Env) int {
	return edit(ctx, env, func(ctx context.Context, e *editor) error { return e.status(ctx, args, nil) })
}

// car is what a train asks of RunStatusCar besides.
type car struct {
	// keepTaken leaves an item that somebody has (In progress or Needs you) as it is, and only posts the
	// comment: a train's revert may come late.
	keepTaken bool
	// reopened says that an earlier try reopened the issue: a workflow of the project can have made it In
	// progress for that. When no lane is known to have it, it stays, and the comment says so.
	reopened bool
	// reason is why hopper itself parks an item. It can be a code that --reason refuses from others.
	reason string
}

// RunStatusCar is RunStatus for a train (train_status in lib/hopper/cmd_depart.sh), with --keep-taken,
// --reopened and --reason CODE, for any code. In place of the answer it prints "reopened " once it has reopened the issue (with
// --keep-taken), and "true" once the Status is written, or stays: the train has to know that also when
// the command fails after it.
func RunStatusCar(ctx context.Context, args []string, env run.Env) int {
	return edit(ctx, env, func(ctx context.Context, e *editor) error {
		e.silent = true
		c := car{}
		// Only before the ref: a comment can say anything.
		for ; len(args) > 0; args = args[1:] {
			if args[0] == "--keep-taken" {
				c.keepTaken = true
			} else if args[0] == "--reopened" {
				c.reopened = true
			} else if args[0] == "--reason" && len(args) > 1 {
				c.reason = args[1]
				args = args[1:]
			} else {
				break
			}
		}
		return e.status(ctx, args, &c)
	})
}

// mark tells a train how far it came.
func (e *editor) mark(c *car, text string) error {
	if c == nil {
		return nil
	}
	if _, err := io.WriteString(e.env.Stdout, text); err != nil {
		return failed("can't print the answer: %v.", err)
	}
	return nil
}

func (e *editor) status(ctx context.Context, args []string, c *car) error {
	const how = "usage: hopper status REF STATUS [--comment TEXT] [--no-close] [--reason CODE | --duplicate-of REF2]"
	var text, slug, comment, reason, duplicate string
	if c != nil {
		reason = c.reason
	}
	noClose := false
	for len(args) > 0 {
		switch arg := args[0]; {
		case arg == "--comment":
			if len(args) < 2 {
				return usage("--comment needs text.")
			}
			comment = args[1]
			args = args[1:]
		case arg == "--reason":
			if len(args) < 2 {
				return usage("--reason needs a value.")
			}
			if reason = args[1]; !slices.Contains(parkReasons, reason) {
				return usage("--reason takes question, audits, limit, owner-step or not-ready: %s", reason)
			}
			args = args[1:]
		case arg == "--duplicate-of":
			if len(args) < 2 || args[1] == "" {
				return usage("--duplicate-of needs an issue ref.")
			}
			duplicate = args[1]
			args = args[1:]
		case arg == "--no-close":
			noClose = true
		case strings.HasPrefix(arg, "-"):
			return usage("unknown option for status: %s (see hopper status --help)", arg)
		case text == "":
			text = arg
		case slug == "":
			slug = arg
		default:
			return usage(how)
		}
		args = args[1:]
	}
	if text == "" || slug == "" {
		return usage(how)
	}
	name, err := statusName(slug)
	if err != nil {
		return usage("%v", err)
	}
	if name == "Waiting" {
		return usage("an item waits for other items: use hopper hold REF --until REF2.")
	}
	if noClose && name != "Done" {
		return usage("--no-close only goes with done.")
	}
	if reason != "" && name != "Needs you" {
		return usage("--reason only goes with needs-you.")
	}
	if duplicate != "" {
		if name != "Needs you" && name != "Done" {
			return usage("--duplicate-of only goes with needs-you or done.")
		}
		if reason != "" {
			return usage("use either --reason or --duplicate-of.")
		}
		other, err := e.ref(ctx, duplicate)
		if err != nil {
			return err
		}
		duplicate = other.String()
	}
	ref, err := e.ref(ctx, text)
	if err != nil {
		return err
	}
	if strings.EqualFold(ref.String(), duplicate) {
		return usage("%s can't be a duplicate of itself.", ref)
	}
	item, err := e.lockItem(ctx, ref)
	if err != nil {
		return err
	}
	if err := e.hasStatus(name); err != nil {
		return err
	}
	post := func() error { return e.client.Comment(ctx, item.Kind, ref.Repo, number(ref), comment) }
	// Status, not BoardStatus: a closed issue is Done, whatever column it was left in.
	if c != nil && c.keepTaken && (is(item.Status, "in progress") || is(item.Status, "needs you")) {
		if err := e.mark(c, "true"); err != nil {
			return err
		}
		if c.reopened && is(item.Status, "in progress") && !e.records.Has(ref.String()) {
			e.env.Note(fmt.Sprintf("%[1]s is In progress, but no lane is known to have it; if nobody does, run hopper status %[1]s todo.", ref))
			if comment != "" {
				comment += fmt.Sprintf("\n\nThis issue is In progress, but no lane is known to have it: a workflow of the project may have set that when the issue was reopened. If nobody has it, run `hopper status %s todo`.", ref)
			}
		}
		if comment != "" && post() != nil {
			return failed("left %s as it is (%s), but couldn't post the comment.", ref, *item.Status)
		}
		return nil
	}
	if item.Kind != "pr" && (name == "Todo" || name == "In progress" || name == "Needs you") {
		if err := e.reopenIfClosed(ctx, ref, item); err != nil {
			return err
		}
		if c != nil && c.keepTaken && item.State == "CLOSED" {
			if err := e.mark(c, "reopened "); err != nil {
				return err
			}
		}
	}
	if err := e.setStatus(ctx, item.ItemID, name); err != nil {
		return err
	}
	if err := e.mark(c, "true"); err != nil {
		return err
	}
	if name != "In progress" {
		e.records.Clear(ref.String())
	}
	if duplicate != "" {
		var more jsontext.Object
		more.Set("duplicate_of", duplicate)
		e.eventMore(ctx, "duplicate", ref.Repo, ref.String(), ref.String()+" is a duplicate of "+duplicate, new(false), &more)
	}
	if comment != "" {
		if post() != nil {
			if name == "Needs you" {
				e.parked(ctx, ref, comment, reason, duplicate) // the item has left the queue: the owner must still hear of it
			}
			return failed("set %s to %s, but couldn't post the comment.", ref, name)
		}
		e.note("commented")
	}
	if name == "Done" && !noClose && item.Kind != "pr" {
		if err := e.closeIfOpen(ctx, ref, item.State, "set "+ref.String()+" to Done"); err != nil {
			return err
		}
	}
	if waits := shortRefs(item.Repo, item.OpenBlockers()); name == "Todo" && waits != "" {
		e.note(fmt.Sprintf("still waiting for %s; hopper hold %s --clear ends that", waits, ref))
	}
	if name == "Needs you" {
		e.parked(ctx, ref, comment, reason, duplicate)
	}
	e.locks.ReleaseLane()
	e.say("%s: %s%s", ref, name, e.noted())
	return nil
}

// ---- done

// RunDone is hopper done: In review, off the queue, and the pull request noted on the issue.
func RunDone(ctx context.Context, args []string, env run.Env) int {
	return edit(ctx, env, func(ctx context.Context, e *editor) error {
		var text, pr string
		for len(args) > 0 {
			switch arg := args[0]; {
			case arg == "--pr":
				if len(args) < 2 {
					return usage("--pr needs a number or URL.")
				}
				pr = args[1]
				args = args[1:]
			case strings.HasPrefix(arg, "-"):
				return usage("unknown option for done: %s (see hopper done --help)", arg)
			case text != "":
				return usage("done takes one issue ref.")
			default:
				text = arg
			}
			args = args[1:]
		}
		if text == "" {
			return usage("usage: hopper done REF [--pr N|URL]")
		}
		ref, err := e.ref(ctx, text)
		if err != nil {
			return err
		}
		pull := ""
		if pr != "" {
			if pull = pullRef(ref.Repo, pr); pull == "" {
				return usage("--pr takes a PR number or URL: %s", pr)
			}
		}
		item, err := e.lockItem(ctx, ref)
		if err != nil {
			return err
		}
		if err := e.setStatus(ctx, item.ItemID, "In review"); err != nil {
			return err
		}
		e.records.Clear(ref.String())
		if _, err := e.leaveQueue(ctx, item); err != nil {
			return err
		}
		event := ref.String() + " is In review"
		if pull != "" {
			if err := e.client.Comment(ctx, item.Kind, ref.Repo, number(ref), "Implemented in "+pull+"."); err != nil {
				return failed("set %s to In review, but couldn't post the PR note.", ref)
			}
			event += ": " + pull
		}
		e.event(ctx, "in-review", ref.Repo, ref.String(), event, nil)
		e.locks.ReleaseLane()
		if pull != "" {
			e.say("%[1]s: In review, PR %[2]s (the issue stays open until the PR merges or you run hopper shipped %[1]s)", ref, pull)
			return nil
		}
		e.say("%[1]s: In review (the issue stays open; run hopper shipped %[1]s when it's live)", ref)
		return nil
	})
}

var pullNumber = regexp.MustCompile(`^#?[1-9]`)

// pullRef is how done names a pull request: its URL, or its ref in the issue's repo. "" when text is
// neither.
func pullRef(repo, text string) string {
	switch {
	case strings.ContainsFunc(text, unicode.IsSpace):
		return ""
	case strings.HasPrefix(text, "https://"):
		return text
	case pullNumber.MatchString(text):
		return repo + "#" + strings.TrimPrefix(text, "#")
	}
	return ""
}

// leaveQueue takes an item off the queue when it is on it, without an event.
func (e *editor) leaveQueue(ctx context.Context, item board.Item) (left bool, err error) {
	if item.Queue == nil {
		return false, nil
	}
	quiet := e.quiet
	e.quiet = true
	defer func() { e.quiet = quiet }()
	return true, e.unqueue(ctx, item)
}

// ---- shipped

// RunShipped is hopper shipped: it's live, so Done, off the queue, a shipping comment, closed. Every
// step is skipped when it is already true, so running it again after a failure finishes the job, and
// running it on a shipped issue changes nothing.
func RunShipped(ctx context.Context, args []string, env run.Env) int {
	return edit(ctx, env, func(ctx context.Context, e *editor) error { return e.shipped(ctx, args, "") })
}

// RunShippedCar is RunShipped for a train (train_shipped in lib/hopper/cmd_depart.sh): --board FILE
// REF... names the board that the train read long before. It counts only when GitHub can't give a new
// one, and then the Status is written whatever the old one says, as a lane can have claimed the item
// since.
func RunShippedCar(ctx context.Context, args []string, env run.Env) int {
	return edit(ctx, env, func(ctx context.Context, e *editor) error {
		old := ""
		if len(args) > 0 && args[0] == "--board" {
			if len(args) < 2 || args[1] == "" {
				return usage("--board needs a file.")
			}
			old, args = args[1], args[2:]
		}
		return e.shipped(ctx, args, old)
	})
}

var (
	commitSHA   = regexp.MustCompile(`^[0-9a-fA-F]{7,40}$`)
	shippedLine = regexp.MustCompile(`^(shipped|(shipped|merged) in [0-9a-f]{7,40})\.$`)
)

func (e *editor) shipped(ctx context.Context, args []string, oldBoard string) error {
	var text, sha, comment string
	merged := false
	for len(args) > 0 {
		switch arg := args[0]; {
		case arg == "--commit" || arg == "--comment":
			if len(args) < 2 {
				return usage("%s needs a value.", arg)
			}
			if arg == "--commit" {
				sha = args[1]
			} else {
				comment = args[1]
			}
			args = args[1:]
		case arg == "--merged":
			merged = true
		case strings.HasPrefix(arg, "-"):
			return usage("unknown option for shipped: %s (see hopper shipped --help)", arg)
		case text != "":
			return usage("shipped takes one issue ref.")
		default:
			text = arg
		}
		args = args[1:]
	}
	if text == "" {
		return usage("usage: hopper shipped REF [--commit SHA [--merged]] [--comment TEXT]")
	}
	if sha != "" && !commitSHA.MatchString(sha) {
		return usage("--commit takes a commit SHA (7 to 40 hex digits): %s", sha)
	}
	sha = strings.ToLower(sha)
	// For a repo with nowhere to deploy: merged is all it is.
	verb := "Shipped"
	if merged {
		if sha == "" {
			return usage("--merged needs the merge commit: --commit SHA.")
		}
		verb = "Merged"
	}
	ref, err := e.ref(ctx, text)
	if err != nil {
		return err
	}
	if err := e.locks.Lane(ctx, ref.Repo); err != nil {
		return err
	}
	stale, err := e.loadOr(ctx, oldBoard)
	if err != nil {
		return err
	}
	item, err := e.need(ref)
	if err != nil {
		return err
	}
	if err := e.hasStatus("Done"); err != nil {
		return err
	}
	// Read before any write: the comments say whether shipping was already noted, and the state is
	// fresher than the project's.
	state, noted, err := e.shipping(ctx, ref, item, sha)
	if err != nil {
		return err
	}
	if stale || !is(item.BoardStatus, "done") {
		if err := e.setStatus(ctx, item.ItemID, "Done"); err != nil {
			return err
		}
		e.note("Done")
	}
	e.records.Clear(ref.String())
	if left, err := e.leaveQueue(ctx, item); err != nil {
		return err
	} else if left {
		e.note("off the queue")
	}
	if !noted {
		body := "Shipped."
		did := "shipping noted"
		if sha != "" {
			body = verb + " in " + sha + "."
			did = strings.ToLower(verb) + " in " + sha
		}
		if comment != "" {
			body = strings.TrimRight(body+"\n\n"+comment, "\n")
		}
		if err := e.client.Comment(ctx, item.Kind, ref.Repo, number(ref), body); err != nil {
			return failed("couldn't post the shipping comment on %s. Run hopper shipped again to finish.", ref)
		}
		e.note(did)
	}
	if item.Kind != "pr" {
		if err := e.closeIfOpen(ctx, ref, state, ref.String()+" is Done and its shipping is noted"); err != nil {
			return err
		}
	}
	e.locks.ReleaseLane() // what follows only comments on other items
	switch {
	case len(e.notes) > 0:
		e.say("%s: %s", ref, strings.Replace(strings.Join(e.notes, ", "), "closed", "issue closed", 1))
	case item.Kind == "pr":
		e.say("%s: already shipped (Done, shipping comment found)", ref)
	default:
		e.say("%s: already shipped (Done, closed, shipping comment found)", ref)
	}
	// They are Todo already, so this is never a failure to ship.
	if err := e.releaseWaiting(ctx, item); err != nil && ctx.Err() == nil {
		if text := err.Error(); text != "" {
			e.env.Note(text)
		}
		e.env.Note(fmt.Sprintf("couldn't note on every item that waited for %s that it can go on; they are back in Todo anyway.", ref))
	}
	return nil
}

// loadOr reads the board, or takes the one in file when GitHub can't give it. stale says that it did.
func (e *editor) loadOr(ctx context.Context, file string) (stale bool, err error) {
	var old *board.Board
	if file != "" {
		text, err := os.ReadFile(file)
		if err == nil {
			err = json.Unmarshal(text, &old)
		}
		if err == nil && (old == nil || old.ProjectID == "") {
			err = fmt.Errorf("it holds no board")
		}
		if err != nil {
			return false, failed("can't read the board in %s: %v.", file, err)
		}
	}
	err = e.load(ctx)
	if err == nil || old == nil || ctx.Err() != nil {
		return false, err
	}
	e.env.Note(err.Error())
	e.board = old
	return true, nil
}

// shipping reads an issue's state, and whether a comment says already that it shipped: in sha, or in
// anything when sha is "".
func (e *editor) shipping(ctx context.Context, ref refs.Ref, item board.Item, sha string) (state string, noted bool, err error) {
	read := e.unheard().IssueView
	if item.Kind == "pr" {
		read = e.unheard().PullView
	}
	var view struct {
		State    string
		Comments []struct{ Body string }
	}
	text, err := read(ctx, ref.Repo, number(ref))
	if err == nil {
		err = json.Unmarshal([]byte(text), &view)
	}
	if err != nil || view.State == "" {
		return "", false, failed("can't read %s's comments and state on GitHub. Nothing was changed.", ref)
	}
	noted = slices.ContainsFunc(view.Comments, func(c struct{ Body string }) bool {
		line, _, _ := strings.Cut(c.Body, "\n")
		line = jsontext.Lower(strings.TrimSpace(line))
		if sha == "" {
			return shippedLine.MatchString(line)
		}
		return line == "shipped in "+sha+"." || line == "merged in "+sha+"."
	})
	return view.State, noted, nil
}

// releaseWaiting comments on each item that waited for the shipped one and has no open blocker left.
// The same comment is never posted twice, so a rerun, or the next car of the same train, adds nothing.
func (e *editor) releaseWaiting(ctx context.Context, shipped board.Item) error {
	waited := func() []board.Item {
		var items []board.Item
		for _, item := range e.board.Items {
			if !item.Archived && item.State == "OPEN" && (item.BoardStatus == nil || is(item.BoardStatus, "todo")) &&
				slices.ContainsFunc(item.Blockers, func(b board.Blocker) bool { return b.ID == shipped.ContentID }) {
				items = append(items, item)
			}
		}
		return items
	}
	if shipped.ContentID == "" || len(waited()) == 0 {
		return nil
	}
	// Read again: the cars of a train close together, and the loaded board may be from before.
	if err := e.load(ctx); err != nil {
		return err
	}
	free := slices.DeleteFunc(waited(), func(item board.Item) bool {
		return slices.ContainsFunc(item.OpenBlockers(), func(b board.Blocker) bool { return b.ID != shipped.ContentID })
	})
	if len(free) == 0 {
		return nil
	}
	var ids []string
	for _, item := range free {
		ids = append(ids, item.ContentID)
	}
	comments, err := e.unheard().Comments(ctx, ids)
	if err != nil {
		return failed("") // the caller's sentence says it
	}
	var problem error
	for _, item := range free {
		line := noLongerWaiting(item.Blockers)
		if slices.ContainsFunc(comments[item.ContentID], func(body string) bool {
			first, _, _ := strings.Cut(strings.ReplaceAll(body, "\r", ""), "\n")
			return first == line
		}) {
			continue
		}
		if err := e.client.Comment(ctx, "issue", item.Repo, strconv.Itoa(item.Number), line); err != nil {
			problem = failed("")
		} else {
			e.say("%s: no longer waiting, back to Todo", item.Ref)
		}
	}
	return problem
}

// noLongerWaiting is the comment for an item whose blockers all shipped.
func noLongerWaiting(blockers []board.Blocker) string {
	var names []string
	for _, b := range slices.SortedFunc(slices.Values(blockers), byRef) {
		names = append(names, b.Ref)
	}
	last := len(names) - 1
	list := names[last]
	if last > 0 {
		list = strings.Join(names[:last], ", ") + " and " + list
	}
	return "No longer waiting: " + list + " shipped."
}

// byRef orders blockers by repo and then by number.
func byRef(a, b board.Blocker) int {
	repoA, numberA, _ := strings.Cut(a.Ref, "#")
	repoB, numberB, _ := strings.Cut(b.Ref, "#")
	if order := strings.Compare(repoA, repoB); order != 0 {
		return order
	}
	nA, _ := strconv.Atoi(numberA)
	nB, _ := strconv.Atoi(numberB)
	return nA - nB
}
