package train

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/holtonma/hopper/cli/internal/jsontext"
	"github.com/holtonma/hopper/cli/internal/run"
	"github.com/holtonma/hopper/cli/internal/trainstate"
)

// now is the time in a gateBox.
const now = 1799229600

// next runs train next and returns its JSON as "action|reason", "|+SECONDS" when there is a time, and "|TRAIN".
func (b *gateBox) next() string {
	b.t.Helper()
	if code := Run(b.t.Context(), []string{"next", "o/app", "--json"}, b.env()); code != run.OK {
		return fmt.Sprintf("%d %s", code, &b.stderr)
	}
	o := jsontext.ParseObject([]byte(b.stdout.String()))
	says := jsontext.Text(o.Get("action")) + "|" + jsontext.Text(o.Get("reason"))
	if o.Has("until") {
		says += fmt.Sprintf("|+%d", whole(o.Get("until"))-now)
	}
	if o.Has("train") {
		says += "|" + jsontext.Text(o.Get("train"))
	}
	return says
}

func (b *gateBox) says(want string) {
	b.t.Helper()
	if got := b.next(); got != want {
		b.t.Errorf("got  %s\nwant %s", got, want)
	}
}

func TestNextWithoutATrain(t *testing.T) {
	b := newGate(t)
	b.answers()
	b.says("done|nothing ready and nothing in progress for o/app")
	b.item(301, "Waiting")
	b.answers()
	b.says("wait|nothing ready yet; lanes are working|+1800")
	b.holds(app+"/next.json", "{\n  \"action\": \"wait\",\n  \"reason\": \"nothing ready yet; lanes are working\",\n  \"until\": 1799231400,\n  \"until_local\": \"Wed 10:30 UTC\"\n}\n")
	b.does(b.env(), run.OK, "wait until Wed 10:30 UTC: nothing ready yet; lanes are working\n", "", "next")
	b.items[0] = strings.Replace(b.items[0], `{"name": "Waiting"}`, "null", 1) // no status is Todo
	b.answers()
	b.says("wait|nothing ready yet; lanes are working|+1800")

	b.readyCar(nil)
	b.says("assemble|1 car(s) ready and the timer is due")
	b.does(b.env(), run.OK, "assemble: 1 car(s) ready and the timer is due\n", "", "next", "O/App")
	// After a train today, the timer counts from it.
	b.state("20270106-1", `{"id": "20270106-1", "status": "shipped", "merged_at": "2027-01-06T09:00:00Z", "merged_day": "2027-01-06"}`)
	b.says("wait|1 car(s) ready; waiting for 3 or the timer|+3600")
	b.state("20270106-1", `{"id": "20270106-1", "status": "shipped", "merged_at": "2027-01-06T08:00:00Z", "merged_day": "2027-01-06"}`)
	b.says("assemble|1 car(s) ready and the timer is due")
	b.state("20270106-1", `{"id": "20270106-1", "status": "shipped", "merged_at": "once", "merged_day": "2027-01-06"}`)
	b.says("1 hopper: can't read when train 20270106-1 of o/app merged; fix merged_at in its state.json\n")
	b.remove(app + "/runs/20270106-1/state.json")
	for _, n := range []int{310, 320} {
		b.pull(n, nil)
		b.item(n+1, "In review")
		b.review("hopper-app-"+strconv.Itoa(n+1), b.head)
	}
	b.answers()
	b.says("assemble|3 cars ready")
}

func TestNextWithWaitingCars(t *testing.T) {
	b := newGate(t)
	b.readyCar(fields{"commits": ciOf(b.head, ran("test", "FAILURE"))})
	b.says("assemble|1 car(s) failed CI or conflict with the default branch; assemble sends them back to their lanes")
	const pending = "wait|nothing ready yet; lanes are working; CI is still running for o/app#300|+180"
	b.readyCar(fields{"mergeable": "UNKNOWN"})
	b.says(pending)
	if got := jsontext.Compact(trainstate.ReadObject(app + "/next.json").Get("pending_ci")); got != `["o/app#300"]` {
		t.Errorf("pending_ci is %s", got)
	}
	// GitHub hasn't caught up with the head: neither bumped nor forgotten (#99).
	b.readyCar(fields{"commits": ciOf(b.base, ran("test", "FAILURE"))})
	b.says(pending)

	b.readyCar(fields{"labels": fields{"nodes": []any{fields{"name": "needs-owner"}}}})
	const park = "assemble|1 item(s) excluded from trains; assemble parks them for the owner"
	const lanes = "wait|nothing ready yet; lanes are working|+1800"
	b.says(park)
	for at, want := range map[string]string{strconv.Itoa(now - 1799): lanes, strconv.Itoa(now - 1800): park, "soon": park} {
		b.write(app+"/park-failed", at+"\n")
		b.says(want)
	}
}

