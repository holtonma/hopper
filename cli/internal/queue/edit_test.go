package queue

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/holtonma/hopper/cli/internal/clock"
	"github.com/holtonma/hopper/cli/internal/run"
)

// desk is a world whose gh takes changes too. It notes them in the file writes, answers a call from
// the file a.<operation> (a.<operation>.2 for its second call), and fails those named in fail. A file
// term.<operation> makes it send us TERM during that call, which then still does its work.
type desk struct{ *world }

const fields = `[{"id":"PRI","name":"Priority","options":[{"id":"p0","name":"P0"},{"id":"p1","name":"P1"},{"id":"p2","name":"P2"},{"id":"p3","name":"P3"}]},
	{"id":"ST","name":"Status","options":[{"id":"todo","name":"Todo"},{"id":"prog","name":"In Progress"},{"id":"need","name":"Needs you"},
	{"id":"rev","name":"In review"},{"id":"done","name":"Done"}]},{"id":"Q","name":"Queue"}]`

const fakeGH = `#!/bin/sh
cd 'HOME' || exit 9
op="$1-$2"
for a in "$@"; do
  case "$a" in
    'query='*) op="${a#query=}"; op="${op#query }"; op="${op#mutation }"; op="${op%%(*}" ;;
    --input) cat >input; op=HopperLaneItems ;;
    repos/*/issues*) op=issues ;;
    repos/*/pulls*) op=pulls ;;
  esac
done
echo x >>"n.$op"
n=$(($(wc -l <"n.$op")))
case "$op" in
  HopperProject | HopperItemId | HopperLaneItems | *-view | issues | pulls) ;;
  *)
    printf '%s' "$op" >>writes
    skip=no
    for a in "$@"; do
      case "$a" in
        query=* | project=* | -f | -F | api | graphql | issue | pr | edit | comment | close | reopen | -R) ;;
        --jq) skip=yes ;;
        *) if [ "$skip" = yes ]; then skip=no; else printf ' %s' "$a" >>writes; fi ;;
      esac
    done
    echo >>writes ;;
esac
# The signal is in before gh ends: it waits for this process to have taken it.
if [ -f "term.$op" ]; then kill -TERM $PPID; sleep 0.2; fi
if grep -qx -e "$op" -e "$op.$n" fail 2>/dev/null; then echo "no $op" >&2; exit 1; fi
if [ -f "a.$op.$n" ]; then cat "a.$op.$n"; elif [ -f "a.$op" ]; then cat "a.$op"; fi
`

func newDesk(t *testing.T) *desk {
	t.Helper()
	d := &desk{newWorld(t)}
	d.write("bin/gh", strings.Replace(fakeGH, "HOME", d.home, 1))
	d.write("a.repo-view", "o/app\n")
	d.write("a.HopperItemId", "Issue C_new\n")
	d.write("a.HopperAdd", "I_new \n")
	d.write("a.HopperLaneItems", `{"data":{"nodes":[]}}`)
	d.view(`{"state":"OPEN","comments":[]}`)
	blocker := func(repo, n, state string) string {
		return `{"id":"C` + n + `","number":` + n + `,"state":"` + state + `","repository":{"nameWithOwner":"` + repo + `"}}`
	}
	d.items("a.HopperProject", fields,
		node("Issue", "o/app", "1", "OPEN", "", "", `,"priority":{"name":"P1"},"status":{"name":"Todo"},"queue":{"number":2}`),
		node("Issue", "O/App", "2", "OPEN", "", "", `,"priority":{"name":"P0"},"status":{"name":"In Progress"},"queue":{"number":1}`),
		node("Issue", "o/app", "3", "OPEN", "", blocker("o/app", "1", "OPEN")+","+blocker("o/web", "9", "OPEN"), `,"status":{"name":"Needs you"}`),
		node("Issue", "o/app", "4", "CLOSED", "", "", `,"status":{"name":"Done"}`),
		node("PullRequest", "o/app", "5", "OPEN", "", "", `,"priority":{"name":"P2"},"queue":{"number":4.5}`),
		node("Issue", "o/app", "6", "OPEN", "", "", `,"status":{"name":"In review"},"isArchived":true`),
		node("Issue", "o/app", "7", "OPEN", "", blocker("o/web", "9", "CLOSED")+","+blocker("o/app", "11", "CLOSED")+","+blocker("o/app", "1", "OPEN"), ""),
		node("Issue", "o/web", "9", "OPEN", "", blocker("o/app", "7", "OPEN"), `,"status":{"name":"Todo"}`))
	return d
}

func (d *desk) view(text string) {
	d.write("a.issue-view", text)
	d.write("a.pr-view", text)
}

// items writes a board. Each item's issue has an ID of its own: C and its number.
func (d *desk) items(name, fields string, nodes ...string) {
	for i, n := range nodes {
		_, number, _ := strings.Cut(n, `{"id":"I`)
		number, _, _ = strings.Cut(number, `"`)
		nodes[i] = strings.Replace(n, `"id":"C","number"`, `"id":"C`+number+`","number"`, 1)
	}
	d.write(name, `{"data":{"repositoryOwner":{"projectV2":{"id":"P","title":"H","url":"u","fields":{"nodes":`+fields+`},
	"items":{"pageInfo":{"hasNextPage":false,"endCursor":null},"nodes":[`+strings.Join(nodes, ",")+`]}}}}}`)
}

func (d *desk) read(name string) string {
	text, err := os.ReadFile(filepath.Join(d.home, name))
	if err != nil && !os.IsNotExist(err) {
		d.t.Fatal(err)
	}
	return string(text)
}

const state = ".local/state/hopper/"

