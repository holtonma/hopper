package train

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/holtonma/hopper/cli/internal/gh"
	"github.com/holtonma/hopper/cli/internal/jsontext"
	"github.com/holtonma/hopper/cli/internal/lanes"
)

// The on-merge deploy workflow, and what depart does with CI meanwhile: wait_workflow, watch_workflow, the re-runs
// of failed CI (deploy.rerun_failed_ci) and the cancel of a deploy run that depart gave up on, as cmd_depart.sh had
// them.

// cancelWaitSeconds is CANCEL_WAIT_SECONDS: how long depart waits for a cancelled deploy run to stop. GitHub ends a
// job that ignores the cancel after 5 minutes.
const cancelWaitSeconds = 360

// ---- the checks of a commit, as JQ_BRANCH_CHECKS read them

// branchCheck is one check of a commit, the newest of its name and workflow.
type branchCheck struct {
	name    string
	result  string
	status  string
	run     int64
	actions bool
	state   string // running, green, red or notrun
}

// number reads a JSON number, or otherwise when it isn't one.
func number(v any, otherwise int64) int64 {
	if n, ok := v.(json.Number); ok {
		if i, err := strconv.ParseInt(n.String(), 10, 64); err == nil {
			return i
		}
		if f, err := n.Float64(); err == nil {
			return int64(f)
		}
	}
	return otherwise
}

// branchChecks is JQ_BRANCH_CHECKS: the commit's checks (the contexts of gh_commit_checks), without those of a
// PR or a schedule, the newest run of each name and workflow, in jq's group_by order. False when they can't be
// read.
func branchChecks(contexts string) ([]branchCheck, bool) {
	var nodes []any
	dec := jsontext.NewDecoder([]byte(contexts))
	v, err := dec.Next()
	if err != nil {
		return nil, false
	}
	nodes, _ = v.([]any)
	type check struct {
		branchCheck
		steps    int64
		workflow int64
	}
	var all []check
	for _, n := range nodes {
		node, ok := n.(*jsontext.Object)
		if !ok {
			return nil, false
		}
		var c check
		if node.Get("__typename") == "CheckRun" {
			suite := jsontext.Child(node, "checkSuite")
			run := jsontext.Child(suite, "workflowRun")
			event := raw(or(run.Get("event"), ""))
			if slices.Contains([]string{"pull_request", "pull_request_target", "schedule"}, event) {
				continue
			}
			c.name = raw(node.Get("name"))
			c.steps = number(or(jsontext.Child(node, "steps").Get("totalCount"), json.Number("0")), 0)
			c.status = raw(or(node.Get("status"), "COMPLETED"))
			c.result = raw(or(node.Get("conclusion"), "PENDING"))
			c.actions = jsontext.Child(suite, "app").Get("slug") == "github-actions"
			c.workflow = number(or(jsontext.Child(run, "workflow").Get("databaseId"), json.Number("0")), 0)
			c.run = number(or(run.Get("databaseId"), json.Number("0")), 0)
		} else {
			c.name = raw(node.Get("context"))
			c.result = raw(or(node.Get("state"), "PENDING"))
			c.status = "COMPLETED"
			if s := node.Get("state"); s == "PENDING" || s == "EXPECTED" {
				c.status = s.(string)
			}
			c.workflow = -1
		}
		all = append(all, c)
	}
	slices.SortStableFunc(all, func(a, b check) int {
		if a.name != b.name {
			return strings.Compare(a.name, b.name)
		}
		return int(min(max(a.workflow-b.workflow, -1), 1))
	})
	var out []branchCheck
	for i := 0; i < len(all); {
		j := i
		newest := all[i].run
		for j < len(all) && all[j].name == all[i].name && all[j].workflow == all[i].workflow {
			newest = max(newest, all[j].run)
			j++
		}
		for _, c := range all[i:j] {
			if c.run != newest {
				continue
			}
			switch {
			case c.status != "COMPLETED" || c.result == "PENDING" || c.result == "EXPECTED":
				c.state = "running"
			case c.result == "SUCCESS":
				c.state = "green"
			case slices.Contains([]string{"FAILURE", "TIMED_OUT", "ERROR"}, c.result) && !(c.actions && c.steps == 0):
				c.state = "red"
			default:
				c.state = "notrun"
			}
			out = append(out, c.branchCheck)
		}
		i = j
	}
	return out, true
}

