package train

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/holtonma/hopper/cli/internal/clock"
	"github.com/holtonma/hopper/cli/internal/files"
	"github.com/holtonma/hopper/cli/internal/gh"
	"github.com/holtonma/hopper/cli/internal/jsontext"
	"github.com/holtonma/hopper/cli/internal/lock"
	"github.com/holtonma/hopper/cli/internal/refs"
	"github.com/holtonma/hopper/cli/internal/run"
	"github.com/holtonma/hopper/cli/internal/trainstate"
)

const (
	soon = 3 * time.Minute  // look again while a car only waits for GitHub
	idle = 30 * time.Minute // look again when nothing says when something changes
	// After a park that failed, and between two tries to send back the cars of a train that was reverted, with how
	// often that is tried.
	parkRetry   = 30 * time.Minute
	returnRetry = 2 * time.Minute
	returnTries = 3
)

// decision is what the conductor should do now, and for wait, until when.
type decision struct {
	action, reason string
	until          time.Time        // zero when there is no time
	train          string           // its ID, or ""
	state          *jsontext.Object // that train's state, when the conductor needs it, or nil
	zone           *time.Location   // for showing until, when state doesn't say
	pending        []string         // the cars that only wait for CI
}

// next is hopper train next: what the /conductor session should do now.
func next(ctx context.Context, args []string, env run.Env) int {
	if !gh.Installed() {
		return env.Fail(run.Error, noGH)
	}
	repo, asJSON := "", false
	for _, arg := range args {
		switch {
		case arg == "--json":
			asJSON = true
		case strings.HasPrefix(arg, "-"):
			return env.Fail(run.Usage, "unknown option for train next: "+arg)
		case repo != "":
			return env.Fail(run.Usage, "train next takes one owner/repo.")
		default:
			repo = arg
		}
	}
	if repo == "" {
		var err error
		if repo, err = gh.New(env).CurrentRepo(ctx); err != nil || repo == "" {
			return env.Fail(run.Usage, "not in a GitHub checkout; use hopper train next owner/repo")
		}
	} else if !refs.ValidRepo(repo) {
		return env.Fail(run.Usage, "train next takes owner/repo: "+repo)
	}
	state, err := env.StateDir()
	if err != nil {
		return env.Fail(run.Error, err.Error()+".")
	}
	repo = jsontext.Lower(repo)
	p := planner{ctx: ctx, env: env, repo: repo, trains: state + "/trains", now: env.Clock.Now()}
	p.dir = p.trains + "/" + repo
	d, err := p.decide()
	if err != nil {
		return env.Fail(run.Error, err.Error())
	}
	text := jsontext.Indent(d.json())
	// For the status line. An enabled repo has the folder.
	if info, err := os.Stat(p.dir); err == nil && info.IsDir() {
		_ = files.Publish(p.dir+"/next.json", text+"\n") // it would only be missing from that line
	}
	if !asJSON {
		text = d.action + ": " + d.reason
		if !d.until.IsZero() {
			text = d.action + " until " + d.local() + ": " + d.reason
		}
	}
	return say(env, text)
}

// local is until for people, where the deploy window is.
func (d *decision) local() string {
	zone := d.zone
	if d.state != nil {
		zone = time.UTC
		if name, ok := jsontext.Child(jsontext.Child(d.state, "settings"), "windows").Get("timezone").(string); ok {
			if its, err := clock.Zone(strings.TrimRight(name, "\n")); err == nil {
				zone = its
			}
		}
	}
	if zone == nil {
		zone = time.UTC
	}
	return d.until.In(zone).Format("Mon 15:04 MST")
}