// does runs a command and checks all of it: what it said, its answer, what it sent to GitHub, its
// events and its exit code, each on a line of its own. fail names the calls to GitHub that fail.
// Only the lane records stay for the next run.
func (d *desk) does(c command, args []string, fail string, want ...string) {
	d.t.Helper()
	old, err := filepath.Glob(filepath.Join(d.home, "n.*"))
	if err != nil {
		d.t.Fatal(err)
	}
	for _, name := range append(old, filepath.Join(d.home, "writes"), filepath.Join(d.home, state, "events.jsonl")) {
		if err := os.Remove(name); err != nil && !os.IsNotExist(err) {
			d.t.Fatal(err)
		}
	}
	d.write("fail", strings.ReplaceAll(fail, " ", "\n"))
	var out, said strings.Builder
	now := clock.Real()
	now.Now = func() time.Time { return time.Date(2026, 12, 15, 1, 2, 3, 0, time.UTC) }
	code := c(d.t.Context(), args, run.Env{
		Getenv: func(name string) string { return d.vars[name] }, Stdout: &out, Stderr: &said, Clock: now,
	})
	got := said.String() + out.String() + d.read("writes")
	for line := range strings.Lines(d.read(state + "events.jsonl")) {
		var ev struct {
			Kind, Text string
			Repo, Ref  *string
			Notify     *bool
		}
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			d.t.Fatal(err)
		}
		got += "event " + ev.Kind + " " + orDash(ev.Repo) + " " + orDash(ev.Ref) + ": " + ev.Text
		if ev.Notify != nil {
			got += " (notify " + strconv.FormatBool(*ev.Notify) + ")"
		}
		got += "\n"
	}
	if code != 0 {
		got += "exit " + strconv.Itoa(code) + "\n"
	}
	w := strings.Join(want, "\n")
	if w != "" {
		w += "\n"
	}
	if got != w {
		d.t.Errorf("%q, failing %q:\ngot\n%s\nwant\n%s", args, fail, got, w)
	}
	for _, lock := range []string{"lane-locks/o/app.lock", "lanes/o/app.lock", "board.lock"} {
		if left, err := filepath.Glob(filepath.Join(d.home, state, lock, "*")); err != nil || len(left) > 0 {
			d.t.Errorf("%q: %v is left (%v)", args, left, err)
		}
	}
}

func orDash(text *string) string {
	if text == nil {
		return "-"
	}
	return *text
}

func words(text string) []string { return strings.Fields(text) }

func TestUsageOfChanges(t *testing.T) {
	d := newDesk(t)
	const (
		badRef = " (use 12, #12 or owner/repo#12)"
		add    = "use either: hopper add REF... or: hopper add --repo owner/repo (--open | --dependabot)"
		claim  = "claim takes one issue ref (see hopper claim --help)"
		status = "usage: hopper status REF STATUS [--comment TEXT] [--no-close] [--reason CODE | --duplicate-of REF2]"
		hold   = "usage: hopper hold REF (--until REF2 [REF3...] | --clear)"
		move   = "usage: hopper move REF (--before REF2 | --after REF2 | --top)"
		ship   = "usage: hopper shipped REF [--commit SHA [--merged]] [--comment TEXT]"
	)
	for _, tt := range []struct {
		c          command
		args, want string
	}{
		{RunAdd, "", "add needs at least one issue or PR ref (see hopper add --help)"},
		{RunAdd, "1 x", "not an issue ref: x" + badRef},
		{RunAdd, "--priority", "--priority needs a value."},
		{RunAdd, "1 --priority P4", "priority must be P0, P1, P2 or P3: P4"},
		{RunAdd, "--repo", "--repo needs owner/repo."},
		{RunAdd, "--repo app --open", "--repo takes owner/repo: app"},
		{RunAdd, "--repo o/app", add},
		{RunAdd, "--open", add},
		{RunAdd, "--repo o/app --open 1", add},
		{RunAdd, "--nope", "unknown option for add: --nope (see hopper add --help)"},
		{RunSet, "1", "usage: hopper set REF --priority P0..P3"},
		{RunSet, "1 --priority", "--priority needs a value."},
		{RunSet, "1 --priority x", "priority must be P0, P1, P2 or P3: x"},
		{RunSet, "1 2", "set takes one issue ref."},
		{RunSet, "--nope", "unknown option for set: --nope (see hopper set --help)"},
		{RunSet, "x --priority P1", "not an issue ref: x" + badRef},
		{RunMove, "1", move},
		{RunMove, "--top", move},
		{RunMove, "1 --before", "--before needs an issue ref."},
		{RunMove, "1 --top --after 2", "use one of --before, --after or --top."},
		{RunMove, "1 2 --top", "move takes one issue ref to move."},
		{RunMove, "1 --nope", "unknown option for move: --nope (see hopper move --help)"},
		{RunMove, "x --top", "not an issue ref: x" + badRef},
		{RunMove, "1 --after x", "not an issue ref: x" + badRef},
		{RunMove, "1 --after O/APP#1", "can't move o/app#1 relative to itself."},
		{RunClaim, "", claim},
		{RunClaim, "1 2", claim},
		{RunClaim, "1 --lane", "--lane needs a name."},
		{RunClaim, "1 --lane -x", "--lane takes 1 to 64 letters, digits, dots, colons, - or _: -x"},
		{RunClaim, "--nope", "unknown option for claim: --nope (see hopper claim --help)"},
		{RunClaim, "x", "not an issue ref: x" + badRef},
		{RunStatus, "1", status},
		{RunStatus, "1 todo x", status},
		{RunStatus, "1 --reason question", status},
		{RunStatus, "1 --duplicate-of 2", status},
		{RunStatus, "1 todo --comment", "--comment needs text."},
		{RunStatus, "1 nope", "unknown status: nope (todo, in-progress, needs-you, in-review, done)"},
		{RunStatus, "1 waiting", "an item waits for other items: use hopper hold REF --until REF2."},
		{RunStatus, "1 todo --no-close", "--no-close only goes with done."},
		{RunStatus, "--nope", "unknown option for status: --nope (see hopper status --help)"},
		{RunStatus, "x todo", "not an issue ref: x" + badRef},
		{RunDone, "", "usage: hopper done REF [--pr N|URL]"},
		{RunDone, "1 2", "done takes one issue ref."},
		{RunDone, "1 --pr", "--pr needs a number or URL."},
		{RunDone, "1 --pr http://x", "--pr takes a PR number or URL: http://x"},
		{RunDone, "--nope", "unknown option for done: --nope (see hopper done --help)"},
		{RunDone, "x", "not an issue ref: x" + badRef},
		{RunShipped, "", ship},
		{RunShipped, "1 2", "shipped takes one issue ref."},
		{RunShipped, "1 --comment", "--comment needs a value."},
		{RunShipped, "1 --commit abc", "--commit takes a commit SHA (7 to 40 hex digits): abc"},
		{RunShipped, "1 --merged", "--merged needs the merge commit: --commit SHA."},
		{RunShipped, "--nope", "unknown option for shipped: --nope (see hopper shipped --help)"},
		{RunShipped, "x", "not an issue ref: x" + badRef},
		{RunShippedCar, "--board", "--board needs a file."},
		{RunHold, "1", hold},
		{RunHold, "1 --until", hold},
		{RunHold, "1 --until 2 --clear", hold},
		{RunHold, "1 2 --clear", "hold takes one issue ref before --until."},
		{RunHold, "--nope", "unknown option for hold: --nope (see hopper hold --help)"},
		{RunHold, "1 --until x", "not an issue ref: x" + badRef},
		{RunHold, "x --clear", "not an issue ref: x" + badRef},
		{RunQueue, "add", "queue add needs at least one issue ref."},
		{RunQueue, "add --front", "queue add needs at least one issue ref."},
		{RunQueue, "add 1 x", "not an issue ref: x" + badRef},
		{RunQueue, "rm", "queue rm needs at least one issue ref."},
		{RunQueue, "rm x", "not an issue ref: x" + badRef},
		{RunQueue, "clear 1", "queue clear takes no arguments."},
	} {
		d.does(tt.c, words(tt.args), "", "hopper: "+tt.want, "exit 2")
	}
}