// redOfRun is JQ_RED_OF_RUN: the red checks of a run, by name, sorted and once each.
func redOfRun(checks []branchCheck, run int64) []string {
	names := []string{}
	for _, c := range checks {
		if c.state == "red" && c.run == run {
			names = append(names, c.name)
		}
	}
	slices.Sort(names)
	return slices.Compact(names)
}

// texts is a list of texts as JSON.
func texts(list []string) []any {
	out := make([]any, 0, len(list))
	for _, s := range list {
		out = append(out, s)
	}
	return out
}

// idList is a list of IDs as JSON.
func idList(list []int64) []any {
	out := make([]any, 0, len(list))
	for _, n := range list {
		out = append(out, json.Number(strconv.FormatInt(n, 10)))
	}
	return out
}

// commitChecks is gh_commit_checks with branch_checks, gh's words going to the train's log.
func (d *departure) commitChecks(sha string) ([]branchCheck, bool) {
	contexts, err := d.client.CommitContexts(d.ctx, d.repo, sha, d.dlog())
	if err != nil {
		return nil, false
	}
	return branchChecks(contexts)
}

// ---- the re-runs of CI that failed while a deploy waits

// truthy is jq's truth: anything but null and false.
func truthy(v any) bool { return jsontext.Given(v) }

// reruns is the state's ci_reruns, its entries that are objects.
func reruns(st *jsontext.Object) []*jsontext.Object {
	list, _ := st.Get("ci_reruns").([]any)
	var out []*jsontext.Object
	for _, v := range list {
		if o, ok := v.(*jsontext.Object); ok {
			out = append(out, o)
		}
	}
	return out
}

// asked is (.started or .pending): a re-run that was asked for and not refused.
func asked(r *jsontext.Object) bool { return truthy(r.Get("started")) || truthy(r.Get("pending")) }

// editReruns changes each entry of ci_reruns that match picks.
func (d *departure) editReruns(match func(*jsontext.Object) bool, change func(*jsontext.Object)) error {
	return d.edit(func(st *jsontext.Object) {
		list, ok := st.Get("ci_reruns").([]any)
		if !ok {
			return
		}
		for _, v := range list {
			if r, ok := v.(*jsontext.Object); ok && match(r) {
				change(r)
			}
		}
	})
}

// settleReruns is settle_reruns: what became of the re-runs that the train's state has for sha and no result yet.
// More than one attempt means the failed jobs were re-run, also when the answer to that got lost (pending). A
// refused one isn't looked at: someone else may have re-run it. When the names of the checks that failed again
// can't be read, the result waits for the next look, except in mode look, which is the last.
func (d *departure) settleReruns(sha, mode string) error {
	st, err := d.state()
	if err != nil {
		return err
	}
	for _, e := range reruns(st) {
		if e.Get("sha") != sha || !asked(e) || e.Get("result") != nil {
			continue
		}
		run := raw(e.Get("run"))
		r := d.runOf(d.client, run)
		if r == nil || !greater(or(r.Get("run_attempt"), json.Number("1")), 1) {
			continue
		}
		again := []any{}
		if r.Get("status") == "completed" && r.Get("conclusion") != "success" {
			checks, ok := d.commitChecks(sha)
			id := number(e.Get("run"), 0)
			if !ok && mode != "look" {
				continue
			}
			if ok {
				again = texts(redOfRun(checks, id))
			}
		}
		if err := d.editReruns(func(x *jsontext.Object) bool {
			return x.Get("sha") == sha && equal(x.Get("run"), r.Get("id")) && asked(x)
		}, func(x *jsontext.Object) {
			x.Set("started", true)
			x.Set("pending", false)
			if r.Get("status") == "completed" {
				x.Set("result", r.Get("conclusion"))
				x.Set("failed_again", again)
			}
		}); err != nil {
			return err
		}
	}
	return nil
}

// joinEscapedLines is join_escaped_lines: YAML's double-quoted text may go on after a backslash at the end of a line.
func joinEscapedLines(text string) string {
	var b strings.Builder
	on := false
	for _, line := range strings.Split(strings.TrimSuffix(text, "\n"), "\n") {
		line = strings.TrimSuffix(line, "\r")
		if on {
			line = strings.TrimLeft(line, " \t")
		}
		on = strings.HasSuffix(line, "\\")
		line = strings.TrimSuffix(line, "\\")
		b.WriteString(line)
		if !on {
			b.WriteString("\n")
		}
	}
	return b.String()
}

// yamlEscape is an escape that may spell a word in YAML: \x, \u or \U.
var yamlEscape = regexp.MustCompile(`\\[xuU]`)

