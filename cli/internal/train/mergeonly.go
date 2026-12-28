package train

import (
	"io"
	"regexp"
	"slices"
	"strings"

	"github.com/holtonma/hopper/cli/internal/events"
	"github.com/holtonma/hopper/cli/internal/files"
	"github.com/holtonma/hopper/cli/internal/jsontext"
	"github.com/holtonma/hopper/cli/internal/settings"
)

// A merge-only train (deploy.none): after the merge, the required checks on the default branch decide. From
// cmd_depart.sh's "merge-only trains" part.

// refreshCI is refresh_ci: after checks that never ran, the fix may be in ci.required itself: from then on the
// train uses the committed ci settings, when they can be read and are valid.
func (d *departure) refreshCI(branch string) error {
	text, err := d.quietly().SettingsFile(d.ctx, d.repo, branch)
	if err != nil {
		return d.alive()
	}
	if _, problems := settings.Parse(text); len(problems) > 0 {
		return nil
	}
	committed := jsontext.ParseObject([]byte(text))
	if committed == nil {
		return nil
	}
	ci := committed.Get("ci")
	return d.edit(func(st *jsontext.Object) { st.Set("ci_now", ci) })
}

var (
	squashedPR = regexp.MustCompile(`\(#([0-9]+)\)$`)
	mergedPR   = regexp.MustCompile(`^Merge pull request #([0-9]+) `)
	revertsOf  = regexp.MustCompile(`This reverts commit ([0-9a-f]{7,40})`)
)

// lines is a git answer as lines, none when it is empty.
func gitLines(text string) []string {
	if text == "" {
		return nil
	}
	return strings.Split(text, "\n")
}

// commitPR is commit_pr: the PR that brought commit into the branch at end, by the commit messages, or "".
func (d *departure) commitPR(dir, commit, end string) string {
	subject, _ := d.git(dir, "log", "-1", "--format=%s", commit)
	if m := squashedPR.FindStringSubmatch(lastLine(subject)); m != nil {
		return m[1]
	}
	merges, err := d.git(dir, "log", "--reverse", "--merges", "--ancestry-path", "--format=%H", commit+".."+end)
	if err != nil {
		return ""
	}
	for _, m := range gitLines(merges) {
		if d.isAncestor(dir, commit, m+"^1") {
			continue
		}
		subject, _ := d.git(dir, "log", "-1", "--format=%s", m)
		if found := mergedPR.FindStringSubmatch(firstLine(subject)); found != nil {
			return found[1]
		}
	}
	return ""
}

func lastLine(text string) string { return text[strings.LastIndex(text, "\n")+1:] }

func firstLine(text string) string { line, _, _ := strings.Cut(text, "\n"); return line }

// undoneBy is undone_by: the commit in base..end that took commit (which PR brought in) out again, or "". By what
// git and GitHub write: "This reverts commit <hash>" of commit or of a merge that brought it in, or "Reverts
// owner/repo#PR". A revert that was itself taken out doesn't count.
func (d *departure) undoneBy(dir, base, end, commit, repo, pr string) string {
	found, err := d.git(dir, "log", "--format=%H", "-E", "-i", "--grep=This reverts commit [0-9a-f]{7,40}", "--grep=Reverts [^ ]+#[0-9]+", base+".."+end)
	if err != nil {
		return ""
	}
	var reverts *regexp.Regexp
	if pr != "" {
		reverts = regexp.MustCompile(`(?im)(^|[[:space:]])Reverts ` + regexp.QuoteMeta(repo) + `#` + regexp.QuoteMeta(pr) + `([^0-9]|$)`)
	}
	for _, r := range gitLines(found) {
		if r == "" || r == commit {
			continue
		}
		body, _ := d.git(dir, "log", "-1", "--format=%B", r)
		hit := false
		for _, m := range revertsOf.FindAllStringSubmatch(body, -1) {
			t, err := d.git(dir, "rev-parse", "-q", "--verify", m[1]+"^{commit}")
			if err != nil {
				continue
			}
			if t == commit {
				hit = true
			} else if _, err := d.git(dir, "rev-parse", "-q", "--verify", t+"^2"); err == nil &&
				d.isAncestor(dir, commit, t) && !d.isAncestor(dir, commit, t+"^1") {
				hit = true
			}
		}
		if reverts != nil && reverts.MatchString(body) {
			hit = true
		}
		if !hit || d.undoneBy(dir, r, end, r, repo, d.commitPR(dir, r, end)) != "" {
			continue
		}
		return r
	}
	return ""
}