// Whatever must be there is looked for before the first write, and no command goes on without a board.
func TestNothingToChange(t *testing.T) {
	d := newDesk(t)
	missing := "hopper: o/app#99 is not in the Hopper project. Add it: hopper add o/app#99"
	unread := []string{"no HopperProject", "hopper: can't read project 1 of o. Check: hopper doctor", "exit 1"}
	for _, tt := range []struct {
		c    command
		args string
	}{
		{RunSet, "99 --priority P1"}, {RunMove, "99 --top"}, {RunMove, "1 --after 99"}, {RunClaim, "99"}, {RunStatus, "99 todo"},
		{RunDone, "99"}, {RunShipped, "99"}, {RunHold, "99 --until 1"}, {RunHold, "1 --until 99"}, {RunHold, "99 --clear"},
		{RunQueue, "add 3 99"}, {RunQueue, "rm 1 99"},
	} {
		d.does(tt.c, words(tt.args), "", missing, "exit 1")
		d.does(tt.c, words(tt.args), "HopperProject", unread...)
	}
	d.does(RunAdd, words("11"), "HopperProject", unread...)
	d.does(RunQueue, words("clear"), "HopperProject", unread...)

	// A board without the fields.
	d.items("a.HopperProject", `[]`, node("Issue", "o/app", "1", "OPEN", "", "", `,"queue":{"number":2}`),
		node("Issue", "o/app", "2", "OPEN", "", "", ""), node("Issue", "o/app", "3", "OPEN", "", "", `,"priority":{"name":"P1"}`))
	noField := func(name string) []string {
		return []string{"hopper: the project has no " + name + " field. Run: hopper init", "exit 1"}
	}
	noOption := func(name string) []string {
		return []string{`hopper: the Status field has no option "` + name + `". Run: hopper init`, "exit 1"}
	}
	d.does(RunClaim, words("1"), "", noOption("In progress")...)
	d.does(RunStatus, words("1 todo"), "", noOption("Todo")...)
	d.does(RunDone, words("1"), "", noField("Status")...)
	d.does(RunShipped, words("1"), "", noOption("Done")...)
	d.does(RunSet, words("1 --priority P1"), "", noField("Priority")...)
	d.does(RunQueue, words("add 2"), "", noField("Queue")...)
	d.does(RunQueue, words("clear"), "", noField("Queue")...)
}

func TestAdd(t *testing.T) {
	d := newDesk(t)
	one := []string{"HopperAdd content=C_new", "HopperSetOption item=I_new field=ST option=todo", "HopperSetOption item=I_new field=PRI option=p1"}
	d.does(RunAdd, words("11 #12 --priority p1"), "", "added: o/app#11 (priority P1)", "added: o/app#12 (priority P1)",
		one[0], one[1], one[2], one[0], one[1], one[2],
		"event queued o/app o/app#11: o/app#11 added (priority P1) (notify false)",
		"event queued o/app o/app#12: o/app#12 added (priority P1) (notify false)")
	d.does(RunAdd, words("1 6"), "", "already present: o/app#1",
		"already present, archived: o/app#6. Unarchive it on the board to see it here.")
	d.does(RunAdd, words("O/APP#1 --priority P0"), "", "already present: O/APP#1 (priority P0)",
		"HopperSetOption item=I1 field=PRI option=p0", "event queued o/app O/APP#1: O/APP#1: priority P0 (notify false)")
	d.does(RunAddQuiet, words("11"), "", one[0], one[1])

	d.does(RunAdd, words("11"), "HopperItemId", "no HopperItemId", "hopper: can't find issue or PR o/app#11. Check the ref and that gh can see the repo.", "exit 1")
	d.does(RunAdd, words("11"), "HopperAdd", "no HopperAdd", "hopper: couldn't add o/app#11 to the project.", one[0], "exit 1")
	d.does(RunAdd, words("11"), "HopperSetOption", "no HopperSetOption", "hopper: couldn't set Status to Todo.",
		"hopper: o/app#11 was added, but without a Status, which counts as Todo.", one[0], one[1],
		"event queued o/app o/app#11: o/app#11 added (notify false)", "exit 1")
	d.does(RunAdd, words("1 --priority P2"), "HopperSetOption", "no HopperSetOption", "hopper: couldn't set Priority to P2.",
		"hopper: o/app#1 was on the board already, but its priority wasn't set. Set it with: hopper set o/app#1 --priority P2",
		"HopperSetOption item=I1 field=PRI option=p2", "exit 1")
}