func (d *decision) json() *jsontext.Object {
	var o jsontext.Object
	o.Set("action", d.action)
	o.Set("reason", d.reason)
	if !d.until.IsZero() {
		o.Set("until", json.Number(strconv.FormatInt(d.until.Unix(), 10)))
		o.Set("until_local", d.local())
	}
	if d.train != "" {
		o.Set("train", d.train)
	}
	if d.state != nil {
		release := jsontext.Child(d.state, "release")
		o.Set("release_pr", release.Get("pr"))
		o.Set("worktree", d.state.Get("worktree"))
		o.Set("base", d.state.Get("base"))
		o.Set("head", release.Get("head"))
		o.Set("review_id", d.state.Get("review_id"))
		o.Set("plan", d.state.Get("plan"))
		o.Set("phase", d.state.Get("phase"))
	}
	if len(d.pending) > 0 {
		o.Set("pending_ci", list(d.pending))
	}
	return &o
}

// planner works out a decision for a repo.
type planner struct {
	ctx         context.Context
	env         run.Env
	repo        string // in lower case
	trains, dir string // the folder of all trains, and the repo's
	now         time.Time

	gate          *gate // nil until it was needed
	merged, limit int   // trains that merged today, and how many may
}

// state reads a train's state again: a depart at work changes it.
func (p *planner) state(id string) (*jsontext.Object, error) {
	if state := trainstate.ReadObject(p.dir + "/runs/" + id + "/state.json"); state != nil {
		return state, nil
	}
	return nil, fmt.Errorf("can't read the state of train %s of %s in %s/runs; look for a damaged state.json", id, p.repo, p.dir)
}

func text(o *jsontext.Object, key string) string {
	if v := o.Get(key); jsontext.Given(v) {
		return jsontext.Text(v)
	}
	return ""
}

func (p *planner) decide() (*decision, error) {
	var id string
	var open *jsontext.Object
	for _, t := range trainstate.Read(p.dir) {
		if t.Open() {
			id, open = t.ID, t.State
			break
		}
	}
	if open != nil {
		// A merged train finishes whatever else is true, so a revert is never left half done.
		if text(open, "merge") != "" || open.Get("phase") == "merge" {
			return p.finish(id, open), nil
		}
	} else if d := p.owed(); d != nil {
		// Also when departures are stopped.
		return d, nil
	}
	g, err := runGate(p.ctx, p.env, p.repo)
	if err != nil {
		return nil, err
	}
	p.gate = g
	if len(g.hard) > 0 {
		return p.halted(id), nil
	}
	day := trainstate.Today(p.env, g.settings)
	p.merged = trainstate.Merged(trainstate.Read(p.dir), day)
	p.limit, _ = trainstate.Budget(p.dir, day, g.settings).(int)
	if open != nil {
		return p.goOn(id, open)
	}
	return p.start()
}

// finish is for a train that merged.
func (p *planner) finish(id string, state *jsontext.Object) *decision {
	d := &decision{action: "depart", train: id, state: state}
	switch {
	case !trainstate.NoDeploy(state):
		d.reason = "train " + id + " merged; finish deploying, verifying or reverting it"
	case state.Get("reverting") != true && trainstate.Stopped(p.trains, p.dir) != nil && text(state, "unchecked") != "":
		// Looking again finds the same until the owner has done something.
		return &decision{action: "stopped", train: id, reason: fmt.Sprintf(
			"train %[1]s is merged, but its checks prove nothing: %[2]s. To go on, %[3]s, then hopper train start %[4]s; or revert it: hopper train depart %[4]s --train %[1]s --revert",
			id, text(state, "unchecked"), jsontext.Text(state.Get("unchecked_fix")), p.repo)}
	default:
		d.reason = "train " + id + " merged; finish its checks on " + jsontext.Text(state.Get("default_branch")) + ", or its revert"
	}
	return d
}

