package train

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/holtonma/hopper/cli/internal/checkout"
	"github.com/holtonma/hopper/cli/internal/config"
	"github.com/holtonma/hopper/cli/internal/events"
	"github.com/holtonma/hopper/cli/internal/files"
	"github.com/holtonma/hopper/cli/internal/gh"
	"github.com/holtonma/hopper/cli/internal/jsontext"
	"github.com/holtonma/hopper/cli/internal/lanes"
	"github.com/holtonma/hopper/cli/internal/run"
	"github.com/holtonma/hopper/cli/internal/settings"
	"github.com/holtonma/hopper/cli/internal/trainstate"
)

// hopper train assemble [OWNER/REPO] [--skip N,M]: build a release branch from the ready cars, test it, and open its
// release PR. It was cmd_train_assemble in lib/hopper/cmd_depart.sh: the command line, the JSON it prints, its exit
// codes, events and state files are the same, so the shell's depart departs what this assembles.

// assembly is one run of assemble.
type assembly struct {
	ctx    context.Context
	env    run.Env
	client *gh.Client
	repo   string
	dir    string // the repo's folder in the trains folder
	lock   *trainLock
	busy   *busy
	te     *trainEnv

	gate     *gate
	s        *jsontext.Object // the settings
	text     string           // as they were written
	def      string           // the default branch
	co       string           // the main checkout
	wt       string           // the release folder
	rules    map[string]string
	notify   bool
	per      int
	reviewed bool

	mark, day, since string
	id, branch, d    string
	logPath          string
	log              io.Writer
	logFile          *os.File
	base, start      string
	failedRuns       int              // the runs of the tests that failed, for the names of their logs
	buildSlot        int              // the machine's build slot that the tests run in, or 0
	reused           *jsontext.Object // how the last run of the tests reused a car's checks, or nil

	cars, merged, bumped, leftOut []*jsontext.Object
	flaky                         []any
	caughtUp                      bool
	was                           string // the numbers it had before, when other trains took them
	rhead                         string
}

// fail is die: the message, and exit 1.
func (a *assembly) fail(message string) error { return lanes.Fail(run.Error, message) }

// nothing is the shell's nothing: the message, and exit 3.
func nothing(message string) error { return lanes.Fail(run.Nothing, message) }

var skipList = regexp.MustCompile(`^[0-9]+(,[0-9]+)*$`)

// assemble is the command.
func assemble(ctx context.Context, args []string, env run.Env) int {
	if !gh.Installed() { // first, as need_basics was
		return env.Fail(run.Error, noGH)
	}
	repo, skip := "", ""
	for len(args) > 0 {
		switch arg := args[0]; {
		case arg == "--skip":
			if len(args) < 2 {
				return env.Fail(run.Usage, "--skip needs PR numbers, like --skip 250,251.")
			}
			if !skipList.MatchString(args[1]) {
				return env.Fail(run.Usage, "--skip takes PR numbers, like --skip 250,251: "+args[1])
			}
			skip, args = args[1], args[2:]
		case strings.HasPrefix(arg, "-"):
			return env.Fail(run.Usage, "unknown option for train assemble: "+arg)
		default:
			if repo != "" {
				return env.Fail(run.Usage, "train assemble takes one owner/repo.")
			}
			repo, args = arg, args[1:]
		}
	}
	repo, code := repoArg(ctx, env, "assemble", repo)
	if code != run.OK {
		return code
	}
	state, err := env.StateDir()
	if err != nil {
		return env.Fail(run.Error, err.Error()+".")
	}
	dir := state + "/trains/" + repo
	// A repo without a folder has no train lock either, so it stops here.
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		return env.Fail(run.Error, repo+" can't depart: not enabled: the owner runs hopper train enable "+repo)
	}
	ctx, stop := lanes.Guard(ctx)
	defer stop()
	a := &assembly{ctx: ctx, env: env, client: gh.New(env), repo: repo, dir: dir}
	err = a.run(skip)
	a.end()
	return lanes.Exit(ctx, env, err)
}

// end is train_exit: the busy record goes, then the lock, so that the next holder's busy event comes after our idle
// one.
func (a *assembly) end() {
	if a.logFile != nil {
		_ = a.logFile.Close()
	}
	a.busy.end(context.WithoutCancel(a.ctx))
	a.lock.drop()
}

// say is train_busy.
func (a *assembly) say(text string, testing []int) {
	if a.busy == nil {
		a.busy = &busy{env: a.env, repo: a.repo, dir: a.dir, lock: a.lock}
	}
	a.busy.say(a.ctx, a.id, text, testing)
}

// logf writes to the train's log.
func (a *assembly) logf(format string, args ...any) { _, _ = fmt.Fprintf(a.log, format, args...) }

// tell writes to the train's log and to stderr, as tee does.
func (a *assembly) tell(format string, args ...any) {
	a.logf(format, args...)
	_, _ = fmt.Fprintf(a.env.Stderr, format, args...)
}