// ciStartsDeploy is ci_starts_deploy: could CI that finishes start the on-merge deploy (workflow_run)? A re-run
// could then deploy the train again after its rollback. GitHub goes by the workflow's file on the default branch,
// and a revert puts the file from before the train back, so both must be free of the word, even in a comment. True
// as well when a file can't be read or may spell the word with an escape.
func (d *departure) ciStartsDeploy() bool {
	st, err := d.state()
	if err != nil {
		return true
	}
	wf := text(jsontext.Child(jsontext.Child(st, "settings"), "deploy"), "on_merge")
	for _, ref := range []string{"", raw(or(st.Get("base"), "unknown"))} {
		where := ref
		if where == "" {
			where = "default branch"
		}
		file, err := d.client.WorkflowFile(d.ctx, d.repo, wf, ref, d.dlog())
		if err != nil || file == "" || yamlEscape.MatchString(file) {
			d.logf("hopper: couldn't tell from %s (%s) whether workflow_run starts it, so no CI is re-run now\n", wf, where)
			return true
		}
		if strings.Contains(joinEscapedLines(file), "workflow_run") {
			d.logf("hopper: %s (%s) mentions workflow_run, so no CI is re-run\n", wf, where)
			return true
		}
	}
	return false
}

// mayRerun is may_rerun: may CI be asked to re-run for this workflow and commit? One request, whichever run it was
// for. One whose answer is still unknown (pending) counts; only those that GitHub refused, up to 3 in all, may be
// followed by another.
func (d *departure) mayRerun(sha, wf string) bool {
	st, err := d.state()
	if err != nil {
		return false
	}
	refused := 0.0
	for _, e := range reruns(st) {
		if e.Get("sha") != sha || e.Get("workflow") != wf {
			continue
		}
		if asked(e) {
			return false
		}
		if n, ok := e.Get("refused").(json.Number); ok {
			f, _ := n.Float64()
			refused += f
		}
	}
	return refused < 3
}

// rerunNoted is rerun_noted: does the train's state have a request for this workflow and commit that GitHub didn't
// refuse?
func (d *departure) rerunNoted(sha, wf string) bool {
	st, err := d.state()
	if err != nil {
		return false
	}
	return slices.ContainsFunc(reruns(st), func(e *jsontext.Object) bool {
		return e.Get("sha") == sha && e.Get("workflow") == wf && asked(e)
	})
}

// left is gh_left: the seconds left for gh calls; plenty outside within.
func (d *departure) left() int64 {
	if d.until == 0 {
		return 3600
	}
	return d.until - d.now()
}

// timeToAsk is time_to_ask: there is time for a request to re-run CI. One that is cut off stays pending for good.
func (d *departure) timeToAsk() bool { return d.left() >= 15 }

// trainCI is train_ci: the ci settings for a train's waits after the merge: those it was assembled with, or the
// ones refresh_ci took over.
func trainCI(st *jsontext.Object) *jsontext.Object {
	if c, ok := or(st.Get("ci_now"), jsontext.Child(st, "settings").Get("ci")).(*jsontext.Object); ok {
		return c
	}
	return &jsontext.Object{}
}

// deploys says whether a workflow file is one that deploys: on_merge, or a word of the deploy or rollback command.
func deploys(deploy *jsontext.Object, wf string) bool {
	words := []any{deploy.Get("on_merge")}
	for _, key := range []string{"command", "rollback"} {
		if list, ok := or(deploy.Get(key), []any{}).([]any); ok {
			words = append(words, list...)
		}
	}
	for _, w := range words {
		switch w := w.(type) {
		case nil:
		case string:
			if parts := strings.Split(w, "/"); parts[len(parts)-1] == wf {
				return true
			}
		default:
			return false // jq's split fails on it
		}
	}
	return false
}

// within runs work with every gh call of it ending within seconds, as gh_within did. Errors of the work end only it,
// as they ended gh_within's subshell, unless the departure was stopped.
func (d *departure) withinDo(seconds int64, work func() error) error {
	saved, until := d.client, d.until
	d.until = d.now() + seconds // one look at the clock, as gh_within took one
	d.client = d.client.Within(time.Unix(d.until, 0))
	err := work() // it ends only the work, as gh_within's subshell did
	d.client, d.until = saved, until
	return d.subshell(err)
}

// rerunFailedCIWithin is gh_within SECONDS rerun_failed_ci ... || true.
func (d *departure) rerunFailedCIWithin(seconds int64, sha, mode string) error {
	return d.withinDo(seconds, func() error { return d.rerunFailedCI(sha, mode) })
}