// owed is for cars that a revert couldn't send back to their lanes, or nil. Not for ever: an item that is gone from
// the board would block every train.
func (p *planner) owed() *decision {
	type debt struct {
		id    string
		at    int64
		state *jsontext.Object
	}
	var debts []debt
	for _, id := range trainstate.IDs(p.dir) {
		state := trainstate.ReadObject(p.dir + "/runs/" + id + "/state.json")
		if state == nil || trainstate.Empty(state.Get("unreturned")) {
			continue
		}
		tries := jsontext.Child(state, "return_tries")
		if whole(tries.Get("n")) < returnTries {
			debts = append(debts, debt{id, whole(tries.Get("at")), state})
		}
	}
	if len(debts) == 0 {
		return nil
	}
	first := slices.MinFunc(debts, func(a, b debt) int { return int(min(1, max(-1, a.at-b.at))) })
	d := &decision{action: "depart", train: first.id, state: first.state, reason: "cars of train " + first.id + " aren't back in their lanes yet; depart sends them"}
	if again := time.Unix(first.at, 0).Add(returnRetry); again.After(p.now) {
		d.action, d.until = "wait", again
		d.reason = "cars of train " + first.id + " aren't back in their lanes yet; depart tries again then"
	}
	return d
}

func whole(v any) int64 {
	if i, ok := v.(int); ok { // a car the gate made, not read from JSON
		return int64(i)
	}
	n, _ := v.(json.Number)
	i, err := n.Int64()
	if err != nil {
		return 0
	}
	return i
}

// halted is for a repo where no train may depart, however long it waits. id is the open train, or "".
func (p *planner) halted(id string) *decision {
	d := &decision{action: "stopped", reason: strings.Join(p.gate.hard, "; "), train: id}
	if last := p.lastDeparted(); last != nil && last.Get("status") == "revert-failed" {
		look := "Check production again"
		if trainstate.NoDeploy(last) {
			look = "See whether it is reverted"
		}
		d.reason += ". " + look + " with hopper train depart " + p.repo + " --train " + text(last, "id")
	}
	return d
}

// lastDeparted returns the state of the last train that merged, or nil.
func (p *planner) lastDeparted() *jsontext.Object {
	var last *jsontext.Object
	for _, t := range trainstate.Read(p.dir) {
		if t.State != nil && text(t.State, "merged_at") != "" {
			last = t.State
		}
	}
	return last
}

// may says whether a train may depart now, by the window and the budget.
func (p *planner) may() bool { return p.gate.window.Open && p.merged < p.limit }

// why says what keeps trains from departing now.
func (p *planner) why() string {
	if p.merged >= p.limit {
		return fmt.Sprintf("today's budget of %d trains is spent", p.limit)
	}
	return "the deploy window is closed (" + p.gate.window.Reason + ")"
}

// later is when a train may depart next, or zero when that isn't in sight.
func (p *planner) later() time.Time {
	from := p.now
	if p.merged >= p.limit {
		from = p.gate.settings.NextMidnight(from)
	}
	at, _ := p.gate.settings.NextOpening(from)
	return at
}

func (p *planner) wait(until time.Time, train string, state *jsontext.Object, reason string) *decision {
	return &decision{action: "wait", reason: reason, until: until, train: train, state: state, zone: p.gate.settings.Zone()}
}