// An item that is on the board counts as added, also when a later write fails (#229).
func TestAddStopsAfterTheItemIsOnTheBoard(t *testing.T) {
	d := newDesk(t)
	add, status, pri := "HopperAdd content=C_new", "HopperSetOption item=I_new field=ST option=todo", "HopperSetOption item=I_new field=PRI option=p1"
	event := "event queued o/app o/app#11: o/app#11 added (notify false)"
	set := "hopper set o/app#11 --priority P1"
	for was, says := range map[string]string{
		"":        "but without a Status, which counts as Todo.",
		"todo":    "and its Status was Todo already.",
		"Backlog": "but its Status is still Backlog. If nobody has taken it, set it with: hopper status o/app#11 todo.",
	} {
		d.write("a.HopperAdd", "I_new "+was+"\n")
		says = "hopper: o/app#11 was added, " + says
		d.does(RunAdd, words("11 12"), "HopperSetOption", "no HopperSetOption", "hopper: couldn't set Status to Todo.", says, add, status, event, "exit 1")
		d.does(RunAdd, words("11 12 --priority P1"), "HopperSetOption", "no HopperSetOption", "hopper: couldn't set Status to Todo.",
			says+" Set its priority with: "+set, add, status, event, "exit 1")
	}
	d.write("a.HopperAdd", "I_new \n")
	noPriority := []string{"no HopperSetOption", "hopper: couldn't set Priority to P1.", "hopper: o/app#11 was added, but without its priority. Set it with: " + set}
	d.does(RunAdd, words("11 12 --priority P1"), "HopperSetOption.2", append(noPriority, add, status, pri, event, "exit 1")...)
	d.write("a.issues", "1\n11\n12\n")
	d.does(RunAdd, words("--repo o/app --open --priority P1"), "HopperSetOption.2", append(noPriority, "1 added from o/app.", add, status, pri,
		"event queued o/app -: 1 added from o/app (notify false)", "exit 1")...)

	// Someone else added it and moved it on.
	d.write("a.HopperAdd", "I_new In Progress\n")
	d.does(RunAdd, words("--repo o/app --open --priority P1"), "HopperSetOption", "no HopperSetOption", "hopper: couldn't set Priority to P1.",
		"hopper: o/app#11 was on the board already, but its priority wasn't set. Set it with: "+set, "0 added from o/app.", add, pri, "exit 1")
}

func TestAddChecksThePriorityFirst(t *testing.T) {
	d := newDesk(t)
	d.items("a.HopperProject", strings.Replace(fields, `"Priority"`, `"Other"`, 1))
	d.does(RunAdd, words("11 --priority P0"), "", "hopper: the project has no Priority field. Run: hopper init", "exit 1")
	d.items("a.HopperProject", strings.Replace(fields, `"P0"`, `"Urgent"`, 1))
	d.does(RunAdd, words("11 --priority P0"), "", `hopper: the Priority field has no option "P0". Run: hopper init`, "exit 1")
}

// A signal stops the next write, not the one that is on its way, and what is on the board has its event.
func TestASignalDuringAdd(t *testing.T) {
	d := newDesk(t)
	add, status := "HopperAdd content=C_new", "HopperSetOption item=I_new field=ST option=todo"
	event := "event queued o/app o/app#11: o/app#11 added (notify false)"
	d.write("term.HopperAdd", "")
	d.does(RunAdd, words("11 12"), "", "hopper: o/app#11 was added, but without a Status, which counts as Todo.", add, event, "exit 143")
	if err := os.Remove(filepath.Join(d.home, "term.HopperAdd")); err != nil {
		t.Fatal(err)
	}
	d.write("term.HopperSetOption", "")
	d.does(RunAdd, words("11 12"), "", "added: o/app#11", add, status, event, "exit 143")
}

func TestAddAll(t *testing.T) {
	d := newDesk(t)
	d.write("a.issues", "1\n21\n")
	d.write("a.pulls", "5\n31\n")
	d.does(RunAdd, words("--repo o/app --open --dependabot"), "", "added: o/app#21", "added: o/app#31", "2 added from o/app.",
		"HopperAdd content=C_new", "HopperSetOption item=I_new field=ST option=todo",
		"HopperAdd content=C_new", "HopperSetOption item=I_new field=ST option=todo",
		"event queued o/app -: 2 added from o/app (notify false)")
	d.does(RunAdd, words("--repo o/app --open"), "issues", "no issues", "hopper: can't list the open issues of o/app.", "exit 1")
	d.does(RunAdd, words("--repo o/app --dependabot"), "pulls", "no pulls", "hopper: can't list the open pull requests of o/app.", "exit 1")
	d.does(RunAdd, words("--repo o/app --open"), "HopperAdd", "no HopperAdd", "hopper: couldn't add o/app#21 to the project.", "0 added from o/app.", "HopperAdd content=C_new", "exit 1")
	// What was added before it stopped still has its event (#223).
	d.does(RunAdd, words("--repo o/app --open --dependabot"), "HopperAdd.2", "no HopperAdd", "hopper: couldn't add o/app#31 to the project.",
		"added: o/app#21", "1 added from o/app.", "HopperAdd content=C_new", "HopperSetOption item=I_new field=ST option=todo", "HopperAdd content=C_new",
		"event queued o/app -: 1 added from o/app (notify false)", "exit 1")
	d.write("a.issues", "1\n")
	d.does(RunAdd, words("--repo o/app --open"), "", "0 added from o/app.")
}

func TestSetAndMove(t *testing.T) {
	d := newDesk(t)
	d.does(RunSet, words("1 --priority p3"), "", "o/app#1: priority P3", "HopperSetOption item=I1 field=PRI option=p3",
		"event queued o/app o/app#1: o/app#1: priority P3 (notify false)")
	d.does(RunSet, words("1 --priority P3"), "HopperSetOption", "no HopperSetOption", "hopper: couldn't set Priority to P3.",
		"HopperSetOption item=I1 field=PRI option=p3", "exit 1")

	d.does(RunMove, words("5 --top"), "", "moved o/app#5 to the top", "HopperMove item=I5",
		"event queued o/app o/app#5: o/app#5 moved to the top (notify false)")
	d.does(RunMove, words("5 --top"), "HopperMove", "no HopperMove", "hopper: couldn't move o/app#5.", "HopperMove item=I5", "exit 1")
	d.does(RunMove, words("5 --before 2"), "", "moved o/app#5 before o/app#2 (priority P0)",
		"HopperMove item=I5 after=I1", "HopperSetOption item=I5 field=PRI option=p0",
		"event queued o/app o/app#5: o/app#5 moved before o/app#2 (notify false)")
	d.does(RunMove, words("1 --after 3"), "", "moved o/app#1 after o/app#3 (priority -)", "HopperMove item=I1 after=I3",
		"HopperClear item=I1 field=PRI", "event queued o/app o/app#1: o/app#1 moved after o/app#3 (notify false)")
	d.does(RunMove, words("1 --after 3"), "HopperClear", "no HopperClear", "hopper: couldn't clear the priority of o/app#1.",
		"HopperMove item=I1 after=I3", "HopperClear item=I1 field=PRI", "exit 1")
	d.does(RunMove, words("1 --after 3"), "HopperMove", "no HopperMove", "hopper: couldn't move o/app#1.", "HopperMove item=I1 after=I3", "exit 1")
}

