package train

import (
	"context"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/holtonma/hopper/cli/internal/clock"
	"github.com/holtonma/hopper/cli/internal/events"
	"github.com/holtonma/hopper/cli/internal/gh"
	"github.com/holtonma/hopper/cli/internal/jsontext"
	"github.com/holtonma/hopper/cli/internal/lanes"
	"github.com/holtonma/hopper/cli/internal/run"
	"github.com/holtonma/hopper/cli/internal/settings"
	"github.com/holtonma/hopper/cli/internal/trainstate"
)

// hopper train depart, up to the merge (#345): the check whether GitHub merged before a crash, the gate, the check
// that a revert could be pushed, the review, the release PR's CI, the gate again, and the merge. departcmd.go has the
// command line, the train lock and what comes after the merge (#346). The messages, exit codes, events and state are
// those that lib/hopper/cmd_depart.sh had.

// ---- what depart up to the merge does

func (d *departure) fail(message string) error { return lanes.Fail(run.Error, message) }

// alive is nil while the departure may go on: it wasn't stopped.
func (d *departure) alive() error {
	if err := d.ctx.Err(); err != nil {
		return context.Cause(d.ctx)
	}
	return nil
}

// endIfStopped is for a wait whose polls run commands: a stop (Ctrl-C or TERM) during one cuts it short, and its
// answer then isn't a no. The run ends once that command returns, as the shell's did: run it as defer
// d.endIfStopped(&err).
func (d *departure) endIfStopped(err *error) {
	if *err == nil {
		*err = d.alive()
	}
}

func (d *departure) say(text string) { _, _ = fmt.Fprintln(d.env.Stdout, text) }

// state reads the train's state.
func (d *departure) state() (*jsontext.Object, error) {
	if st := trainstate.ReadObject(d.file); st != nil {
		return st, nil
	}
	return nil, d.fail("no train " + d.id + " for " + d.repo + ".")
}

// edit is state_edit for this train.
func (d *departure) edit(change func(*jsontext.Object)) error { return d.editState(d.file, change) }

// event appends one. An event that can't be written is missing only from the events log, as for the shell.
func (d *departure) event(ev events.Event) { events.Append(d.ctx, d.env, ev) }

// releasePR is the number of the train's PR.
func releasePR(st *jsontext.Object) (int, string) {
	pr := text(jsontext.Child(st, "release"), "pr")
	n, err := strconv.Atoi(pr)
	if err != nil {
		return 0, pr
	}
	return n, pr
}

// stamp is the time as text, as `date -u +%Y-%m-%dT%H:%M:%SZ` gave it.
func (d *departure) stamp() string { return stamp(d.env) }

// toMerge is depart up to the merge, for an open train that hasn't merged.
func (d *departure) toMerge() error {
	st, err := d.state()
	if err != nil {
		return err
	}
	if !merged(st) && st.Get("phase") == "merge" {
		// The merge may have happened before a crash: ask GitHub.
		n, _ := releasePR(st)
		answer, err := d.client.PullStateSaying(d.ctx, d.repo, n, d.env.Stderr)
		if err != nil {
			if err := d.alive(); err != nil {
				return err
			}
			return d.fail("can't read the release PR of train " + d.id + ".")
		}
		if ps := jsontext.ParseObject([]byte(answer)); ps != nil && ps.Get("state") == "MERGED" {
			// As jq -r .mergeCommit.oid gave it: "null" when GitHub didn't say (#346 can do better).
			if err := d.mergedNow(raw(jsontext.Child(ps, "mergeCommit").Get("oid"))); err != nil {
				return err
			}
		}
		if st, err = d.state(); err != nil {
			return err
		}
	}
	if !merged(st) {
		for _, step := range []func() error{d.gateStep, d.pushCheck, d.review, d.ci, d.gateStep, d.merge} {
			if err := step(); err != nil {
				return err
			}
		}
	}
	return nil
}

// merged says whether the state has a merge, as `jq -r '.merge // empty'` that isn't empty did for the shell.
func merged(st *jsontext.Object) bool { return text(st, "merge") != "" }

// raw is a value as jq -r prints it.
func raw(v any) string {
	if v == nil {
		return "null"
	}
	return jsontext.Text(v)
}