// goOn is for the open train, which hasn't merged.
func (p *planner) goOn(id string, state *jsontext.Object) (*decision, error) {
	if p.departing(id) {
		state, err := p.state(id)
		if err != nil {
			return nil, err
		}
		return p.wait(p.now.Add(5*time.Minute), id, state, "train "+id+" waits: a depart is still working on it"), nil
	}
	// GitHub is read before the state: depart sets phase merge before it merges, so a head that the train's own merge
	// moved never counts. One that can't be read counts as not moved; depart looks again before it merges.
	head, headErr := p.gate.client.BranchHead(p.ctx, p.repo, jsontext.Text(state.Get("default_branch")))
	state, err := p.state(id)
	if err != nil {
		return nil, err
	}
	// Built on an old commit, it could never merge: no review or CI for it.
	if headErr == nil && state.Get("status") == "open" && state.Get("merge") == nil && state.Get("phase") != "merge" && state.Get("base") != head {
		if p.may() {
			return &decision{action: "assemble", train: id,
				reason: fmt.Sprintf("train %s is out of date: %s moved since it was assembled; assemble builds a new one", id, p.gate.branch)}, nil
		}
		return p.wait(p.later(), id, nil, fmt.Sprintf("train %s is out of date (%s moved), and a new one waits: %s", id, p.gate.branch, p.why())), nil
	}
	// The last push check: a refusal holds for the session it ran in, or for all after three in a row; an origin that
	// couldn't be reached is tried again after 10 minutes.
	push := jsontext.Child(state, "push_check")
	if push.Get("result") == "refused" && (push.Get("session") == sessionMark(os.Environ()) || whole(push.Get("refusals")) >= 3) {
		return &decision{action: "stopped", train: id, reason: fmt.Sprintf(
			"train %[1]s can't depart: its revert couldn't be pushed. Fix what hopper train depart %[2]s printed and run it again, or run hopper train abandon %[2]s %[1]s", id, p.repo)}, nil
	}
	if again := time.Unix(whole(push.Get("at")), 0).Add(10 * time.Minute); push.Get("result") == "unreachable" && again.After(p.now) {
		return p.wait(again, id, state, "train "+id+" waits: git couldn't reach origin to check that its revert could be pushed"), nil
	}
	if review := text(state, "review_id"); review != "" && !p.reviewed(review, state) {
		return &decision{action: "review", train: id, state: state, reason: "train " + id + " needs its rex-pair review"}, nil
	}
	if !p.may() {
		return p.wait(p.later(), id, state, "train "+id+" waits: "+p.why()), nil
	}
	if asleep := awakeProblem(p.ctx); asleep != "" {
		return p.wait(p.now.Add(5*time.Minute), id, state, "train "+id+" waits: "+asleep), nil
	}
	return &decision{action: "depart", train: id, state: state, reason: "train " + id + " is assembled and reviewed"}, nil
}

// reviewed says whether a train's review is done: one that couldn't be looked at isn't.
func (p *planner) reviewed(id string, state *jsontext.Object) bool {
	// The release head is only in the release folder.
	of := reviewed{
		repo: p.repo, head: jsontext.Text(jsontext.Child(state, "release").Get("head")),
		branch: jsontext.Text(state.Get("default_branch")), checkout: text(state, "worktree"),
	}
	return slices.ContainsFunc(reviewDirs(p.env, id), func(dir string) bool {
		problem, err := reviewProblem(p.ctx, dir, of)
		return err == nil && problem == ""
	})
}

// departing says whether a depart that still runs is working on a train. Its record is busy.<pid>.json (train_busy in
// lib/hopper/cmd_depart.sh).
func (p *planner) departing(id string) bool {
	return slices.ContainsFunc(trainstate.Shown(p.dir), func(name string) bool {
		if !strings.HasPrefix(name, "busy.") || !strings.HasSuffix(name, ".json") {
			return false
		}
		record := trainstate.ReadObject(p.dir + "/" + name)
		if record == nil || record.Get("doing") != "depart" || record.Get("train") != id {
			return false
		}
		pid := jsontext.Text(record.Get("pid"))
		started, _ := record.Get("started").(string)
		// Another process can have the pid now.
		return trainstate.WholePid.MatchString(pid) && lock.Alive(pid) && started != "" && started == trainstate.ProcessStarted(p.ctx, pid)
	})
}