// rerunFailedCI is rerun_failed_ci: while a deploy waits for sha's CI, re-run the failed jobs of a required run
// that failed, once for each workflow and commit, and keep it in the train's state for the report. Never a run of a
// workflow that deploys. Mode look only notes what became of earlier re-runs. A state that can't be written ends
// it, before anything is re-run.
func (d *departure) rerunFailedCI(sha, mode string) error {
	if err := d.settleReruns(sha, mode); err != nil || mode != "rerun" {
		return err
	}
	checks, ok := d.commitChecks(sha)
	if !ok {
		return nil
	}
	st, err := d.state()
	if err != nil {
		return err
	}
	required, _ := trainCI(st).Get("required").([]any)
	var ids []int64
	for _, c := range checks {
		if c.state == "red" && c.actions && c.run > 0 && slices.ContainsFunc(required, func(v any) bool { return v == c.name }) {
			ids = append(ids, c.run)
		}
	}
	slices.Sort(ids)
	ids = slices.Compact(ids)
	deploy := jsontext.Child(jsontext.Child(st, "settings"), "deploy")
	for _, id := range ids {
		run := strconv.FormatInt(id, 10)
		r := d.runOf(d.client, run)
		// GitHub re-runs only a finished run; one with more attempts was re-run already.
		if r == nil || raw(r.Get("status"))+" "+raw(or(r.Get("run_attempt"), json.Number("1"))) != "completed 1" {
			continue
		}
		wf := workflowOf(raw(or(r.Get("path"), "")))
		if wf == "" || deploys(deploy, wf) || !d.mayRerun(sha, wf) {
			continue
		}
		red := redOfRun(checks, id)
		if d.ciStartsDeploy() || !d.timeToAsk() {
			return nil
		}
		// The train lock keeps out another depart, but not what a killed one left running, which may have come
		// this far too: only the one that makes this file asks. It stays, unless GitHub refused.
		claim := d.dir + "/runs/" + d.id + "/rerun." + sha + "." + wf
		f, err := os.OpenFile(claim, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o666)
		if err != nil {
			d.logf("hopper: %s: cannot overwrite existing file\n", claim)
			if _, there := os.Lstat(claim); there == nil && !d.rerunNoted(sha, wf) {
				d.logf("hopper: CI of %s (%s) isn't re-run: another depart is asking for it now, or was cut off before it noted that, "+
					"so it isn't known whether it asked (%s)\n", sha, wf, claim)
			}
			continue
		}
		_ = f.Close()
		if !d.mayRerun(sha, wf) { // the other one was refused meanwhile
			_ = os.Remove(claim)
			continue
		}
		// Noted first: without a record, no re-run. Nor when the wait for the state's lock took the time.
		at := stamp(d.env)
		same := func(x *jsontext.Object) bool {
			return x.Get("sha") == sha && x.Get("workflow") == wf && equal(x.Get("run"), r.Get("id"))
		}
		noted, err := d.editStateIf(d.file, d.timeToAsk, func(st *jsontext.Object) {
			all, _ := or(st.Get("ci_reruns"), []any{}).([]any)
			refused := json.Number("0")
			sum, seen := 0.0, false
			kept := []any{}
			for _, v := range all {
				x, ok := v.(*jsontext.Object)
				if ok && same(x) {
					if n, ok := x.Get("refused").(json.Number); ok {
						f, _ := n.Float64()
						sum, seen = sum+f, true
					}
					continue
				}
				kept = append(kept, v)
			}
			if seen {
				refused = json.Number(strconv.FormatFloat(sum, 'f', -1, 64))
			}
			var e jsontext.Object
			e.Set("sha", sha)
			e.Set("workflow", wf)
			e.Set("run", r.Get("id"))
			e.Set("url", r.Get("html_url"))
			e.Set("checks", texts(red))
			e.Set("at", at)
			e.Set("started", false)
			e.Set("pending", true)
			e.Set("refused", refused)
			st.Set("ci_reruns", append(kept, &e))
		})
		if err != nil || !noted {
			_ = os.Remove(claim)
			if err == nil {
				err = errNoTimeToAsk
			}
			return err
		}
		answer := d.client.AskRerun(d.ctx, d.repo, run, d.dlog())
		d.logf("hopper: asked to re-run the failed jobs of run %s (%s) on %s: %s\n", run, wf, sha, answer)
		switch answer {
		case "accepted":
			if err := d.editReruns(same, func(x *jsontext.Object) {
				x.Set("started", true)
				x.Set("pending", false)
			}); err != nil {
				return err
			}
			d.say("CI failed on " + short(sha) + " (" + strings.Join(red, ", ") + ") while its deploy waits; re-running the failed jobs of " + wf + " once")
		case "refused":
			if err := d.editReruns(same, func(x *jsontext.Object) {
				x.Set("refused", addOne(x.Get("refused")))
				x.Set("pending", false)
			}); err != nil {
				return err
			}
			_ = os.Remove(claim)
		}
	}
	return nil
}