func TestQueueAdd(t *testing.T) {
	d := newDesk(t)
	add := func(text string) []string { return words("add " + text) }
	d.does(RunQueue, add("3 7"), "", "queued: o/app#3 (at 5)", "queued: o/app#7 (at 6)",
		"HopperSetNumber item=I3 field=Q number=5", "HopperSetNumber item=I7 field=Q number=6",
		"event queued o/app o/app#3: o/app#3 queued (at 5) (notify false)", "event queued o/app o/app#7: o/app#7 queued (at 6) (notify false)")
	d.does(RunQueue, add("5 3 O/app#3"), "", "already queued: o/app#5 (at 4)", "queued: o/app#3 (at 5)", "already queued: O/app#3 (at 5)",
		"HopperSetNumber item=I3 field=Q number=5", "event queued o/app o/app#3: o/app#3 queued (at 5) (notify false)")
	d.does(RunQueue, add("3"), "HopperSetNumber", "no HopperSetNumber", "hopper: couldn't set Queue.", "HopperSetNumber item=I3 field=Q number=5", "exit 1")
	d.does(RunQueue, add("--front 3"), "", "queued first: o/app#3",
		"HopperSetNumber item=I3 field=Q number=1", "HopperSetNumber item=I2 field=Q number=2", "HopperSetNumber item=I1 field=Q number=3", "HopperSetNumber item=I5 field=Q number=4",
		"event queued o/app o/app#3: o/app#3 queued (at 1) (notify false)")
	d.does(RunQueueAddQuiet, words("--front 1"), "",
		"HopperSetNumber item=I1 field=Q number=1", "HopperSetNumber item=I2 field=Q number=2", "HopperSetNumber item=I5 field=Q number=3")
	// What isn't queued doesn't count, so the place after -2 is -1.
	d.items("a.HopperProject", fields, node("Issue", "o/app", "1", "OPEN", "", "", `,"queue":{"number":-2}`), node("Issue", "o/app", "2", "OPEN", "", "", ""))
	d.does(RunQueue, add("2"), "", "queued: o/app#2 (at -1)", "HopperSetNumber item=I2 field=Q number=-1",
		"event queued o/app o/app#2: o/app#2 queued (at -1) (notify false)")
}

func TestQueueRemoveAndClear(t *testing.T) {
	d := newDesk(t)
	d.does(RunQueue, words("rm 3"), "", "not queued: o/app#3")
	d.does(RunQueue, words("rm 2 3"), "", "not queued: o/app#3", "removed from the queue: o/app#2 o/app#3",
		"HopperClear item=I2 field=Q", "HopperSetNumber item=I1 field=Q number=1", "HopperSetNumber item=I5 field=Q number=2",
		"event queued o/app O/App#2: O/App#2 taken off the queue (notify false)")
	d.does(RunQueue, words("rm 2"), "HopperClear", "no HopperClear", "hopper: couldn't clear Queue.", "HopperClear item=I2 field=Q", "exit 1")
	d.does(RunQueue, words("clear"), "", "queue cleared", "HopperClear item=I2 field=Q", "HopperClear item=I1 field=Q", "HopperClear item=I5 field=Q",
		"event queued - -: queue cleared (3 items) (notify false)")
	d.does(RunQueue, words("clear"), "HopperClear.2", "no HopperClear", "hopper: couldn't clear Queue.", "HopperClear item=I2 field=Q", "HopperClear item=I1 field=Q", "exit 1")
}

func TestClaim(t *testing.T) {
	d := newDesk(t)
	d.does(RunClaim, words("1 --lane lane-1"), "", "o/app#1: In progress, assigned to you",
		"HopperSetOption item=I1 field=ST option=prog", "issue-edit 1 o/app --add-assignee @me",
		"event claimed o/app o/app#1: o/app#1 claimed by lane-1 (notify false)")
	if got := d.read(state + "lanes/o/app/1.json"); !strings.Contains(got, `"lane-1"`) || !strings.Contains(got, "2026-12-15T01:02:03Z") {
		t.Errorf("record %q", got)
	}
	d.write(state+"lanes/o/app/2.json", `{"lane":"lane-1"}`)
	d.does(RunClaim, words("2 --lane lane-2"), "",
		"hopper: o/app#2 is In progress for lane-1; pick another item, or take it over with hopper claim o/app#2 --force.", "exit 1")
	d.does(RunClaim, words("4"), "issue-reopen", "no issue-reopen", "hopper: couldn't reopen o/app#4 on GitHub; nothing was changed.", "issue-reopen 4 o/app", "exit 1")
	d.does(RunClaim, words("5"), "pr-edit", "no pr-edit", "hopper: set o/app#5 to In progress, but couldn't assign it to you.",
		"HopperSetOption item=I5 field=ST option=prog", "pr-edit 5 o/app --add-assignee @me", "exit 1")
	d.does(RunClaim, words("1"), "HopperSetOption", "no HopperSetOption", "hopper: couldn't set Status to In progress.",
		"HopperSetOption item=I1 field=ST option=prog", "exit 1")
}

