package train

import (
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/holtonma/hopper/cli/internal/events"
	"github.com/holtonma/hopper/cli/internal/files"
	"github.com/holtonma/hopper/cli/internal/jsontext"
)

// ci is depart_ci: the release PR's required checks must be green at its head, unless the car's are of the same
// tree. A train whose CI failed is counted against each car, and a car at the limit is bumped; then it is abandoned.
func (d *departure) ci() error {
	st, err := d.state()
	if err != nil {
		return err
	}
	if err := d.statePhase("ci"); err != nil {
		return err
	}
	_, pr := releasePR(st)
	// The gate has just seen that the car's checks are green at its head.
	if reuseCI(d.ctx, d.client, d.env, d.repo, d.id, d.file) {
		reused := jsontext.Child(st, "checks_reused")
		if raw(reused.Get("ci")) == "true" { // as `jq -r .checks_reused.ci` printed it
			return nil
		}
		if err := d.edit(func(st *jsontext.Object) {
			r, ok := st.Get("checks_reused").(*jsontext.Object)
			if !ok {
				r = &jsontext.Object{}
			}
			r.Set("ci", true)
			st.Set("checks_reused", r)
		}); err != nil {
			return err
		}
		quiet := false
		d.event(events.Event{Kind: "reused", Repo: d.repo, Ref: d.repo + "#" + pr,
			Text: "train " + d.id + " didn't wait for the checks of its PR; " + reusedText(reused), Train: d.id, Notify: &quiet})
		d.say("train " + d.id + " doesn't wait for the checks of its PR; " + reusedText(reused))
		return nil
	}
	ciSet := jsontext.Child(d.set, "ci")
	minutes := 60
	if v := ciSet.Get("timeout_minutes"); jsontext.Given(v) {
		minutes, _ = strconv.Atoi(jsontext.Text(v))
	}
	why, err := d.waitCI(pr, ciSet, minutes, text(jsontext.Child(st, "release"), "head"))
	if err != nil {
		return err
	}
	if why == "" {
		return d.edit(func(st *jsontext.Object) {
			if r, ok := st.Get("checks_reused").(*jsontext.Object); ok {
				r.Set("ci", false)
			}
		})
	}
	// Count a failed train against each car, bump those at the limit and abandon the train: one write, under this
	// process's own mark from the first count on, so a mark that can't be had counts nothing.
	let, err := d.hold("CI failure")
	if err != nil {
		return err
	}
	defer let()
	limit := 2
	if v := jsontext.Child(d.set, "trains").Get("bump_after_failed"); jsontext.Given(v) {
		limit, _ = strconv.Atoi(jsontext.Text(v))
	}
	d.notify = jsontext.Child(d.set, "notify").Get("push") != false
	file := d.dir + "/failures"
	cars, _ := st.Get("cars").([]any)
	for _, c := range cars {
		car, _ := c.(*jsontext.Object)
		pr := text(car, "pr")
		n, err := d.countFailure(file, pr)
		if err != nil {
			return err
		}
		if n >= limit {
			reason := fmt.Sprintf("%s was in %d trains whose CI failed (last: %s). Bring the branch up to date with the default branch (merge it in), "+
				"check CI on its own PR, audit again, and mark it In review again.", pr, n, why)
			if err := d.alive(); err != nil {
				return err
			}
			if err := d.bumpFrom(d.id, car, reason, reason, "train-ci", nil); err != nil {
				return err
			}
			if err := d.forget(file, pr); err != nil {
				return err
			}
		}
	}
	if err := d.abandonNow(why, "ci"); err != nil {
		return err
	}
	return d.fail("train " + d.id + " abandoned: " + why + ".")
}

// failureLines reads the failures file: "PR N" lines. A missing one is empty.
func failureLines(file string) ([]string, error) {
	text, err := os.ReadFile(file)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil || len(text) == 0 {
		return nil, err
	}
	return strings.Split(strings.TrimSuffix(string(text), "\n"), "\n"), nil
}

