package train

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/holtonma/hopper/cli/internal/files"
	"github.com/holtonma/hopper/cli/internal/gh"
	"github.com/holtonma/hopper/cli/internal/jsontext"
	"github.com/holtonma/hopper/cli/internal/refs"
	"github.com/holtonma/hopper/cli/internal/run"
	"github.com/holtonma/hopper/cli/internal/trainstate"
)

// A train's report, runs/<id>/report.md: what shipped (or failed), the PRs, each car PR's verification steps, and the
// follow-ups. It was write_report, refresh_report, report_head and followups_section in lib/hopper: depart still
// writes it there through train-write-report, and train followups writes it again here.

// RunWriteReport is train-write-report OWNER/REPO ID [--refresh], for depart in shell: write_report, or with
// --refresh refresh_report. It never fails a departure: what can't be written is a note on stderr.
func RunWriteReport(ctx context.Context, args []string, env run.Env) int {
	refresh := len(args) == 3 && args[2] == "--refresh"
	if !(len(args) == 2 || refresh) || !refs.ValidRepo(args[0]) || !trainID.MatchString(args[1]) {
		return env.Fail(run.Usage, "usage: train-write-report OWNER/REPO ID [--refresh]")
	}
	state, err := env.StateDir()
	if err != nil {
		return env.Fail(run.Error, err.Error()+".")
	}
	repo := jsontext.Lower(args[0])
	r := &reports{ctx: ctx, env: env, client: gh.New(env), repo: repo, dir: state + "/trains/" + repo}
	if refresh {
		r.refresh(args[1])
	} else {
		r.write(args[1])
	}
	return run.OK
}

// reports writes the reports of a repo's trains.
type reports struct {
	ctx    context.Context
	env    run.Env
	client *gh.Client
	repo   string
	dir    string // the repo's folder in the trains folder
}

func (r *reports) file(id string) string { return r.dir + "/runs/" + id + "/report.md" }

// state is the train's state, or nil.
func (r *reports) state(id string) *jsontext.Object {
	return trainstate.ReadObject(r.dir + "/runs/" + id + "/state.json")
}

// publish writes a report all at once.
func (r *reports) publish(file, text string) {
	if files.Publish(file, text) != nil {
		r.env.Note("couldn't write the report " + file + ".")
	}
}

// write is write_report: the head, each car PR's verification steps from GitHub, and the follow-ups.
func (r *reports) write(id string) {
	st := r.state(id)
	var b strings.Builder
	for _, line := range reportHead(st) {
		b.WriteString(line + "\n")
	}
	b.WriteString("\n## Your verification steps\n")
	for _, v := range listOf(st, "cars") {
		car := objectOf(v)
		fmt.Fprintf(&b, "\n### %s\n\n", jsontext.Text(car.Get("pr")))
		b.WriteString(verificationSteps(r.body(car)))
	}
	for _, line := range followupsSection(st) {
		b.WriteString(line + "\n")
	}
	r.publish(r.file(id), b.String())
}

// body is a car PR's description, or "" when GitHub can't give it.
func (r *reports) body(car *jsontext.Object) string {
	number := int(whole(car.Get("number")))
	answer, err := r.client.PullState(r.ctx, r.repo, number)
	if err != nil {
		return ""
	}
	pull := jsontext.ParseObject([]byte(answer))
	if pull == nil || !jsontext.Given(pull.Get("body")) {
		return ""
	}
	return strings.TrimRight(jsontext.Text(pull.Get("body")), "\n")
}

var heading = regexp.MustCompile(`^#+ `)

// verificationSteps is the section of a PR's description whose heading says verif, up to the next heading, without
// the blank lines it starts with: each line with its line end.
func verificationSteps(body string) string {
	var b strings.Builder
	on, started := false, false
	for _, line := range strings.Split(body, "\n") {
		if heading.MatchString(line) {
			if on {
				break
			}
			if strings.Contains(strings.ToLower(line), "verif") {
				on = true
				continue
			}
		}
		if !on || (!started && line == "") {
			continue
		}
		started = true
		b.WriteString(line + "\n")
	}
	return b.String()
}

const stepsHeading = "## Your verification steps"

