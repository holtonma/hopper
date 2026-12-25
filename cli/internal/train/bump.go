package train

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/holtonma/hopper/cli/internal/checkout"
	"github.com/holtonma/hopper/cli/internal/events"
	"github.com/holtonma/hopper/cli/internal/files"
	"github.com/holtonma/hopper/cli/internal/jsontext"
	"github.com/holtonma/hopper/cli/internal/lanes"
	"github.com/holtonma/hopper/cli/internal/lock"
	"github.com/holtonma/hopper/cli/internal/run"
	"github.com/holtonma/hopper/cli/internal/trainstate"
)

// Cars back to their lanes, and items parked for the owner. bump_car, bump_send_back and park_excluded in
// lib/hopper/cmd_depart.sh are the same, for depart and train bump until #344 and #345.

// boardCommand is a command of internal/queue, which internal/command hands over: command groups don't import each
// other.
type boardCommand func(ctx context.Context, args []string, env run.Env) int

var statusCar, queueFront boardCommand

// SetBoard gives this package the board's commands that a train needs: status-car and queue-add-quiet.
func SetBoard(status, front boardCommand) { statusCar, queueFront = status, front }

// board runs one of them: its answer, and an error when Ctrl-C stopped it, which stops the train too.
func (a *assembly) board(command boardCommand, args ...string) (string, int, error) {
	if command == nil {
		return "", run.Error, nil
	}
	var answer bytes.Buffer
	env := a.env
	env.Stdin, env.Stdout = strings.NewReader(""), &answer
	code := command(a.ctx, args, env)
	if code == 130 || code == 143 {
		return answer.String(), code, &lanes.Failure{Code: code}
	}
	return answer.String(), code, a.stopped(nil)
}

// bump sends a car back to its lane: comment, Todo, front of the queue, event. Only Ctrl-C fails it. code is why,
// and conflict what conflictJSON says, both for the event.
func (a *assembly) bump(c *jsontext.Object, reason, code string, conflict *jsontext.Object) error {
	return a.bumpFrom(a.id, c, reason, reason, code, conflict)
}

// bumpFrom bumps car c from a train: the item's comment says why, and so does the event, whose text can be shorter
// (it stays as it was before #343 for failed tests).
func (a *assembly) bumpFrom(train string, c *jsontext.Object, comment, reason, code string, conflict *jsontext.Object) error {
	item, pr := text(c, "item"), text(c, "pr")
	_, rc, err := a.board(statusCar, item, "todo", "--comment", "Train bump: "+train+"\n"+comment)
	if err != nil {
		return err
	}
	if rc != 0 {
		a.env.Note("couldn't send " + item + " back to Todo; do it by hand.")
	}
	if _, rc, err = a.board(queueFront, "--front", item); err != nil {
		return err
	}
	if rc != 0 {
		a.env.Note("couldn't put " + item + " first in the queue.")
	}
	var more jsontext.Object
	more.Set("reason", code)
	more.Set("pr", pr)
	if conflict != nil {
		more.Set("conflict", conflict)
	}
	events.Append(a.ctx, a.env, events.Event{Kind: "bumped", Repo: a.repo, Ref: item, Text: pr + " bumped from train " + train + ": " + reason,
		Train: train, Notify: &a.notify, More: &more})
	return nil
}

// ---- what a conflict bump records (#256)

// conflictTry tries to merge head into base, two commits, in dir's objects alone: {real, paths}. real is true when git
// finds a conflict, false when it merges cleanly, and null when it can't say (a commit that isn't here, or a git before
// 2.38).
func (a *assembly) conflictTry(dir, base, head string) *jsontext.Object {
	var o jsontext.Object
	o.Set("real", nil)
	o.Set("paths", []any{})
	out, err := plumbing(a.ctx, dir, "", "merge-tree", "--write-tree", "--name-only", "--no-messages", "-z", base, head)
	parts := strings.Split(out, "\x00")
	// Without the tree it made there was no merge: git exits with 1 for a missing commit too.
	if !commitID.MatchString(parts[0]) {
		return &o
	}
	var exit interface{ ExitCode() int }
	switch {
	case err == nil:
		o.Set("real", false)
	case errors.As(err, &exit) && exit.ExitCode() == 1:
		var paths []string
		for _, p := range parts[1:] {
			if p != "" {
				paths = append(paths, p)
			}
		}
		slices.Sort(paths)
		all := []any{}
		for _, p := range slices.Compact(paths) {
			all = append(all, p)
		}
		o.Set("real", true)
		o.Set("paths", all)
	}
	return &o
}

