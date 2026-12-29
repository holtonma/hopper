package train

import (
	"encoding/json"
	"io"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/holtonma/hopper/cli/internal/gh"
	"github.com/holtonma/hopper/cli/internal/jsontext"
)

// The deploy of a train that has merged, and its check: depart_deploy_verify and what it uses in cmd_depart.sh.

// below is jq's v < n for a number n: null and false are below every number, and texts, lists and objects above.
func below(v any, n float64) bool {
	switch v := v.(type) {
	case nil, bool:
		return true
	case json.Number:
		f, err := v.Float64()
		return err == nil && f < n
	case float64:
		return v < n
	case int:
		return float64(v) < n
	}
	return false
}

// parseWhole reads a whole number as the shell's arithmetic did.
func parseWhole(text string) (int64, error) { return strconv.ParseInt(strings.TrimSpace(text), 10, 64) }

// deployMinutes is the settings' deploy.timeout_minutes // 30.
func deployMinutes(s *jsontext.Object) int64 {
	return minutesOf(jsontext.Child(s, "deploy").Get("timeout_minutes"), 30)
}

// deployCommand is the settings' deploy.command, as JSON, as `jq -c .deploy.command` gave it.
func deployCommand(s *jsontext.Object) any { return jsontext.Child(s, "deploy").Get("command") }

// words is a command of the settings as its words: a list of texts.
func words(v any) []string {
	list, _ := v.([]any)
	out := make([]string, 0, len(list))
	for _, w := range list {
		out = append(out, raw(w))
	}
	return out
}

// commandDispatches is command_dispatches: is the command gh workflow run? It only starts a deploy, so its success
// proves nothing.
func commandDispatches(command any) bool {
	list, ok := command.([]any)
	if !ok {
		return false
	}
	first := ""
	if len(list) > 0 {
		s, ok := list[0].(string)
		if !ok && list[0] != nil {
			return false // jq's split fails on it
		}
		first = s
	}
	parts := strings.Split(first, "/")
	return parts[len(parts)-1] == "gh" && len(list) >= 3 && list[1] == "workflow" && list[2] == "run"
}

// commandWorkflow is command_workflow: the workflow file a command starts (gh workflow run FILE.yml, in this repo and
// on the default branch), or "" when its runs can't be told from others: a script's workflow isn't known, runs carry
// the file and not the workflow's name or ID, and those on another branch aren't listed.
func commandWorkflow(repo string, command any, branch string) string {
	if !commandDispatches(command) {
		return ""
	}
	list, _ := command.([]any)
	for _, word := range list {
		if _, ok := word.(string); !ok {
			return "" // jq's startswith fails on it
		}
	}
	w := words(command)
	var repos, refs []string
	for i, word := range w {
		switch {
		case (word == "-R" || word == "--repo") && i+1 < len(w):
			repos = append(repos, w[i+1])
		case (word == "-R" || word == "--repo"):
			repos = append(repos, "")
		case (word == "-r" || word == "--ref") && i+1 < len(w):
			refs = append(refs, w[i+1])
		case word == "-r" || word == "--ref":
			refs = append(refs, "\x00") // null, which no branch is
		}
	}
	for _, word := range w {
		switch {
		case strings.HasPrefix(word, "--repo="):
			repos = append(repos, strings.TrimPrefix(word, "--repo="))
		case strings.HasPrefix(word, "-R") && word != "-R":
			repos = append(repos, strings.TrimPrefix(word, "-R"))
		}
	}
	for _, word := range w {
		switch {
		case strings.HasPrefix(word, "--ref="):
			refs = append(refs, strings.TrimPrefix(word, "--ref="))
		case strings.HasPrefix(word, "-r") && word != "-r":
			refs = append(refs, strings.TrimPrefix(word, "-r"))
		}
	}
	if len(w) < 4 || strings.HasPrefix(w[3], "-") || !yamlFile.MatchString(w[3]) {
		return ""
	}
	for _, r := range repos {
		if jsontext.Lower(r) != jsontext.Lower(repo) {
			return ""
		}
	}
	for _, r := range refs {
		if r != branch {
			return ""
		}
	}
	return w[3]
}

// deployRuns is JQ_DEPLOY_RUNS: the runs that could be a deploy, so not scheduled ones or those of a PR.
func deployRuns(runs []gh.WorkflowRun) []gh.WorkflowRun {
	return slices.DeleteFunc(slices.Clone(runs), func(r gh.WorkflowRun) bool {
		return slices.Contains([]string{"schedule", "pull_request", "pull_request_target"}, r.Event)
	})
}

