package desk

import (
	"strings"
	"testing"

	"github.com/holtonma/hopper/cli/internal/jsontext"
	"github.com/holtonma/hopper/cli/internal/run"
)

// answer is what another machine says. A change is applied to its JSON text.
const answer = `{"v":1,"cursor":{"saved":null,"end":3,"from":2},"notes":[{"n":1,"at":"T","text":"x"}],
 "trains":[{"repo":"o/far","enabled":true,"stopped":null,"window":{"open":false,"reason":"r"},"ready":null,"today":1,"budget":null,
   "open_train":{"id":"t","phase":null,"hold":true},"recent":[{"id":"a","status":null,"when":null,"cars":[1],"merge_only":false,"notify":true}]},
  {"repo":"o/bad","error":"why"}],
 "lanes":[{"repo":"o/app","lane":null,"ref":"O/APP#1","claimed_at":"T","block":"block:a","registered":true,
   "pane":{"block":"block:a","state":"idle","paused_until":null},"review":{"run":"r","kind":"audit","n":null,"outcome":"ok","verdict":null}}],
 "conductors":[{"repo":"o/far","registered":true,"train":"t","phase":null,"pane":null,"review":null,"review_limit":50}]}`

func TestAnswersAreChecked(t *testing.T) {
	if readable([]byte(answer)) == nil {
		t.Fatal("a good answer must be taken")
	}
	for _, tt := range [][2]string{
		{`"v":1`, `"v":1.0`}, {`"v":1`, `"v":1,"more":[1]`}, {`"phase":null,"hold":true`, `"phase":"ci"`}, {`,"review_limit":50`, ""},
	} {
		if readable([]byte(strings.Replace(answer, tt[0], tt[1], 1))) == nil {
			t.Errorf("%s must be taken", tt[1])
		}
	}
	for _, tt := range [][2]string{
		{`"v":1`, `"v":2`}, {`"v":1`, `"v":"1"`}, {`{"saved":null`, `{"saved":"1"`}, {`"end":3`, `"end":{}`}, {`"text":"x"`, `"text":5`},
		{`"n":1`, `"n":null`}, {`"repo":"o/far","enabled"`, `"repo":null,"enabled"`}, {`"stopped":null`, `"stopped":"x"`}, {`"open":false`, `"open":0`},
		{`"hold":true`, `"hold":"x"`}, {`"cars":[1]`, `"cars":["1"]`}, {`"error":"why"`, `"error":null`}, {`{"repo":"o/bad","error":"why"}`, "5"},
		{`"lane":null`, `"lane":5`}, {`"state":"idle"`, `"state":"odd"`}, {`"run":"r"`, `"run":null`}, {`"review_limit":50`, `"review_limit":null`},
		{`"conductors":[`, `"conductors":[5,`}, {`"lanes":[`, `"lanes":{},"x":[`}, {`{"v":1`, `{} {"v":1`}, {`{"v":1`, `[{"v":1`},
	} {
		text := strings.Replace(answer, tt[0], tt[1], 1)
		if text == answer || readable([]byte(text)) != nil {
			t.Errorf("%s must not be taken", tt[1])
		}
	}
	if readable([]byte(answer+"{}")) != nil || readable(nil) != nil {
		t.Error("an answer is one value")
	}
}