func (a *assembly) run(skip string) error {
	held, err := takeTrainLock(a.ctx, a.env, a.repo, a.dir, "assemble")
	if err != nil {
		return err
	}
	a.lock = held
	open := openTrain(a.dir)
	if open != "" {
		if err := a.replaceable(open); err != nil {
			return err
		}
	}
	g, err := runGate(a.ctx, a.env, a.repo)
	if err != nil {
		return a.fail(err.Error())
	}
	a.gate = g
	if len(g.problems) > 0 {
		return a.fail(a.repo + " can't depart: " + strings.Join(g.problems, "; "))
	}
	if g.checkout == "" {
		return a.fail("no local checkout of " + a.repo + "; clone it first.")
	}
	a.text, a.def, a.co = g.text, g.branch, g.checkout
	a.s = jsontext.ParseObject([]byte(g.text))
	cfg, err := config.Load(a.env)
	if err != nil {
		return a.fail(err.Error())
	}
	// Before anything is written.
	if why := releaseFolderProblem(a.dir, a.repo, a.co, cfg.File); why != "" {
		return a.fail(why)
	}
	if open != "" {
		// Before looking for ready cars: left open, it would make train next say assemble forever.
		if err := a.replaceable(open); err != nil { // again: the gate took a while
			return err
		}
		if err := a.abandon(open, "the default branch moved since assembly", "base-moved"); err != nil {
			return err
		}
		a.env.Note(fmt.Sprintf("train %s was out of date (%s moved since it was assembled); abandoned it.", open, a.def))
	}
	a.te = newTrainEnv(a.env, a.s) // after abandon, which uses the old train's
	ready := a.readySet()
	a.notify = jsontext.Child(a.s, "notify").Get("push") != false
	a.per = int(whole(jsontext.Child(a.s, "trains").Get("cars_per_train")))
	a.reviewed = jsontext.Child(a.s, "trains").Get("review") != false
	a.rules = g.settings.MergeRules()
	back, err := a.sendBack()
	if err != nil {
		return err
	}
	if prs := back.Get("ci_failed").([]any); len(prs) > 0 {
		fmt.Fprintf(a.env.Stderr, "sent back to their lanes (CI failed): %s\n", joinTexts(prs))
	}
	if prs := back.Get("conflicts").([]any); len(prs) > 0 {
		fmt.Fprintf(a.env.Stderr, "sent back to their lanes (conflict with the default branch): %s\n", joinTexts(prs))
	}
	parked, err := a.parkExcluded()
	if err != nil {
		return err
	}
	if len(parked) > 0 {
		fmt.Fprintf(a.env.Stderr, "parked for the owner (excluded from trains): %s\n", joinTexts(parked))
	}
	// Every ready car, in check order: the first cars_per_train that fit together make the train.
	skipped := map[int]bool{}
	for _, n := range strings.Split(skip, ",") {
		if number, err := strconv.Atoi(n); err == nil {
			skipped[number] = true
		}
	}
	for _, c := range g.cars {
		if c.ready() && !skipped[c.pull.Number] {
			a.cars = append(a.cars, c.whole())
		}
	}
	if len(a.cars) == 0 {
		return nothing("no ready cars in " + a.repo + "; lanes are working.")
	}

	// The release folder, beside the checkout.
	folder := &releaseFolder{env: a.env, te: a.te, repo: a.repo, dir: a.dir, checkout: a.co, config: cfg.File}
	if a.wt, err = folder.get(a.ctx); err != nil {
		return err
	}

	// The train's ID and records.
	random := make([]byte, 8)
	if _, err := rand.Read(random); err != nil {
		return a.fail("couldn't read random bytes; run hopper train assemble " + a.repo + " again.")
	}
	a.mark = hex.EncodeToString(random)
	started, err := a.env.Unix()
	if err != nil {
		return a.fail(err.Error())
	}
	a.day = time.Unix(started, 0).In(g.settings.Zone()).Format(time.DateOnly)
	// Every look at the day's release PRs goes back to the same time, however long this takes (a Mac may sleep for
	// days). 3 days: a date lasts 50 hours from the first time zone to the last, and windows.timezone can change
	// between two trains of the same date.
	a.since = time.Unix(started-259200, 0).UTC().Format("2006-01-02T15:04:05Z")
	n, err := a.freeNumber(io.Discard)
	if err != nil {
		return err
	}
	if n == 0 {
		return a.fail("couldn't see on GitHub which trains " + a.repo + " had today; check your network and access, then run hopper train assemble " + a.repo + " again.")
	}
	a.number(n)
	// Plain mkdir: a folder that is there already is another train's.
	if os.MkdirAll(a.dir+"/runs", 0o777) != nil || os.Mkdir(a.d, 0o777) != nil {
		return a.fail("can't create " + a.d + "; run hopper train assemble " + a.repo + " again.")
	}
	if a.logFile, err = os.OpenFile(a.logPath, os.O_WRONLY|os.O_CREATE|os.O_TRUNC|os.O_APPEND, 0o666); err != nil {
		return a.fail("can't create " + a.d + "; run hopper train assemble " + a.repo + " again.")
	}
	a.log = a.logFile
	a.say("train "+a.id+": assembling", nil)
	fetch := []string{"fetch", "-q", "origin", a.def}
	for _, c := range a.cars {
		fetch = append(fetch, text(c, "head_branch"))
	}
	if a.te.origin(a.ctx, a.wt, a.log, fetch...) != nil {
		return a.stopped(a.fail("couldn't fetch " + a.repo + "'s branches; check your network and access."))
	}

	// Cars whose branch moved since check are stale: leave them out.
	var kept []*jsontext.Object
	for _, c := range a.cars {
		head, _, err := checkout.Ask(a.ctx, a.wt, "rev-parse", "-q", "--verify", "refs/remotes/origin/"+text(c, "head_branch"))
		if err != nil {
			return a.stopped(err)
		}
		if head == text(c, "head") {
			kept = append(kept, c)
		} else {
			a.logf("left out %s: its branch moved since the check\n", text(c, "pr"))
		}
	}
	a.cars = kept

	// base is the commit the train is built on and tested with, whatever a later fetch brings.
	if a.base, err = a.originHead(); err != nil {
		return err
	}
	if same, err := a.sameSettingsAt(a.base); err != nil {
		return err
	} else if !same {
		return a.noTrain(a.changed(), "settings-changed")
	}
	if err := a.build(ready); err != nil {
		return err
	}
	return a.open(back, parked)
}

