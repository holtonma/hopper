package train

import (
	"context"
	"encoding/json"
	"errors"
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
	"github.com/holtonma/hopper/cli/internal/lock"
	"github.com/holtonma/hopper/cli/internal/refs"
	"github.com/holtonma/hopper/cli/internal/run"
	"github.com/holtonma/hopper/cli/internal/settings"
	"github.com/holtonma/hopper/cli/internal/trainstate"
)

// hopper train depart, up to the merge (#345): the check whether GitHub merged before a crash, the gate, the check
// that a revert could be pushed, the review, the release PR's CI, the gate again, and the merge. The rest of depart
// (lib/hopper/cmd_depart.sh) parses the command line, holds the train lock, and deploys, verifies, reverts and
// finishes after the merge, until #346. It runs this as train-depart-merge, in its own process: the messages, exit
// codes, events and state are those its shell had.

const departMergeUsage = "train-depart-merge takes owner/repo, a train ID and --board FILE; hopper train depart runs it."

// errParentGone ends a departure whose depart process is gone: as one process, it would have died with it.
var errParentGone = errors.New("the depart that holds the train lock is gone")

// watchEvery is how often a departure looks whether its depart process is still there.
const watchEvery = 200 * time.Millisecond

// departure is train-depart-merge at work on one train.
type departure struct {
	*trainOps
	id    string
	file  string           // the train's state
	log   string           // its train.log
	board string           // where the board the gate read goes, for the rest of depart
	wait  clock.Clock      // the shell's time: pathClock, or a test's
	gate  *gate            // what the last gate found
	set   *jsontext.Object // the gate's committed settings (GATE_SETTINGS)

	parent     int    // the depart process, which holds the train lock
	parentMark string // its mark in the lock
	held       int    // holds of this process's own mark (hold)
}

// RunDepartMerge is train-depart-merge OWNER/REPO ID --board FILE.
func RunDepartMerge(ctx context.Context, args []string, env run.Env) int {
	if len(args) != 4 || args[2] != "--board" || !refs.ValidRepo(args[0]) || !trainID.MatchString(args[1]) {
		return env.Fail(run.Usage, departMergeUsage)
	}
	state, err := env.StateDir()
	if err != nil {
		return env.Fail(run.Error, err.Error()+".")
	}
	repo := jsontext.Lower(args[0])
	ctx, stop := lanes.Guard(ctx)
	defer stop()
	watched, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	shellEnv := env
	shellEnv.Clock = pathClock()
	dir := state + "/trains/" + repo
	d := &departure{
		trainOps: &trainOps{ctx: watched, env: env, client: gh.New(shellEnv), repo: repo, dir: dir},
		id:       args[1], file: dir + "/runs/" + args[1] + "/state.json", log: dir + "/runs/" + args[1] + "/train.log",
		board: args[3], wait: shellEnv.Clock, parent: os.Getppid(),
	}
	if err := d.join(); err != nil {
		return lanes.Exit(ctx, env, err)
	}
	d.holds = d.alive
	go d.watch(cancel)
	err = d.run()
	if errors.Is(err, errParentGone) || errors.Is(context.Cause(watched), errParentGone) {
		return 143 // as a process that was killed: there is nobody to tell
	}
	return lanes.Exit(watched, env, err)
}

// ---- the train lock, which the depart process holds

// join checks that the depart process that started this one holds the train lock for this train. The lock stays
// its own, as it was before #345: whoever comes after a depart that was killed takes it over at once. So this one
// looks before every write whether the depart is still there, and stops when it isn't: for a state edit with the
// state file's lock taken, since every other command's edit waits for that lock too. Steps that work outside the
// state (the push check, a bump, an abandon, the merge) hold the train with a mark of this process's own.
func (d *departure) join() error {
	d.parentMark = d.dir + "/train.lock/pid." + strconv.Itoa(d.parent)
	note := trainstate.ReadObject(d.parentMark)
	if !d.parentHolds() || note == nil || note.Get("doing") != "depart" || note.Get("train") != d.id {
		return lanes.Fail(run.Error, departMergeUsage)
	}
	return nil
}

// parentHolds says whether the depart process is still there, with its mark in the lock.
func (d *departure) parentHolds() bool {
	return os.Getppid() == d.parent && lock.Alive(strconv.Itoa(d.parent)) && trainstate.IsFile(d.parentMark)
}

// watch ends the departure when the depart process is gone, so that a wait or a command it runs stops too.
func (d *departure) watch(cancel context.CancelCauseFunc) {
	for d.env.Clock.Sleep(d.ctx, watchEvery) == nil {
		if !d.parentHolds() {
			cancel(errParentGone)
			return
		}
	}
}

// alive is nil while the departure may go on writing: it wasn't stopped, and the depart process still holds the
// lock.
func (d *departure) alive() error {
	if err := d.ctx.Err(); err != nil {
		return context.Cause(d.ctx)
	}
	if !d.parentHolds() {
		return errParentGone
	}
	return nil
}