// workflowOf is a run's workflow file: the last part of its path, without a reusable workflow's ref.
func workflowOf(path string) string {
	path, _, _ = strings.Cut(path, "@")
	parts := strings.Split(path, "/")
	return parts[len(parts)-1]
}

// runsSince is gh_runs_since, with gh's words in the train's log.
func (d *departure) runsSince(branch string, since int64, commit string) ([]gh.WorkflowRun, error) {
	return d.client.RunsSinceSaying(d.ctx, d.repo, branch, time.Unix(since, 0), commit, d.dlog())
}

// conclusionText is a run's conclusion as jq printed it in a text: null until it ended.
func conclusionText(c string) string {
	if c == "" {
		return "null"
	}
	return c
}

// settleDeploy is settle_deploy: what really happened to a deploy whose command failed, since the command may only
// have lost sight of it (the Mac slept, the network dropped). True when production shows sha once every run that
// could be deploying has finished; false when it didn't, or (mode deploy) when the run the command started failed.
// Runs count when they are of commit, or on the default branch since since. Other workflows' results prove nothing,
// so they only say how long to wait. For a redeploy, production may already have shown sha from the first time
// (settleStale), which proves nothing either; settleNeed then says what would. settleIdle is true after a false that
// found no sign of a deploy.
func (d *departure) settleDeploy(s *jsontext.Object, sha, commit string, since int64, branch, mode string, command any, dir string) (_ bool, err error) {
	defer d.endIfStopped(&err)
	why := d.whyFailed
	v := deployVerify(s)
	url := raw(v.Get("version_url"))
	tmo := deployMinutes(s)
	grace := minutesOf(v.Get("grace_minutes"), 3)
	wf, need, after := "", "", int64(0)
	if mode == "deploy" {
		wf = commandWorkflow(d.repo, command, branch)
		need, after = d.settleNeed, d.settleAfter
	}
	proven := need == ""
	d.settleIdle = false
	d.logf("hopper: checking on GitHub and %s what really happened\n", url)
	settled := func() bool {
		if mode == "deploy" {
			return d.probeLive(url, sha, branch, dir)
		}
		return d.probeVersion(url, sha)
	}
	var quietSince, noneSince int64 = -1, -1
	d.liveSeen = ""
	w := d.startWait()
	from := since - 60
	for {
		st := "unread"
		if runs, err := d.runsSince(branch, from, commit); err == nil {
			all := deployRuns(runs)
			var own *gh.WorkflowRun
			bad := false
			for i := range all {
				r := all[i]
				if wf == "" || workflowOf(r.Path) != wf || r.ID <= after {
					continue
				}
				at, ok := createdAt(r)
				bad = bad || !ok // jq's fromdateiso8601 fails on it
				if ok && at >= from && (own == nil || r.ID >= own.ID) {
					own = &all[i]
				}
			}
			isProven := need == "" || (need == "own" && own != nil && own.Conclusion == "success")
			switch {
			case bad:
			case own != nil && own.Status == "completed" && own.Conclusion != "success":
				st = "failed: " + conclusionText(own.Conclusion)
			case slices.ContainsFunc(all, func(r gh.WorkflowRun) bool { return r.Status != "completed" }):
				st, proven = "running", isProven
			case isProven:
				st, proven = "quiet", true
			default:
				st, proven = "missing", false
			}
			for _, r := range runs {
				d.settleLast = max(d.settleLast, r.ID)
			}
		}
		answered := w.answered()
		switch {
		case strings.HasPrefix(st, "failed: "):
			end := strings.TrimPrefix(st, "failed: ")
			d.whyFailed = "the " + wf + " run ended as " + end
			if end == "failure" || end == "timed_out" {
				d.deployOver = true
			}
			return false, nil
		case st == "quiet": // the grace runs from the first answer that had every run finished
			if quietSince < 0 {
				quietSince = answered
			}
			if settled() {
				return true, nil
			}
			if answered-quietSince >= grace*60 {
				d.whyFailed = why
				if d.whyFailed == "" {
					d.whyFailed = url + " did not show " + short(sha) + " within " + itoa64(grace) + " minutes of the deploy finishing"
				}
				d.deployOver = true
				if wf == "" {
					d.settleIdle = true
				}
				return false, nil
			}
		case st == "missing": // 5 minutes for the run to appear, from the first answer without it
			if !d.settleStale && settled() {
				return true, nil
			}
			quietSince = -1
			if noneSince < 0 {
				noneSince = answered
			}
			// A run that can't be matched may be going on unseen, so only the timeout ends that wait.
			if need != "change" && answered-noneSince >= 300 {
				if need == "none" {
					d.whyFailed = joined(why, "production may already have shown "+short(sha)+" before the command, so nothing proves it was deployed again")
				} else {
					d.whyFailed = joined(why, "no new "+wf+" run of "+short(sha)+" succeeded")
				}
				d.settleIdle = true
				return false, nil
			}
		default:
			quietSince = -1
			if st != "unread" {
				noneSince = -1
			}
		}
		if w.waited >= tmo*60 {
			if (proven || !d.settleStale) && settled() {
				return true, nil
			}
			d.whyFailed = joined(why, url+" didn't show "+short(sha)+" within "+itoa64(tmo)+" minutes")
			return false, nil
		}
		if err := w.tick(st == "unread"); err != nil {
			return false, err
		}
	}
}