// refresh is refresh_report: the head again after the train's state changed, without asking GitHub. The verification
// steps and what follows them stay as they are. Nothing when there is no report.
func (r *reports) refresh(id string) {
	file := r.file(id)
	text, err := os.ReadFile(file)
	if err != nil {
		return
	}
	at := -1
	for start := 0; start < len(text); {
		end := strings.IndexByte(string(text[start:]), '\n')
		line := string(text[start:])
		if end >= 0 {
			line = line[:end]
		}
		if line == stepsHeading {
			at = start
			break
		}
		if end < 0 {
			break
		}
		start += end + 1
	}
	if at < 0 {
		return
	}
	var b strings.Builder
	for _, line := range reportHead(r.state(id)) {
		b.WriteString(line + "\n")
	}
	b.WriteString("\n")
	b.Write(text[at:])
	r.publish(file, b.String())
}

// followups is report_followups: the report with its follow-ups written again. They are its last section, and no
// line above it can be its heading. A report that isn't there is written whole.
func (r *reports) followups(id string) {
	file := r.file(id)
	if !trainstate.IsFile(file) {
		r.write(id)
		return
	}
	text, err := os.ReadFile(file)
	if err != nil {
		r.env.Note("couldn't write the report " + file + ".")
		return
	}
	var b strings.Builder
	blank := ""
	lines := strings.Split(string(text), "\n")
	if strings.HasSuffix(string(text), "\n") {
		lines = lines[:len(lines)-1]
	}
	for _, line := range lines {
		if line == "## Follow-ups" {
			break
		}
		if line == "" {
			blank += "\n"
			continue
		}
		b.WriteString(blank + line + "\n")
		blank = ""
	}
	for _, line := range followupsSection(r.state(id)) {
		b.WriteString(line + "\n")
	}
	r.publish(file, b.String())
}

// followupsSection is the last section of a shipped train's report: nothing without findings.
func followupsSection(st *jsontext.Object) []string {
	findings := listOf(st, "findings")
	if st == nil || st.Get("status") != "shipped" || len(findings) == 0 {
		return nil
	}
	out := []string{"", "## Follow-ups", "", "The review found these and let the train ship.", ""}
	pending := false
	for _, v := range findings {
		f := objectOf(v)
		issue := "not filed yet"
		if jsontext.Given(f.Get("issue")) {
			issue = jsontext.Text(f.Get("issue"))
		}
		out = append(out, "- "+issue+" ("+jqJoin(append([]any{f.Get("severity")}, listOf(f, "cars")...), ", ")+"): "+jsontext.Text(f.Get("title")))
		pending = pending || f.Get("queued") != true
	}
	if pending {
		out = append(out, "", "To file them, run: `hopper train followups "+jsontext.Text(st.Get("repo"))+" "+jsontext.Text(st.Get("id"))+"`")
	}
	return out
}

// ---- the head of the report

// objectOf is a value as an object: an empty one when it isn't one.
func objectOf(v any) *jsontext.Object {
	if o, ok := v.(*jsontext.Object); ok {
		return o
	}
	return &jsontext.Object{}
}

// listOf is a list in an object, or none.
func listOf(o *jsontext.Object, key string) []any {
	if o == nil {
		return nil
	}
	list, _ := o.Get(key).([]any)
	return list
}

// jqJoin is jq's join: null is empty, and other values that aren't text are as JSON.
func jqJoin(list []any, sep string) string {
	texts := make([]string, 0, len(list))
	for _, v := range list {
		if v == nil {
			texts = append(texts, "")
		} else {
			texts = append(texts, jsontext.Text(v))
		}
	}
	return strings.Join(texts, sep)
}

// first7 is jq's .[:7] of a text, as it goes into a string: null stays null.
func first7(v any) string {
	s, ok := v.(string)
	if !ok {
		return jsontext.Text(v)
	}
	runes := []rune(s)
	return string(runes[:min(7, len(runes))])
}

// equal is jq's == for the values a train's state holds.
func equal(a, b any) bool {
	na, aok := a.(json.Number)
	nb, bok := b.(json.Number)
	if aok && bok {
		x, errA := strconv.ParseFloat(string(na), 64)
		y, errB := strconv.ParseFloat(string(nb), 64)
		return errA == nil && errB == nil && x == y
	}
	return jsontext.Compact(a) == jsontext.Compact(b)
}

