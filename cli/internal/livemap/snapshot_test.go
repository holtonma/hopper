package livemap

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/holtonma/hopper/cli/internal/files"
	"github.com/holtonma/hopper/cli/internal/trainstate"
)

// always is the settings of docs/conductor.md, with trains that may leave at any time.
func always(t *testing.T) string {
	t.Helper()
	text, err := os.ReadFile("../../../test/fixtures/train/conductor.json")
	if err != nil {
		t.Fatal(err)
	}
	var settings map[string]any
	if err := json.Unmarshal(text, &settings); err != nil {
		t.Fatal(err)
	}
	settings["windows"] = map[string]any{"timezone": "UTC", "open": []any{map[string]any{"days": []any{"mon", "tue", "wed", "thu", "fri", "sat", "sun"}, "from": "00:00", "to": "24:00"}}}
	text, err = json.Marshal(settings)
	if err != nil {
		t.Fatal(err)
	}
	return string(text)
}

func (b *box) trains() string { return b.state + "/hopper/trains" }

func (b *box) enable(repo string) { b.write(b.trains()+"/"+repo+"/enabled", "main\n") }

func (b *box) train(repo, id, state string) {
	b.write(b.trains()+"/"+repo+"/runs/"+id+"/state.json", state+"\n")
}

func TestTheBoard(t *testing.T) {
	b := newBox(t)
	b.board(
		item("o/app#1", `,"priority":{"name":"P2"},"queue":{"number":1}`),
		item("O/App#2", `,"priority":{"name":"P0"}`),
		item("o/app#3", `,"queue":{"number":2}`),
		item("o/app#4", `,"status":{"name":"In Progress"}`),
		item("o/app#10", `,"status":{"name":"In progress"}`),
		item("o/app#5", `,"status":{"name":"In review"}`),
		item("o/app#6", `,"status":{"name":"Needs you"}`),
		strings.Replace(item("o/app#7", ""), `"blockedBy":{"nodes":[]}`,
			`"blockedBy":{"nodes":[{"id":"B","number":1,"state":"OPEN","repository":{"nameWithOwner":"o/app"}}]}`, 1),
		strings.Replace(item("o/app#8", `,"status":{"name":"In progress"}`), `"isArchived":false`, `"isArchived":true`, 1),
		strings.Replace(item("o/web#9", ""), `"labels":{"totalCount":0,"nodes":[]}`,
			`"labels":{"totalCount":2,"nodes":[{"name":"Store-Release"},{"name":"wontfix"}]}`, 1),
		strings.Replace(item("o/web#11", ""), `"labels":{"totalCount":0,"nodes":[]}`,
			`"labels":{"totalCount":1,"nodes":[{"name":"needs-owner"}]}`, 1),
		strings.Replace(item("o/web#12", ""), `"labels":{"totalCount":0,"nodes":[]}`,
			`"labels":{"totalCount":1,"nodes":[{"name":"owner-task"}]}`, 1),
		strings.Replace(item("o/app#13", ""), `"state":"OPEN"`, `"state":"CLOSED"`, 1),
	)
	lane := func(ref, lane, at string) {
		repo, n, _ := strings.Cut(strings.ToLower(ref), "#")
		b.write(b.state+"/hopper/lanes/"+repo+"/"+n+".json", `{"ref":"`+ref+`","lane":"`+lane+`","claimed_at":"`+at+`","repo":"o/app"}`+"\n")
	}
	lane("o/app#10", "2", "2026-12-10T10:00:00Z")
	lane("O/APP#4", "1", "2026-12-10T10:00:00Z")
	lane("o/app#8", "3", "2026-12-09T10:00:00Z")
	lane("o/app#1", "4", "2026-12-09T10:00:00Z")
	b.enable("o/zed")
	v := b.snapshot()
	if got := pick(v, "generated_at"); got != `"2026-12-10T12:00:00Z"` {
		t.Errorf("generated_at %s", got)
	}
	if got := pick(v, "repos"); !strings.Contains(got, `"repo":"o/app"`) {
		t.Fatalf("repos %s", got)
	}
	names := []string{}
	for _, r := range v["repos"].([]any) {
		names = append(names, r.(map[string]any)["repo"].(string))
	}
	if strings.Join(names, " ") != "o/app o/web o/zed" {
		t.Errorf("repos %v", names)
	}
	app := v["repos"].([]any)[0]
	for path, want := range map[string]string{
		"queued": "2", "in_progress": "2", "in_review": "1", "needs_you": "1", "waiting": "1",
		"todo": `{"held":{"needs-owner":0,"owner-task":0,"store-release":0,"wontfix":0},"takeable":3}`,
	} {
		if got := pick(app, "hopper", path); got != want {
			t.Errorf("hopper.%s = %s, want %s", path, got, want)
		}
	}
	if got := pick(app, "hopper", "waiting_items"); got != `[{"for":["o/app#1"],"ref":"o/app#7","title":"T7","url":"u/7"}]` {
		t.Errorf("waiting_items %s", got)
	}
	if got := pick(app, "lanes"); got != `[{"claimed_at":"2026-12-10T10:00:00Z","lane":"1","ref":"o/app#4"},{"claimed_at":"2026-12-10T10:00:00Z","lane":"2","ref":"o/app#10"}]` {
		t.Errorf("lanes %s", got)
	}
	if got := pick(app, "hopper", "next"); got != `[{"ref":"o/app#1","title":"T1","url":"u/1","why":"queue"},{"ref":"o/app#3","title":"T3","url":"u/3","why":"queue"},{"ref":"O/App#2","title":"T2","url":"u/2","why":"priority"}]` {
		t.Errorf("next %s", pick(app, "hopper", "next"))
	}
	if got := pick(v["repos"].([]any)[1], "hopper", "todo", "held"); got != `{"needs-owner":1,"owner-task":1,"store-release":1,"wontfix":0}` {
		t.Errorf("o/web held %s", got)
	}
	if got := pick(v["repos"].([]any)[2], "signal"); got != `"wait"` {
		t.Errorf("o/zed signal %s", got)
	}
	if got := pick(app, "signal"); got != `"off"` {
		t.Errorf("o/app signal %s", got)
	}
	// One repo, with the board's casing.
	v = b.snapshot("--repo", "O/APP")
	if got := pick(v, "repos", 0, "repo"); got != `"o/app"` || len(v["repos"].([]any)) != 1 {
		t.Errorf("--repo %s", pick(v, "repos"))
	}
	// Damaged lane records.
	b.write(b.state+"/hopper/lanes/o/app/10.json", "nope\n")
	if code := b.run("--json"); code != 0 {
		t.Errorf("a damaged lane record: %d %s", code, &b.stderr)
	}
}