// errNoTimeToAsk ends rerunFailedCI when the wait for the state's lock took the time to ask.
var errNoTimeToAsk = errors.New("no time left to ask for a re-run")

// addOne is jq's x += 1: null + 1 is 1.
func addOne(v any) any {
	if v == nil {
		return json.Number("1")
	}
	if n, ok := v.(json.Number); ok {
		if i, err := strconv.ParseInt(n.String(), 10, 64); err == nil {
			return json.Number(strconv.FormatInt(i+1, 10))
		}
		f, _ := n.Float64()
		return json.Number(strconv.FormatFloat(f+1, 'f', -1, 64))
	}
	return v
}

// ---- the deploy workflow

// workflowRuns is gh_workflow_runs: the runs of a workflow for a commit, as gh run list gave them, or nil.
func (d *departure) workflowRuns(client *gh.Client, wf, sha string, stderr io.Writer) []any {
	answer, err := client.WorkflowRuns(d.ctx, d.repo, wf, sha, stderr)
	if err != nil {
		return nil
	}
	v, err := jsontext.NewDecoder([]byte(answer)).Next()
	list, ok := v.([]any)
	if err != nil || !ok {
		return nil
	}
	return list
}

// runsVerdict is watch_workflow's look at the runs: none, running, success or failed: CONCLUSION; "" when they
// can't be read.
func runsVerdict(runs []any) string {
	if runs == nil {
		return ""
	}
	if len(runs) == 0 {
		return "none"
	}
	field := func(r any, key string) any {
		if o, ok := r.(*jsontext.Object); ok {
			return o.Get(key)
		}
		return nil
	}
	if slices.ContainsFunc(runs, func(r any) bool { return field(r, "status") != "completed" }) {
		return "running"
	}
	if slices.ContainsFunc(runs, func(r any) bool { return field(r, "conclusion") == "success" }) {
		return "success"
	}
	return "failed: " + raw(field(runs[0], "conclusion"))
}

// waitWorkflow is wait_workflow: wait for the on-merge deploy workflow's run of sha to succeed. With a train ID
// (watch), failed CI on sha is re-run once meanwhile (deploy.rerun_failed_ci).
func (d *departure) waitWorkflow(wf, sha string, minutes int64, watch string) (bool, error) {
	ok, err := d.watchWorkflow(wf, sha, minutes, watch)
	if err != nil {
		return false, err
	}
	if watch != "" {
		if err := d.rerunFailedCIWithin(60, sha, "look"); err != nil {
			return false, err
		}
	}
	return ok, nil
}