// Every machine is in the brief: with its state, or with why there is none.
func TestMachines(t *testing.T) {
	b := newBox(t)
	b.config("machine=mini # small", "machine=off", "machine=quiet", "machine=bare", "machine=old", "machine=junk", "machine=failed", "machine=silent", "machine=killed", "machine=hung")
	b.write("hosts/mini", "printf '%s' \"$3\" >asked-mini; cat answer")
	b.write("answer", answer)
	b.write("hosts/off", "printf 'first\\nssh: connect to host off:\\tno\\n \\n' >&2; exit 255")
	b.write("hosts/quiet", "exit 255")
	b.write("hosts/bare", "exit 127")
	b.write("hosts/old", "exit 2")
	b.write("hosts/junk", "echo '{\"v\": 1}'")
	b.write("hosts/failed", "echo 'hopper: it broke' >&2; exit 1")
	b.write("hosts/silent", "exit 7")
	b.write("hosts/killed", "kill -KILL $$")
	b.write("hosts/hung", "trap '' TERM; while :; do sleep 1; done")
	t.Setenv("HOPPER_DESK_WAIT", "3")
	doc := b.json("brief")
	b.has(doc, map[string]string{
		"machines.0.local": "true", "machines.0.error": "null",
		"machines.1.name": `"mini"`, "machines.1.local": "false", "machines.1.error": "null", "machines.1.cursor.from": "2", "machines.1.v": "null",
		"machines.2.error":  `"can't be reached with ssh: ssh: connect to host off: no"`,
		"machines.3.error":  `"can't be reached with ssh: no message"`,
		"machines.4.error":  `"hopper is not on PATH there; install it, or link it into ~/.local/bin."`,
		"machines.5.error":  `"its hopper has no desk command yet; update hopper there."`,
		"machines.6":        `{"name":"junk","local":false,"error":"its answer isn't one this hopper can read; update hopper on both machines."}`,
		"machines.7.error":  `"hopper there failed: hopper: it broke"`,
		"machines.8.error":  `"hopper there failed: exit 7"`,
		"machines.9.error":  `"hopper there failed: exit 137"`,
		"machines.10.error": `"it didn't answer within 3 seconds."`,
		"repos.0.repo":      `"o/app"`, "repos.1.repo": `"o/bad"`, "repos.2.repo": `"o/far"`, "generated_at": `"2026-12-19T10:02:03Z"`,
	})
	b.config("machine=-x")
	b.want(run.Error, "", "hopper: machine= in "+b.home+"/.config/hopper/config takes an ssh host, like mini or me@mini: -x\n", "brief")
	b.remove(".config/hopper/config")
	b.write(".config/hopper/config/x", "")
	if code := b.desk("brief"); code != run.Error || !strings.Contains(b.stderr.String(), "can't read hopper's config") {
		t.Errorf("got %d, %s", code, &b.stderr)
	}
}

func TestASignalStopsIt(t *testing.T) {
	b := newBox(t)
	b.config("machine=mini")
	b.write("hosts/mini", "kill -TERM $PPID; exec sleep 300")
	b.want(143, "", "", "brief")
	b.write("bin/rex-pair", "#!/bin/sh\nkill -INT $PPID; exec sleep 300\n")
	b.want(130, "", "", "machine", "--json")
}

func TestBoard(t *testing.T) {
	b := newBox(t)
	b.enable("o/trains")
	b.enable("o/app")
	b.board(`{"ref":"O/App#1","title":"One"}`, `{"ref":"o/app#2","queue":2}`, `{"ref":"o/app#3","queue":1}`, `{"ref":"o/app#4","status":"Todo"}`,
		`{"ref":"o/app#5"}`, `{"ref":"o/app#6"}`, `{"ref":"o/app#7","status":"Needs you","title":"Seven"}`, `{"ref":"o/app#8","blocked":["o/x#1"]}`,
		`{"ref":"o/app#9","status":"In review"}`, `{"ref":"o/app#10","state":"CLOSED"}`, `{"ref":"o/old#11","archived":true}`, `{"ref":"o/app#12","labels":["owner-task"]}`)
	nodes := `{"id":"C_O/App#1","comments":{"nodes":[]}},{"id":"C_o/app#2","comments":{"nodes":[]}},{"id":"C_o/app#3","comments":{"nodes":[]}},` +
		`{"id":"C_o/app#4","comments":{"nodes":[]}},{"id":"C_o/app#5","comments":{"nodes":[]}}`
	b.comments(`[` + nodes + `,{"id":"C_o/app#6","comments":{"nodes":[{"body":"Train bump: CI"}]}}]`)
	doc := b.json("brief")
	b.has(doc, map[string]string{
		"board": "null", "next_error": "null",
		"repos.0.repo": `"O/App"`, "repos.0.next.0": `{"ref":"o/app#6","title":"","why":"bump","url":"https://x/6"}`, "repos.0.next.1.ref": `"o/app#3"`,
		"repos.0.next.3.ref": `"O/App#1"`, "repos.0.next.5": "nothing",
		"repos.0.needs_you": `[{"ref":"o/app#7","title":"Seven","url":"https://x/7"}]`,
		"repos.0.waiting":   `[{"ref":"o/app#8","title":"","for":["o/x#1"],"url":"https://x/8"}]`,
		"repos.0.in_review": "1", "repos.1": `{"repo":"o/trains","next":[],"needs_you":[],"waiting":[],"in_review":0}`, "repos.2": "nothing",
	})
	const order = `"the order under Next may be wrong, as an item that a train sent back comes first: `
	b.comments(`[` + nodes + `]`)
	b.has(b.json("brief"), map[string]string{"next_error": order + `GitHub's answer leaves out some items' comments; try again in a few minutes."`, "repos.0.next.0.ref": `"o/app#3"`})
	b.write("comments", `{"data":{}}`)
	b.has(b.json("brief"), map[string]string{
		"next_error": order + `GitHub's answer about the comments of the board's candidates isn't what hopper expects; try again, and report it if it stays."`,
	})
	b.write("comments.err", "gh: no (HTTP 401)\n")
	b.has(b.json("brief"), map[string]string{"next_error": order + `can't read the comments of the board's candidates; check gh auth status and try again."`})
	t.Setenv("HOPPER_RETRY_SECONDS", "0")
	b.write("comments.err", "net/http: TLS handshake timeout\n")
	b.has(b.json("brief"), map[string]string{"next_error": order + `can't reach GitHub to read the comments of the board's candidates; try again in a few minutes."`})
}