// revertedBy is reverted_by: did someone take the train out of the default branch again? A newer head that
// reverts the train contains its merge too. revertedBy is that commit, or "". A branch that was moved to before the
// train (a force-push) no longer holds it either: then it is the branch's head. False when origin can't be fetched,
// or it and GitHub's API don't agree yet, so that this is never taken for "no".
func (d *departure) revertedByOf(st *jsontext.Object) (bool, error) {
	d.revertedBy = ""
	wt, branch, m := raw(st.Get("worktree")), raw(st.Get("default_branch")), raw(st.Get("merge"))
	if ok, err := d.fetchRetried(wt); err != nil || !ok {
		return false, err
	}
	if !d.isAncestor(wt, m, "refs/remotes/origin/"+branch) {
		head, err := d.git(wt, "rev-parse", "-q", "--verify", "refs/remotes/origin/"+branch)
		if err != nil {
			return false, nil
		}
		if github, _ := d.client.BranchHeadSaying(d.ctx, d.repo, branch, d.dlog()); github != head {
			return false, d.alive()
		}
		d.revertedBy = head
		return true, nil
	}
	d.revertedBy = d.undoneBy(wt, m, "refs/remotes/origin/"+branch, m, d.repo, raw(jsontext.Child(st, "release").Get("pr")))
	return true, nil
}

// onDefault is on_default: is sha on the train's default branch, as it was last fetched?
func (d *departure) onDefault(st *jsontext.Object, sha string) bool {
	return d.isAncestor(raw(st.Get("worktree")), sha, "refs/remotes/origin/"+raw(st.Get("default_branch")))
}

// revertHolds is revert_holds: does a revert that was merged once, in commit by pr, still hold? It can have been
// reverted itself, or force-pushed away.
func (d *departure) revertHolds(st *jsontext.Object, commit, pr string) (bool, error) {
	wt := raw(st.Get("worktree"))
	if ok, err := d.fetchRetried(wt); err != nil {
		return false, err
	} else if !ok {
		return false, d.fail("couldn't fetch " + d.repo + " to see whether the revert of train " + raw(st.Get("id")) +
			" is still there; check your network and try again.")
	}
	return d.onDefault(st, commit) && d.undoneBy(wt, commit, "refs/remotes/origin/"+raw(st.Get("default_branch")), commit, d.repo, pr) == "", nil
}

// pullField is gh_pull_state | jq -r .KEY // empty, gh's words going to stderr.
func (d *departure) pullField(pr string, stderr io.Writer, field func(*jsontext.Object) any) (string, bool) {
	n, ok := prNumber(pr)
	if !ok {
		return "", false
	}
	answer, err := d.client.PullStateSaying(d.ctx, d.repo, n, stderr)
	if err != nil {
		return "", false
	}
	o := jsontext.ParseObject([]byte(answer))
	if o == nil {
		return "", true
	}
	v := field(o)
	if !jsontext.Given(v) {
		return "", true
	}
	return jsontext.Text(v), true
}

// prNumber reads a PR number.
func prNumber(text string) (int, bool) {
	n, err := parseWhole(text)
	return int(n), err == nil && n > 0
}

// pullState is the PR's state, "" when unknown.
func (d *departure) pullState(pr string, stderr io.Writer) string {
	s, _ := d.pullField(pr, stderr, func(o *jsontext.Object) any { return o.Get("state") })
	return s
}

// dropRevertPR is drop_revert_pr: someone else's commit took the train out, so hopper's own revert PR isn't
// wanted, unless it is what merged.
func (d *departure) dropRevertPR(pr string) error {
	if d.pullState(pr, d.dlog()) == "MERGED" {
		return nil
	}
	n, _ := prNumber(pr)
	if d.client.ClosePull(d.ctx, d.repo, n, "Train "+d.id+" was already reverted in "+short(d.revertedBy)+".", d.dlog()) != nil {
		d.note("couldn't close the revert PR #" + pr + "; close it by hand.")
	}
	if err := d.alive(); err != nil {
		return err
	}
	return d.edit(func(st *jsontext.Object) {
		st.Delete("revert_pr")
		st.Delete("revert_head")
	})
}

// note is a line on stderr, as printf 'hopper: ...\n' >&2 wrote it.
func (d *departure) note(text string) { d.env.Note(text) }