func TestTrains(t *testing.T) {
	b := newBox(t)
	b.board(item("o/app#1", ""), item("o/app#2", ""))
	b.enable("o/app")
	b.write(b.trains()+"/o/app/settings.json", always(t)+"\n")
	b.write(b.trains()+"/o/app/last-check.json", `{"window":{"open":true,"reason":null},"ready":1,"checked_at":1765000000,"cars":[
	{"pr":"o/app#20","title":"Ready one","item":"O/APP#1","url":"u20","ready":true},
	{"pr":"o/app#21.5","title":"","item":null,"url":"u21","ready":false,"reasons":["CI is red"]}]}`+"\n")
	b.train("o/app", "20261210-1", `{"id":"20261210-1","status":"shipped","cars":[{"number":5}],"shipped_at":"2026-12-10T10:00:00Z"}`)
	v := b.snapshot()
	app := v["repos"].([]any)[0]
	if got := pick(app, "platform"); got != `{"checked_at":"2025-12-06T05:46:40Z","parked":[{"item":null,"pr":21.5,"reasons":["CI is red"],"title":null,"url":"u21"}],"ready":[{"item":"o/app#1","pr":20,"title":"Ready one","url":"u20"}]}` {
		t.Errorf("platform %s", got)
	}
	if got := pick(app, "last_train", "cars"); got != `[5]` {
		t.Errorf("last_train %s", pick(app, "last_train"))
	}
	if got := pick(app, "signal"); got != `"go"` {
		t.Errorf("signal %s", got)
	}
	for _, c := range []struct{ state, since, cars string }{
		{`{"id":"20261210-2","status":"open","phase":"review","release":{"pr":9},"stops":{"review":"2026-12-10T11:00:00Z"},
		"cars":[{"number":6,"title":"Six","item":"o/APP#2","url":"u6"}]}`, `"2026-12-10T11:00:00Z"`,
			`[{"item":"o/app#2","pr":6,"title":"Six","url":"u6"}]`},
		{`{"id":"20261210-2","status":"open","phase":"assembled","created":"2026-12-10T09:00:00Z","cars":false}`, `"2026-12-10T09:00:00Z"`, `[]`},
		{`{"id":"20261210-2","status":"open","phase":"deploy","phase_at":"2026-12-10T12:00:00Z"}`, `"2026-12-10T12:00:00Z"`, `[]`},
		{`{"id":"20261210-2","status":"open","phase":null,"stops":{}}`, `null`, `[]`},
	} {
		b.train("o/app", "20261210-2", c.state)
		app := b.snapshot()["repos"].([]any)[0]
		if got := pick(app, "train", "since"); got != c.since {
			t.Errorf("%s: since %s", c.state, got)
		}
		if got := pick(app, "train", "cars"); got != c.cars {
			t.Errorf("%s: cars %s", c.state, got)
		}
	}
	b.write(b.trains()+"/o/app/stop", "why\n")
	if got := pick(b.snapshot(), "repos", 0, "signal"); got != `"stop"` {
		t.Errorf("stopped: %s", got)
	}
	b.write(b.trains()+"/o/app/settings.json", `{"version":1,"deploy":{"none":true,"verify":{"version_url":"https://app.example.com/v?x=1"}}}`+"\n")
	app = b.snapshot()["repos"].([]any)[0]
	if pick(app, "merge_only") != "true" || pick(app, "destination") != `{"commit":null,"host":"app.example.com","version_url":"https://app.example.com/v?x=1"}` {
		t.Errorf("merge_only %s, destination %s", pick(app, "merge_only"), pick(app, "destination"))
	}
	b.write(b.trains()+"/o/app/settings.json", `{"version":1,"deploy":{"verify":{"version_url":"ftp://x"}}}`+"\n")
	if got := pick(b.snapshot(), "repos", 0, "destination", "host"); got != "null" {
		t.Errorf("a host that isn't https: %s", got)
	}
}