func (d *departure) watchWorkflow(wf, sha string, minutes int64, watch string) (bool, error) {
	d.whyFailed = ""
	noneSince := int64(-1)
	w := d.startWait()
	for {
		var runs []any
		if watch != "" {
			runs = d.workflowRuns(d.within(60), wf, sha, io.Discard)
			w.count(60)
		} else {
			runs = d.workflowRuns(d.client, wf, sha, io.Discard)
		}
		if err := d.alive(); err != nil {
			return false, err
		}
		answered := w.answered()
		st := runsVerdict(runs)
		if st == "" {
			st = "unread"
		}
		if watch != "" && (st == "success" || strings.HasPrefix(st, "failed: ")) {
			if err := d.subshell(d.settleDeployCancel(sha, runs)); err != nil {
				return false, err
			}
		}
		switch {
		case st == "success":
			return true, nil
		case strings.HasPrefix(st, "failed: "):
			end := strings.TrimPrefix(st, "failed: ")
			d.whyFailed = "the " + wf + " run " + end
			if end == "failure" || end == "timed_out" {
				d.deployOver = true
				d.failedRun = ""
				if r, ok := runs[0].(*jsontext.Object); ok && jsontext.Given(r.Get("databaseId")) {
					d.failedRun = jsontext.Text(r.Get("databaseId"))
				}
			}
			return false, nil
		case st == "none": // 5 minutes for it to appear, from the first answer that had none
			if noneSince < 0 {
				noneSince = answered
			}
			if answered-noneSince >= 300 {
				d.whyFailed = "no " + wf + " run started for " + short(sha)
				return false, nil
			}
		case st == "running":
			// Not when CI that finishes can start the deploy (workflow_run): a re-run could then deploy the train
			// again after its rollback. Nor on the last look, right before that rollback.
			left := minutes*60 - w.waited
			if watch != "" && left > 0 && !slices.ContainsFunc(runs, func(r any) bool {
				o, ok := r.(*jsontext.Object)
				return ok && o.Get("event") == "workflow_run"
			}) {
				left = min(left, d.ciLookSeconds())
				if err := d.rerunFailedCIWithin(left, sha, "rerun"); err != nil {
					return false, err
				}
				w.count(left)
				// That took the time that was left: the deploy may have finished meanwhile.
				if w.waited >= minutes*60 {
					continue
				}
			}
		}
		if w.waited >= minutes*60 {
			d.whyFailed = "the " + wf + " run didn't finish within " + itoa64(minutes) + " minutes"
			if watch != "" {
				if err := d.cancelWaitingDeploy(sha, wf); err != nil {
					return false, err
				}
			}
			return false, nil
		}
		if err := w.tick(st == "unread"); err != nil {
			return false, err
		}
	}
}

// ---- cancelling a deploy run that depart gave up on

// cancelling is CANCEL_ASKED, CANCEL_OK and CANCEL_OVER: what depart asks GitHub to cancel: whether the deploy runs
// are known, those that an earlier depart asked for before it was killed, those to wait for, those of them still to
// ask for, whether GitHub accepted a request for one, and the CI re-runs still to ask for.
type cancelling struct {
	known    bool
	before   []int64
	runs     []int64
	left     []int64
	accepted bool
	ci       []int64
	ok       string // CANCEL_OK: unconfirmed or failed
	over     string // CANCEL_OVER: yes, or finished CONCLUSION
}

// ids is cancel_run_ids: the IDs of the deploy runs that were cancelled, by this depart or an earlier one.
func (c *cancelling) ids() []int64 {
	ids := append(slices.Clone(c.before), c.runs...)
	slices.Sort(ids)
	return slices.Compact(ids)
}

func idsText(ids []int64) string { return jsontext.Compact(idList(ids)) }

// minus is $a - $b.
func minus(a, b []int64) []int64 {
	return slices.DeleteFunc(slices.Clone(a), func(n int64) bool { return slices.Contains(b, n) })
}

// runIDs are the databaseIds of runs, those that match.
func runIDs(runs []any, match func(*jsontext.Object) bool) []int64 {
	var ids []int64
	for _, r := range runs {
		if o, ok := r.(*jsontext.Object); ok && match(o) {
			ids = append(ids, number(o.Get("databaseId"), 0))
		}
	}
	return ids
}

// askDeployCancel is ask_deploy_cancel: ask GitHub to cancel the deploy runs still to ask for, and then the CI
// re-runs. When the deploy runs aren't known yet, they are the unfinished ones in runs, the runs of wf for sha; when
// runs is nil they are read here. An empty or unreadable list says nothing.
func (d *departure) askDeployCancel(sha, wf string, given *[]any) {
	c := &d.cancel
	var all []any
	if given != nil {
		all = *given
	} else {
		all = d.workflowRuns(d.client, wf, sha, d.dlog())
	}
	if len(all) > 0 {
		over := runIDs(all, func(o *jsontext.Object) bool { return o.Get("status") == "completed" })
		if c.known {
			c.left = minus(c.left, over)
		} else {
			c.known = true
			c.runs = minus(runIDs(all, func(*jsontext.Object) bool { return true }), over)
			c.left = slices.Clone(c.runs)
		}
	}
	for _, id := range slices.Clone(c.left) {
		if d.client.RunCancel(d.ctx, d.repo, strconv.FormatInt(id, 10), d.dlog()) == nil {
			c.left = minus(c.left, []int64{id})
			c.accepted = true
		}
	}
	for _, id := range slices.Clone(c.ci) {
		run := strconv.FormatInt(id, 10)
		if d.client.RunCancel(d.ctx, d.repo, run, d.dlog()) != nil {
			if r := d.runOf(d.client, run); r == nil || r.Get("status") != "completed" {
				continue
			}
		}
		c.ci = minus(c.ci, []int64{id})
	}
}