// revertedCars is reverted_cars: the cars that were taken out of the default branch on their own, as
// [{number, by}].
func (d *departure) revertedCars(st *jsontext.Object) []any {
	wt, m := raw(st.Get("worktree")), raw(st.Get("merge"))
	out := []any{}
	cars, _ := st.Get("cars").([]any)
	for _, c := range cars {
		car, ok := c.(*jsontext.Object)
		if !ok {
			continue
		}
		by := d.undoneBy(wt, m, "refs/remotes/origin/"+raw(st.Get("default_branch")), raw(car.Get("head")), d.repo, raw(car.Get("number")))
		if by != "" {
			var o jsontext.Object
			o.Set("number", car.Get("number"))
			o.Set("by", by)
			out = append(out, &o)
		}
	}
	return out
}

// checksVerdict is wait_checks' verdict on a commit's checks: v is red, wait, never or green; why says which, and
// fix (run or push) what to do about it.
type checksVerdict struct{ v, fix, why string }

// checkWords is how a check is named in why: its name, then how it did.
func checkWords(c branchCheck) string {
	how := c.result
	if c.state == "running" {
		how = c.status
	}
	words := c.name + " " + strings.ReplaceAll(strings.ToLower(how), "_", " ")
	if c.state == "notrun" && c.result == "FAILURE" {
		words += " without starting"
	}
	return words
}

// verdictOf is the jq program of wait_checks.
func verdictOf(read []branchCheck, ci *jsontext.Object) checksVerdict {
	unproven := func(c branchCheck) bool {
		return c.state == "red" || (c.state == "notrun" && c.result != "SKIPPED" && c.result != "NEUTRAL")
	}
	optional, _ := or(ci.Get("optional_when_skipped"), []any{}).([]any)
	anyUnproven := slices.ContainsFunc(read, unproven)
	all := make([]branchCheck, len(read))
	for i, c := range read {
		switch {
		case c.result != "SKIPPED" || !slices.Contains(optional, any(c.name)) || anyUnproven:
		case slices.ContainsFunc(read, func(x branchCheck) bool { return x.state == "running" && x.run == c.run }):
			c.state, c.status = "running", "PENDING"
		default:
			c.state = "green"
		}
		all[i] = c
	}
	type entry struct {
		check   branchCheck
		missing bool
	}
	var picked []entry
	required, _ := ci.Get("required").([]any)
	for _, n := range required {
		name := raw(n)
		found := false
		for _, c := range all {
			if c.name == name {
				picked, found = append(picked, entry{check: c}), true
			}
		}
		if !found {
			picked = append(picked, entry{check: branchCheck{name: name, state: "missing"}, missing: true})
		}
	}
	why := func(state string) (string, bool) {
		var words []string
		for _, e := range picked {
			if e.check.state != state {
				continue
			}
			if e.missing {
				words = append(words, e.check.name+" has not run")
			} else {
				words = append(words, checkWords(e.check))
			}
		}
		slices.Sort(words)
		return strings.Join(slices.Compact(words), ", "), len(words) > 0
	}
	if w, ok := why("red"); ok {
		return checksVerdict{v: "red", why: w}
	}
	if w, ok := why("running"); ok {
		return checksVerdict{v: "wait", fix: "run", why: w}
	}
	if w, ok := why("notrun"); ok {
		return checksVerdict{v: "never", fix: "run", why: w}
	}
	if w, ok := why("missing"); ok {
		return checksVerdict{v: "wait", fix: "push", why: w}
	}
	return checksVerdict{v: "green"}
}

// waitChecks is wait_checks: how the required checks of a commit did, waiting for them. checks is green, red (one
// ran and failed) or never (one didn't run to an end, so nothing is proven). whyFailed says which, and checksFix what
// to do about never. A check that may be skipped is green then, unless another one failed or was cancelled. It waits
// for an unfinished one of its workflow run.
func (d *departure) waitChecks(sha string, ci *jsontext.Object, minutes int64) error {
	var last *checksVerdict
	w := d.startWait()
	for {
		var v *checksVerdict
		if read, ok := d.commitChecks(sha); ok {
			found := verdictOf(read, ci)
			v, last = &found, &found
			if found.v != "wait" {
				d.checks = found.v
				break
			}
		}
		if err := d.alive(); err != nil {
			return err
		}
		if w.waited >= minutes*60 {
			d.checks = "never"
			break
		}
		if err := w.tick(v == nil); err != nil {
			return err
		}
	}
	if last == nil {
		last = &checksVerdict{v: "wait", fix: "run", why: "GitHub did not say how they did"}
	}
	d.whyFailed = last.why
	d.checksFix = "fix the runner or limit and re-run it"
	if last.fix == "push" {
		d.checksFix = "push a commit that runs it, or correct ci.required"
	}
	return nil
}