func TestDamagedTrains(t *testing.T) {
	b := newBox(t)
	b.board(item("o/app#1", ""))
	b.enable("o/app")
	broken := "hopper: couldn't put together the map of o/app from its train state in " + b.trains() + "/o/app.\n"
	for _, c := range []struct{ check, settings, stderr string }{
		{`{"cars":[{"pr":"no number"}]}`, "", broken},
		{`{"cars":[{"pr":"o/app#x"}]}`, "", broken},
		{`{"cars":[3]}`, "", broken},
		{`{"cars":[{"pr":"o/app#Inf","ready":true}]}`, "", broken},
		{`{"cars":[{"pr":"o/app#-Inf","ready":true}]}`, "", broken},
		{`{"cars":[{"pr":"o/app#NaN","ready":true}]}`, "", broken},
		{"", `{"version":1,"deploy":{"verify":{"version_url":5}}}`, broken},
	} {
		if err := os.RemoveAll(b.trains() + "/o/app/last-check.json"); err != nil {
			t.Fatal(err)
		}
		if c.check != "" {
			b.write(b.trains()+"/o/app/last-check.json", c.check+"\n")
		}
		if c.settings != "" {
			b.write(b.trains()+"/o/app/settings.json", c.settings+"\n")
		}
		b.want(1, b.run("--json"), "", c.stderr)
	}
	if err := os.Remove(b.trains() + "/o/app/settings.json"); err != nil {
		t.Fatal(err)
	}
	for _, state := range []string{
		`{"id":"20261210-2","status":"open","phase":"review","cars":"x"}`,
		`{"id":"20261210-2","status":"open","phase":"review","cars":[3]}`,
		`{"id":"20261210-2","status":"open","phase":"review","stops":3}`,
		`{"id":"20261210-2","status":"open","phase":5,"stops":{}}`,
	} {
		b.train("o/app", "20261210-2", state)
		file := b.trains() + "/o/app/runs/20261210-2/state.json"
		b.want(1, b.run("--json"), "", "hopper: can't read the cars of train 20261210-2 of o/app in "+file+".\n")
	}
	b.train("o/app", "20261210-2", "nope")
	if code := b.run("--json"); code != 1 || !strings.HasPrefix(b.stderr.String(), "hopper: can't read the train state of o/app") {
		t.Errorf("a state that can't be read: %d %q", code, &b.stderr)
	}
}