// stopped is err, or the reason why the context ended when it did.
func (a *assembly) stopped(err error) error {
	if stopped := lanes.Stopped(a.ctx); stopped != nil {
		return stopped
	}
	return err
}

func (a *assembly) changed() string {
	return gh.SettingsPath + " changed on " + a.def + " meanwhile; run hopper train assemble " + a.repo + " again"
}

// originHead is the default branch's commit in the release folder.
func (a *assembly) originHead() (string, error) {
	head, ok, err := checkout.Ask(a.ctx, a.wt, "rev-parse", "origin/"+a.def)
	if err != nil || !ok {
		return "", a.stopped(a.fail("can't read origin/" + a.def + " in " + a.wt + "."))
	}
	return head, nil
}

// number gives the train the number n of its day.
func (a *assembly) number(n int) {
	a.id = strings.ReplaceAll(a.day, "-", "") + "-" + strconv.Itoa(n)
	a.branch = "release/" + a.day + "-" + strconv.Itoa(n)
	a.d = a.dir + "/runs/" + a.id
	a.logPath = a.d + "/train.log"
}

// readySet is ready_set: the ready cars and their heads, by PR, for broken-base.
func (a *assembly) readySet() []any {
	var ready []*jsontext.Object
	for _, c := range a.gate.cars {
		if c.ready() {
			var o jsontext.Object
			o.Set("head", c.pull.Head)
			o.Set("pr", c.ref())
			ready = append(ready, &o)
		}
	}
	slices.SortStableFunc(ready, func(x, y *jsontext.Object) int { return strings.Compare(text(x, "pr"), text(y, "pr")) })
	all := []any{}
	for _, o := range ready {
		all = append(all, o)
	}
	return all
}

// replaceable fails unless open train id may be replaced: out of date, and nobody works on it.
func (a *assembly) replaceable(id string) error {
	p := &planner{ctx: a.ctx, env: a.env, dir: a.dir}
	if p.departing(id) {
		return a.fail("hopper train depart is still working on train " + id + " of " + a.repo + "; wait until it ends.")
	}
	if !a.outdated(id) {
		return a.fail(fmt.Sprintf("train %s of %s is still open; depart or abandon it first (hopper train abandon %s %s).", id, a.repo, a.repo, id))
	}
	return nil
}

// outdated is train_outdated: open train id was built on a commit that is no longer the default branch's head.
// GitHub is read before the state: depart sets phase merge before it merges, so a head that the train's own merge
// moved never counts. A head that can't be read counts as not moved. next.go has the same rule.
func (a *assembly) outdated(id string) bool {
	file := a.dir + "/runs/" + id + "/state.json"
	state := trainstate.ReadObject(file)
	if state == nil {
		return false
	}
	head, err := a.client.BranchHead(a.ctx, a.repo, jsontext.Text(state.Get("default_branch")))
	if err != nil || head == "" {
		return false
	}
	if state = trainstate.ReadObject(file); state == nil {
		return false
	}
	return state.Get("status") == "open" && state.Get("merge") == nil && state.Get("phase") != "merge" && state.Get("base") != head
}

// noTrain ends an assembly without a train: nothing of it is kept, and assemble exits 3.
func (a *assembly) noTrain(reason, code string) error {
	if a.logFile != nil {
		_ = a.logFile.Close()
		a.logFile, a.log = nil, io.Discard
	}
	_ = os.RemoveAll(a.d)
	quiet := context.WithoutCancel(a.ctx)
	_ = a.te.gitIn(quiet, a.wt, nil, "switch", "-q", "--discard-changes", "--detach", a.base)
	_ = a.te.gitIn(quiet, a.wt, nil, "branch", "-q", "-D", a.branch)
	events.Append(quiet, a.env, events.Event{Kind: "abandoned", Repo: a.repo, Text: "no train: " + reason, Train: a.id,
		Notify: &a.notify, More: reasonOf(code)})
	return nothing("no train for " + a.repo + ": " + reason + ".")
}

// reasonOf is event_reason: {reason: code}, or nil.
func reasonOf(code string) *jsontext.Object {
	if code == "" {
		return nil
	}
	var o jsontext.Object
	o.Set("reason", code)
	return &o
}