// joined is ${why:+$why; }more.
func joined(why, more string) string {
	if why == "" {
		return more
	}
	return why + "; " + more
}

// createdAt is when a run was made, in seconds, as jq's fromdateiso8601 read it: false when it can't.
func createdAt(r gh.WorkflowRun) (int64, bool) {
	t, err := time.Parse("2006-01-02T15:04:05Z", r.CreatedAt)
	if err != nil {
		return 0, false
	}
	return t.Unix(), true
}

// runCommands is run_commands: each command of a list of argv lists, in dir, with {sha} replaced, appending what
// they print to the train's log. It is false at the first that fails.
func (d *departure) runCommands(dir string, commands any, sha string) (bool, error) {
	list, _ := commands.([]any)
	for _, c := range list {
		w := words(c)
		d.logf("$ %s\n", strings.Join(w, " "))
		if err := d.runArgv(dir, sha, w); err != nil {
			return false, d.alive()
		}
		if err := d.alive(); err != nil { // stopped while it ran: the shell's trap ends it now
			return false, err
		}
	}
	return true, nil
}

// deploySHA is deploy_sha: wait for the on-merge workflow, or run deploy.command from a checkout of sha. A redeploy
// always runs the command: the on-merge run of sha is an old one.
func (d *departure) deploySHA(s *jsontext.Object, sha, dir string) (bool, error) {
	deploy := jsontext.Child(s, "deploy")
	wf := text(deploy, "on_merge")
	tmo := deployMinutes(s)
	if wf != "" && !d.redeploy {
		watch := ""
		if raw(or(deploy.Get("rerun_failed_ci"), false)) == "true" {
			watch = d.id
		}
		return d.waitWorkflow(wf, sha, tmo, watch)
	}
	d.whyFailed = "couldn't check out " + short(sha) + " to deploy it (see the train log)"
	if ok, err := d.checkoutSHA(dir, sha); err != nil || !ok {
		return false, err
	}
	d.whyFailed = "the deploy command failed (see the train log)"
	return d.runCommands(dir, []any{deploy.Get("command")}, sha)
}

// newerHead is newer_head: the default branch's head, when it has moved past sha and still contains it; else "". A
// head that can't be read (after 3 tries) counts as not moved.
func (d *departure) newerHead(branch, sha, dir string) (string, error) {
	for i := 1; i <= 3; i++ {
		if h, err := d.client.BranchHeadSaying(d.ctx, d.repo, branch, io.Discard); err == nil && h != "" {
			if h == sha {
				return "", nil
			}
			if d.fetchOrigin(dir) {
				if !d.isAncestor(dir, sha, h) {
					return "", nil
				}
				return h, nil
			}
		}
		if err := d.alive(); err != nil {
			return "", err
		}
		if i < 3 {
			if err := d.sleep(int64(d.pollSeconds())); err != nil {
				return "", err
			}
		}
	}
	return "", nil
}