// carsOut is JQ_CARS_OUT: record r as the cars that are out of the default branch. With another list the items are
// gone through again, also those already marked: a car that is out now goes back to its lane, and one that is in
// again ships.
func carsOut(st *jsontext.Object, r []any) {
	if !equal(or(st.Get("reverted_cars"), []any{}), r) {
		st.Set("items_shipped", false)
	}
	st.Set("reverted_cars", r)
	out := func(n any) bool {
		return slices.ContainsFunc(r, func(c any) bool { o, ok := c.(*jsontext.Object); return ok && equal(o.Get("number"), n) })
	}
	returned, _ := or(st.Get("returned"), []any{}).([]any)
	st.Set("returned", keep(returned, out))
	unreturned, _ := or(st.Get("unreturned"), []any{}).([]any)
	st.Set("unreturned", keep(unreturned, func(v any) bool {
		o, ok := v.(*jsontext.Object)
		return ok && out(o.Get("number"))
	}))
}

// keep is [.[] | select(f)].
func keep(list []any, f func(any) bool) []any {
	out := []any{}
	for _, v := range list {
		if f(v) {
			out = append(out, v)
		}
	}
	return out
}

// departChecks is depart_checks: after the merge of a merge-only train, the required checks on the default branch
// decide. It returns when they are green; else the train is reverted, or stays open when nothing is proven.
func (d *departure) departChecks() error {
	st, err := d.state()
	if err != nil {
		return err
	}
	m, branch, wt := raw(st.Get("merge")), raw(st.Get("default_branch")), raw(st.Get("worktree"))
	ci := trainCI(st)
	tmo := minutesOf(ci.Get("timeout_minutes"), 60)
	if err := d.statePhase("checks"); err != nil {
		return err
	}
	target, limit, red := m, tmo, ""
	// On another try the fix may be a newer commit, so the merge gets only a look at first.
	if text(st, "unchecked") != "" {
		limit = 0
	}
	first := limit
	for {
		// A skip on a newer commit says nothing about the train: its path filter looked at another push.
		look := ci
		if target != m {
			look = &jsontext.Object{}
			for _, key := range ci.Keys() {
				if key != "optional_when_skipped" {
					look.Set(key, ci.Get(key))
				}
			}
		}
		if err := d.waitChecks(target, look, limit); err != nil {
			return err
		}
		if ok, err := d.revertedByOf(st); err != nil {
			return err
		} else if !ok {
			return d.fail("couldn't fetch " + d.repo + " to see whether train " + d.id + " is still on " + branch + ". It stays open; run hopper train depart " + d.repo + " again.")
		}
		if d.revertedBy != "" {
			if target == m && d.checks == "red" {
				red = d.whyFailed
			}
			why, code := "it was reverted by hand", "by-hand"
			if red != "" {
				why, code = "its checks failed on "+branch+": "+red+"; "+why, "checks"
			}
			return d.revert(why, code)
		}
		// What a newer commit's checks say counts only while that commit is there (a force-push can take it away):
		// else the merge is looked at afresh.
		if !d.onDefault(st, target) {
			d.say(short(target) + " isn't on " + branch + " any more, so its checks don't count; looking at " + short(m) + " again")
			target, limit, red = m, first, ""
			continue
		}
		if d.checks == "green" {
			break
		}
		if target == m && d.checks == "red" {
			red = d.whyFailed
		}
		// A newer push can cancel the checks of this one, or bring the fix. revertedBy just fetched it.
		head, err := d.git(wt, "rev-parse", "-q", "--verify", "refs/remotes/origin/"+branch)
		if err != nil {
			head = target
		}
		if head != target {
			d.say("the checks of " + short(target) + " aren't green (" + d.whyFailed + "), but " + branch + " has moved on to " + short(head) + "; looking at that")
			target, limit = head, tmo
			continue
		}
		if red != "" && target != m {
			// That was before the wait for the newer commit: the merge's checks may have been run again.
			target = m
			if err := d.waitChecks(m, ci, 0); err != nil {
				return err
			}
			if d.checks == "green" {
				break
			}
			red = d.whyFailed
			if d.checks != "red" {
				red, limit = "", tmo
				continue
			}
		}
		if red != "" {
			return d.revert("its checks failed on "+branch+": "+red, "checks")
		}
		if target == m && d.checks == "never" && limit != tmo {
			limit = tmo
			continue
		}
		return d.checksUnproven(target)
	}
	r := d.revertedCars(st)
	if err := d.edit(func(st *jsontext.Object) {
		carsOut(st, r)
		st.Set("verified", true)
		st.Set("checked", target)
		st.Delete("unchecked")
	}); err != nil {
		return err
	}
	if target == m {
		d.say("train " + d.id + ": the checks of " + short(m) + " on " + branch + " are green")
	} else {
		d.say("train " + d.id + ": the checks of " + short(target) + ", a newer commit of " + branch + " that contains " + short(m) + ", are green")
	}
	return nil
}