// pollSeconds is POLL_SECONDS: how long the pauses between tries grow. Tests set it to 0.
func (a *assembly) pollSeconds() time.Duration {
	if n, err := strconv.Atoi(a.env.Getenv("HOPPER_POLL_SECONDS")); err == nil && n >= 0 {
		return time.Duration(n) * time.Second
	}
	return 30 * time.Second
}

// retry is retry: up to 4 tries, with growing pauses. It fails when the context ends.
func (a *assembly) retry(try func() bool) bool {
	for i := 1; i <= 4; i++ {
		if try() {
			return true
		}
		if i < 4 && a.env.Clock.Sleep(a.ctx, a.pollSeconds()*time.Duration(i)) != nil {
			return false
		}
	}
	return false
}

// sameSettingsAt says whether the settings at commit are still the ones the gate read, checked by the gate's own
// rules: settings that break one count as changed, even when they would read as the same.
func (a *assembly) sameSettingsAt(commit string) (bool, error) {
	text, missing := "", false
	read := a.retry(func() bool {
		var err error
		text, err = a.client.SettingsFile(a.ctx, a.repo, commit)
		missing = errors.Is(err, gh.ErrMissing)
		return err == nil || missing
	})
	if !read {
		return false, a.stopped(a.fail(fmt.Sprintf("can't read %s from %s at %s. Check your network and gh auth status, then assemble again.",
			gh.SettingsPath, a.repo, commit[:min(7, len(commit))])))
	}
	if missing {
		return false, nil
	}
	if _, problems := settings.Parse(text); len(problems) > 0 {
		return false, nil
	}
	return sameJSON(text, a.text), nil
}

// sameJSON says whether two JSON texts are the same value, the order of keys aside (jq -S).
func sameJSON(x, y string) bool {
	var vx, vy any
	if json.Unmarshal([]byte(x), &vx) != nil || json.Unmarshal([]byte(y), &vy) != nil {
		return false
	}
	bx, err1 := json.Marshal(vx)
	by, err2 := json.Marshal(vy)
	return err1 == nil && err2 == nil && bytes.Equal(bx, by)
}

// carMerged is car_merged: the car is in the default branch already. base contains its head, or GitHub says it's
// merged (a squash or a rebase merge).
func (a *assembly) carMerged(c *jsontext.Object) bool {
	if _, ok, err := checkout.Ask(a.ctx, a.wt, "merge-base", "--is-ancestor", text(c, "head"), a.base); err == nil && ok {
		return true
	}
	state, err := a.client.PullState(a.ctx, a.repo, int(whole(c.Get("number"))))
	if err != nil {
		return false
	}
	o := jsontext.ParseObject([]byte(state))
	return o != nil && o.Get("state") == "MERGED"
}

// without returns cars without the one of PR pr.
func without(cars []*jsontext.Object, pr string) []*jsontext.Object {
	return slices.DeleteFunc(slices.Clone(cars), func(c *jsontext.Object) bool { return text(c, "pr") == pr })
}

// joinTexts joins the texts of a list with ", ".
func joinTexts(list []any) string {
	var texts []string
	for _, v := range list {
		texts = append(texts, jsontext.Text(v))
	}
	return strings.Join(texts, ", ")
}

// prs joins the PRs of cars with ", ".
func prs(cars []*jsontext.Object) string {
	var texts []string
	for _, c := range cars {
		texts = append(texts, text(c, "pr"))
	}
	return strings.Join(texts, ", ")
}

func itoa(n int) string { return strconv.Itoa(n) }

// withRule is a car with the files merged by rule, last.
func withRule(c *jsontext.Object, byRule []any) *jsontext.Object {
	o := &jsontext.Object{}
	for _, key := range c.Keys() {
		if key != "merged_by_rule" {
			o.Set(key, c.Get(key))
		}
	}
	o.Set("merged_by_rule", byRule)
	return o
}

// carNote is {pr, item, reason}, for bumped and left_out.
func carNote(c *jsontext.Object, reason string) *jsontext.Object {
	var o jsontext.Object
	o.Set("pr", c.Get("pr"))
	o.Set("item", c.Get("item"))
	o.Set("reason", reason)
	return &o
}

// conflictsWith is which cars already merged a car conflicts with, from the paths that conflicted. git may give a
// renamed file's new name, whichever of the two renamed it.
func conflictsWith(paths []string, c *jsontext.Object, merged []*jsontext.Object) string {
	ps := slices.Clone(paths)
	for _, f := range fileList(c) {
		if previous := text(f, "previous"); previous != "" && slices.Contains(paths, text(f, "path")) {
			ps = append(ps, previous)
		}
	}
	var with []string
	for _, m := range merged {
		if slices.ContainsFunc(fileList(m), func(f *jsontext.Object) bool {
			previous := text(f, "previous")
			return slices.Contains(ps, text(f, "path")) || previous != "" && slices.Contains(ps, previous)
		}) {
			with = append(with, text(m, "pr"))
		}
	}
	return strings.Join(with, ", ")
}