// beforeRedeploy is before_redeploy: before a redeploy's command runs, wait until no run of the train's is unfinished
// (an interrupted redeploy may have left one), note the newest run, and whether production may show sha already.
// Nothing is deployed when that can't be known.
func (d *departure) beforeRedeploy(s *jsontext.Object, sha, dir, branch string) (err error) {
	defer d.endIfStopped(&err)
	st, err := d.state()
	if err != nil {
		return err
	}
	m := raw(st.Get("merge"))
	since, _ := fromDate(st.Get("merged_at"))
	url := raw(deployVerify(s).Get("version_url"))
	tmo := deployMinutes(s)
	w := d.startWait()
	var runs []gh.WorkflowRun
	for {
		left := -1
		if got, err := d.runsSince(branch, since, m); err == nil {
			runs = got
			left = 0
			for _, r := range deployRuns(got) {
				if r.Status != "completed" {
					left++
				}
			}
		}
		if left == 0 {
			break
		}
		if w.waited >= tmo*60 {
			return d.fail("a workflow run of " + d.repo + " hasn't finished, or its runs can't be read, so train " + d.id +
				" wasn't deployed again. It stays open: run hopper train depart " + d.repo + " when that has passed.")
		}
		if err := w.tick(left < 0); err != nil {
			return err
		}
	}
	d.settleAfter = 0
	for _, r := range runs {
		d.settleAfter = max(d.settleAfter, r.ID)
	}
	d.settleStale = true
	off, err := d.offCommit(url, sha, branch, dir, 4)
	if err != nil {
		return err
	}
	if off == 0 {
		d.settleStale = false
	}
	return nil
}

// waitRerun is wait_rerun: wait for the re-run of a failed workflow run. The list of runs can still show the old
// failure for a while, so only a second attempt counts. A refused re-run and one whose answer got lost look alike at
// first: either has 5 minutes to start. 0 when it succeeded, 1 when it failed, 2 when no second attempt showed up, 3
// when no answer said whether one did.
func (d *departure) waitRerun(run, wf string, minutes int64) (_ int, err error) {
	defer d.endIfStopped(&err)
	noneSince, last := int64(-1), ""
	w := d.startWait()
	for {
		st := "unread"
		if r := d.runOf(d.client, run); r != nil {
			switch {
			case below(or(r.Get("run_attempt"), json.Number("1")), 2):
				st = "none"
			case r.Get("status") != "completed":
				st = "running"
			default:
				st = "ended: " + raw(r.Get("conclusion"))
			}
		}
		switch {
		case st == "ended: success":
			return 0, nil
		case strings.HasPrefix(st, "ended: "):
			d.whyFailed = "the " + wf + " run " + strings.TrimPrefix(st, "ended: ")
			return 1, nil
		case st == "none":
			if noneSince < 0 {
				noneSince = w.waited
			}
			if w.waited-noneSince >= 300 {
				d.whyFailed = "the " + wf + " run failed and couldn't be re-run"
				return 2, nil
			}
		}
		if st != "unread" {
			last = st
		}
		if w.waited >= minutes*60 {
			switch last {
			case "none":
				d.whyFailed = "the " + wf + " run failed and couldn't be re-run"
				return 2, nil
			case "":
				d.whyFailed = "the " + wf + " run failed, and GitHub didn't say within " + itoa64(minutes) + " minutes whether its re-run started"
				return 3, nil
			}
			d.whyFailed = "the re-run of the " + wf + " run didn't finish within " + itoa64(minutes) + " minutes"
			return 1, nil
		}
		if err := w.tick(st == "unread"); err != nil {
			return 0, err
		}
	}
}

// runOf is gh_run: one workflow run, as {id, status, conclusion, run_attempt, path, html_url}, or nil when GitHub
// didn't give one with an id. gh's words go to the train's log.
func (d *departure) runOf(client *gh.Client, run string) *jsontext.Object {
	answer, err := client.WithStderr(d.dlog()).Run(d.ctx, d.repo, run, d.dlog())
	if err != nil {
		return nil
	}
	r := jsontext.ParseObject([]byte(answer))
	if r == nil || !jsontext.Given(r.Get("id")) {
		return nil
	}
	var o jsontext.Object
	for _, key := range []string{"id", "status", "conclusion", "run_attempt", "path", "html_url"} {
		o.Set(key, r.Get(key))
	}
	return &o
}

// retryEnded is retry_ended: how the train's deploy retry ended, for the report and for a depart that goes on after a
// cut.
func (d *departure) retryEnded(result string) error {
	if result == "failure" {
		d.whyFailed += ", after one more try"
	}
	why := d.whyFailed
	return d.edit(func(st *jsontext.Object) {
		retry, ok := st.Get("deploy_retry").(*jsontext.Object)
		if !ok {
			retry = &jsontext.Object{}
		}
		retry.Set("result", result)
		if result == "success" {
			retry.Set("failure", nil)
		} else {
			retry.Set("failure", why)
		}
		st.Set("deploy_retry", retry)
	})
}