func TestStatus(t *testing.T) {
	d := newDesk(t)
	record := state + "lanes/o/app/1.json"
	d.write(record, "{}")
	d.does(RunStatus, words("1 in-progress"), "", "o/app#1: In progress", "HopperSetOption item=I1 field=ST option=prog")
	if d.read(record) == "" {
		t.Error("In progress must keep the lane's record")
	}
	d.does(RunStatus, words("1 in-review"), "", "o/app#1: In review", "HopperSetOption item=I1 field=ST option=rev")
	if d.read(record) != "" {
		t.Error("the lane's record is left")
	}
	d.does(RunStatus, []string{"1", "needs you", "--comment", "Why?\n\tOr not"}, "", "o/app#1: Needs you (commented)",
		"HopperSetOption item=I1 field=ST option=need", "issue-comment 1 o/app --body Why?\n\tOr not", "event parked o/app o/app#1: Why?  Or not")
	d.does(RunStatus, words("5 needs-you"), "", "o/app#5: Needs you", "HopperSetOption item=I5 field=ST option=need", "event parked o/app o/app#5: o/app#5 needs you")
	long := strings.Repeat("é", 201)
	d.does(RunStatus, []string{"5", "needs-you", "--comment", long}, "pr-comment", "no pr-comment", "hopper: set o/app#5 to Needs you, but couldn't post the comment.",
		"HopperSetOption item=I5 field=ST option=need", "pr-comment 5 o/app --body "+long, "event parked o/app o/app#5: "+strings.Repeat("é", 199)+"…", "exit 1")
	d.does(RunStatus, words("3 todo"), "", "o/app#3: Todo (still waiting for #1, o/web#9; hopper hold o/app#3 --clear ends that)",
		"HopperSetOption item=I3 field=ST option=todo")
	d.does(RunStatus, words("4 todo"), "", "o/app#4: Todo (reopened)", "issue-reopen 4 o/app", "HopperSetOption item=I4 field=ST option=todo")
	d.does(RunStatus, words("4 todo"), "issue-reopen", "no issue-reopen", "hopper: couldn't reopen o/app#4 on GitHub; nothing was changed.", "issue-reopen 4 o/app", "exit 1")

	done, closing := "HopperSetOption item=I1 field=ST option=done", "issue-close 1 o/app --reason completed"
	d.does(RunStatus, words("1 done"), "", "o/app#1: Done (closed)", done, closing)
	d.does(RunStatus, words("1 done --no-close"), "", "o/app#1: Done", done)
	d.does(RunStatus, words("1 done"), "issue-close", "no issue-close", "hopper: set o/app#1 to Done, but couldn't close the issue on GitHub.", done, closing, "exit 1")
	d.write("a.issue-view", "CLOSED\n") // a workflow of the project got there first
	d.does(RunStatus, words("1 done"), "issue-close", "o/app#1: Done (closed)", done, closing)
}

// Why an item is parked goes into its event, and only there (#256).
func TestStatusReasons(t *testing.T) {
	d := newDesk(t)
	log := func(want ...string) {
		t.Helper()
		if got := d.read(state + "events.jsonl"); strings.Count(got, "\n") != len(want) {
			t.Errorf("%d events wanted: %s", len(want), got)
		} else {
			for i, line := range strings.Split(strings.TrimSpace(got), "\n") {
				if !strings.HasSuffix(line, want[i]+"}") {
					t.Errorf("event %s doesn't end with %s", line, want[i])
				}
			}
		}
	}
	need := "HopperSetOption item=I1 field=ST option=need"
	parked := "event parked o/app o/app#1: o/app#1 needs you"
	repeats := "event duplicate o/app o/app#1: o/app#1 is a duplicate of O/Web#9 (notify false)"
	for _, reason := range parkReasons {
		d.does(RunStatus, words("1 needs-you --reason "+reason), "", "o/app#1: Needs you", need, parked)
		log(`"train":null,"reason":"` + reason + `"`)
	}
	d.does(RunStatus, words("1 needs-you"), "", "o/app#1: Needs you", need, parked)
	log(`"train":null`)
	both := []string{`"notify":false,"duplicate_of":"O/Web#9"`, `"train":null,"reason":"duplicate","duplicate_of":"O/Web#9"`}
	d.does(RunStatus, words("1 needs-you --duplicate-of O/Web#9"), "", "o/app#1: Needs you", need, repeats, parked)
	log(both...)
	// The comment fails after the Status is written: the events are there all the same.
	d.does(RunStatus, words("1 needs-you --duplicate-of O/Web#9 --comment x"), "issue-comment", "no issue-comment",
		"hopper: set o/app#1 to Needs you, but couldn't post the comment.", need, "issue-comment 1 o/app --body x", repeats,
		"event parked o/app o/app#1: x", "exit 1")
	log(both...)
	d.does(RunStatus, words("1 done --no-close --duplicate-of O/Web#9"), "", "o/app#1: Done", "HopperSetOption item=I1 field=ST option=done", repeats)
	log(both[0])
	// A train's own reason, which nobody else can give.
	d.does(RunStatusCar, words("--reason exclusion 1 needs-you"), "", "true"+need, parked)
	log(`"train":null,"reason":"exclusion"`)

	for args, want := range map[string]string{
		"1 needs-you --reason":                           "--reason needs a value.",
		"1 needs-you --reason exclusion":                 "--reason takes question, audits, limit, owner-step or not-ready: exclusion",
		"1 todo --reason question":                       "--reason only goes with needs-you.",
		"1 needs-you --duplicate-of":                     "--duplicate-of needs an issue ref.",
		"1 todo --duplicate-of 2":                        "--duplicate-of only goes with needs-you or done.",
		"1 needs-you --reason question --duplicate-of 2": "use either --reason or --duplicate-of.",
		"1 needs-you --duplicate-of O/App#1":             "o/app#1 can't be a duplicate of itself.",
	} {
		d.does(RunStatus, words(args), "", "hopper: "+want, "exit 2")
	}
}

// What a train gets: how far it came, and no answer.
func TestStatusCar(t *testing.T) {
	d := newDesk(t)
	todo := "HopperSetOption item=I1 field=ST option=todo"
	d.does(RunStatusCar, words("1 todo --comment x"), "", "true"+todo, "issue-comment 1 o/app --body x")
	d.does(RunStatusCar, words("1 todo --comment x"), "issue-comment", "no issue-comment", "hopper: set o/app#1 to Todo, but couldn't post the comment.",
		"true"+todo, "issue-comment 1 o/app --body x", "exit 1")
	d.does(RunStatusCar, words("1 todo --comment x"), "HopperSetOption", "no HopperSetOption", "hopper: couldn't set Status to Todo.", todo, "exit 1")
	d.does(RunStatusCar, words("--keep-taken 4 todo --comment x"), "", "reopened trueissue-reopen 4 o/app", "HopperSetOption item=I4 field=ST option=todo", "issue-comment 4 o/app --body x")
	// Somebody has it: only the comment.
	d.does(RunStatusCar, words("--keep-taken 2 todo --comment x"), "", "trueissue-comment 2 o/app --body x")
	d.does(RunStatusCar, words("--keep-taken 3 todo --comment x"), "issue-comment", "no issue-comment",
		"hopper: left o/app#3 as it is (Needs you), but couldn't post the comment.", "trueissue-comment 3 o/app --body x", "exit 1")
}