// fileList is a car's files.
func fileList(c *jsontext.Object) []*jsontext.Object {
	list, _ := c.Get("files").([]any)
	var found []*jsontext.Object
	for _, v := range list {
		if f, ok := v.(*jsontext.Object); ok {
			found = append(found, f)
		}
	}
	return found
}

// numbers are the PR numbers of cars.
func numbers(cars []*jsontext.Object) []int {
	var all []int
	for _, c := range cars {
		all = append(all, int(whole(c.Get("number"))))
	}
	return all
}

// build merges cars until there are per, then runs the tests.
//   - A car that conflicts with the default branch is bumped. One that conflicts only with a car already in this
//     train is left out: merging the default branch in couldn't help yet.
//   - When the tests fail, the last car merged is bumped, and the rest must pass on their own (a lower limit) before
//     the train is filled again. Adding a new car straight away would blame it for an older car's fault. But first
//     base must pass without any car (baseOK).
//   - When the default branch moved during the tests, its new commits are merged in (build is false for that round),
//     or the train is built again on them, and the tests run again.
func (a *assembly) build(ready []any) error {
	limit, passed, gone := a.per, "", ""
	build, baseOK, moves, failed := true, false, 0, false
	for {
		if build {
			if a.te.gitIn(a.ctx, a.wt, a.log, "switch", "-q", "--discard-changes", "-C", a.branch, a.base) != nil {
				return a.stopped(a.fail(fmt.Sprintf("couldn't start %s from %s at %s in %s.", a.branch, a.def, short(a.base), a.wt)))
			}
			a.start, a.caughtUp, a.merged, a.leftOut = a.base, false, nil, nil
			for _, c := range slices.Clone(a.cars) {
				if len(a.merged) >= limit {
					break
				}
				head := text(c, "head")
				m := a.mergeCar(a.ctx, a.wt, head, a.message(c), a.rules)
				if err := a.stopped(nil); err != nil {
					return err
				}
				if m.ok {
					if len(m.byRule) > 0 {
						a.logf("merged by rule in %s: %s\n", text(c, "pr"), byRuleText(m.byRule))
					}
					a.merged = append(a.merged, withRule(c, m.byRule))
					continue
				}
				if len(a.merged) > 0 {
					with := conflictsWith(m.conflict, c, a.merged)
					if with == "" {
						with = "the cars before it"
					}
					reason := "conflicts with " + with
					if p := m.paths(); p != "" {
						reason += " in " + p
					}
					reason += "; it waits for a later train"
					alone, err := a.conflictsAlone(a.ctx, head)
					if err != nil {
						return a.stopped(err)
					}
					if alone.ok {
						a.logf("left out %s: %s\n", text(c, "pr"), reason)
						a.leftOut = append(a.leftOut, carNote(c, reason))
						continue
					}
					m = alone
				}
				reason := text(c, "pr") + " conflicts with the default branch"
				if p := m.paths(); p != "" {
					reason += " in " + p
				}
				reason += ". Bring the branch up to date with the default branch (merge it in; never rebase or force-push), resolve the conflict, run the diff audit again at the new head, and mark it In review again."
				paths := []any{}
				for _, p := range m.conflict {
					paths = append(paths, p)
				}
				var try jsontext.Object
				try.Set("real", true)
				try.Set("paths", paths)
				if err := a.bump(c, reason, "conflict", a.conflictJSON(a.wt, a.base, head, &try)); err != nil {
					return err
				}
				a.bumped = append(a.bumped, carNote(c, reason))
				a.cars = without(a.cars, text(c, "pr"))
			}
			if len(a.merged) == 0 {
				reason := "every car was bumped"
				if gone != "" {
					reason = "no car is left; merged into " + a.def + " by hand meanwhile: " + gone
				}
				return a.noTrain(reason, "no-cars")
			}
		}
		build = true
		set := prs(a.merged)
		tlog := a.d + "/tests.log"
		ok := true
		var result testResult
		if set != passed { // the same cars again need no second run
			a.logf("--- tests with %s on %s\n", set, short(a.base))
			a.say("train "+a.id+": testing "+set, numbers(a.merged))
			var riders []riding
			if !failed { // after tests that failed the car may be at fault, so then its own checks don't count
				for _, c := range a.merged {
					riders = append(riders, riding{PR: text(c, "pr"), Head: text(c, "head")})
				}
			}
			commands, same := testsToRun(a.ctx, a.env, a.wt, a.base, riders, a.s)
			a.reused = same
			if same != nil && same.Get("tests") == true {
				a.tell("hopper: skipping the tests; %s.\n", reusedText(same))
			}
			var err error
			if result, err = a.runTests(tlog, commands, set); err != nil {
				return err
			}
			ok = result.ok
			a.say("train "+a.id+": assembling", nil)
			a.appendLog(tlog)
		}
		if ok {
			passed = set
			if a.reused == nil || a.reused.Get("tests") != true {
				baseOK = true
			}
			_ = os.Remove(a.dir + "/broken-base")
			// Room left, and cars not tried yet? Fill the train.
			if limit < a.per && len(a.cars) > len(a.merged)+len(a.leftOut) {
				limit = a.per
				continue
			}
			// Full. Did the default branch move while the tests ran?
			if !a.retry(func() bool { return a.te.origin(a.ctx, a.wt, a.log, "fetch", "-q", "origin", a.def) == nil }) {
				return a.stopped(a.fail("couldn't fetch " + a.repo + "'s " + a.def + " after the tests; check your network and access, then assemble again."))
			}
			old := a.base
			var err error
			if a.base, err = a.originHead(); err != nil {
				return err
			}
			if a.base == old {
				break
			}
			passed, baseOK = "", false // whatever passed, passed on the old base
			moves++
			if moves > 2 {
				return a.noTrain(a.def+" kept moving while the train was tested; run hopper train assemble "+a.repo+" again", "base-moved")
			}
			a.tell("hopper: %s moved to %s while the train was tested; testing again with it.\n", a.def, short(a.base))
			if same, err := a.sameSettingsAt(a.base); err != nil {
				return err
			} else if !same {
				return a.noTrain(a.changed(), "settings-changed")
			}
			// Cars that someone merged by hand have arrived already.
			prGone := ""
			for _, c := range slices.Clone(a.cars) {
				if !a.carMerged(c) {
					continue
				}
				prGone = text(c, "pr")
				if gone != "" {
					gone += ", "
				}
				gone += prGone
				a.tell("hopper: %s is merged into %s already; the train goes without it.\n", prGone, a.def)
				a.cars = without(a.cars, prGone)
			}
			if prGone != "" {
				continue
			}
			// Merge the new commits in. When that conflicts, or the branch was force-pushed, build again on them,
			// which finds the car that conflicts. What the tests changed must not get in the way. No merge rules
			// here: the new build uses them car by car, and so the train's review hears of it.
			if _, ok, err := checkout.Ask(a.ctx, a.wt, "merge-base", "--is-ancestor", old, a.base); err == nil && ok &&
				a.te.gitIn(a.ctx, a.wt, a.log, "reset", "-q", "--hard") == nil &&
				a.mergeCar(a.ctx, a.wt, a.base, a.catchUpMessage(), nil).ok {
				build, a.caughtUp = false, true
			}
			if err := a.stopped(nil); err != nil {
				return err
			}
			continue
		}
		failed = true
		tail := lastLines(tlog, 40)
		kept, err := a.keepLog(tlog) // before anything removes tlog or tests again into it
		if err != nil {
			return err
		}
		if !baseOK {
			if err := a.withoutCars(tlog, ready); err != nil {
				return err
			}
			baseOK = true
			_ = os.Remove(a.dir + "/broken-base")
		}
		last := a.merged[len(a.merged)-1]
		c := &jsontext.Object{}
		for _, key := range last.Keys() {
			if key != "merged_by_rule" {
				c.Set(key, last.Get(key))
			}
		}
		before := "the default branch"
		if len(a.merged) > 1 {
			before = prs(a.merged[:len(a.merged)-1])
		}
		why := "The train's tests failed with " + text(c, "pr") + " added to " + before + ". Bring the branch up to date with the default branch (merge it in), fix it, audit again, and mark it In review again."
		lines := "The tests' last lines:\n```\n" + tail + "\n```"
		// The comment names the tests that failed and the kept log; the event's text stays as it was.
		if err := a.bumpFrom(a.id, c, why+failedList(result.failed)+lines+keptLine(kept), why+" "+lines, "train-tests", nil); err != nil {
			return err
		}
		a.bumped = append(a.bumped, carNote(c, "The train's tests failed with it."))
		a.cars = without(a.cars, text(c, "pr"))
		limit = len(a.merged) - 1
		if limit <= 0 {
			limit = a.per
		}
	}
	return nil
}