// finishRerun is finish_rerun: wait for the re-run that the train's state has, and note how it ended.
func (d *departure) finishRerun(s *jsontext.Object) (_ bool, err error) {
	defer d.endIfStopped(&err)
	st, err := d.state()
	if err != nil {
		return false, err
	}
	retry := jsontext.Child(st, "deploy_retry")
	rc, err := d.waitRerun(raw(retry.Get("run")), raw(jsontext.Child(s, "deploy").Get("on_merge")), deployMinutes(s))
	if err != nil {
		return false, err
	}
	result := map[int]string{0: "success", 2: "not-started", 3: "unknown"}[rc]
	if result == "" {
		result = "failure"
	}
	if err := d.retryEnded(result); err != nil {
		return false, err
	}
	// CI that was re-run during the first try may have finished only now.
	if raw(or(jsontext.Child(s, "deploy").Get("rerun_failed_ci"), false)) == "true" {
		if now, err := d.state(); err == nil {
			d.rerunFailedCIWithin(60, raw(jsontext.Child(now, "deploy_retry").Get("sha")), "look")
		}
	}
	return rc == 0, nil
}

// waitRunsOver is wait_runs_over: wait until no workflow run that could be deploying is unfinished, by the same runs
// as settleDeploy. False when that isn't so within the timeout. It keeps settleLast up to date.
func (d *departure) waitRunsOver(branch string, since int64, commit string, minutes int64) (_ bool, err error) {
	defer d.endIfStopped(&err)
	w := d.startWait()
	for {
		unread := true
		if runs, err := d.runsSince(branch, since-60, commit); err == nil {
			unread = false
			for _, r := range runs {
				d.settleLast = max(d.settleLast, r.ID)
			}
			if !slices.ContainsFunc(deployRuns(runs), func(r gh.WorkflowRun) bool { return r.Status != "completed" }) {
				return true, nil
			}
		}
		if w.waited >= minutes*60 {
			return false, nil
		}
		if err := w.tick(unread); err != nil {
			return false, err
		}
	}
}

// showsBefore is shows_before: production still shows before, the commit from before the train, and not sha. Asked
// only once.
func (d *departure) showsBefore(s *jsontext.Object, sha, dir, branch, before string) (bool, error) {
	off, err := d.offCommit(raw(deployVerify(s).Get("version_url")), sha, branch, dir, 1)
	if err != nil || off != 0 {
		return false, err
	}
	return strings.Contains(d.versionBody, before) || strings.Contains(d.versionBody, short(before)), nil
}

