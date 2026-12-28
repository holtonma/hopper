package train

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/holtonma/hopper/cli/internal/events"
	"github.com/holtonma/hopper/cli/internal/files"
	"github.com/holtonma/hopper/cli/internal/jsontext"
	"github.com/holtonma/hopper/cli/internal/proc"
)

// markOf is the mark of this session's environment. Tests replace it.
var markOf = func() string { return sessionMark(os.Environ()) }

// problemOf is reviewProblem. Tests replace it: besides a stop, its only error is a git that doesn't answer in a minute.
var problemOf = reviewProblem

// pushCheck is depart_push_check: a train whose revert couldn't be pushed doesn't merge. A pass counts for this
// release head and this session's environment, so a slow hook runs once; the next session may lack its tools.
func (d *departure) pushCheck() error {
	st, err := d.state()
	if err != nil {
		return err
	}
	release := jsontext.Child(st, "release")
	head := text(release, "head")
	// Without a mark, a check that nobody made could count as one.
	mark := markOf()
	if mark == "" {
		return d.fail("train " + d.id + " can't depart: couldn't tell this session from another (see above). It stays open; run hopper train depart " + d.repo + " again.")
	}
	was := jsontext.Child(st, "push_check")
	if was.Get("result") == "ok" && was.Get("head") == head && was.Get("session") == mark {
		return nil
	}
	// The mark first: the log is the train's, and so is the release folder.
	let, err := d.hold("push check")
	if err != nil {
		return err
	}
	logFile := d.dir + "/runs/" + d.id + "/push-check.log"
	if err := os.WriteFile(logFile, nil, 0o666); err != nil {
		let()
		return d.fail("couldn't write " + logFile + ".")
	}
	te := newTrainEnv(d.env, jsontext.Child(st, "settings"))
	rc := d.rehearse(te, text(st, "worktree"), text(st, "base"), head, text(release, "branch"), logFile)
	if err := d.alive(); err != nil {
		let()
		return err // cut off: what it found says nothing
	}
	logged, _ := os.ReadFile(logFile) // what can't be read is only missing from train.log
	if err := d.appendLog(func(out io.Writer) error {
		_, err := out.Write(append([]byte("--- push check\n"), logged...))
		return err
	}); err != nil && d.alive() == nil {
		d.env.Note("couldn't write " + d.log + ".")
	}
	if rc == rehearsalSlow {
		// A hook may still be at work in the release folder, after the mark is gone: as the shell did while it
		// waited for that hook, nothing else may work there. Departures stop, which the gate of assemble and of
		// depart refuses, until the owner starts them again.
		why := "train " + d.id + "'s push check didn't finish within " + spoken(rehearseWithin) + ", and a hook may still be at work in " +
			text(st, "worktree")
		stopped := d.stopDepartures(why, "push-check-slow", jsontext.Child(jsontext.Child(st, "settings"), "notify").Get("push") != false)
		let()
		return d.fail(why + " (see " + logFile + "). " + stopped + " When it has stopped, run hopper train start " + d.repo +
			" and hopper train depart " + d.repo + ". The train stays open.")
	}
	let()
	result := "ok"
	switch rc {
	case 0:
	case 128:
		result = "unreachable"
	default:
		result = "refused"
	}
	at := d.wait.Now().Unix()
	if err := d.edit(func(st *jsontext.Object) {
		before := jsontext.Child(st, "push_check")
		refusals := json.Number("0")
		if result != "ok" {
			n := 0
			if v, ok := before.Get("refusals").(json.Number); ok {
				n, _ = strconv.Atoi(v.String())
			}
			if result == "refused" {
				n++
			}
			refusals = json.Number(strconv.Itoa(n))
		}
		var announced any
		switch result {
		case "refused":
			announced = result
		case "unreachable":
			announced = before.Get("announced")
			if !jsontext.Given(announced) {
				announced = result
			}
		}
		var o jsontext.Object
		o.Set("result", result)
		o.Set("head", head)
		o.Set("session", mark)
		o.Set("at", json.Number(strconv.FormatInt(at, 10)))
		o.Set("refusals", refusals)
		o.Set("announced", announced)
		st.Set("push_check", &o)
	}); err != nil {
		return err
	}
	if result == "ok" {
		return nil
	}
	var why, next string
	if result == "refused" {
		why = "its revert couldn't be pushed from this session"
		next = "Fix the hook, key or tool it names, then run hopper train depart " + d.repo
	} else {
		why = "git couldn't reach origin to check that its revert could be pushed"
		next = "Check the network and this session's access to origin, then run hopper train depart " + d.repo
	}
	// Once for each kind of trouble; an outage that the owner let pass must not hide a refusal.
	if now, err := d.state(); err == nil && text(was, "announced") != jsontext.Text(jsontext.Child(now, "push_check").Get("announced")) {
		notify := jsontext.Child(jsontext.Child(st, "settings"), "notify").Get("push") != false
		_, pr := releasePR(st)
		d.event(events.Event{Kind: "push-refused", Repo: d.repo, Ref: d.repo + "#" + pr, Text: next + ". Train " + d.id + " can't depart: " + why,
			Train: d.id, Notify: &notify})
	}
	var lines bytes.Buffer
	fmt.Fprintf(&lines, "hopper: the last lines of %s:\n", logFile)
	for _, line := range lastLinesOf(string(logged), 20) {
		lines.WriteString("  " + line + "\n")
	}
	_, _ = d.env.Stderr.Write(lines.Bytes())
	return d.fail("train " + d.id + " can't depart: " + why + ". It stays open. " + next + ". If the fix is a commit on " + text(st, "default_branch") +
		" (the settings' env, say), run hopper train abandon " + d.repo + " " + d.id + " and assemble a new train instead.")
}