// withoutCars runs the tests on base alone, when nothing has passed on it yet: is it the cars, or the default
// branch itself? When it is the default branch, no car is bumped, and there is no train.
func (a *assembly) withoutCars(tlog string, ready []any) error {
	a.logf("--- tests with no car on %s\n", short(a.base))
	if a.te.gitIn(a.ctx, a.wt, a.log, "switch", "-q", "--discard-changes", "--detach", a.base) != nil {
		return a.stopped(a.fail(fmt.Sprintf("couldn't check out %s at %s in %s; see %s.", a.def, short(a.base), a.wt, a.logPath)))
	}
	a.say("train "+a.id+": testing "+a.def+" without cars", nil)
	commands := []any{}
	if setup, ok := a.s.Get("setup").([]any); ok {
		commands = append(commands, setup...)
	}
	if tests, ok := a.s.Get("tests").([]any); ok {
		commands = append(commands, tests...)
	}
	result, err := a.runTests(tlog, commands, "no car")
	if err != nil {
		return err
	}
	a.say("train "+a.id+": assembling", nil)
	a.appendLog(tlog)
	if result.ok {
		return nil
	}
	var o jsontext.Object
	o.Set("sha", a.base)
	o.Set("ready", ready)
	if files.Publish(a.dir+"/broken-base", jsontext.Compact(&o)+"\n") != nil {
		return a.fail("can't write " + a.dir + "/broken-base.")
	}
	if _, err := a.keepLog(tlog); err != nil { // before noTrain removes it
		return err
	}
	fmt.Fprintf(a.env.Stderr, "hopper: the tests' last lines on %s without any car:\n", a.def)
	for _, line := range strings.Split(lastLines(tlog, 20), "\n") {
		fmt.Fprintf(a.env.Stderr, "  %s\n", line)
	}
	a.tellFailed(result.failed)
	return a.noTrain(fmt.Sprintf("the tests fail on %s at %s without any car, so no car was bumped for it; fix %s, or run hopper train assemble %s again if that was a fluke",
		a.def, short(a.base), a.def, a.repo), "base-broken")
}