// start is for when there is no open train.
func (p *planner) start() (*decision, error) {
	g := p.gate
	if !p.may() {
		return p.wait(p.later(), "", nil, p.why()), nil
	}
	due := time.Unix(0, 0)
	if last := p.lastDeparted(); last != nil {
		at, err := time.Parse(time.RFC3339, text(last, "merged_at"))
		if err != nil {
			return nil, fmt.Errorf("can't read when train %s of %s merged; fix merged_at in its state.json", text(last, "id"), p.repo)
		}
		due = at
	}
	due = due.Add(g.settings.Every()).Truncate(time.Second)
	ready, per := g.ready(), g.settings.CarsPerTrain()
	back, parks := len(sendBack(g.cars)), len(excluded(g.cars))
	if p.parkFailedLately() {
		parks = 0
	}
	assemble := func(reason string) (*decision, error) { return &decision{action: "assemble", reason: reason}, nil }
	// Cars to send back or to park go first, whatever the branch does: one of them may hold its fix.
	if ready > 0 && back == 0 && parks == 0 {
		if broken := p.stillBroken(); broken != "" {
			return p.waitFor(p.now.Add(idle), fmt.Sprintf("the tests fail on %s at %s without any car; waiting for it to move or for another ready car", g.branch, short(broken))), nil
		}
	}
	switch {
	case ready >= per:
		return assemble(fmt.Sprintf("%d cars ready", ready))
	case back > 0:
		return assemble(plural(back) + " failed CI or conflict with the default branch; assemble sends them back to their lanes")
	case parks > 0:
		return assemble(fmt.Sprintf("%d item(s) excluded from trains; assemble parks them for the owner", parks))
	case ready > 0 && (p.merged == 0 || !p.now.Before(due)):
		return assemble(plural(ready) + " ready and the timer is due")
	case ready > 0:
		return p.waitFor(due, fmt.Sprintf("%s ready; waiting for %d or the timer", plural(ready), per)), nil
	case !p.active():
		return &decision{action: "done", reason: "nothing ready and nothing in progress for " + p.repo}, nil
	}
	return p.waitFor(p.now.Add(idle), "nothing ready yet; lanes are working"), nil
}

// waitFor waits until a time, or looks again soon while a car only waits for its CI.
func (p *planner) waitFor(until time.Time, reason string) *decision {
	pending := pendingCI(p.gate.cars)
	if len(pending) > 0 {
		reason += "; CI is still running for " + strings.Join(pending, ", ")
		if again := p.now.Add(soon); until.After(again) {
			until = again
		}
	}
	d := p.wait(until, "", nil, reason)
	d.pending = pending
	return d
}

// parkFailedLately says whether assemble couldn't set an item's status a moment ago.
func (p *planner) parkFailedLately() bool {
	said, err := os.ReadFile(p.dir + "/park-failed")
	if err != nil {
		return false
	}
	at, err := strconv.ParseInt(strings.TrimRight(string(said), "\n"), 10, 64)
	return err == nil && p.now.Before(time.Unix(at, 0).Add(parkRetry))
}

// stillBroken returns the commit of the default branch whose own tests failed, as long as it is the last one and the
// same cars are ready: assemble would only fail again. A branch that can't be read counts as unchanged. assemble
// writes the record (broken_base_file in lib/hopper/cmd_depart.sh).
func (p *planner) stillBroken() string {
	record := trainstate.ReadObject(p.dir + "/broken-base")
	if record == nil {
		return ""
	}
	broken, _ := record.Get("sha").(string)
	was, _ := record.Get("ready").([]any)
	var then, now []string
	for _, v := range was {
		c, _ := v.(*jsontext.Object)
		if c == nil {
			return ""
		}
		then = append(then, jsontext.Text(c.Get("pr"))+" "+jsontext.Text(c.Get("head")))
	}
	for _, c := range p.gate.cars {
		if c.ready() {
			now = append(now, c.ref()+" "+c.pull.Head)
		}
	}
	slices.Sort(then)
	slices.Sort(now)
	if broken == "" || !slices.Equal(then, now) {
		return ""
	}
	if head, err := p.gate.client.BranchHead(p.ctx, p.repo, p.gate.branch); err == nil && head != broken {
		return ""
	}
	return broken
}

// active says whether the board has items of the repo that will still change by themselves: Todo, In progress, In
// review, or Waiting, which is Todo again later.
func (p *planner) active() bool {
	for _, item := range p.gate.board.Items {
		status := "Todo"
		if item.Status != nil {
			status = *item.Status
		}
		if jsontext.Lower(item.Repo) == p.repo && slices.Contains([]string{"todo", "waiting", "in progress", "in review"}, jsontext.Lower(status)) {
			return true
		}
	}
	return false
}