// writeFailures puts the lines of one PR last, or none: the others stay as they were.
func (d *departure) writeFailures(file, pr string, last string) error {
	lines, err := failureLines(file)
	if err != nil {
		return d.fail("couldn't read " + file + ".")
	}
	lines = slices.DeleteFunc(lines, func(l string) bool { f := strings.Fields(l); return len(f) > 0 && f[0] == pr })
	if last != "" {
		lines = append(lines, last)
	}
	out := strings.Join(lines, "\n")
	if len(lines) > 0 {
		out += "\n"
	}
	if err := d.alive(); err != nil {
		return err
	}
	if files.Publish(file, out) != nil {
		return d.fail("couldn't write " + file + ".")
	}
	return nil
}

// countFailure adds one failed train to a car's count and returns it.
func (d *departure) countFailure(file, pr string) (int, error) {
	lines, err := failureLines(file)
	if err != nil {
		return 0, d.fail("couldn't read " + file + ".")
	}
	n := 0
	for _, l := range lines {
		if f := strings.Fields(l); len(f) > 1 && f[0] == pr {
			n, _ = strconv.Atoi(f[1])
		}
	}
	n++
	return n, d.writeFailures(file, pr, pr+" "+strconv.Itoa(n))
}

// forget takes a car out of the count, once it was bumped.
func (d *departure) forget(file, pr string) error { return d.writeFailures(file, pr, "") }

// ---- waiting, as the shell counted it

// pollMax is POLL_MAX: more seconds than this for one poll means that the machine slept.
const pollMax = 300

// waiter is wait_start and wait_tick: every wait counts awake time. The time a poll took counts too, since reads
// that are tried again can take minutes, but at most pollMax of it. A pause that took much longer than it should
// means the same (or the clock was set), and then only the pause counts. A poll that got no answer doubles the
// pause, up to 4 times POLL_SECONDS, until one is answered again.
type waiter struct {
	d      *departure
	waited int64
	at     int64
	delay  int64
}

func (d *departure) startWait() *waiter {
	return &waiter{d: d, at: d.wait.Now().Unix(), delay: int64(d.pollSeconds())}
}

// tick pauses between two polls. It fails only when the departure is cut off.
func (w *waiter) tick(unread bool) error {
	poll := int64(w.d.pollSeconds())
	if !unread {
		w.delay = poll
	}
	t := w.d.wait.Now().Unix()
	took := t - w.at
	if err := w.d.wait.Sleep(w.d.ctx, time.Duration(w.delay)*time.Second); err != nil {
		return err
	}
	if err := w.d.alive(); err != nil {
		return err
	}
	w.at = w.d.wait.Now().Unix()
	pause := w.at - t
	if took > pollMax {
		w.slept("a check", took, pollMax)
		took = pollMax
	}
	if pause > w.delay+60 {
		w.slept("the pause between two checks", pause, w.delay)
		pause = w.delay
	}
	took = max(took, 0)
	pause = max(pause, w.delay)
	w.waited += took + pause
	if unread && w.delay < poll*4 {
		w.delay *= 2
	}
	return nil
}

func (w *waiter) slept(what string, seconds, counted int64) {
	if err := w.d.appendLog(func(out io.Writer) error {
		_, err := fmt.Fprintf(out, "hopper: %s took %d seconds; this machine probably slept, so only %d of them count\n", what, seconds, counted)
		return err
	}); err != nil && w.d.alive() == nil {
		w.d.env.Note("couldn't write " + w.d.log + ".")
	}
}