// appendLog adds the tests' log to the train's.
func (a *assembly) appendLog(tlog string) {
	if text, err := os.ReadFile(tlog); err == nil {
		_, _ = a.log.Write(text)
	}
}

// lastLines is $(tail -n N FILE): its last n lines, without the line end after the last.
func lastLines(file string, n int) string {
	text, err := os.ReadFile(file)
	if err != nil {
		return ""
	}
	lines := strings.Split(strings.TrimSuffix(string(text), "\n"), "\n")
	if len(text) == 0 {
		return ""
	}
	return strings.TrimRight(strings.Join(lines[max(0, len(lines)-n):], "\n"), "\n")
}

// message is car_message: the message of a car's merge commit. The mark is random, so that no other machine can
// build the same commits from the same cars: a release branch on origin with our head is always ours.
func (a *assembly) message(c *jsontext.Object) string {
	return "Train " + a.id + ": " + text(c, "pr") + " " + text(c, "title") + "\n\nAssembly: " + a.mark
}

func (a *assembly) catchUpMessage() string {
	return "Train " + a.id + ": " + a.def + " at " + short(a.base)
}

// reusedText is JQ_REUSED: why a train doesn't test again.
func reusedText(reused *jsontext.Object) string {
	return "reused the car's checks: same tree as " + text(reused, "pr") + " at " + short(text(reused, "head"))
}