// greater is jq's a > b for a number b: null and false come before every number.
func greater(a any, b float64) bool {
	n, ok := a.(json.Number)
	if !ok {
		_, isText := a.(string)
		_, isObject := a.(*jsontext.Object)
		_, isList := a.([]any)
		return isText || isObject || isList // they come after numbers
	}
	x, err := strconv.ParseFloat(string(n), 64)
	return err == nil && x > b
}

// took is a span of seconds, as the report says it.
func took(s int64) string {
	switch {
	case s < 60:
		return fmt.Sprintf("%ds", s)
	case s < 3600:
		return fmt.Sprintf("%dm %ds", s/60, s%60)
	}
	return fmt.Sprintf("%dh %dm", s/3600, s%3600/60)
}

// fromDate is jq's fromdateiso8601.
func fromDate(v any) (int64, bool) {
	s, ok := v.(string)
	if !ok {
		return 0, false
	}
	t, err := time.Parse("2006-01-02T15:04:05Z", s)
	if err != nil {
		return 0, false
	}
	return t.Unix(), true
}

// head builds the lines of a report's head.
type head struct {
	st    *jsontext.Object
	lines []string
}

func (h *head) add(lines ...string)    { h.lines = append(h.lines, lines...) }
func (h *head) get(key string) any     { return h.st.Get(key) }
func (h *head) text(key string) string { return jsontext.Text(h.st.Get(key)) }
func (h *head) given(key string) bool  { return jsontext.Given(h.st.Get(key)) }

// reportHead is the report up to the verification steps, from a train's state: nothing without one. A time in its
// stops that isn't one ends it there, as jq did.
func reportHead(st *jsontext.Object) []string {
	if st == nil {
		return nil
	}
	h := &head{st: st}
	h.top()
	if !h.stops() {
		return h.lines
	}
	h.reruns()
	h.retry()
	h.flaky()
	h.add("", "## Cars", "")
	for _, v := range listOf(st, "cars") {
		c := objectOf(v)
		h.add("- " + jsontext.Text(c.Get("pr")) + " (item " + jsontext.Text(c.Get("item")) + "): " + jsontext.Text(c.Get("title")))
	}
	if bumped := listOf(st, "bumped"); len(bumped) > 0 {
		h.add("", "## Bumped", "")
		for _, v := range bumped {
			b := objectOf(v)
			reason, _, _ := strings.Cut(jsontext.Text(b.Get("reason")), "\n")
			h.add("- " + jsontext.Text(b.Get("pr")) + ": " + reason)
		}
	}
	return h.lines
}