func TestBusy(t *testing.T) {
	b := newBox(t)
	b.board(item("o/app#1", ""))
	b.enable("o/app")
	pid := strconv.Itoa(os.Getpid())
	started := trainstate.ProcessStarted(context.Background(), pid)
	if started == "" {
		t.Skip("ps can't say when this process started")
	}
	busy := func(name, train, doing, since, testing string) {
		b.write(b.trains()+"/o/app/"+name, `{"pid":`+pid+`,"started":`+strconv.Quote(started)+`,"train":"`+train+
			`","doing":"`+doing+`","since":"`+since+`","testing":`+testing+`}`+"\n")
	}
	busy("busy.1.json", "20261210-3", "assemble", "2026-12-10T10:00:00Z", "[1,2]")
	busy("busy.2.json", "20261210-4", "assemble", "2026-12-10T09:00:00Z", "[]")
	busy("busy.3.json", "bad", "assemble", "2026-12-10T08:00:00Z", "[]")
	busy("busy.4.json", "20261210-5", "nap", "2026-12-10T08:00:00Z", "[]")
	busy("busy.5.json", "20261210-6", "assemble", "yesterday", "[]")
	busy("busy.6.json", "20261210-7", "assemble", "2026-12-10T08:00:00Z", `["x"]`)
	b.write(b.trains()+"/o/app/busy.7.json", `{"pid":999999999,"started":"x","train":"20261210-8","doing":"assemble","since":"2026-12-10T07:00:00Z","testing":[]}`+"\n")
	b.write(b.trains()+"/o/app/busy.8.json", `{"pid":"1","train":"20261210-8"}`+"\n")
	b.write(b.trains()+"/o/app/busy.9.json", "nope\n")
	b.write(b.trains()+"/o/app/busy.10.json/x", "")
	if got := pick(b.snapshot(), "repos", 0, "assembling"); got != `{"id":"20261210-4","since":"2026-12-10T09:00:00Z","testing":[]}` {
		t.Errorf("assembling %s", got)
	}
	b.train("o/app", "20261210-3", `{"id":"20261210-3","status":"open","phase":"ci","cars":[]}`)
	busy("busy.11.json", "20261210-3", "depart", "2026-12-10T11:00:00Z", "[]")
	app := b.snapshot()["repos"].([]any)[0]
	if pick(app, "train", "working") != "true" || pick(app, "assembling") != "null" {
		t.Errorf("train %s, assembling %s", pick(app, "train"), pick(app, "assembling"))
	}
}