var (
	trainMerge = regexp.MustCompile(`^Train ([0-9]{8}-[0-9]+): ([^ #]+#[0-9]+)( |$)`)
	pullMerge  = regexp.MustCompile(`^Merge pull request #([0-9]+) from (.*)`)
	releaseOf  = regexp.MustCompile(`^\S+/release/[0-9-]+$`)
	squashed   = regexp.MustCompile(`\(#([0-9]+)\)$`)
)

// conflictCauses are the merged PRs that changed one of paths in what base has and head doesn't, as [{pr, train}],
// the newest first. A commit inside a branch often names an issue, so a number counts only where it is a PR: a merge
// or squash on the default branch's own chain, with GitHub's own title, and the merge of a car, which a car's merge
// message names. A release PR isn't one: its cars are.
func (a *assembly) conflictCauses(dir, base, head string, paths []any) []any {
	hit := map[string]bool{}
	for _, p := range paths {
		hit[jsontext.Text(p)] = true
	}
	show := []string{"log", "--diff-merges=first-parent", "--name-only", "-z", "-n", "1000"}
	chain, _ := plumbing(a.ctx, dir, "", append(show, "--first-parent", "--format=%x1echain%x00%P%x00%s", head+".."+base)...)
	all, _ := plumbing(a.ctx, dir, "", append(show, "--merges", "--format=%x1eall%x00%P%x00%s", head+".."+base)...)
	r := jsontext.Lower(a.repo)
	causes := []any{}
	seen := map[string]bool{}
	for _, record := range strings.Split(chain+all, "\x1e") {
		if record == "" {
			continue
		}
		f := strings.Split(record, "\x00")
		for len(f) < 3 {
			f = append(f, "")
		}
		onChain, merge, subject := f[0] == "chain", strings.Contains(f[1], " "), f[2]
		if !slices.ContainsFunc(f[3:], func(file string) bool { return hit[strings.TrimLeft(file, "\n")] }) {
			continue
		}
		var pr string
		var train any
		switch {
		case merge && !onChain:
			m := trainMerge.FindStringSubmatch(subject)
			if m == nil || !strings.HasPrefix(jsontext.Lower(m[2]), r+"#") {
				continue
			}
			pr, train = jsontext.Lower(m[2]), m[1]
		case onChain && merge:
			m := pullMerge.FindStringSubmatch(subject)
			if m == nil || releaseOf.MatchString(m[2]) {
				continue
			}
			pr = r + "#" + m[1]
		case onChain:
			m := squashed.FindStringSubmatch(subject)
			if m == nil {
				continue
			}
			pr = r + "#" + m[1]
		default:
			continue
		}
		if seen[pr] {
			continue
		}
		seen[pr] = true
		var o jsontext.Object
		o.Set("pr", pr)
		o.Set("train", train)
		causes = append(causes, &o)
	}
	return causes
}

// conflictJSON is the conflict of an event: {real, paths, path_count, with, base}. It goes to other programs as one
// argument, which Linux keeps under 128 KB, so it has at most 50 paths, none of them very long, and 20 causes. base is
// empty when it isn't known. What can't be found out is null or empty.
func (a *assembly) conflictJSON(dir, base, head string, try *jsontext.Object) *jsontext.Object {
	paths, _ := try.Get("paths").([]any)
	with := []any{}
	if base != "" && len(paths) > 0 {
		with = a.conflictCauses(dir, base, head, paths)
	}
	short := []any{}
	for _, p := range paths {
		if len(jsontext.Compact(p)) <= 1000 && len(short) < 50 {
			short = append(short, p)
		}
	}
	var o jsontext.Object
	o.Set("real", try.Get("real"))
	o.Set("paths", short)
	o.Set("path_count", len(paths))
	o.Set("with", with[:min(20, len(with))])
	o.Set("base", orNull(base))
	return &o
}