// top is the list at the head, and what to do next.
func (h *head) top() {
	only := jsontext.Child(jsontext.Child(h.st, "settings"), "deploy").Get("none") == true
	repo, id, def := h.text("repo"), h.text("id"), h.text("default_branch")
	h.add("# Train "+id+" of "+repo+": "+h.text("status"), "")
	if only {
		h.add("- Merge-only: nothing is deployed. Shipped means merged, with green checks on " + def)
	}
	h.add("- Release PR: " + jsontext.Text(jsontext.Child(h.st, "release").Get("url")))
	if h.given("merge") {
		h.add("- Merge commit: " + h.text("merge"))
	}
	if h.get("live") != nil && !equal(h.get("live"), h.get("merge")) {
		h.add("- Live commit: " + h.text("live") + " (newer, and contains the merge)")
	}
	if h.get("checked") != nil && !equal(h.get("checked"), h.get("merge")) {
		h.add("- Checked commit: " + h.text("checked") + " (newer, and contains the merge)")
	}
	h.add("- Assembled: " + h.text("created"))
	for _, line := range []struct{ key, label string }{{"merged_at", "Merged"}, {"shipped_at", "Shipped"}, {"failure", "Failure"}} {
		if h.given(line.key) {
			h.add("- " + line.label + ": " + h.text(line.key))
		}
	}
	if reused, ok := h.get("checks_reused").(*jsontext.Object); ok {
		tests, ci := jsontext.Given(reused.Get("tests")), jsontext.Given(reused.Get("ci"))
		if tests || ci {
			var what []string
			if tests {
				what = append(what, "the train's tests")
			}
			if ci {
				what = append(what, "the checks of its PR")
			}
			h.add("- Not tested again: " + strings.Join(what, " and ") + "; " + reusedText(reused))
		}
	}
	switch {
	case h.given("revert_pr"):
		merged := " (not merged)"
		if h.given("revert_merge") {
			merged = " (merged " + first7(h.get("revert_merge")) + ")"
		}
		h.add("- Revert PR: #" + h.text("revert_pr") + merged)
	case h.given("revert_merge"):
		h.add("- Reverted in: " + h.text("revert_merge"))
	}
	owed := listOf(h.st, "unreturned")
	has := func(list []any, n any, key string) bool {
		for _, v := range list {
			o, isObject := v.(*jsontext.Object)
			if key != "" && isObject && equal(o.Get(key), n) || key == "" && equal(v, n) {
				return true
			}
		}
		return false
	}
	for _, rv := range listOf(h.st, "reverted_cars") {
		r := objectOf(rv)
		for _, cv := range listOf(h.st, "cars") {
			c := objectOf(cv)
			if !equal(c.Get("number"), r.Get("number")) {
				continue
			}
			var then string
			switch {
			case c.Get("kind") != "issue":
				then = "a new PR has to bring it back"
			case has(owed, r.Get("number"), "number"):
				then = "it goes back to its lane"
			case has(listOf(h.st, "returned"), r.Get("number"), ""):
				then = "it is back in its lane"
			default:
				then = "a later train shipped its item"
			}
			h.add("- Reverted by hand: " + jsontext.Text(c.Get("pr")) + ", in " + first7(r.Get("by")) + "; " + then)
		}
	}
	for _, ov := range owed {
		o := objectOf(ov)
		for _, cv := range listOf(h.st, "cars") {
			c := objectOf(cv)
			if equal(c.Get("number"), o.Get("number")) {
				h.add("- Not back in its lane yet: " + jsontext.Text(c.Get("item")) + " (" + jsontext.Text(c.Get("pr")) + "). `hopper train depart " + repo + "` tries again")
			}
		}
	}
	depart := "`hopper train depart " + repo + " --train " + id
	if h.given("unchecked") {
		h.add("- Checks: "+h.text("unchecked"), "", "## What next", "",
			"The train is merged, and its checks on "+def+" prove nothing. Either:", "",
			"- "+h.text("unchecked_fix")+", then `hopper train start "+repo+"` and `hopper train depart "+repo+"`, or",
			"- revert it: "+depart+" --revert`")
	}
	status, unreverted := h.get("status"), h.get("revert_merge") == nil
	if only && status == "revert-failed" && unreverted {
		h.add("", "## What next", "", def+" still holds the train. Either:", "",
			"- fix the revert PR and try again: "+depart+" --revert`, or",
			"- if you reverted it by hand, record that: "+depart+"`")
	}
	if !only && (status == "reverted" || status == "revert-failed") && unreverted {
		h.add("", "## What next", "")
		if status == "revert-failed" {
			h.add("Production could not be shown back on a good commit. When nothing is deploying any more, check it again: "+depart+"`.", "")
		}
		h.add(def+" still holds the train. Either:", "",
			"- revert it: "+depart+" --revert`, or",
			"- put it back: `hopper train start "+repo+"`, then "+depart+" --redeploy`")
	}
}

// stops lists the stops in the order the train came to them. Each lasts until the next one, the last until the train
// ended, and merge until it merged: a redeploy may be days later. false: a time isn't one.
func (h *head) stops() bool {
	stops, _ := h.get("stops").(*jsontext.Object)
	if stops == nil || len(stops.Keys()) == 0 {
		return true
	}
	h.add("", "## Stops", "")
	keys := stops.Keys()
	for i, key := range keys {
		value := stops.Get(key)
		var end any
		if key == "merge" {
			end = h.get("merged_at")
		}
		for _, next := range []func() any{
			func() any {
				if i+1 < len(keys) {
					return stops.Get(keys[i+1])
				}
				return nil
			},
			func() any { return h.get("shipped_at") },
			func() any { return h.get("failed_at") },
		} {
			if !jsontext.Given(end) {
				end = next()
			}
		}
		if !jsontext.Given(end) {
			h.add("- " + key + ": from " + jsontext.Text(value))
			continue
		}
		to, ok := fromDate(end)
		from, ok2 := fromDate(value)
		if !ok || !ok2 {
			return false
		}
		h.add("- " + key + ": " + took(max(to-from, 0)) + " (from " + jsontext.Text(value) + ")")
	}
	return true
}