// On the next try, In progress with no lane's record may be a workflow's doing: the comment says so.
func TestStatusCarReopenedBefore(t *testing.T) {
	d := newDesk(t)
	again := words("--keep-taken --reopened 2 todo --comment x")
	d.write(state+"lanes/o/app/2.json", `{"lane":null}`)
	d.does(RunStatusCar, again, "", "trueissue-comment 2 o/app --body x")
	if err := os.Remove(filepath.Join(d.home, state, "lanes/o/app/2.json")); err != nil {
		t.Fatal(err)
	}
	d.does(RunStatusCar, again, "",
		"hopper: o/app#2 is In progress, but no lane is known to have it; if nobody does, run hopper status o/app#2 todo.",
		"trueissue-comment 2 o/app --body x", "", "This issue is In progress, but no lane is known to have it: a workflow of the project may have "+
			"set that when the issue was reopened. If nobody has it, run `hopper status o/app#2 todo`.")
}

// An answer that can't be printed fails the command, after all of its writes and events. Not add: it
// succeeds when its items were added (#231), and fails only when GitHub does.
func TestAnswersThatCantBePrinted(t *testing.T) {
	const unsaid = "hopper: can't print the answer: disk full.\n"
	d := newDesk(t)
	d.write("a.issues", "1\n11\n12\n")
	for _, tt := range []struct {
		c              command
		args, fail     string
		code           int
		said           string
		sent           string
		writes, events int
	}{
		{RunQueue, "add 3 7", "", run.Error, unsaid, "HopperSetNumber", 2, 2},
		{RunAdd, "11 12", "", run.OK, unsaid + unsaid, "HopperAdd", 2, 2},
		{RunAdd, "1", "", run.OK, unsaid, "HopperAdd", 0, 0},
		{RunAdd, "--repo o/app --open", "", run.OK, unsaid + unsaid + unsaid, "HopperAdd", 2, 1},
		{RunAdd, "--repo o/app --open", "HopperAdd.2", run.Error,
			unsaid + "no HopperAdd\nhopper: couldn't add o/app#12 to the project.\n" + unsaid, "HopperAdd", 2, 1},
	} {
		d.write("writes", "")
		d.write("n.HopperAdd", "")
		d.write("fail", tt.fail)
		d.write(state+"events.jsonl", "")
		var said strings.Builder
		code := tt.c(t.Context(), words(tt.args), run.Env{Getenv: func(name string) string { return d.vars[name] },
			Stdout: full{}, Stderr: &said, Clock: clock.Real()})
		if code != tt.code || said.String() != tt.said {
			t.Errorf("%s, failing %q: exit %d, %q", tt.args, tt.fail, code, said.String())
		}
		if got := strings.Count(d.read("writes"), tt.sent+" "); got != tt.writes {
			t.Errorf("%s, failing %q: %d times %s, want %d", tt.args, tt.fail, got, tt.sent, tt.writes)
		}
		if got := strings.Count(d.read(state+"events.jsonl"), "\n"); got != tt.events {
			t.Errorf("%s, failing %q: %d events, want %d", tt.args, tt.fail, got, tt.events)
		}
	}
}

func TestDone(t *testing.T) {
	d := newDesk(t)
	d.does(RunDone, words("3 --pr https://x/1"), "", "o/app#3: In review, PR https://x/1 (the issue stays open until the PR merges or you run hopper shipped o/app#3)",
		"HopperSetOption item=I3 field=ST option=rev", "issue-comment 3 o/app --body Implemented in https://x/1.", "event in-review o/app o/app#3: o/app#3 is In review: https://x/1")
	d.does(RunDone, words("3 --pr 12"), "issue-comment", "no issue-comment", "hopper: set o/app#3 to In review, but couldn't post the PR note.",
		"HopperSetOption item=I3 field=ST option=rev", "issue-comment 3 o/app --body Implemented in o/app#12.", "exit 1")
	d.does(RunDone, words("2"), "HopperClear", "no HopperClear", "hopper: couldn't clear Queue.",
		"HopperSetOption item=I2 field=ST option=rev", "HopperClear item=I2 field=Q", "exit 1")
}

func TestShipped(t *testing.T) {
	d := newDesk(t)
	done, closing := "HopperSetOption item=I3 field=ST option=done", "issue-close 3 o/app --reason completed"
	d.does(RunShipped, words("3"), "", "o/app#3: Done, shipping noted, issue closed", done, "issue-comment 3 o/app --body Shipped.", closing)
	d.does(RunShipped, words("3 --commit ABCDEF1 --comment more"), "", "o/app#3: Done, shipped in abcdef1, issue closed", done,
		"issue-comment 3 o/app --body Shipped in abcdef1.", "", "more", closing)
	d.does(RunShipped, words("3 --commit abcdef1 --merged"), "", "o/app#3: Done, merged in abcdef1, issue closed", done,
		"issue-comment 3 o/app --body Merged in abcdef1.", closing)

	// What can fail, and how to finish.
	d.does(RunShipped, words("3"), "HopperSetOption", "no HopperSetOption", "hopper: couldn't set Status to Done.", done, "exit 1")
	d.does(RunShipped, words("3"), "issue-comment", "no issue-comment", "hopper: couldn't post the shipping comment on o/app#3. Run hopper shipped again to finish.",
		done, "issue-comment 3 o/app --body Shipped.", "exit 1")
	d.does(RunShipped, words("3"), "issue-close", "no issue-close", "hopper: o/app#3 is Done and its shipping is noted, but couldn't close the issue on GitHub.",
		done, "issue-comment 3 o/app --body Shipped.", closing, "exit 1")

	// Shipped already: nothing is written again.
	d.view(`{"state":"CLOSED","comments":[{"body":null},{"body":" shipped in ABCDEF1. \r\nmore"}]}`)
	d.does(RunShipped, words("4 --commit abcdef1"), "", "o/app#4: already shipped (Done, closed, shipping comment found)")
	d.does(RunShipped, words("4 --commit abcdef2"), "", "o/app#4: shipped in abcdef2", "issue-comment 4 o/app --body Shipped in abcdef2.")
}

func TestShippedReleasesWhatWaited(t *testing.T) {
	d := newDesk(t)
	// #3 waits for o/web#9 too. #7 waited for two others, which are closed.
	line := "No longer waiting: o/app#1, o/app#11 and o/web#9 shipped."
	d.view(`{"state":"CLOSED","comments":[{"body":"Shipped."}]}`)
	base := []string{"HopperSetOption item=I1 field=ST option=done", "HopperClear item=I1 field=Q", "HopperSetNumber item=I5 field=Q number=2"}
	shipped := "o/app#1: Done, off the queue"
	posted := "issue-comment 7 o/app --body " + line
	sorry := "hopper: couldn't note on every item that waited for o/app#1 that it can go on; they are back in Todo anyway."
	d.does(RunShipped, words("1"), "", append(append([]string{shipped, "o/app#7: no longer waiting, back to Todo"}, base...), posted)...)
	d.does(RunShipped, words("1"), "issue-comment", append(append([]string{"no issue-comment", sorry, shipped}, base...), posted)...)
	// Noted already: not twice.
	d.write("a.HopperLaneItems", `{"data":{"nodes":[{"id":"C7","comments":{"nodes":[{"body":"x"},{"body":"`+line+`\r\nmore"}]}}]}}`)
	d.does(RunShipped, words("1"), "", append([]string{shipped}, base...)...)
}