// deployRetry is deploy_retry: a deploy of sha, begun at since, failed. Try it once more when that is safe: it is
// over, the train had no retry yet, and production still shows the commit from before the train. True only when the
// second try worked. Not for a redeploy, nor when the train is being reverted.
func (d *departure) deployRetry(s *jsontext.Object, sha, dir, branch string, since int64) (bool, error) {
	if !d.deployOver || d.redeploy {
		return false, nil
	}
	st, err := d.state()
	if err != nil {
		return false, err
	}
	if st.Get("reverting") == true || st.Has("deploy_retry") {
		return false, nil
	}
	before := text(st, "before")
	if before == "" {
		return false, nil
	}
	run := d.failedRun
	var r *jsontext.Object
	var jobs any
	what := "running the deploy command"
	if jsontext.Child(s, "deploy").Has("on_merge") {
		if run == "" {
			return false, nil
		}
		if r = d.runOf(d.client, run); r == nil {
			return false, nil
		}
		// One that was re-run already, by hand or by hopper, isn't re-run again.
		if raw(r.Get("status"))+" "+raw(or(r.Get("run_attempt"), json.Number("1"))) != "completed 1" {
			return false, nil
		}
		jobs = d.failedJobs(run)
		what = "re-running the failed jobs"
		if names, ok := jobs.([]any); ok && len(names) > 0 {
			what += " (" + jqJoin(names, ", ") + ")"
		}
	}
	if ok, err := d.showsBefore(s, sha, dir, branch, before); err != nil || !ok {
		return false, err
	}
	if r == nil {
		// Another workflow may still be deploying: two at once could go live in any order. The site is looked at
		// again after the wait, right before the retry. If the branch moved on meanwhile, the caller deploys the
		// newer head instead.
		over, err := d.waitRunsOver(branch, since, sha, deployMinutes(s))
		if err != nil || !over {
			return false, err
		}
		head, err := d.newerHead(branch, sha, dir)
		if err != nil || head != "" {
			return false, err
		}
		if ok, err := d.showsBefore(s, sha, dir, branch, before); err != nil || !ok {
			return false, err
		}
	}
	// Noted first, so that an interrupted depart starts no other retry: the next one waits for the re-run, or looks
	// what came of the command (resumeCommand).
	at := stamp(d.env)
	why := d.whyFailed
	after := d.settleLast
	if err := d.edit(func(st *jsontext.Object) {
		var o jsontext.Object
		o.Set("sha", sha)
		o.Set("why", why)
		o.Set("at", at)
		if r != nil {
			o.Set("run", r.Get("id"))
			o.Set("url", r.Get("html_url"))
		} else {
			o.Set("run", nil)
			o.Set("url", nil)
		}
		o.Set("jobs", jobs)
		o.Set("after", json.Number(itoa64(after)))
		o.Set("result", nil)
		st.Set("deploy_retry", &o)
	}); err != nil {
		return false, err
	}
	d.say("deploying " + short(sha) + " failed (" + why + "), and production still shows " + short(before) + "; " + what + " once more")
	d.logf("hopper: deploying %s failed (%s); %s once more\n", sha, why, what)
	if r != nil {
		if d.client.RunRerun(d.ctx, d.repo, run, d.dlog()) != nil {
			d.logf("hopper: GitHub didn't confirm the re-run of run %s; looking whether it started\n", run)
		}
		if err := d.alive(); err != nil {
			return false, err
		}
		return d.finishRerun(s)
	}
	d.settleAfter = d.settleLast // the first try's run proves nothing about this one
	start := d.now()
	ok, err := d.deploySHA(s, sha, dir)
	if err != nil {
		return false, err
	}
	if !ok {
		if ok, err = d.settleDeploy(s, sha, sha, start, branch, "deploy", deployCommand(s), dir); err != nil {
			return false, err
		}
	}
	if ok {
		return true, d.retryEnded("success")
	}
	return false, d.retryEnded("failure")
}

// failedJobs is gh_run_failed_jobs: the names of the jobs that failed in a run's last attempt, as a JSON list, or nil.
func (d *departure) failedJobs(run string) any {
	answer, err := d.client.RunJobsView(d.ctx, d.repo, run, d.dlog())
	if err != nil {
		return nil
	}
	o := jsontext.ParseObject([]byte(answer))
	jobs, ok := o.Get("jobs").([]any)
	if o == nil || !ok {
		return nil
	}
	names := []any{}
	for _, j := range jobs {
		job, ok := j.(*jsontext.Object)
		if !ok {
			return nil
		}
		if c := job.Get("conclusion"); c == "failure" || c == "timed_out" {
			names = append(names, job.Get("name"))
		}
	}
	return names
}

// retryNoted is retry_noted: how the second try of sha ended, if an interrupted depart got as far as noting it.
func (d *departure) retryNoted(sha string) (*jsontext.Object, error) {
	if d.redeploy {
		return nil, nil
	}
	st, err := d.state()
	if err != nil {
		return nil, err
	}
	retry, ok := st.Get("deploy_retry").(*jsontext.Object)
	if st.Get("reverting") == true || !ok || retry.Get("sha") != sha || retry.Get("result") == nil {
		return nil, nil
	}
	return retry, nil
}

// retryPending is retry_pending: did an interrupted depart start a second try of sha whose end isn't known yet?
func (d *departure) retryPending(sha string) bool {
	if d.redeploy {
		return false
	}
	st, err := d.state()
	if err != nil {
		return false
	}
	retry := jsontext.Child(st, "deploy_retry")
	return st.Get("reverting") != true && retry.Get("sha") == sha && retry.Get("result") == nil
}

// rerunPending is rerun_pending: is that second try a re-run of sha's on-merge run?
func (d *departure) rerunPending(sha string) bool {
	if !d.retryPending(sha) {
		return false
	}
	st, err := d.state()
	return err == nil && jsontext.Child(st, "deploy_retry").Get("run") != nil
}