// reruns is the section on CI re-runs.
func (h *head) reruns() {
	reruns := listOf(h.st, "ci_reruns")
	if len(reruns) == 0 {
		return
	}
	h.add("", "## CI re-runs", "")
	for _, v := range reruns {
		r := objectOf(v)
		line := "- " + jqJoin(listOf(r, "checks"), ", ") + " failed on " + first7(r.Get("sha")) + " (" + jsontext.Text(r.Get("url")) + "/attempts/1). "
		result := r.Get("result")
		switch {
		case !jsontext.Given(r.Get("started")):
			if greater(r.Get("refused"), 0) && !jsontext.Given(r.Get("pending")) {
				line += "GitHub refused to re-run the failed jobs."
			} else {
				line += "It isn't known whether the failed jobs were re-run."
			}
		case result == nil:
			line += "The failed jobs were re-run once, and hadn't finished when the deploy ended."
		case result == "success":
			line += "The failed jobs were re-run once and passed."
		case result == "failure":
			line += "The failed jobs were re-run once and failed again"
			if again := listOf(r, "failed_again"); len(again) > 0 {
				line += ": " + jqJoin(again, ", ") + "."
			} else {
				line += "."
			}
		default:
			line += "The failed jobs were re-run once, and that ended as " + jsontext.Text(result) + "."
		}
		line += map[any]string{
			"yes":         " The deploy gave up while its run still waited, so depart cancelled that run: a re-run that passed later couldn't deploy the train after its rollback.",
			"finished":    " The deploy gave up while its run still waited, but that run ended by itself or before the cancel took effect.",
			"unconfirmed": " The deploy gave up while its run still waited, and depart asked GitHub to cancel that run but didn't see it stop: check that it didn't deploy the train after its rollback.",
			"failed":      " The deploy gave up while its run still waited, and depart couldn't cancel that run: check that it didn't deploy the train after its rollback.",
		}[cancelKey(r.Get("deploy_cancel"))]
		if equal(r.Get("sha"), h.get("merge")) {
			whose := "release"
			if reused, ok := h.get("checks_reused").(*jsontext.Object); ok && jsontext.Given(reused.Get("ci")) {
				whose = "car's"
			}
			line += " The same code passed CI on the " + whose + " PR, so the check is probably unreliable: fix it."
		}
		h.add(line)
	}
}

// cancelKey is deploy_cancel as a key of the texts above: only text can be one.
func cancelKey(v any) any {
	if s, ok := v.(string); ok {
		return s
	}
	return nil
}

// retry is the section on a deploy that was tried again.
func (h *head) retry() {
	r, ok := h.get("deploy_retry").(*jsontext.Object)
	if !ok {
		return
	}
	h.add("", "## Deploy retry", "",
		"- Deploying "+first7(r.Get("sha"))+" failed ("+jsontext.Text(r.Get("why"))+"), and production still showed "+first7(h.get("before"))+", from before the train.")
	ran := jsontext.Given(r.Get("run"))
	if ran {
		jobs := "not known"
		if list := listOf(r, "jobs"); len(list) > 0 {
			jobs = jqJoin(list, ", ")
		}
		h.add("- Failed jobs: " + jobs + " (" + jsontext.Text(r.Get("url")) + "/attempts/1)")
	}
	result := r.Get("result")
	var line string
	switch {
	case result == "not-started":
		line = "The failed jobs couldn't be re-run."
	case ran && result != "success" && result != "failure":
		line = "A re-run of the failed jobs was asked for once; whether it started and how it ended isn't known."
	default:
		line = "The deploy command was run once more"
		if ran {
			line = "The failed jobs were re-run once"
		}
		switch result {
		case "success":
			line += " and that worked."
		case "failure":
			line += ", and the deploy failed again."
		default:
			line += "; how that ended isn't known."
		}
	}
	h.add("- " + line)
}

// flaky is the section on tests that failed once and passed when they ran again.
func (h *head) flaky() {
	flaky := listOf(h.st, "flaky_tests")
	if len(flaky) == 0 {
		return
	}
	h.add("", "## Flaky tests", "", "These failed once in the train's tests and passed when they ran again on their own. Fix them.", "")
	for _, v := range flaky {
		f := objectOf(v)
		for _, t := range listOf(f, "tests") {
			h.add("- " + jsontext.Text(t) + " (with " + jsontext.Text(f.Get("with")) + ")")
		}
	}
}