func TestNextWhenTheWindowIsClosed(t *testing.T) {
	b := newGate(t)
	b.readyCar(nil)
	b.write("settings", strings.Replace(gateSettings, `"from": "09:00"`, `"from": "10:30"`, 1))
	b.says("wait|the deploy window is closed (outside the deploy windows (wed 10:00 UTC))|+1800")
	// The budget: the next day's opening, as a new one starts at midnight.
	b.write("settings", gateSettings)
	for _, id := range []string{"20270106-1", "20270106-2"} {
		b.state(id, `{"id": "`+id+`", "status": "shipped", "merged_at": "2027-01-06T08:00:00Z", "merged_day": "2027-01-06"}`)
	}
	b.says("wait|today's budget of 2 trains is spent|+82800")
	// Nothing in sight has no time.
	b.write("settings", strings.Replace(gateSettings, `"windows": {`, `"windows": {"blackouts": [{"from": "2027-01-01T00:00", "to": "2027-03-01T00:00"}], `, 1))
	if got := b.next(); !strings.HasPrefix(got, "wait|today's budget of 2 trains is spent") || strings.Contains(got, "|+") {
		t.Errorf("got %s", got)
	}
}

func TestNextWhenStopped(t *testing.T) {
	b := newGate(t)
	b.readyCar(nil)
	b.write(app+"/stop", "enough\n")
	b.says("stopped|stopped: enough")
	b.state("20270105-1", `{"id": "20270105-1", "status": "revert-failed", "merged_at": "2027-01-05T08:00:00Z"}`)
	b.says("stopped|stopped: enough. Check production again with hopper train depart o/app --train 20270105-1")
	b.state("20270105-1", `{"id": "20270105-1", "status": "revert-failed", "merged_at": "2027-01-05T08:00:00Z", "settings": {"deploy": {"none": true}}}`)
	b.says("stopped|stopped: enough. See whether it is reverted with hopper train depart o/app --train 20270105-1")
	b.state("20270106-1", `{"id": "20270106-1", "status": "open"}`)
	b.says("stopped|stopped: enough. See whether it is reverted with hopper train depart o/app --train 20270105-1|20270106-1")
	b.write("cars.err", "no\n")
	b.says("1 no\nhopper: can't read o/app's pull requests. Check the repo and gh auth status.\n")
}

// A merged train is finished before anything else is looked at.
func TestNextAfterTheMerge(t *testing.T) {
	b := newGate(t)
	b.write("cars.err", "no\n")
	b.write(app+"/stop", "enough\n")
	const id = "20270106-1"
	b.state(id, `{"id": "`+id+`", "status": "open", "merge": "abc"}`)
	b.says("depart|train " + id + " merged; finish deploying, verifying or reverting it|" + id)
	b.state(id, `{"id": "`+id+`", "status": "open", "phase": "merge", "release": {"pr": 9, "head": "h"}, "worktree": "/w", "base": "b", "review_id": "r", "plan": "p"}`)
	b.says("depart|train " + id + " merged; finish deploying, verifying or reverting it|" + id)
	if got := b.stdout.String(); jsontext.Compact(jsontext.ParseObject([]byte(got))) != `{"action":"depart","reason":"train `+id+` merged; finish deploying, verifying or reverting it","train":"`+id+
		`","release_pr":9,"worktree":"/w","base":"b","head":"h","review_id":"r","plan":"p","phase":"merge"}` {
		t.Errorf("got %s", got)
	}
	const none = `"default_branch": "main", "settings": {"deploy": {"none": true}}`
	b.state(id, `{"id": "`+id+`", "status": "open", "merge": "abc", `+none+`}`)
	b.says("depart|train " + id + " merged; finish its checks on main, or its revert|" + id)
	b.state(id, `{"id": "`+id+`", "status": "open", "merge": "abc", "unchecked": "nothing ran", "unchecked_fix": "fix CI", `+none+`}`)
	b.says("stopped|train " + id + " is merged, but its checks prove nothing: nothing ran. To go on, fix CI, then hopper train start o/app; or revert it: hopper train depart o/app --train " + id + " --revert|" + id)
	b.remove(app + "/stop")
	b.says("depart|train " + id + " merged; finish its checks on main, or its revert|" + id)

	// Cars that a revert couldn't send back, the longest waiting first, three times at most.
	b.state(id, fmt.Sprintf(`{"id": "%s", "status": "reverted", "unreturned": ["o/app#1"], "return_tries": {"n": 1, "at": %d}}`, id, now-60))
	b.says("wait|cars of train " + id + " aren't back in their lanes yet; depart tries again then|+60|" + id)
	b.state("20270106-2", fmt.Sprintf(`{"id": "20270106-2", "status": "reverted", "unreturned": ["o/app#2"], "return_tries": {"n": 2, "at": %d}}`, now-120))
	b.says("depart|cars of train 20270106-2 aren't back in their lanes yet; depart sends them|20270106-2")
	b.state("20270106-2", `{"status": "reverted", "unreturned": ["o/app#2"], "return_tries": {"n": 3, "at": 1}}`)
	b.state(id, `{"status": "reverted", "unreturned": []}`)
	if got := b.next(); !strings.HasPrefix(got, "1 no\n") {
		t.Errorf("got %s", got)
	}
}