// statePhase is state_phase: the train moves to a stop. The first time there, stops keeps when, and a quiet event
// says so; a second gate, a resume or a step back to ci changes neither. phase_at is when it last came to the stop
// it is at.
func (d *departure) statePhase(phase string) error {
	var first bool
	var pr string
	if st := trainstate.ReadObject(d.file); st != nil {
		stops, _ := st.Get("stops").(*jsontext.Object)
		if stops == nil || stops.Get(phase) == nil {
			first, pr = true, text(jsontext.Child(st, "release"), "pr")
		}
	}
	t := d.stamp()
	if err := d.edit(func(st *jsontext.Object) {
		if st.Get("phase") != phase {
			st.Set("phase_at", t)
		}
		st.Set("phase", phase)
		st.Set("updated", t)
		stops, ok := st.Get("stops").(*jsontext.Object)
		if !ok {
			stops = &jsontext.Object{}
		}
		if !jsontext.Given(stops.Get(phase)) {
			stops.Set(phase, t)
		}
		st.Set("stops", stops)
	}); err != nil {
		return err
	}
	// After the state: a crash in between loses the event, and never repeats it.
	if first && pr != "" {
		quiet := false
		d.event(events.Event{Kind: "stop", Repo: d.repo, Ref: d.repo + "#" + pr, Text: "train " + d.id + " at " + phase, Train: d.id, Notify: &quiet})
	}
	return nil
}

// mergedNow notes the merge: its commit, when, and the day where the deploy window is.
func (d *departure) mergedNow(commit string) error {
	st, err := d.state()
	if err != nil {
		return err
	}
	zone, err := clock.Zone(text(jsontext.Child(jsontext.Child(st, "settings"), "windows"), "timezone"))
	if err != nil {
		zone = time.UTC // as date with a TZ it doesn't know
	}
	day := d.wait.Now().In(zone).Format(time.DateOnly)
	t := d.stamp()
	return d.edit(func(st *jsontext.Object) {
		st.Set("merge", commit)
		st.Set("merged_at", t)
		st.Set("merged_day", day)
	})
}

// gateStep is depart_gate. Its refusals leave the train open; a car that changed abandons it.
func (d *departure) gateStep() error {
	if err := d.statePhase("gate"); err != nil {
		return err
	}
	if why := awakeProblem(d.ctx); why != "" {
		return d.fail("train " + d.id + " can't depart: " + why + ". It stays open.")
	}
	if !gh.Installed() {
		return d.fail(noGH)
	}
	g, err := runGate(d.ctx, d.env, d.repo)
	if err != nil {
		if err := d.alive(); err != nil {
			return err
		}
		return d.fail(err.Error())
	}
	if err := d.alive(); err != nil {
		return err // a gate whose writes were skipped because depart is gone
	}
	// As train_gate checked what the gate printed: a board without its project's ID isn't one (codex's diff audit 2).
	if g.board == nil || g.board.ProjectID == "" {
		return d.fail("couldn't read what the gate found for " + d.repo + "; run hopper train check " + d.repo + ".")
	}
	d.gate = g
	if len(g.hard) > 0 {
		return d.fail("train " + d.id + " can't depart: " + strings.Join(g.hard, "; ") + ". It stays open.")
	}
	if !g.window.Open {
		return d.fail("train " + d.id + " can't depart: the deploy window is closed (" + g.window.Reason + "). It stays open.")
	}
	if d.set == nil {
		d.set = jsontext.ParseObject([]byte(g.text))
	}
	today := d.wait.Now().In(g.settings.Zone()).Format(time.DateOnly)
	limit := trainstate.Budget(d.dir, today, g.settings)
	if n, ok := limit.(int); !ok || trainstate.Merged(trainstate.Read(d.dir), today) >= n {
		return d.fail("train " + d.id + " can't depart: today's budget of " + jsontext.Text(limit) + " trains is spent. It stays open.")
	}
	st, err := d.state()
	if err != nil {
		return d.fail("couldn't check the cars of train " + d.id + "; run hopper train depart " + d.repo + " again. It stays open.")
	}
	stale, ok := staleCars(st, g.cars)
	if !ok {
		return d.fail("couldn't check the cars of train " + d.id + "; run hopper train depart " + d.repo + " again. It stays open.")
	}
	if stale != "" {
		if err := d.abandonNow("a car changed: "+stale, "car-changed"); err != nil {
			return err
		}
		return d.fail("train " + d.id + " abandoned: " + stale + ". Assemble a new one.")
	}
	return nil
}

// staleCars says which cars of a train aren't what the gate sees now, or "". It isn't ok when the state's cars can't
// be read: jq's .cars[] failed on them.
func staleCars(st *jsontext.Object, now []*car) (string, bool) {
	var stale []string
	cars, ok := st.Get("cars").([]any)
	if !ok {
		return "", false
	}
	for _, c := range cars {
		o, ok := c.(*jsontext.Object)
		if !ok {
			return "", false
		}
		pr := text(o, "pr")
		var seen *car
		for _, n := range now {
			if n.ref() == pr {
				seen = n
				break
			}
		}
		switch {
		case seen == nil:
			stale = append(stale, pr+" is no longer a car")
		case seen.pull.Head != text(o, "head"):
			stale = append(stale, pr+" moved to "+short(seen.pull.Head))
		case !seen.ready():
			stale = append(stale, pr+" is no longer ready: "+strings.Join(brief(seen.reasons), "; "))
		}
	}
	return strings.Join(stale, "; "), true
}