// hold puts this process's own mark in the train lock for a write or a step that works outside the state (the push
// check in the release folder, a bump, an abandon, the merge on GitHub), and gives back what takes it away. Holds nest:
// the mark goes with the last. A depart that is killed meanwhile must not free the train while the write or the step
// may go on, as a deploy that goes on after its hopper was killed holds it (#106).
//
// It works as the lock does: the mark first, then the look at the others'. Of this process and one that takes over the
// lock from a depart that was killed, the later to write its mark sees the other's: either that one sees this mark and
// waits, or this one sees that depart no longer holds the lock, or another's live mark, and makes no write. A mark of
// one that only waits for the lock goes again at once, so this one tries again for a while. Between writes there is
// no mark: whoever comes after a depart killed while it waits takes the train over at once, as before #345.
func (d *departure) hold(step string) (func(), error) {
	// Also within an outer hold: no step starts once depart is gone (codex's diff audit 6 of #345).
	if err := d.alive(); err != nil {
		return nil, err
	}
	if d.held > 0 {
		d.held++
		return d.let, nil
	}
	dir := d.dir + "/train.lock"
	mark := dir + "/pid." + strconv.Itoa(os.Getpid())
	for tries := 0; ; tries++ {
		// Without it, nothing would hold the train if depart died meanwhile: no write then.
		if err := os.WriteFile(mark, nil, 0o666); err != nil {
			return nil, d.fail("couldn't put a mark in the train lock for the " + step + " of train " + d.id + "; check that " + dir +
				" can be written. The train stays open.")
		}
		writeNote(d.ctx, dir, mark, "depart", d.id, os.Getpid(), true)
		d.held = 1
		err := d.alive()
		if err == nil && !d.othersHold(dir) {
			return d.let, nil
		}
		d.let()
		if err == nil && tries < holdTries {
			err = d.env.Clock.Sleep(d.ctx, holdPause)
		}
		if err != nil {
			return nil, err
		}
		if tries >= holdTries {
			return nil, d.fail("another hopper command has a mark in the train lock of train " + d.id + " while depart holds it; " +
				"run hopper train depart " + d.repo + " again. It stays open.")
		}
	}
}

// holdTries and holdPause are how long hold waits for one that only waits for the lock: 10 seconds.
const (
	holdTries = 100
	holdPause = 100 * time.Millisecond
)

// let takes one hold away, and the mark with the last.
func (d *departure) let() {
	if d.held--; d.held > 0 {
		return
	}
	d.held = 0
	dir := d.dir + "/train.lock"
	_ = os.Remove(dir + "/pid." + strconv.Itoa(os.Getpid()))
	if !d.parentHolds() {
		_ = os.Remove(dir) // only when it is empty
	}
}

// othersHold says whether a live process besides depart and this one has a mark in the lock, other than one that
// depart runs for this train (train-exec's, whose note says so).
func (d *departure) othersHold(dir string) bool {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return true
	}
	for _, e := range entries {
		pid, ok := strings.CutPrefix(e.Name(), "pid.")
		if !ok || pid == strconv.Itoa(d.parent) || pid == strconv.Itoa(os.Getpid()) || !lock.Alive(pid) {
			continue
		}
		note := trainstate.ReadObject(dir + "/" + e.Name())
		if note == nil || note.Get("doing") != "depart" || note.Get("train") != d.id || note.Get("command") != true {
			return true
		}
	}
	return false
}

// ---- what depart up to the merge does

func (d *departure) fail(message string) error { return lanes.Fail(run.Error, message) }

func (d *departure) say(text string) { _, _ = fmt.Fprintln(d.env.Stdout, text) }

// state reads the train's state.
func (d *departure) state() (*jsontext.Object, error) {
	if st := trainstate.ReadObject(d.file); st != nil {
		return st, nil
	}
	return nil, d.fail("no train " + d.id + " for " + d.repo + ".")
}

// edit is state_edit, once the departure may still write, under its own mark.
func (d *departure) edit(change func(*jsontext.Object)) error {
	let, err := d.hold("state edit")
	if err != nil {
		return err
	}
	defer let()
	return d.editState(d.file, change)
}

// event appends one, once the departure may still write, under its own mark. An event that can't be written is
// missing only from the events log, as for the shell.
func (d *departure) event(ev events.Event) {
	if let, err := d.hold("event"); err == nil {
		events.Append(d.ctx, d.env, ev)
		let()
	}
}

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

func (d *departure) run() error {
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
	d.passBoard()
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

// passBoard writes the board the last gate read, for the rest of depart: it falls back on it when GitHub can't
// give a newer one after the deploy.
func (d *departure) passBoard() {
	if d.gate == nil || d.gate.board == nil {
		return
	}
	let, err := d.hold("board")
	if err != nil {
		return // depart is gone, or its lock can't be marked: it reads the board again when it needs it
	}
	defer let()
	text, err := json.Marshal(d.gate.board)
	if err == nil {
		err = os.WriteFile(d.board, []byte(jsontext.Compact(jsontext.ParseObject(text))+"\n"), 0o600)
	}
	if err != nil {
		d.env.Note("couldn't pass on the board that the gate read; depart reads it again when it needs it.")
	}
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
	// What the gate writes (the guard's block list, last-check.json, settings.json and the ready event) is under the
	// mark, so a gate that outlives its depart can't put older settings over what the next holder wrote (codex's diff
	// audits 1 and 2 of review hopper-hopper-345-2). Its reads from GitHub aren't.
	g, err := runGateWriting(d.ctx, d.env, d.repo, func() (func(), error) { return d.hold("gate") })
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

// abandonNow is abandon_train, once the departure may still write.
func (d *departure) abandonNow(why, cause string) error {
	let, err := d.hold("abandoning")
	if err != nil {
		return err
	}
	defer let()
	return d.abandon(d.id, why, cause)
}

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
	// Only while the depart process holds the lock, and with a mark of this process's own there while GitHub merges.
	let, err := d.hold("merge")
	if err != nil {
		return err
	}
	err = d.appendLog(func(out io.Writer) error {
		return d.client.MergePull(d.ctx, d.repo, n, text(jsontext.Child(st, "release"), "head"), out)
	})
	let()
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
	// train.log is the train's, as its state is.
	let, err := d.hold("log")
	if err != nil {
		return err
	}
	defer let()
	f, err := os.OpenFile(d.log, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o666)
	if err != nil {
		return err // as >> that fails: gh doesn't run
	}
	defer func() { _ = f.Close() }()
	return write(f)
}