func TestKeptBoard(t *testing.T) {
	b := newBox(t)
	file := b.state + "/hopper/map/board.json"
	b.board(item("o/app#1", ""))
	v := b.snapshot("--board-max-age", "60")
	if got := pick(v, "board"); got != `{"error":null,"read_at":"2026-12-10T12:00:00Z"}` {
		t.Errorf("board %s", got)
	}
	if info, err := os.Stat(file); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("board.json: %v", err)
	}
	// Kept: GitHub isn't asked again, even when it would fail.
	b.write(b.mock+"/HopperProject.exit", "1")
	b.now = b.now.Add(30 * time.Second)
	if got := pick(b.snapshot("--board-max-age", "60"), "repos", 0, "repo"); got != `"o/app"` {
		t.Errorf("kept: %s", got)
	}
	// Too old: asked again, and the failure is shown with the board that was kept.
	b.now = b.now.Add(time.Minute)
	if got := pick(b.snapshot("--board-max-age", "60"), "board"); got != `{"error":"can't read project 1 of o. Check: hopper doctor","read_at":"2026-12-10T12:00:00Z"}` {
		t.Errorf("failed: %s", got)
	}
	// Without a board kept, the failure is the error.
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	b.want(1, b.run("--json", "--board-max-age", "0"), "", "hopper: can't read project 1 of o. Check: hopper doctor\n")
	b.want(1, b.run("--json", "--board-max-age", "60"), "", "hopper: can't read project 1 of o. Check: hopper doctor\n")
	// Another project's board, a damaged one, one from the future, and a board that isn't one.
	b.write(b.mock+"/HopperProject.exit", "0")
	for _, saved := range []string{
		`{"owner":"o","project":"2","tried_at":1,"read_at":1,"error":null,"board":{"items":[]}}`,
		`nope`,
		`{"owner":"o","project":"1","tried_at":9999999999,"read_at":1,"error":null,"board":{"items":[]}}`,
		`{"owner":"o","project":"1","tried_at":1,"read_at":1,"error":null,"board":{"items":3}}`,
		`{"owner":"o","project":"1","tried_at":1,"read_at":"x","error":null,"board":{"items":[]}}`,
		`{"owner":"o","project":"1","tried_at":"x"}`,
	} {
		b.write(file, saved+"\n")
		if got := pick(b.snapshot("--board-max-age", "60"), "board", "read_at"); got != `"2026-12-10T13:30:00Z"` && got != `"2026-12-10T12:01:30Z"` {
			t.Errorf("%s: read_at %s", saved, got)
		}
	}
	b.write(file, `{"owner":"o","project":"1","tried_at":`+strconv.FormatInt(b.now.Unix(), 10)+`,"read_at":null,"error":"down","board":null}`+"\n")
	b.want(1, b.run("--json", "--board-max-age", "60"), "", "hopper: down\n")
	b.write(file, `{"owner":"o","project":"1","tried_at":`+strconv.FormatInt(b.now.Unix(), 10)+`.0,"read_at":1,"error":null,"board":{"items":[],"fields":3}}`+"\n")
	b.want(1, b.run("--json", "--board-max-age", "60"), "", "hopper: can't read the board kept in "+file+"; remove it, and run this again.\n")
	// A board that can't be saved is read every time.
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	publishPrivate = func(string, string) error { return errors.New("no") }
	defer func() { publishPrivate = files.PublishPrivate }()
	b.snapshot("--board-max-age", "60")
	if b.stderr.String() != "hopper: couldn't save the board in "+file+", so every snapshot reads it from GitHub.\n" {
		t.Errorf("not saved: %q", &b.stderr)
	}
}

func TestSnapshotFails(t *testing.T) {
	b := newBox(t)
	b.write(b.home+"/.config/hopper/config", "owner=o\nproject=x\n")
	if code := b.run("--json"); code != 1 || b.stderr.String() == "" {
		t.Errorf("a bad project: %d", code)
	}
	b.write(b.home+"/.config/hopper/config", "owner=o\nproject=1\n")
	b.write(b.mock+"/HopperProject.exit", "1")
	b.want(1, b.run("--json"), "", "hopper: can't read project 1 of o. Check: hopper doctor\n")
	delete(b.vars, "HOME")
	if code := b.run("--json"); code != 1 {
		t.Errorf("without HOME: %d", code)
	}
}

func TestGeneratedBeforeTheTrains(t *testing.T) {
	b := newBox(t)
	b.board(item("o/app#1", ""))
	b.enable("o/app")
	b.train("o/app", "20261210-1", `{"id":"20261210-1","status":"shipped","cars":[],"shipped_at":"2026-12-10T10:00:00Z"}`)
	env := b.env()
	now := env.Clock.Now
	read := 0
	env.Clock.Now = func() time.Time { // each later look at the clock is a minute on
		read++
		return now().Add(time.Duration(read-1) * time.Minute)
	}
	if err := snapshot(context.Background(), env, "", 0, false); err != nil {
		t.Fatal(err)
	}
	var v map[string]any
	if err := json.Unmarshal([]byte(b.stdout.String()), &v); err != nil {
		t.Fatal(err)
	}
	if got := pick(v, "generated_at"); got != `"2026-12-10T12:00:00Z"` {
		t.Errorf("generated_at %s, after %d looks at the clock", got, read)
	}
}

func TestNumbers(t *testing.T) {
	for _, c := range []struct {
		a, b any
		less bool
	}{
		{1, 2, true}, {int64(2), json.Number("1.5"), false}, {json.Number("1"), "x", true}, {1, nil, false},
		{1, true, false}, {"x", 1, false}, {json.Number("x"), 1, false}, {1, []any{}, true},
	} {
		if less(c.a, c.b) != c.less {
			t.Errorf("less(%v, %v) = %v", c.a, c.b, !c.less)
		}
	}
	if n, ok := number(nil, "x"); n != 0 || ok {
		t.Error("no object, no number")
	}
	if _, ok := prNumber(3); ok {
		t.Error("a number isn't a ref")
	}
}