// freshBase is the default branch's commit on origin now, or "". The gate's fetch goes on with what is there when it
// fails, and with an old commit a real conflict could look like none.
func (a *assembly) freshBase() string {
	if a.te.origin(a.ctx, a.co, nil, "fetch", "-q", "origin", a.def) != nil {
		return ""
	}
	head, ok, err := checkout.Ask(a.ctx, a.co, "rev-parse", "-q", "--verify", "refs/remotes/origin/"+a.def+"^{commit}")
	if err != nil || !ok {
		return ""
	}
	return head
}

// sendBack bumps each car that the gate sends back once: In review, but its CI failed, or GitHub says it conflicts
// with the default branch. It returns {ci_failed: [PR], conflicts: [PR]}.
func (a *assembly) sendBack() (*jsontext.Object, error) {
	back := sendBack(a.gate.cars)
	ciFailed, conflicts := []any{}, []any{}
	now, _ := a.env.Unix()
	day := strings.ReplaceAll(time.Unix(now, 0).In(a.gate.settings.Zone()).Format(time.DateOnly), "-", "")
	base := ""
	if slices.ContainsFunc(back, func(v any) bool { return v.(*jsontext.Object).Get("conflict") == true }) {
		base = a.freshBase()
	}
	for _, v := range back {
		c := v.(*jsontext.Object)
		failures, _ := c.Get("ci_failures").([]any)
		conflict := c.Get("conflict") == true
		code, label := "ci", "ci"
		var record *jsontext.Object
		if conflict {
			if len(failures) == 0 {
				code = "conflict"
			}
			try := &jsontext.Object{}
			try.Set("real", nil)
			try.Set("paths", []any{})
			if base != "" {
				try = a.conflictTry(a.co, base, text(c, "head"))
			}
			record = a.conflictJSON(a.co, base, text(c, "head"), try)
		}
		var names []string
		for _, f := range failures {
			names = append(names, strings.TrimPrefix(jsontext.Text(f), "CI: "))
		}
		failed := strings.Join(names, ", ")
		reason := text(c, "pr") + " can't go in a train: "
		switch {
		case failed == "":
			label = "conflict"
			reason += "it conflicts with the default branch. Merge the default branch into its branch (never rebase or force-push), resolve the conflict"
		case conflict:
			reason += "its required checks failed (" + failed + "), and it conflicts with the default branch. Merge the default branch into its branch (never rebase or force-push), resolve the conflict, fix the checks"
		default:
			reason += "its required checks failed (" + failed + "). Fix them on its branch (merge the default branch in if needed; never rebase or force-push)"
		}
		reason += ", audit again at the new head, and mark it In review."
		if err := a.bumpFrom(label+"-"+day, c, reason, reason, code, record); err != nil {
			return nil, err
		}
		if len(failures) > 0 {
			ciFailed = append(ciFailed, c.Get("pr"))
		}
		if conflict {
			conflicts = append(conflicts, c.Get("pr"))
		}
	}
	var o jsontext.Object
	o.Set("ci_failed", ciFailed)
	o.Set("conflicts", conflicts)
	return &o, nil
}