// abandonNow is abandon_train.
func (d *departure) abandonNow(why, cause string) error { return d.abandon(d.id, why, cause) }

// merge is depart_merge: the release PR into the default branch, only at the head that was tested and reviewed,
// and only when the default branch hasn't moved since assembly.
func (d *departure) merge() error {
	st, err := d.state()
	if err != nil {
		return err
	}
	branch := text(st, "default_branch")
	before, err := d.client.BranchHeadSaying(d.ctx, d.repo, branch, d.env.Stderr)
	if err != nil {
		if err := d.alive(); err != nil {
			return err
		}
		return d.fail("can't read " + d.repo + "'s default branch head; train " + d.id + " stays open.")
	}
	// The default branch must not have moved since assembly: the release branch was tested on it.
	if before != text(st, "base") {
		if err := d.abandonNow("the default branch moved since assembly", "base-moved"); err != nil {
			return err
		}
		return d.fail("train " + d.id + " abandoned: the default branch moved since it was assembled. Assemble a new one.")
	}
	if err := d.edit(func(st *jsontext.Object) { st.Set("before", before) }); err != nil {
		return err
	}
	if err := d.statePhase("merge"); err != nil {
		return err
	}
	n, pr := releasePR(st)
	saved := jsontext.Child(st, "settings")
	if raw(st.Get("merge_announced")) != "true" { // once, however often it's tried; as jq -r printed it
		text := "train " + d.id + " is merging and deploying; don't merge by hand until it ships"
		if s, _ := settings.Parse(jsontext.Compact(saved)); s != nil && s.MergeOnly() {
			text = "train " + d.id + " is merging; don't merge by hand until its checks on " + branch + " are done"
		}
		notify := jsontext.Child(saved, "notify").Get("push") != false
		d.event(events.Event{Kind: "merging", Repo: d.repo, Ref: d.repo + "#" + pr, Text: text, Train: d.id, Notify: &notify})
		if err := d.edit(func(st *jsontext.Object) { st.Set("merge_announced", true) }); err != nil {
			return err
		}
	}
	err = d.appendLog(func(out io.Writer) error {
		return d.client.MergePull(d.ctx, d.repo, n, text(jsontext.Child(st, "release"), "head"), out)
	})
	if err != nil {
		if err := d.alive(); err != nil {
			return err
		}
		// Perhaps because the PR's own checks haven't run, so the next depart waits for them.
		if err := d.edit(func(st *jsontext.Object) {
			if reused, ok := st.Get("checks_reused").(*jsontext.Object); ok && jsontext.Given(reused.Get("ci")) {
				reused.Set("ci_refused", true)
			}
		}); err != nil {
			return err
		}
		// Back before merge only when GitHub says the PR is still open; otherwise a rerun checks.
		if answer, err := d.client.PullStateSaying(d.ctx, d.repo, n, d.env.Stderr); err == nil {
			if ps := jsontext.ParseObject([]byte(answer)); ps != nil && ps.Get("state") == "OPEN" {
				if err := d.statePhase("ci"); err != nil {
					return err
				}
			}
		}
		return d.fail("GitHub refused to merge train " + d.id + "'s PR; see " + d.log + ". The train stays open.")
	}
	answer, err := d.client.PullStateSaying(d.ctx, d.repo, n, d.env.Stderr)
	commit := ""
	if ps := jsontext.ParseObject([]byte(answer)); err == nil && ps != nil {
		commit = text(jsontext.Child(ps, "mergeCommit"), "oid")
	}
	if commit == "" {
		return d.fail("merged train " + d.id + ", but couldn't read its merge commit; run hopper train depart " + d.repo + " again.")
	}
	if err := d.mergedNow(commit); err != nil {
		return err
	}
	d.say("merged train " + d.id + " into " + branch + " as " + short(commit))
	return nil
}

// appendLog runs write with the train's log open for appending, as >>"$DLOG" 2>&1 did.
func (d *departure) appendLog(write func(io.Writer) error) error {
	f, err := os.OpenFile(d.log, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o666)
	if err != nil {
		return err // as >> that fails: gh doesn't run
	}
	defer func() { _ = f.Close() }()
	return write(f)
}