// cancelRound is cancel_round: one round of requests, within seconds. It sets ok to unconfirmed when nothing of the
// deploy is left to ask for and GitHub accepted a request (or no run was unfinished), else to failed. A round that
// is cut off changes nothing.
func (d *departure) cancelRound(seconds int64, sha, wf string, runs *[]any) error {
	was := d.cancel
	was.before, was.runs, was.left, was.ci = slices.Clone(was.before), slices.Clone(was.runs), slices.Clone(was.left), slices.Clone(was.ci)
	if err := d.withinDo(seconds, func() error { d.askDeployCancel(sha, wf, runs); return nil }); err != nil {
		d.cancel = was
		return err
	}
	c := &d.cancel
	c.ok = "failed"
	if c.known && len(c.left) == 0 && (c.accepted || len(c.runs) == 0) {
		c.ok = "unconfirmed"
	}
	return nil
}

// cancelledRuns is JQ_CANCELLED_RUNS: from the list of a workflow's runs of one commit, whether the cancelled runs
// ids (all runs, when there is none) are over: running, yes (all cancelled) or finished CONCLUSION. An empty list or a
// missing run proves nothing, so that is running too. "" when the list can't be read.
func cancelledRuns(runs []any, ids []int64) string {
	if runs == nil {
		return ""
	}
	all := runIDs(runs, func(*jsontext.Object) bool { return true })
	if len(runs) == 0 || len(minus(ids, all)) > 0 || slices.ContainsFunc(runs, func(r any) bool {
		o, ok := r.(*jsontext.Object)
		return !ok || o.Get("status") != "completed"
	}) {
		return "running"
	}
	for _, r := range runs {
		o := r.(*jsontext.Object)
		if len(ids) > 0 && !slices.Contains(ids, number(o.Get("databaseId"), 0)) {
			continue
		}
		if c := o.Get("conclusion"); c != "cancelled" {
			return "finished " + raw(c)
		}
	}
	return "yes"
}

// waitCancelledRuns is wait_cancelled_runs: wait until the cancelled runs are over, and set over to how. False when
// depart didn't see that within cancelWaitSeconds. GitHub may have been down for the first requests, so what it
// hasn't accepted is asked for again after each look, also when only the list can't be read. That counts towards
// the same limit.
func (d *departure) waitCancelledRuns(sha, wf string) (bool, error) {
	c := &d.cancel
	w := d.startWait()
	for {
		runs := d.workflowRuns(d.within(60), wf, sha, d.dlog())
		if err := d.alive(); err != nil {
			return false, err
		}
		w.count(60)
		st := cancelledRuns(runs, c.ids())
		if st == "" {
			st = "unread"
		}
		if st == "yes" || strings.HasPrefix(st, "finished") {
			c.over = st
			return true, nil
		}
		left := cancelWaitSeconds - w.waited
		if left <= 0 {
			return false, nil
		}
		if !c.known || len(c.left) > 0 || len(c.ci) > 0 {
			left = min(left, 60)
			was := c.ok + " " + idsText(c.ids())
			list := runs
			if list == nil {
				list = []any{}
			}
			if err := d.cancelRound(left, sha, wf, &list); err != nil {
				return false, err
			}
			w.count(left)
			if ids := c.ids(); c.ok+" "+idsText(ids) != was {
				if err := d.subshell(d.noteDeployCancel(sha, c.ok, ids)); err != nil {
					return false, err
				}
			}
		}
		if err := w.tick(st == "unread"); err != nil {
			return false, err
		}
	}
}

// subshell is what an error did in one of the shell's ( ... ) || true: die said why on stderr, and only that part
// ended. It is the departure's own stop, if it was stopped, else nil.
func (d *departure) subshell(err error) error {
	if stop := d.alive(); stop != nil {
		return stop
	}
	if f, ok := errors.AsType[*lanes.Failure](err); ok && f.Message != "" {
		d.env.Note(f.Message)
	} else if err != nil && !ok && !errors.Is(err, errNoTimeToAsk) { // that one was a plain return 1
		d.env.Note(err.Error())
	}
	return nil
}

// noteDeployCancel is note_deploy_cancel: keep in the train's state what became of the deploy run of sha that
// depart cancelled and, when they are given, the IDs of the runs it asked to cancel.
func (d *departure) noteDeployCancel(sha, ok string, ids []int64) error {
	return d.editReruns(func(x *jsontext.Object) bool { return x.Get("sha") == sha && asked(x) }, func(x *jsontext.Object) {
		x.Set("deploy_cancel", ok)
		if ids != nil {
			x.Set("deploy_cancel_runs", idList(ids))
		}
	})
}