// parkExcluded parks each item whose PRs only the owner can merge, once, for the owner: Needs you, a comment, and the
// event the desk pushes. It returns the PRs parked. When an item's status can't be set, train next waits half an hour
// (parkRetry in next.go) before it asks for another try.
func (a *assembly) parkExcluded() ([]any, error) {
	parked := []any{}
	failed := false
	for _, v := range excluded(a.gate.cars) {
		group := v.(*jsontext.Object)
		prList, _ := group.Get("prs").([]any)
		many := len(prList) > 1
		need, them, verb := "needs", "it", "it yourself, or close it"
		if many {
			need, them, verb = "need", "them", "them yourself, or close them"
		}
		// Reasons hold file names: in backticks, with none inside, an @name in one notifies nobody.
		var why []string
		cars, _ := group.Get("cars").([]any)
		for _, cv := range cars {
			c := cv.(*jsontext.Object)
			reasons, _ := c.Get("why").([]any)
			for _, r := range reasons {
				line := "- "
				if many {
					line += text(c, "pr") + ": "
				}
				why = append(why, line+"`"+strings.ReplaceAll(jsontext.Text(r), "`", "?")+"`")
			}
		}
		comment := "Train exclusion: " + joinTexts(prList) + " " + need + " the owner's merge\n\n" +
			"This repo's exclusions keep " + them + " off every train:\n" + strings.Join(why, "\n") +
			"\n\nReview and merge " + verb + "."
		// It can fail after it has set the status, and says whether it has.
		answer, _, err := a.board(statusCar, "--reason", "exclusion", text(group, "item"), "needs-you", "--comment", comment)
		if err != nil {
			return nil, err
		}
		if answer == "true" || answer == "true\n" {
			parked = append(parked, prList...)
		} else {
			failed = true
			a.env.Note("couldn't park " + text(group, "item") + "; set it to Needs you by hand.")
		}
	}
	f := a.dir + "/park-failed"
	if failed {
		now, err := a.env.Unix()
		if err == nil {
			_ = files.Publish(f, strconv.FormatInt(now, 10)+"\n")
		}
	} else {
		_ = os.Remove(f)
	}
	return parked, nil
}

// abandon is abandon_train, for the open train that is out of date: its PR closed, its state abandoned, its branch
// gone from the release folder, and the event.
func (a *assembly) abandon(id, why, cause string) error {
	file := a.dir + "/runs/" + id + "/state.json"
	state := trainstate.ReadObject(file)
	if state == nil {
		state = &jsontext.Object{}
	}
	saved := jsontext.Child(state, "settings")
	te := newTrainEnv(a.env, saved)
	notify := jsontext.Child(saved, "notify").Get("push") != false
	release := jsontext.Child(state, "release")
	pr := jsontext.Text(release.Get("pr"))
	number, err := strconv.Atoi(pr)
	if err != nil || a.client.ClosePull(a.ctx, a.repo, number, "Train "+id+" abandoned: "+why, nil) != nil {
		a.env.Note(fmt.Sprintf("couldn't close train %s's PR #%s; close it by hand.", id, pr))
	}
	if err := a.editState(file, func(now *jsontext.Object) {
		now.Set("status", "abandoned")
		now.Set("abandoned", why)
		now.Set("abandoned_for", cause)
		now.Set("updated", stamp(a.env))
	}); err != nil {
		return err
	}
	wt := text(state, "worktree")
	_ = te.gitIn(a.ctx, wt, nil, "checkout", "-q", "--detach")
	_ = te.gitIn(a.ctx, wt, nil, "branch", "-q", "-D", text(release, "branch"))
	events.Append(a.ctx, a.env, events.Event{Kind: "abandoned", Repo: a.repo, Ref: a.repo + "#" + pr, Text: "train " + id + " abandoned: " + why,
		Train: id, Notify: &notify, More: reasonOf(cause)})
	return nil
}

// editState is state_edit: it changes a train's state while it holds the state's lock, so that another command
// can't write back what it read before.
func (a *assembly) editState(file string, change func(*jsontext.Object)) error {
	held, err := lock.Take(a.ctx, a.env.Clock, file+".lock", 30*time.Second)
	switch {
	case errors.Is(err, lock.ErrUnwritable):
		return a.fail("couldn't write " + file + ".")
	case err != nil:
		return a.stopped(a.fail("another hopper command has held " + file + ".lock for 30 seconds; wait until it is done, then try again."))
	}
	defer func() { _ = held.Drop() }()
	text, err := os.ReadFile(file)
	state := jsontext.ParseObject(text)
	if err != nil || state == nil {
		return a.fail("couldn't update the train's state in " + file + ".")
	}
	change(state)
	if files.Publish(file, jsontext.Compact(state)+"\n") != nil {
		return a.fail("couldn't write " + file + ".")
	}
	return nil
}
