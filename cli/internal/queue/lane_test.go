package queue

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

const (
	claimSent  = "HopperSetOption item=I1 field=ST option=prog\nissue-edit 1 o/app --add-assignee @me"
	claimedOne = "P1  o/app#1  T1  (In progress; queue)  claimed"
)

// down makes the calls to GitHub named in ops fail as they do while it can't be reached.
func (d *desk) down(ops string) {
	script := strings.Replace(fakeGH, "HOME", d.home, 1)
	at := strings.LastIndex(script, "if grep -qx")
	d.write("bin/gh", script[:at]+`case " `+ops+` " in *" $op "*) echo 'gh: HTTP 502' >&2; exit 1 ;; esac`+"\n"+script[at:])
	d.vars["HOPPER_RETRY_SECONDS"] = "0"
}

func TestLaneNext(t *testing.T) {
	d := newDesk(t)
	d.does(RunLane, []string{"next", "O/app"}, "", "P1  o/app#1  T1  (Todo; queue)")
	d.does(RunLane, []string{"next", "o/none", "--claim"}, "",
		"hopper: no item for a lane in o/none: nothing in Todo that a lane may take.", "exit 3")
}

func TestLaneNextAsJSON(t *testing.T) {
	d := newDesk(t)
	d.items("a.HopperProject", fields, node("Issue", "o/app", "1", "OPEN", `{"name":"Bug"}`, "", `,"priority":{"name":"P1"},"queue":{"number":2.5}`))
	d.write("a.HopperLaneItems", `{"data":{"nodes":[{"id":"C1","comments":{"nodes":[
		{"body":"Duet prep (supersedes the one from 2026-12-01):\nVerdict: ready\nPlanned at: abcdef0","createdAt":"T1"},{"body":"Yes\r\nok","createdAt":"T2"}]},
		"closedByPullRequestsReferences":{"nodes":[{"number":8,"url":"u/8","state":"OPEN","isDraft":true,"headRefName":"fix","createdAt":"T",
		"repository":{"nameWithOwner":"o/app"}}]}}]}}`)
	code, out, said := d.run(RunLane, "next", "o/app", "--json")
	var got any
	if err := json.Unmarshal([]byte(out), &got); code != 0 || said != "" || err != nil {
		t.Fatalf("exit %d, %v, %q", code, err, said)
	}
	short, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"bump":null,"claimed":false,"kind":"issue","labels":["Bug"],"number":1,"owner_answers":[{"at":"T2","body":"Yes\nok"}],` +
		`"pr":{"draft":true,"head_branch":"fix","number":8,"ref":"o/app#8","url":"u/8"},` +
		`"prep":{"at":"T1","planned_at":"abcdef0","supersedes":"2026-12-01","verdict":"ready"},` +
		`"priority":"P1","queue":2.5,"ref":"o/app#1","repo":"o/app","status":null,"title":"T1","url":"u/1","why":"queue"}`
	if string(short) != want {
		t.Errorf("got\n%s\nwant\n%s", short, want)
	}
	if !strings.HasPrefix(out, "{\n  \"ref\": \"o/app#1\",\n  \"kind\": \"issue\",\n") {
		t.Errorf("the keys aren't in their order:\n%s", out)
	}
	d.does(RunLane, []string{"next", "o/app"}, "", "P1  o/app#1  T1  [Bug]  (Todo; queue)  PR o/app#8")
}

func TestTheOrderOfLanes(t *testing.T) {
	d := newDesk(t)
	item := func(n int, kind, labels, more string) string {
		return node(kind, "o/app", strconv.Itoa(n), "OPEN", labels, "", more)
	}
	ready := `{"name":"Ready-for-Claude"}`
	nodes := []string{
		item(1, "Issue", "", `,"priority":{"name":"P2"}`),
		item(2, "Issue", "", `,"priority":{"name":"P0"}`),
		item(3, "Issue", "", `,"priority":{"name":"P0"}`),
		item(4, "Issue", ready, `,"priority":{"name":"P3"}`),
		item(5, "Issue", ready, `,"queue":{"number":10}`),
		item(6, "PullRequest", "", `,"queue":{"number":9.5}`),
		item(7, "Issue", "", ""),                      // sent back
		item(8, "Issue", "", `,"queue":{"number":3}`), // sent back, and in the queue
		item(9, "Issue", `{"name":"Needs-Owner"}`, `,"priority":{"name":"P0"}`),
		item(10, "Issue", `{"name":"bug"},{"name":"WONTFIX"}`, `,"priority":{"name":"P0"}`),
		item(11, "Issue", "", `,"priority":{"name":"P0"},"isArchived":true`),
		item(12, "Issue", "", `,"priority":{"name":"P0"},"status":{"name":"In review"}`),
	}
	d.write("a.HopperLaneItems", `{"data":{"nodes":[{"id":"C7","comments":{"nodes":[{"body":"Train bump: x"}]}},
		{"id":"C8","comments":{"nodes":[{"body":"Train bump: x"}]}}]}}`)
	var got []string
	for range nodes {
		d.items("a.HopperProject", fields, nodes...)
		code, out, said := d.run(RunLane, "next", "o/app")
		if code == 3 {
			break
		}
		if code != 0 {
			t.Fatalf("exit %d: %s", code, said)
		}
		_, number, _ := strings.Cut(out, "#")
		number, _, _ = strings.Cut(number, " ")
		_, why, _ := strings.Cut(out, "; ")
		why, _, _ = strings.Cut(why, ")")
		got = append(got, number+" "+why)
		n, err := strconv.Atoi(number)
		if err != nil {
			t.Fatal(err)
		}
		nodes[n-1] = item(n, "Issue", "", `,"status":{"name":"Done"}`)
	}
	want := "8 bump, 7 bump, 6 queue, 5 queue, 4 ready-for-claude, 2 priority, 3 priority, 1 priority"
	if strings.Join(got, ", ") != want {
		t.Errorf("got  %s\nwant %s", strings.Join(got, ", "), want)
	}
}

func TestLaneNextClaims(t *testing.T) {
	d := newDesk(t)
	d.vars["HOPPER_LANE_TRACE"], d.vars["REX_PAIR_LANE"] = filepath.Join(d.home, "trace"), "2"
	d.does(RunLane, []string{"next", "o/app", "--claim"}, "", claimedOne, claimSent,
		"event claimed o/app o/app#1: o/app#1 claimed by lane-2 (notify false)")
	var events []string
	for line := range strings.Lines(d.read("trace")) {
		events = append(events, strings.Fields(line)[2])
	}
	if got := strings.Join(events, " "); got != "lock board-read board-loaded claimed release" {
		t.Errorf("trace = %s", got)
	}
	if got := d.read(state + "lanes/o/app/1.json"); !strings.Contains(got, `"o/app#1"`) {
		t.Errorf("record = %s", got)
	}
	for _, lock := range []string{"lane-locks/o/app.lock", "lanes/o/app.lock"} {
		if _, err := os.Stat(filepath.Join(d.home, state, lock)); !os.IsNotExist(err) {
			t.Errorf("%s is left: %v", lock, err)
		}
	}
	d.does(RunLane, []string{"next", "o/app", "--claim", "--lane", "me"}, "", claimedOne, claimSent,
		"event claimed o/app o/app#1: o/app#1 claimed by me (notify false)")
}

func TestLaneNextThatCantGoOn(t *testing.T) {
	claim, look := []string{"next", "o/app", "--claim"}, []string{"next", "o/app"}
	d := newDesk(t)
	d.does(RunLane, claim, "HopperProject", "no HopperProject", "hopper: can't read project 1 of o. Check: hopper doctor", "exit 1")
	d.does(RunLane, look, "HopperLaneItems", "no HopperLaneItems",
		"hopper: can't read the comments of o/app's candidates; check gh auth status and try again.", "exit 1")
	d.does(RunLane, claim, "HopperSetOption", "no HopperSetOption", "hopper: couldn't set Status to In progress.",
		"HopperSetOption item=I1 field=ST option=prog", "exit 1")
	for answer, want := range map[string]string{
		"{}":                     "hopper: GitHub's answer about the comments of o/app's candidates isn't what hopper expects; try again, and report it if it stays.",
		`{"data":{"nodes":[3]}}`: "hopper: can't order the items of o/app, as GitHub's answer about them isn't what hopper expects; try again, and report it if it stays.",
	} {
		d.write("a.HopperLaneItems", answer)
		d.does(RunLane, claim, "", want, "exit 1")
	}

	// What can work in a few minutes is exit 4.
	d.down("HopperLaneItems")
	d.does(RunLane, claim, "", "gh: HTTP 502", "hopper: can't reach GitHub to read the comments of o/app's candidates; try again in a few minutes.", "exit 4")
	d.down("HopperProject")
	d.does(RunLane, look, "", "gh: HTTP 502", "hopper: can't reach GitHub to read project 1 of o; try again in a few minutes.", "exit 4")
	d.write(fmt.Sprintf(state+"lane-locks/o/app.lock/pid.%d", os.Getppid()), "")
	d.vars["HOPPER_LANE_LOCK_WAIT"] = "0"
	d.want(RunLane, "next o/app --claim", 4, "", "hopper: another hopper command is holding the lock for o/app; try again in a minute.\n")
}

func TestLaneNextUsage(t *testing.T) {
	d := newDesk(t)
	for args, want := range map[string]string{
		"later o/app":           "unknown lane command: later o/app (see hopper lane --help)",
		"next":                  "usage: hopper lane next OWNER/REPO [--claim [--lane NAME]] [--json]",
		"next app":              "lane next takes owner/repo: app",
		"next o/app o/b":        "lane next takes one owner/repo.",
		"next -x":               "unknown option for lane next: -x (see hopper lane --help)",
		"next o/app --lane":     "--lane needs a name.",
		"next o/app --lane a/b": "--lane takes 1 to 64 letters, digits, dots, colons, - or _: a/b",
		"next o/app --lane a":   "--lane only goes with --claim.",
	} {
		d.does(RunLane, strings.Fields(args), "", "hopper: "+want, "exit 2")
	}
}

// A rex-pair lane holds one item at a time: one opened again after a restart is told to take the next item.
func TestALaneHoldsOneItem(t *testing.T) {
	d := newDesk(t)
	d.vars["REX_PAIR_LANE"] = "2"
	d.write(state+"lanes/o/app/2.json", `{"lane":"lane-2","ref":"o/app#2","claimed_at":"2026-12-15T00:00:00Z"}`)
	d.does(RunLane, []string{"next", "o/app", "--claim"}, "",
		"hopper: lane-2 already has o/app#2 in progress, so it takes no other item; stop here: the owner or hopper up tells it how to go on.", "exit 1")
	// Named by --lane, it claims as before.
	d.does(RunLane, []string{"next", "o/app", "--claim", "--lane", "lane-2"}, "", claimedOne, claimSent,
		"event claimed o/app o/app#1: o/app#1 claimed by lane-2 (notify false)")
	// A record of another lane, or of an item no longer In progress, doesn't count.
	d = newDesk(t)
	d.vars["REX_PAIR_LANE"] = "2"
	d.write(state+"lanes/o/app/2.json", `{"lane":"lane-1","ref":"o/app#2","claimed_at":"2026-12-15T00:00:00Z"}`)
	d.write(state+"lanes/o/app/3.json", `{"lane":"lane-2","ref":"o/app#3","claimed_at":"2026-12-15T00:00:00Z"}`)
	d.does(RunLane, []string{"next", "o/app", "--claim"}, "", claimedOne, claimSent,
		"event claimed o/app o/app#1: o/app#1 claimed by lane-2 (notify false)")
}