// recheck is depart_recheck: a merge-only train whose checks were green before it was cut off. Someone may have
// taken it, or one of its cars, out of the default branch since, or the commit whose checks were green. It returns
// when the train is still there: with reverted_cars up to date, or with verified false when its checks have to be
// looked at again.
func (d *departure) recheck() error {
	st, err := d.state()
	if err != nil {
		return err
	}
	branch := raw(st.Get("default_branch"))
	if ok, err := d.revertedByOf(st); err != nil {
		return err
	} else if !ok {
		return d.fail("couldn't fetch " + d.repo + " to see whether train " + d.id + " is still on " + branch + ". It stays open; run hopper train depart " + d.repo + " again.")
	}
	if d.revertedBy != "" {
		return d.revert("it was reverted by hand", "by-hand")
	}
	if !d.onDefault(st, raw(or(st.Get("checked"), st.Get("merge")))) {
		d.say("the commit whose checks were green isn't on " + branch + " any more; looking at the checks again")
		return d.edit(func(st *jsontext.Object) {
			st.Set("verified", false)
			st.Delete("checked")
		})
	}
	r := d.revertedCars(st)
	return d.edit(func(st *jsontext.Object) { carsOut(st, r) })
}

// writeStop is write_stop: departures of the repo stop. It says whether the file was written.
func (d *departure) writeStop(why string) bool {
	return files.Publish(d.dir+"/stop", why+"\n"+stamp(d.env)+"\n") == nil
}

// checksUnproven is checks_unproven: nothing shows that the train is broken, or that it isn't: stop, tell the
// owner, revert nothing.
func (d *departure) checksUnproven(commit string) error {
	why, fix := d.whyFailed, d.checksFix
	st, err := d.state()
	if err != nil {
		return err
	}
	branch := raw(st.Get("default_branch"))
	if d.checks == "red" {
		why = why + " on " + short(commit) + ", a newer commit, and the train's own checks didn't finish"
		fix = "fix " + branch
	}
	if err := d.edit(func(st *jsontext.Object) {
		st.Set("unchecked", why)
		st.Set("unchecked_fix", fix)
	}); err != nil {
		return err
	}
	if !d.writeStop("train " + d.id + " is merged, but its checks on " + branch + " prove nothing: " + why) {
		d.note("couldn't stop " + d.repo + "; run hopper train stop " + d.repo + ".")
	}
	_, pr := releasePR(st)
	d.event(events.Event{Kind: "stopped", Repo: d.repo, Ref: d.repo + "#" + pr,
		Text:  "train " + d.id + " is merged, not reverted: its checks on " + branch + " prove nothing. To go on, " + fix + ", then hopper train start " + d.repo + ". Checks: " + why,
		Train: d.id, Notify: notifyOf(jsontext.Child(st, "settings")), More: reasonOf("checks-unproven")})
	d.writeReport()
	return d.fail("train " + d.id + " is merged, but its checks on " + branch + " prove nothing: " + why + ". Nothing was reverted, and departures for " + d.repo +
		" are stopped. To go on, " + fix + ", then run hopper train start " + d.repo + " and hopper train depart " + d.repo + ". Or revert it: hopper train depart " +
		d.repo + " --train " + d.id + " --revert")
}

// writeReport is write_report: the train's report, from its state and GitHub.
func (d *departure) writeReport() { d.reports().write(d.id) }

// refreshReport is refresh_report: the report of a train again, without asking GitHub.
func (d *departure) refreshReport(id string) { d.reports().refresh(id) }

func (d *departure) reports() *reports {
	return &reports{ctx: d.ctx, env: d.env, client: d.client, repo: d.repo, dir: d.dir}
}