// open pushes the release branch and opens its PR, writes the plan and the train's state, and prints what it did.
func (a *assembly) open(back *jsontext.Object, parked []any) error {
	for _, c := range a.merged {
		if list := byRuleOf(c); len(list) > 0 {
			fmt.Fprintf(a.env.Stderr, "merged by rule: %s in %s\n", interp(c.Get("pr")), byRuleText(list))
		}
	}
	for _, c := range a.leftOut {
		fmt.Fprintf(a.env.Stderr, "left out: %s %s\n", interp(c.Get("pr")), interp(c.Get("reason")))
	}
	for _, v := range a.flaky {
		f := v.(*jsontext.Object)
		for _, test := range asList(f.Get("tests")) {
			fmt.Fprintf(a.env.Stderr, "flaky test: %s (failed once with %s, then passed)\n", interp(test), interp(f.Get("with")))
		}
	}
	head, ok, err := checkout.Ask(a.ctx, a.wt, "rev-parse", "HEAD")
	if err != nil || !ok {
		return a.stopped(a.fail("couldn't read " + a.branch + " in " + a.wt + "."))
	}
	a.rhead = head
	// The empty lease makes the push create the branch or fail: without it, git would move another train's branch
	// that points at a commit ours contains.
	for tries := 0; ; tries++ {
		if a.te.origin(a.ctx, a.wt, a.log, "push", "-q", "-u", "--force-with-lease=refs/heads/"+a.branch+":", "origin", a.branch) == nil {
			break
		}
		if err := a.stopped(nil); err != nil {
			return err
		}
		theirs, err := a.te.originAnswer(a.ctx, a.wt, a.log, "ls-remote", "origin", "refs/heads/"+a.branch)
		if err != nil {
			theirs = ""
		}
		if fields := strings.Fields(theirs); len(fields) > 0 {
			theirs = fields[0]
		} else {
			theirs = ""
		}
		if theirs == "" {
			return a.stopped(a.fail("couldn't push " + a.branch + " to " + a.repo + "; see " + a.logPath + "."))
		}
		if theirs == a.rhead {
			break // it got there, only the answer was lost
		}
		if tries >= 5 {
			return a.fail(fmt.Sprintf("couldn't push a release branch to %s: other trains took %d numbers in a row. Is another machine running its trains? Stop one of them, then run hopper train assemble %s again.",
				a.repo, tries+1, a.repo))
		}
		if err := a.renumber(); err != nil {
			return err
		}
	}
	// Another train may have had this number and be gone again, branch and all, since it was picked. Its PR still
	// shows, and ours isn't open yet.
	used, err := a.client.ReleaseBranches(a.ctx, a.repo, a.since, a.log)
	if err != nil {
		return a.stopped(a.fail("pushed " + a.branch + ", but GitHub didn't say whether another train had used the number " + a.id +
			", so no PR was opened. Check your network and access, then run hopper train assemble " + a.repo + " again; you can delete the branch."))
	}
	if slices.Contains(used, a.branch) {
		return a.fail("another train already used the number " + a.id + ", so no PR was opened. Run hopper train assemble " + a.repo +
			" again; you can delete the new branch " + a.branch + ".")
	}
	manifest := a.manifest()
	url, err := a.client.CreatePull(a.ctx, a.repo, a.def, a.branch, "Train "+a.id, manifest)
	if err != nil {
		return a.stopped(a.fail("pushed " + a.branch + ", but couldn't open its PR; open it by hand or run hopper train abandon " + a.repo + " " + a.id + "."))
	}
	number := url[strings.LastIndex(url, "/")+1:]
	if !digitsOnly.MatchString(number) {
		return a.fail("couldn't read the release PR's number from: " + url)
	}
	pr := json.Number(strings.TrimLeft(number, "0"))
	if pr == "" {
		pr = "0"
	}
	var reviewID, plan any
	if a.reviewed {
		reviewID = trainReviewID(a.repo, a.id)
		owner, name, _ := strings.Cut(a.repo, "/")
		file := a.plans() + "/train-" + slugPart(owner) + "-" + slugPart(name) + "-" + a.id + ".md"
		plan = file
		folder := file[:strings.LastIndex(file, "/")]
		if os.MkdirAll(folder, 0o777) != nil {
			return a.fail("can't create " + folder)
		}
		if files.Publish(file, a.plan(a.reused)) != nil {
			return a.fail("couldn't write the train's plan " + file + ".")
		}
	}
	now := stamp(a.env)
	var release jsontext.Object
	release.Set("branch", a.branch)
	release.Set("pr", pr)
	release.Set("url", url)
	release.Set("head", a.rhead)
	cars := []any{}
	for _, c := range a.merged {
		var o jsontext.Object
		for _, key := range []string{"pr", "number", "url", "title", "head", "head_branch", "kind", "item", "files", "merged_by_rule"} {
			o.Set(key, c.Get(key))
		}
		cars = append(cars, &o)
	}
	bumped, left := []any{}, []any{}
	for _, c := range a.bumped {
		var o jsontext.Object
		o.Set("pr", c.Get("pr"))
		o.Set("item", c.Get("item"))
		o.Set("reason", c.Get("reason"))
		bumped = append(bumped, &o)
	}
	for _, c := range a.leftOut {
		var o jsontext.Object
		o.Set("pr", c.Get("pr"))
		o.Set("reason", c.Get("reason"))
		left = append(left, &o)
	}
	flaky := append([]any{}, a.flaky...)
	var reused any
	if a.reused != nil {
		reused = a.reused
	}
	var st jsontext.Object
	for _, kv := range []struct {
		key   string
		value any
	}{
		{"id", a.id}, {"repo", a.repo}, {"status", "open"}, {"phase", "assembled"}, {"created", now}, {"updated", now},
		{"default_branch", a.def}, {"base", a.base}, {"release", &release}, {"worktree", a.wt}, {"review_id", reviewID},
		{"plan", plan}, {"cars", cars}, {"bumped", bumped}, {"left_out", left}, {"settings", a.s},
	} {
		st.Set(kv.key, kv.value)
	}
	if len(flaky) > 0 {
		st.Set("flaky_tests", flaky)
	}
	if reused != nil {
		st.Set("checks_reused", reused)
	}
	if files.Publish(a.d+"/state.json", jsontext.Indent(&st)+"\n") != nil {
		return a.fail("couldn't write " + a.d + "/state.json.")
	}
	events.Append(a.ctx, a.env, events.Event{Kind: "assembled", Repo: a.repo, Ref: a.repo + "#" + string(pr), Text: "train " + a.id + ": " + prs(a.merged),
		Train: a.id, Notify: &a.notify})
	if a.reused != nil && a.reused.Get("tests") == true {
		quiet := false
		events.Append(a.ctx, a.env, events.Event{Kind: "reused", Repo: a.repo, Ref: a.repo + "#" + string(pr),
			Text: "train " + a.id + " skipped its tests; " + reusedText(a.reused), Train: a.id, Notify: &quiet})
	}
	carPRs, bumpedOut, ruled := []any{}, []any{}, []any{}
	for _, c := range a.merged {
		carPRs = append(carPRs, c.Get("pr"))
		if list := byRuleOf(c); len(list) > 0 {
			var o jsontext.Object
			o.Set("pr", c.Get("pr"))
			o.Set("files", list)
			ruled = append(ruled, &o)
		}
	}
	for _, c := range a.bumped {
		var o jsontext.Object
		o.Set("pr", c.Get("pr"))
		o.Set("reason", c.Get("reason"))
		bumpedOut = append(bumpedOut, &o)
	}
	var out jsontext.Object
	for _, kv := range []struct {
		key   string
		value any
	}{
		{"train", a.id}, {"release_pr", pr}, {"url", url}, {"worktree", a.wt}, {"base", a.base}, {"review_id", reviewID},
		{"plan", plan}, {"cars", carPRs}, {"bumped", bumpedOut}, {"merged_by_rule", ruled}, {"left_out", left},
		{"ci_failed", back.Get("ci_failed")}, {"conflicts", back.Get("conflicts")}, {"parked", parked}, {"flaky_tests", flaky},
		{"checks_reused", reused},
	} {
		out.Set(kv.key, kv.value)
	}
	if _, err := fmt.Fprintln(a.env.Stdout, jsontext.Indent(&out)); err != nil {
		return a.fail(fmt.Sprintf("can't print what the train is: %v.", err))
	}
	return nil
}

var digitsOnly = regexp.MustCompile(`^[0-9]+$`)