// lastLinesOf is tail -n N: the last lines of a text.
func lastLinesOf(text string, n int) []string {
	if text == "" {
		return nil
	}
	lines := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	return lines[max(0, len(lines)-n):]
}

// rehearse is rehearse_revert: could a revert of this train be committed and pushed from here? It does what the
// revert does, hooks, signing and all, but pushes with --dry-run. 0 yes, 1 no, 128 origin can't be reached.
func (d *departure) rehearse(train *trainEnv, dir, base, head, branch, logFile string) int {
	log, err := os.OpenFile(logFile, os.O_WRONLY|os.O_APPEND, 0o666)
	if err != nil {
		return 1
	}
	defer func() { _ = log.Close() }()
	// The shell waited for a hook however long it took. A git here may take rehearseWithin; one that doesn't finish
	// in that time may have left a hook at work in the folder, so nothing is cleaned up after it.
	slowEnv := *train
	slowEnv.within = rehearseWithin
	te := &slowEnv
	slow := false
	mind := func(err error) error {
		if errors.Is(err, proc.ErrTimeout) {
			slow = true
		}
		return err
	}
	b := "revert/" + d.id
	// The clean-up runs also after Ctrl-C, unless the depart process is gone.
	quiet := context.WithoutCancel(d.ctx)
	// tidy runs a git of the clean-up. It is false when that git didn't finish: then nothing more is done.
	tidy := func(out io.Writer, args ...string) bool {
		return mind(te.gitIn(quiet, dir, out, args...)) == nil || !slow
	}
	over := func() int { // what a git that didn't finish leaves: the folder is the hook's, or another command's
		if !d.parentHolds() {
			return 1
		}
		return rehearsalSlow
	}
	// A revert that was cut off would stop git switch.
	if !tidy(nil, "revert", "--quit") || !tidy(log, "reset", "-q", "--hard") {
		return over()
	}
	rc := 1
	// The merge as GitHub would make it, then its revert.
	m, err := te.gitAnswer(d.ctx, dir, log, "commit-tree", "-p", base, "-p", head, "-m", "Rehearsal of train "+d.id, head+"^{tree}")
	if mind(err) == nil && mind(te.gitIn(d.ctx, dir, log, "switch", "-q", "--discard-changes", "--no-track", "-C", b, m)) == nil &&
		mind(te.gitIn(d.ctx, dir, log, "revert", "-m", "1", "--no-edit", m)) == nil &&
		// What is pushed is the release head: its diff from the default branch is the train's files, as the real
		// revert's is, so hooks limited to changed files run. The branch has no upstream, which hook managers
		// would compare it with.
		mind(te.gitIn(d.ctx, dir, log, "switch", "-q", "--discard-changes", "--no-track", "-C", b, head)) == nil {
		for i := 1; i <= 4; i++ {
			rc = exitCode(mind(te.origin(d.ctx, dir, log, "push", "--dry-run", "-q", "origin", b)))
			if slow || rc != 128 || i == 4 || d.wait.Sleep(d.ctx, time.Duration(d.pollSeconds()*i)*time.Second) != nil {
				break
			}
		}
	}
	if slow || !d.parentHolds() {
		return over() // the release folder may be another command's by now
	}
	if !tidy(nil, "revert", "--quit") || !tidy(nil, "reset", "-q", "--hard") || !tidy(nil, "switch", "-q", "--discard-changes", branch) {
		return over()
	}
	if now, err := gitHead(quiet, dir, rehearseWithin); errors.Is(err, proc.ErrTimeout) {
		return over()
	} else if err != nil || now == b {
		if !tidy(nil, "switch", "-q", "--discard-changes", "--detach", head) {
			return over()
		}
	}
	if !tidy(nil, "branch", "-q", "-D", b) {
		return over()
	}
	if rc == 0 || rc == 128 {
		return rc
	}
	return 1
}