// resumeCommand is resume_command: an interrupted depart ran the deploy command a second time. Find out what came of
// it before running it again, since its deploy may still be going. 0 when sha is live, 1 when the second try failed or
// running it again isn't safe, 2 when nothing was started and the command can run again.
func (d *departure) resumeCommand(s *jsontext.Object, sha, dir, branch string) (int, error) {
	st, err := d.state()
	if err != nil {
		return 1, err
	}
	retry := jsontext.Child(st, "deploy_retry")
	command := deployCommand(s)
	before := raw(or(st.Get("before"), ""))
	d.settleAfter = 0 // the first try's run proves nothing about the second
	if n, err := parseWhole(raw(or(retry.Get("after"), json.Number("0")))); err == nil {
		d.settleAfter = n
	}
	if commandWorkflow(d.repo, command, branch) != "" {
		d.settleNeed = "own"
	}
	d.whyFailed = ""
	d.say("an interrupted depart ran the deploy command a second time; checking what came of it")
	at, _ := fromDate(retry.Get("at"))
	ok, err := d.settleDeploy(s, sha, sha, at, branch, "deploy", command, dir)
	if err != nil || ok {
		return 0, err
	}
	d.settleNeed = ""
	if !d.settleIdle {
		return 1, nil
	}
	if head, err := d.newerHead(branch, sha, dir); err != nil || head != "" {
		return 1, err
	}
	if before == "" {
		return 1, nil
	}
	if ok, err := d.showsBefore(s, sha, dir, branch, before); err != nil || !ok {
		return 1, err
	}
	return 2, nil
}

// deployCurrent is deploy_current: deploy sha. When that fails but the default branch has moved on and still
// contains sha, the deploy was most likely superseded by the newer push's: deploy (or wait for) the newer head
// instead. It tries again only while the branch keeps moving. A failed deploy.command is believed only after
// settleDeploy has looked. A deploy that failed with the branch unmoved may get one more try (deployRetry). It sets
// deployedSHA.
func (d *departure) deployCurrent(s *jsontext.Object, sha, dir, branch string) (bool, error) {
	target := sha
	command := deployCommand(s)
	for {
		if err := d.edit(func(st *jsontext.Object) { st.Set("deploying", target) }); err != nil {
			return false, err
		}
		d.settleNeed, d.settleAfter, d.settleStale = "", 0, false
		d.deployOver, d.failedRun, d.settleLast = false, "", 0
		if d.redeploy {
			if err := d.beforeRedeploy(s, target, dir, branch); err != nil {
				return false, err
			}
			if commandWorkflow(d.repo, command, branch) != "" {
				d.settleNeed = "own"
			} else if commandDispatches(command) {
				d.settleNeed = "change"
				// The recovery saw production off the train, so whatever shows it now is a change, even when an
				// interrupted redeploy made it.
				if st, err := d.state(); err == nil && raw(or(st.Get("redeploy_off"), false)) == "true" {
					d.settleStale = false
				}
			}
		}
		ok := false
		resumed := 2
		noted, err := d.retryNoted(target)
		if err != nil {
			return false, err
		}
		if noted != nil { // never a third try: go on to the check, or to the revert
			resumed = 0
			if raw(noted.Get("result")) != "success" {
				resumed = 1
				d.whyFailed = raw(or(noted.Get("failure"), "the second try failed too"))
			}
		} else if d.retryPending(target) && !d.rerunPending(target) {
			if resumed, err = d.resumeCommand(s, target, dir, branch); err != nil {
				return false, err
			}
		}
		since := d.now()
		switch {
		case d.rerunPending(target):
			if ok, err = d.finishRerun(s); err != nil {
				return false, err
			}
		case resumed != 2:
			ok = resumed == 0
		default:
			deployed, err := d.deploySHA(s, target, dir)
			if err != nil {
				return false, err
			}
			if deployed {
				ok = true
				// A redeploy has no on-merge run to wait for, and its command may only start one.
				if d.redeploy {
					d.whyFailed = ""
					if ok, err = d.settleDeploy(s, target, "", since, branch, "deploy", command, dir); err != nil {
						return false, err
					}
				}
				break
			}
			head, err := d.newerHead(branch, target, dir)
			if err != nil {
				return false, err
			}
			if head == "" && (d.redeploy || text(jsontext.Child(s, "deploy"), "on_merge") == "") {
				commit := target
				if d.redeploy {
					commit = "" // its earlier runs are old news
					if d.settleNeed == "" && d.settleStale {
						d.settleNeed = "none"
					}
				}
				if ok, err = d.settleDeploy(s, target, commit, since, branch, "deploy", command, dir); err != nil {
					return false, err
				}
			}
		}
		if ok {
			d.deployedSHA = target
			return true, nil
		}
		// An interrupted second try of the command has failed.
		if d.retryPending(target) {
			if err := d.retryEnded("failure"); err != nil {
				return false, err
			}
		}
		head, err := d.newerHead(branch, target, dir)
		if err != nil {
			return false, err
		}
		if head == "" {
			retried, err := d.deployRetry(s, target, dir, branch, since)
			if err != nil {
				return false, err
			}
			if retried {
				d.deployedSHA = target
				return true, nil
			}
			// The branch may have moved during the second try, or the wait for it.
			if head, err = d.newerHead(branch, target, dir); err != nil || head == "" {
				return false, err
			}
		}
		d.say("deploying " + short(target) + " failed (" + d.whyFailed + "), but " + branch + " has moved on to " + short(head) + "; deploying that")
		target = head
	}
}