// A train's own board counts only when GitHub can't give a new one, and then Done is always written.
func TestShippedCar(t *testing.T) {
	d := newDesk(t)
	d.view(`{"state":"CLOSED","comments":[{"body":"Shipped in abcdef1."}]}`)
	d.write("old", `{"project_id":"P","title":"H","url":"u","fields":[{"id":"ST","name":"Status","type":"SINGLE_SELECT","options":[{"id":"done","name":"Done"}]}],
		"items":[{"item_id":"OLD","content_id":"C4","kind":"issue","repo":"o/app","number":4,
		"ref":"o/app#4","title":"T","url":"u","state":"CLOSED","labels":[],"labels_cut":false,"priority":null,"status":"Done","board_status":"Done",
		"queue":null,"archived":false,"position":0,"blockers":[]}]}`)
	car := func(file string) []string {
		return []string{"--board", filepath.Join(d.home, file), "o/app#4", "--commit", "abcdef1"}
	}
	already := "o/app#4: already shipped (Done, closed, shipping comment found)"
	d.does(RunShippedCar, car("old"), "", already)
	d.does(RunShippedCar, car("old")[2:], "", already)
	unread := []string{"no HopperProject", "hopper: can't read project 1 of o. Check: hopper doctor"}
	d.does(RunShippedCar, car("old"), "HopperProject", append(unread, "o/app#4: Done", "HopperSetOption item=OLD field=ST option=done")...)
	d.does(RunShippedCar, car("old")[2:], "HopperProject", append(unread, "exit 1")...)
	d.does(RunShippedCar, car("none"), "", "hopper: can't read the board in "+filepath.Join(d.home, "none")+": open "+
		filepath.Join(d.home, "none")+": no such file or directory.", "exit 1")
}

func TestHold(t *testing.T) {
	d := newDesk(t)
	until := "HopperBlock issue=C2 blocker="
	d.write(state+"lanes/o/app/2.json", "{}")
	d.does(RunHold, words("2 --until 1 O/APP#1 o/web#9"), "", "O/App#2: Waiting for #1, o/web#9 (back to Todo by itself after that)",
		until+"C1", until+"C9", "HopperSetOption item=I2 field=ST option=todo")
	if d.read(state+"lanes/o/app/2.json") != "" {
		t.Error("the lane's record is left")
	}
	for args, why := range map[string]string{
		"1 --until 7": "o/app#1 can't wait for o/app#7: o/app#7 already waits for o/app#1 (directly or through others).",
		"1 --until 3": "o/app#1 can't wait for o/app#3: o/app#3 already waits for o/app#1 (directly or through others).",
		"1 --until 4": "o/app#4 is already done, so there is nothing to wait for.",
		"1 --until 5": "o/app#5 is a pull request, and GitHub can only link issues; wait for the issue it closes.",
		"5 --until 1": "o/app#5 is a pull request, and GitHub can only link issues; hold the issue it closes.",
		"4 --until 1": "o/app#4 is already done, so it can't wait.",
	} {
		d.does(RunHold, words(args), "", "hopper: "+why, "exit 1")
	}
	d.does(RunHold, words("1 --until 1"), "", "hopper: o/app#1 can't wait for itself.", "exit 2")
	d.does(RunHold, words("2 --until 1"), "HopperBlock", "no HopperBlock",
		"hopper: couldn't link O/App#2 to o/app#1 on GitHub, so its Status wasn't changed. Run hopper hold again to finish.", until+"C1", "exit 1")

	d.does(RunHold, words("3 --clear"), "", "o/app#3: no longer waiting (Needs you)", "HopperUnblock issue=C3 blocker=C1", "HopperUnblock issue=C3 blocker=C9")
	d.does(RunHold, words("1 --clear"), "", "o/app#1 isn't waiting for anything.")
	d.does(RunHold, words("3 --clear"), "HopperUnblock", "no HopperUnblock",
		"hopper: couldn't remove the link from o/app#3 to o/app#1 on GitHub. Run hopper hold o/app#3 --clear again to finish.", "HopperUnblock issue=C3 blocker=C1", "exit 1")
}

// Two issues that block each other, as GitHub's own page allows: looking through them ends.
func TestHoldLooksThroughALoop(t *testing.T) {
	d := newDesk(t)
	by := func(n string) string {
		return `{"id":"C` + n + `","number":` + n + `,"state":"OPEN","repository":{"nameWithOwner":"o/app"}}`
	}
	d.items("a.HopperProject", fields, node("Issue", "o/app", "1", "OPEN", "", "", `,"status":{"name":"Todo"}`),
		node("Issue", "o/app", "2", "OPEN", "", by("3"), ""), node("Issue", "o/app", "3", "OPEN", "", by("2"), ""))
	d.does(RunHold, words("1 --until 2"), "", "o/app#1: Waiting for #2 (back to Todo by itself after that)", "HopperBlock issue=C1 blocker=C2")
}

// Each command that takes a lock changes nothing when it can't wait for it. set takes none.
func TestChangesNeedTheirLock(t *testing.T) {
	d := newDesk(t)
	d.vars["HOPPER_LANE_LOCK_WAIT"] = "x"
	for args, c := range map[string]command{"11": RunAdd, "1": RunClaim, "1 todo": RunStatus, "2": RunDone, "3": RunShipped, "1 --until 2": RunHold,
		"1 --top": RunMove, "add 3": RunQueue, "rm 1": RunQueue, "clear": RunQueue} {
		d.does(c, words(args), "", "hopper: HOPPER_LANE_LOCK_WAIT takes whole seconds: x", "exit 2")
	}
	d.does(RunSet, words("1 --priority P1"), "", "o/app#1: priority P1", "HopperSetOption item=I1 field=PRI option=p1",
		"event queued o/app o/app#1: o/app#1: priority P1 (notify false)")
}