// stopDepartures is write_stop and its stopped event, as depart writes them when it stops a repo itself. It says
// what came of it, for the message.
func (d *departure) stopDepartures(why, code string, notify bool) string {
	file := d.dir + "/stop"
	if files.Publish(file, why+"\n"+stamp(d.env)+"\n") != nil {
		return "Departures couldn't be stopped; run hopper train stop " + d.repo + " now."
	}
	var more jsontext.Object
	more.Set("reason", code)
	d.event(events.Event{Kind: "stopped", Repo: d.repo, Text: "departures stopped: " + why, Train: d.id, Notify: &notify, More: &more})
	return "Departures for " + d.repo + " are stopped."
}

// rehearseWithin is how long a git of the push check may take: its hooks can be slow, and the shell waited for them.
// Tests make it short.
var rehearseWithin = 24 * time.Hour

// spoken is a time as a message says it: "24 hours", or Go's own form when it isn't whole hours.
func spoken(t time.Duration) string {
	if t >= time.Hour && t%time.Hour == 0 {
		return strconv.Itoa(int(t/time.Hour)) + " hours"
	}
	return t.String()
}

// rehearsalSlow is what rehearse gives when a git didn't finish in rehearseWithin.
const rehearsalSlow = -1

// gitHead is `git -C dir symbolic-ref -q --short HEAD`, with hopper's own environment, given within to finish.
func gitHead(ctx context.Context, dir string, within time.Duration) (string, error) {
	out, err := proc.Run(ctx, proc.Cmd{Name: "git", Args: []string{"-C", dir, "symbolic-ref", "-q", "--short", "HEAD"}, Timeout: within})
	return strings.TrimSpace(string(out)), err
}

// exitCode is a git's exit code: 0, its own, or 1 when it didn't end by itself.
func exitCode(err error) int {
	if err == nil {
		return 0
	}
	if code, ok := proc.ExitCode(err); ok {
		return code
	}
	return 1
}

// pollSeconds is POLL_SECONDS: how long the pauses between tries grow. Tests set it to 0.
func (d *departure) pollSeconds() int {
	if n, err := strconv.Atoi(d.env.Getenv("HOPPER_POLL_SECONDS")); err == nil && n >= 0 {
		return n
	}
	return 30
}

// review is depart_review: a train with a review ID departs only with a SHIP of its whole diff at its head.
func (d *departure) review() error {
	// No review ID means no review, so a failed read must not look like one.
	unread := d.fail("couldn't read whether train " + d.id + " needs a review; run hopper train depart " + d.repo + " again.")
	text0, err := os.ReadFile(d.file)
	if err != nil {
		return unread
	}
	st := jsontext.ParseObject(text0)
	if st == nil || !onlyOne(text0) {
		return unread
	}
	rid := text(st, "review_id")
	if rid == "" {
		return nil
	}
	if err := d.statePhase("review"); err != nil {
		return err
	}
	first := ""
	of := reviewed{repo: d.repo, head: text(jsontext.Child(st, "release"), "head"), branch: text(st, "default_branch"), checkout: text(st, "worktree")}
	for _, dir := range reviewDirs(d.env, rid) {
		why, err := problemOf(d.ctx, dir, of)
		switch {
		case errors.Is(err, errNoCheckout):
			why = noCheckoutOf + d.repo
		case err != nil:
			d.env.Note(err.Error() + ".") // as train-review-problem said it
			why = "couldn't check the review"
		}
		if why == "" {
			d.keepFindings(dir)
			return nil
		}
		if first == "" {
			first = why
		}
	}
	if err := d.alive(); err != nil {
		return err
	}
	if first == "" {
		first = "no review found"
	}
	return d.fail("review train " + d.id + " first (rex-pair review ID " + rid + "): " + first + ".")
}

// onlyOne says whether a text holds one JSON value and nothing after it, as jq -s read it.
func onlyOne(text []byte) bool {
	dec := json.NewDecoder(bytes.NewReader(text))
	var v any
	if dec.Decode(&v) != nil {
		return false
	}
	return dec.Decode(&v) == io.EOF
}

// keepFindings is keep_findings: the findings of the reviews in run dir, which depart has just accepted, go into the
// train's state. It never fails a departure: what can't be read or written is a note on stderr.
func (d *departure) keepFindings(dir string) {
	st, err := d.state()
	if err != nil {
		return
	}
	found := findingsOf(dir, st, d.env.Getenv("HOME"), d.env.Note)
	if err := d.edit(func(st *jsontext.Object) { st.Set("findings", found) }); err != nil && d.alive() == nil {
		d.env.Note(err.Error())
	}
}