// Without the board the rest still shows.
func TestNoBoard(t *testing.T) {
	b := newBox(t)
	b.claim(5, "")
	b.write("board.note", "a warning\n")
	if code := b.desk("brief"); code != run.OK || b.stderr.String() != "a warning\n" {
		t.Errorf("got %d, %s", code, &b.stderr)
	}
	b.write("board.err", "no network\n")
	b.has(b.json("brief"), map[string]string{
		"board": `{"error":"can't read project 1 of o. Check: hopper doctor"}`, "repos": "[]", "next_error": "null", "machines.0.lanes.0.ref": `"o/app#5"`,
	})
	b.write(".config/hopper/config", "")
	b.has(b.json("brief"), map[string]string{"board.error": `"no Hopper project is set up yet. Run: hopper init"`})
	b.remove("bin/gh", "bin/rex", "bin/rex-pair")
	t.Setenv("PATH", b.home+"/bin")
	b.has(b.json("brief"), map[string]string{"board.error": `"gh is needed (https://cli.github.com)."`})
}

// Only the board says what a lane still has; a registered pane stays a lane.
func TestCurrentLanes(t *testing.T) {
	b := newBox(t)
	b.board(`{"ref":"O/App#1","status":"In progress"}`, `{"ref":"o/app#9","status":"In progress","archived":true}`)
	b.write("reviews", "[]")
	b.claim(1, `,"lane":"one","block":"block:a"`)
	b.claim(2, `,"lane":"two","block":"block:a"`)
	b.claim(3, `,"lane":"three","block":"block:c"`)
	b.claim(4, `,"lane":"four","block":"block:c"`)
	b.claim(5, `,"lane":"five","block":"block:b"`)
	b.claim(9, `,"lane":"nine"`)
	for _, name := range []string{"a", "b", "c", "d"} {
		b.register(name, `,"role":"lane"`)
	}
	doc := b.json("brief")
	var got []string
	machines := objects(doc.Get("machines"))
	for _, lane := range objects(machines[0].Get("lanes")) {
		got = append(got, strings.Join([]string{at(lane, "lane"), at(lane, "ref"), at(lane, "claimed_at"), at(lane, "block"), at(lane, "review")}, " "))
	}
	want := []string{
		`"one" "o/app#1" "T1" "block:a" null`, `null null null "block:d" null`, `"five" null null "block:b" null`, `"three" null null "block:c" null`,
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("got\n%s", strings.Join(got, "\n"))
	}
}