// deployDone is deploy_done: sha is deployed. So a second try of it whose end an interrupted depart missed has worked.
func (d *departure) deployDone(sha string) error {
	return d.edit(func(st *jsontext.Object) {
		st.Set("deployed", true)
		if retry, ok := st.Get("deploy_retry").(*jsontext.Object); ok && retry.Get("sha") == sha && retry.Get("result") == nil {
			retry.Set("result", "success")
		}
	})
}

// deployVerify is depart_deploy_verify: deploy the train (or the newer commit that holds it) and check production.
// A deploy or a check that fails reverts the train.
func (d *departure) deployVerify() error {
	st, err := d.state()
	if err != nil {
		return err
	}
	s := jsontext.Child(st, "settings")
	m := raw(st.Get("merge"))
	branch := raw(st.Get("default_branch"))
	wt := raw(st.Get("worktree"))
	deployed := raw(or(st.Get("deployed"), false)) == "true"
	d.redeploy = raw(or(st.Get("redeploy"), false)) == "true"
	target := raw(or(st.Get("deploying"), st.Get("merge"))) // a newer head, if an earlier run got that far
	// Not for a redeploy: production may show the commit from the first time.
	if !deployed && !d.redeploy && raw(st.Get("phase")) == "deploy" {
		live, err := d.waitLive(raw(deployVerify(s).Get("version_url")), target, 0, branch, wt)
		if err != nil {
			return err
		}
		if live {
			deployed = true // an interrupted deploy that finished
			if err := d.deployDone(target); err != nil {
				return err
			}
		}
	}
	for {
		if !deployed {
			if err := d.statePhase("deploy"); err != nil {
				return err
			}
			ok, err := d.deployCurrent(s, target, wt, branch)
			if err != nil {
				return err
			}
			if !ok {
				return d.revert("deploy failed: "+d.whyFailed, "deploy")
			}
			target = d.deployedSHA
			if err := d.deployDone(target); err != nil {
				return err
			}
		}
		if err := d.statePhase("verify"); err != nil {
			return err
		}
		ok, err := d.verifySHA(s, target, branch, wt) // the commit deployed, not the merge
		if err != nil {
			return err
		}
		if ok {
			break
		}
		// A deploy that stepped aside for a newer push can also finish without an error.
		if d.versionMissing {
			head, err := d.newerHead(branch, target, wt)
			if err != nil {
				return err
			}
			if head != "" {
				d.say(short(target) + " never went live, but " + branch + " has moved on to " + short(head) + "; deploying that")
				target, deployed = head, false
				if err := d.edit(func(st *jsontext.Object) {
					st.Set("deployed", false)
					st.Set("deploying", head)
				}); err != nil {
					return err
				}
				continue
			}
		}
		return d.revert("verification failed: "+d.whyFailed, "verification")
	}
	live := d.liveSHA
	if err := d.edit(func(st *jsontext.Object) {
		st.Set("verified", true)
		st.Set("live", live)
	}); err != nil {
		return err
	}
	if live == m {
		d.say("train " + d.id + " is live at " + short(m))
	} else {
		d.say("train " + d.id + " is live in " + short(live) + ", a newer commit of " + branch + " that contains " + short(m))
	}
	return nil
}