// waitCI is wait_ci: it waits until the PR's required checks are green, and says why not when they aren't: they
// failed, didn't finish in time, or the PR's head moved.
func (d *departure) waitCI(pr string, ci *jsontext.Object, minutes int, head string) (string, error) {
	n, _ := strconv.Atoi(pr)
	w := d.startWait()
	for {
		answer, err := d.client.PullStateSaying(d.ctx, d.repo, n, d.env.Stderr)
		if err := d.alive(); err != nil {
			return "", err
		}
		read := err == nil && answer != "" // an empty answer is none, as [ -n "$s" ] said
		if read {
			ps := jsontext.ParseObject([]byte(answer))
			if ps == nil {
				ps = &jsontext.Object{}
			}
			if head != "" && text(ps, "headRefOid") != head {
				return "the PR's head moved", nil
			}
			switch state := ciState(ps, ci); {
			case state == "green":
				return "", nil
			case strings.HasPrefix(state, "failed: "):
				return "CI " + strings.TrimPrefix(state, "failed: "), nil
			}
		}
		if w.waited >= int64(minutes)*60 {
			return fmt.Sprintf("CI didn't finish within %d minutes", minutes), nil
		}
		if err := w.tick(!read); err != nil {
			return "", err
		}
	}
}

// ciState is ci_state: green, pending, or "failed: " and why, for a PR's state, by the rules of car.ci (cars.go).
func ciState(ps *jsontext.Object, ci *jsontext.Object) string {
	var contexts *jsontext.Object
	if nodes, ok := jsontext.Child(ps, "commits").Get("nodes").([]any); ok && len(nodes) > 0 {
		node, ok := nodes[0].(*jsontext.Object)
		if !ok {
			return "pending"
		}
		contexts = jsontext.Child(jsontext.Child(jsontext.Child(node, "commit"), "statusCheckRollup"), "contexts")
	}
	if contexts == nil {
		contexts = &jsontext.Object{}
	}
	type check struct{ name, r any }
	var all []check
	nodes, _ := contexts.Get("nodes").([]any)
	for _, n := range nodes {
		o, ok := n.(*jsontext.Object)
		if !ok {
			return "pending" // jq couldn't read it
		}
		if o.Get("__typename") != "CheckRun" {
			all = append(all, check{o.Get("context"), or(o.Get("state"), "PENDING")})
		} else if or(o.Get("status"), "COMPLETED") != "COMPLETED" {
			all = append(all, check{o.Get("name"), "PENDING"})
		} else {
			all = append(all, check{o.Get("name"), or(o.Get("conclusion"), "PENDING")})
		}
	}
	is := func(c check, names ...string) bool { r, ok := c.r.(string); return ok && slices.Contains(names, r) }
	skip := "SUCCESS"
	if jsontext.Child(contexts, "pageInfo").Get("hasNextPage") != false {
		skip = "SKIPPED"
	} else if slices.ContainsFunc(all, func(c check) bool { return is(c, "PENDING", "EXPECTED") }) {
		skip = "PENDING"
	}
	optional, _ := ci.Get("optional_when_skipped").([]any)
	for i, c := range all {
		if is(c, "SKIPPED") && slices.Contains(optional, c.name) {
			all[i].r = skip
		}
	}
	var failed []string
	for _, c := range all {
		if is(c, "FAILURE", "ERROR", "CANCELLED", "TIMED_OUT", "ACTION_REQUIRED", "STARTUP_FAILURE") {
			failed = append(failed, jsontext.Text(c.name)+" "+jsontext.Lower(c.r.(string)))
		}
	}
	if len(failed) > 0 {
		return "failed: " + strings.Join(failed, ", ")
	}
	required, _ := ci.Get("required").([]any)
	green, skipped := true, false
	for _, name := range required {
		found := false
		for _, c := range all {
			if c.name == name {
				found = true
				green = green && is(c, "SUCCESS")
				skipped = skipped || is(c, "SKIPPED", "NEUTRAL", "STALE")
			}
		}
		green = green && found
	}
	switch {
	case green:
		return "green"
	case skipped:
		return "failed: a required check was skipped"
	}
	return "pending"
}

// or is jq's //: v, or else when v is null or false.
func or(v, otherwise any) any {
	if jsontext.Given(v) {
		return v
	}
	return otherwise
}