func TestNextWithAnOpenTrain(t *testing.T) {
	b := newGate(t)
	b.readyCar(nil)
	const id = "20270106-1"
	b.write("head", "abc\n")
	train := func(more string) {
		b.state(id, `{"id": "`+id+`", "status": "open", "phase": "open", "merge": null, "default_branch": "main", "base": "abc",
			"release": {"head": "`+b.head+`"}, "worktree": "git/app"`+more+`}`)
	}
	const depart = "depart|train " + id + " is assembled and reviewed|" + id
	train("")
	b.says(depart)
	b.write("head.err", "no") // not known to have moved
	b.says(depart)
	b.remove("head.err")
	closed := strings.Replace(gateSettings, `"from": "09:00"`, `"from": "10:30"`, 1)
	const outside = "the deploy window is closed (outside the deploy windows (wed 10:00 UTC))"
	b.write("settings", closed)
	b.says("wait|train " + id + " waits: " + outside + "|+1800|" + id)
	b.write("head", "def\n")
	b.says("wait|train " + id + " is out of date (main moved), and a new one waits: " + outside + "|+1800|" + id)
	b.write("settings", gateSettings)
	b.says("assemble|train " + id + " is out of date: main moved since it was assembled; assemble builds a new one|" + id)
	b.write("head", "abc\n")

	const refused = "stopped|train " + id + " can't depart: its revert couldn't be pushed. Fix what hopper train depart o/app printed and run it again, or run hopper train abandon o/app " + id + "|" + id
	train(`, "push_check": {"result": "refused", "session": "other", "refusals": 2}`)
	b.says(depart)
	train(`, "push_check": {"result": "refused", "session": "other", "refusals": 3}`)
	b.says(refused)
	train(`, "push_check": {"result": "refused", "session": "` + sessionMark(os.Environ()) + `", "refusals": 1}`)
	b.says(refused)
	train(fmt.Sprintf(`, "push_check": {"result": "unreachable", "at": %d}`, now-590))
	b.says("wait|train " + id + " waits: git couldn't reach origin to check that its revert could be pushed|+10|" + id)
	train(fmt.Sprintf(`, "push_check": {"result": "unreachable", "at": %d}`, now-600))
	b.says(depart)

	train(`, "review_id": "train-app-1", "settings": {"windows": {"timezone": "Asia/Tokyo"}}`)
	const review = "review|train " + id + " needs its rex-pair review|" + id
	b.says(review)
	b.review("train-app-1", b.base) // of an older head
	b.says(review)
	b.review("train-app-1", b.head)
	b.says(depart)
	b.write("bin/uname", "#!/bin/sh\necho Darwin\n")
	b.write("bin/pmset", "#!/bin/sh\necho \"'Battery Power'\"\n")
	b.says("wait|train " + id + " waits: this Mac is on battery power and could sleep while the train is out; plug it in|+300|" + id)
	if got := trainstate.ReadObject(app + "/next.json").Get("until_local"); got != "Wed 19:05 JST" { // where the train's window is
		t.Errorf("until_local is %v", got)
	}

	// A depart that still works on it, and records that aren't of one.
	pid := strconv.Itoa(os.Getpid())
	started := trainstate.ProcessStarted(t.Context(), pid)
	if started == "" {
		t.Fatal("ps can't tell when this process started")
	}
	busy := func(name, pid, doing, train, started string) {
		b.write(app+"/"+name, fmt.Sprintf(`{"pid": %s, "doing": %q, "train": %q, "started": %q}`, pid, doing, train, started))
	}
	b.write("bin/uname", "#!/bin/sh\necho Linux\n")
	busy("busy.1.json", pid, "assemble", id, started)
	busy("busy.2.json", pid, "depart", "20270105-1", started)
	busy("busy.3.json", pid, "depart", id, "then")
	busy("busy.4.json", "0", "depart", id, started)
	b.write(app+"/busy.5.json", "x")
	b.write(app+"/busy.6", "x")
	b.says(depart)
	busy("busy.7.json", pid, "depart", id, started)
	b.says("wait|train " + id + " waits: a depart is still working on it|+300|" + id)
}