// cancelIDs is JQ_CANCEL_IDS: from the train's state, the IDs of the deploy runs of sha that depart asked to cancel.
func cancelIDs(st *jsontext.Object, sha string) []int64 {
	ids := []int64{}
	for _, e := range reruns(st) {
		if e.Get("sha") != sha {
			continue
		}
		list, _ := e.Get("deploy_cancel_runs").([]any)
		for _, v := range list {
			ids = append(ids, number(v, 0))
		}
	}
	slices.Sort(ids)
	return slices.Compact(ids)
}

// cancelWaitingDeploy is cancel_waiting_deploy: depart gives up on the on-merge run of sha while it still waits,
// after it asked to re-run CI of sha. A re-run that passes later would let that run deploy the train after its
// rollback. So the run is cancelled before that rollback, and so are the re-runs that haven't finished. A cancel is
// only a request: a running step can take minutes to stop, and may still deploy. So depart waits for the run to be
// over, also when a request failed. The train's state keeps what depart saw (deploy_cancel) and which runs were
// cancelled (deploy_cancel_runs), before the wait as well, for a depart that is killed meanwhile; a write that fails
// there skips neither the wait nor the message.
func (d *departure) cancelWaitingDeploy(sha, wf string) error {
	st, err := d.state()
	if err != nil {
		return nil
	}
	if !slices.ContainsFunc(reruns(st), func(e *jsontext.Object) bool { return e.Get("sha") == sha && asked(e) }) {
		return nil
	}
	d.say("gave up on the " + wf + " run of " + short(sha) + " while it waited for re-run CI; cancelling it and waiting for it to stop")
	var ci []int64
	for _, e := range reruns(st) {
		if e.Get("sha") == sha && asked(e) && e.Get("result") == nil {
			ci = append(ci, number(e.Get("run"), 0))
		}
	}
	slices.Sort(ci)
	d.cancel = cancelling{before: cancelIDs(st, sha), runs: []int64{}, left: []int64{}, ci: slices.Compact(ci)}
	if err := d.cancelRound(60, sha, wf, nil); err != nil {
		return err
	}
	if err := d.subshell(d.noteDeployCancel(sha, d.cancel.ok, d.cancel.ids())); err != nil {
		return err
	}
	over, err := d.waitCancelledRuns(sha, wf)
	if err != nil {
		return err
	}
	ok := d.cancel.ok // as the wait left it: a later round may have been accepted
	if over {
		ok, _, _ = strings.Cut(d.cancel.over, " ")
	}
	switch ok {
	case "yes":
		d.say("cancelled the " + wf + " run of " + short(sha) + ", so it can't deploy after the rollback")
	case "finished":
		_, end, _ := strings.Cut(d.cancel.over, " ")
		d.say("the " + wf + " run of " + short(sha) + " ended as " + end + ", so it's over before the rollback")
	case "unconfirmed":
		d.say("asked GitHub to cancel the " + wf + " run of " + short(sha) + ", but didn't see it stop within " +
			strconv.Itoa(cancelWaitSeconds/60) + " minutes; check that it doesn't deploy the train after the rollback")
	default:
		d.say("couldn't cancel the " + wf + " run of " + short(sha) + "; check that it doesn't deploy the train after the rollback")
	}
	return d.subshell(d.noteDeployCancel(sha, ok, d.cancel.ids()))
}

// settleDeployCancel is settle_deploy_cancel: a depart that was killed while it waited for a cancelled run left
// unconfirmed or failed in the state. The next one finds the run over, before any rollback: note how it ended,
// judged by the runs that were cancelled. Without their IDs, all runs count.
func (d *departure) settleDeployCancel(sha string, runs []any) error {
	st, err := d.state()
	if err != nil {
		return nil
	}
	if !slices.ContainsFunc(reruns(st), func(e *jsontext.Object) bool {
		c := e.Get("deploy_cancel")
		return e.Get("sha") == sha && (c == "unconfirmed" || c == "failed")
	}) {
		return nil
	}
	over := cancelledRuns(runs, cancelIDs(st, sha))
	if over == "yes" || strings.HasPrefix(over, "finished") {
		how, _, _ := strings.Cut(over, " ")
		return d.noteDeployCancel(sha, how, nil)
	}
	return nil
}