func TestText(t *testing.T) {
	const brief = `{"generated_at":"NOW","board":{"error":"no board"},"next_error":"odd order","machines":[
	{"name":"here","local":true,"error":null,"cursor":{"from":4,"end":5},"notes":[{"n":1,"at":"T","text":"a\u001bb"}],
	 "trains":[{"repo":"o/a","stopped":{"reason":null},"window":{"open":true},"ready":2,"today":1,"budget":10,"open_train":{"id":"t1","phase":"merge","hold":true},
	   "recent":[{"id":"r1","status":"shipped","when":"W","merge_only":true,"notify":true},{"id":"r2","status":"revert-failed","merge_only":true,"notify":false},
	     {"id":"r3","status":"revert-failed","notify":true},{"id":"r4","status":null,"merge_only":true}]},
	  {"repo":"o/b","stopped":{"reason":"why"},"window":{"open":false},"open_train":{"id":"t2"},"recent":[]},{"repo":"o/c","error":"broken"},{"repo":"o/d"}],
	 "lanes":[{"lane":"one","repo":"o/a","ref":"o/a#1","block":"b1","pane":{"state":"idle","paused_until":"3pm","refresh":true},
	    "review":{"kind":"audit","n":2,"verdict":"HOLD","outcome":"ok","reviewer":"agy"}},
	  {"lane":null,"repo":null,"ref":null,"block":"b2","pane":null,"review":null,"review_limit":50},{"review":{"outcome":"failed"}},{"review":{}}],
	 "conductors":[{"repo":"o/a","registered":true,"train":"t1","phase":"merge","pane":{"state":"working"}},{"repo":"o/b","registered":false,"train":"t2","pane":null},
	  {"repo":"o/c","registered":true,"train":null}]},
	{"name":"mini","error":null,"cursor":{"from":1,"end":2},"notes":[],"trains":[],"lanes":[],"conductors":[]},
	{"name":"odd","error":null,"cursor":{"error":"no log"},"notes":[],"notes_error":"bad notes","trains":[],"lanes":[],"conductors":[]},
	{"name":"off","error":"can't be reached"}],
	"repos":[{"repo":"o/a","next":[{"ref":"o/a#3","title":"T\n3","why":"queue"}],"needs_you":[{"ref":"o/a#2","title":"Two","url":"U"}],
	  "waiting":[{"ref":"o/a#4","title":"Four","for":["x#1","y#2"]}],"in_review":3},{"repo":"o/b","next":[],"needs_you":[],"waiting":[],"in_review":0}]}`
	const want = `here (this machine)
  Trains
    o/a: STOPPED (no reason given), window open, 2 ready, train t1 at merge: don't merge by hand now, 1/10 today
      last: r1 merged W, r2 revert-failed (merge-only) (pushes off), r3 revert-failed, r4 ?
    o/b: STOPPED (why), window closed, train t2 at ?
    o/c: broken
    o/d: running, no open train
  Lanes
    one (o/a): o/a#1, audit 2 HOLD (agy), pane idle (usage limit until 3pm) (refresh waiting)
    b2: no item, no review among the newest 50, no pane known
    a lane: no item, review round ? failed
    a lane: no item, review round ? ?
  Conductors
    o/a: train t1 at merge, pane working
    o/b: no conductor registered, train t2 at ?
    o/c: no open train
  Notes
    1. a b (T)

mini
  Trains
    none
  Lanes
    none
  Conductors
    none
  Events: at 1 of 2

odd
  Trains
    none
  Lanes
    none
  Conductors
    none
  Notes
    bad notes
  Events: no log

off: can't be reached

The board: no board

The board: odd order

o/a: 1 need you, 1 waiting, 3 in review
  Needs you
    o/a#2  Two  U
  Next
    o/a#3  T 3  (queue)
  Waiting
    o/a#4  Four  (for x#1, y#2)

o/b: 0 need you, 0 waiting, 0 in review

Go on from event 4. This brief is from NOW.
`
	o := jsontext.ParseObject([]byte(brief))
	if o == nil {
		t.Fatal("the brief isn't JSON")
	}
	if got := briefText(o); got != want {
		t.Errorf("got\n%s", got)
	}
	unknown := jsontext.ParseObject([]byte(`{"machines":[{"name":"here","local":true,"error":"broken"}]}`))
	if got := briefText(unknown); got != "here (this machine): broken\n\nWhere to go on in the events log isn't known.\n" {
		t.Errorf("got\n%s", got)
	}
}