// What a depart does to the state while next looks: the state is read again after GitHub.
func TestStateThatGoesAway(t *testing.T) {
	b := newGate(t)
	b.readyCar(nil)
	const id = "20270106-1"
	file := app + "/runs/" + id + "/state.json"
	b.state(id, `{"id": "`+id+`", "status": "open", "base": "abc"}`)
	b.write("bin/gh", strings.Replace(routes, "answer=head ;;", "answer=head; rm "+file+" ;;", 1))
	want := "1 hopper: can't read the state of train " + id + " of o/app in " + b.dir + "/" + app + "/runs; look for a damaged state.json\n"
	b.says(want)

	pid := strconv.Itoa(os.Getpid())
	b.state(id, `{"id": "`+id+`", "status": "open", "base": "abc"}`)
	b.write(app+"/busy.1.json", fmt.Sprintf(`{"pid": %s, "doing": "depart", "train": %q, "started": %q}`, pid, id, trainstate.ProcessStarted(t.Context(), pid)))
	b.write("bin/gh", routes)
	b.write("bin/git", "#!/bin/sh\nrm -f "+file+"\nPATH=${PATH#*:} exec git \"$@\"\n")
	b.says(want)
}

func TestNextWhenMainIsBroken(t *testing.T) {
	b := newGate(t)
	b.readyCar(nil)
	b.write("head", "abcdef0123\n")
	broken := func(ready string) { b.write(app+"/broken-base", `{"sha": "abcdef0123", "ready": `+ready+`}`) }
	same := `[{"pr": "o/app#300", "head": "` + b.head + `"}]`
	const waits = "wait|the tests fail on main at abcdef0 without any car; waiting for it to move or for another ready car|+1800"
	const goes = "assemble|1 car(s) ready and the timer is due"
	broken(same)
	b.says(waits)
	b.write("head.err", "no") // counts as unchanged
	b.says(waits)
	b.remove("head.err")
	b.write("head", "other\n")
	b.says(goes)
	b.write("head", "abcdef0123\n")
	for _, ready := range []string{`[]`, `[5]`, `[{"pr": "o/app#300", "head": "old"}]`} {
		broken(ready)
		b.says(goes)
	}
	b.write(app+"/broken-base", `{"sha": null, "ready": `+same+`}`)
	b.says(goes)
	broken(same)
	b.pull(310, fields{"mergeable": "CONFLICTING"}) // one to send back goes first
	b.item(311, "In review")
	b.answers()
	b.says("assemble|1 car(s) failed CI or conflict with the default branch; assemble sends them back to their lanes")
}

func TestLocalTime(t *testing.T) {
	at := time.Unix(now, 0)
	if got := (&decision{until: at}).local(); got != "Wed 10:00 UTC" {
		t.Errorf("without a zone: %s", got)
	}
	state := jsontext.ParseObject([]byte(`{"settings": {"windows": {"timezone": "No/Where"}}}`))
	if got := (&decision{until: at, state: state}).local(); got != "Wed 10:00 UTC" {
		t.Errorf("with an unknown zone: %s", got)
	}
	if got := whole(nil); got != 0 {
		t.Errorf("no number is %d", got)
	}
}

func TestNextCutOff(t *testing.T) {
	b := newGate(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if code := Run(ctx, []string{"next", "o/app"}, b.env()); code != run.Error || b.stdout.Len() > 0 {
		t.Errorf("a next that was cut off = %d, %s", code, &b.stdout)
	}
}
