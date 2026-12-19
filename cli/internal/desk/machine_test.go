package desk

import (
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"testing"

	"github.com/holtonma/hopper/cli/internal/run"
)

func TestTrains(t *testing.T) {
	b := newBox(t)
	b.enable("o/app",
		"20261210-1", `{"status":"shipped","shipped_at":"S1"}`,
		"20261210-2", `{"status":"shipped","shipped_at":"S2","cars":[{"number":4},{"number":5}]}`,
		"20261210-3", `{"status":"revert-failed","merged_at":"M3","updated":"U3","settings":{"deploy":{"none":true},"notify":{"push":false}}}`,
		"20261210-4", `{"status":"open","phase":"ci"}`,
		"20261210-5", `{"status":"shipped","cars":["x"]}`,
		"20261210-6", `{"status":"shipped","cars":"x"}`,
		"20261210-7", `{"status":"shipped","settings":"x"}`,
		"20261210-8", `{"status":"shipped","settings":{"deploy":"x"}}`,
		"20261210-10", `{"updated":"U10","settings":{"deploy":null}}`)
	b.enable("o/web", "20261210-1", "nope")
	doc := b.json("machine")
	b.has(doc, map[string]string{
		"trains.0.recent": `[{"id":"20261210-10","status":null,"when":"U10","cars":[],"merge_only":false,"notify":true},` +
			`{"id":"20261210-3","status":"revert-failed","when":"M3","cars":[],"merge_only":true,"notify":false},` +
			`{"id":"20261210-2","status":"shipped","when":"S2","cars":[4,5],"merge_only":false,"notify":true}]`,
		"trains.0.open_train.phase": `"ci"`,
		"trains.1":                  `{"repo":"o/web","error":"its train state on this machine can't be read."}`,
		"conductors.1":              `{"repo":"o/web","registered":false,"train":null,"phase":null,"pane":null}`,
	})
}

func TestLanesAndConductors(t *testing.T) {
	b := newBox(t)
	b.enable("o/app")
	b.claim(1, `,"lane":"lane-1","block":"block:a"`)
	b.claim(2, `,"lane":"block:b"`)
	b.claim(3, "")
	b.register("a", `,"role":"lane","repo":"O/App","paused":{"reset_local":"3pm"}`)
	b.register("c", `,"role":"lane","repo":"O/App","paused":{"reset_local":"3pm","sent":true}`)
	b.register("d", `,"role":"lane","paused":"x"`)
	b.write(paneFiles+"list.json", "[]")
	b.register("old", `,"role":"conductor","repo":"O/App","registered":"R1"`)
	b.register("new", `,"role":"conductor","repo":"o/app","registered":"R2"`)
	b.register("gone", `,"role":"conductor","repo":"o/app","registered":"R3"`)
	b.write(paneFiles+"block_c.refresh", "")
	b.remove("bin/rex-pair")
	for _, name := range []string{"a", "c", "old", "new"} {
		b.write("panes/block:"+name, "working")
	}
	doc := b.json("machine")
	b.has(doc, map[string]string{
		"lanes.0": `{"repo":"o/app","lane":"lane-1","ref":"o/app#1","claimed_at":"T1","block":"block:a","registered":true,` +
			`"pane":{"block":"block:a","state":"working","paused_until":"3pm"}}`,
		"lanes.1": `{"repo":"o/app","lane":"block:b","ref":"o/app#2","claimed_at":"T2","block":"block:b","registered":false,` +
			`"pane":{"block":"block:b","state":"gone","paused_until":null}}`,
		"lanes.2": `{"repo":"o/app","lane":null,"ref":"o/app#3","claimed_at":"T3","block":null,"registered":false,"pane":null}`,
		"lanes.3": `{"repo":"O/App","lane":null,"ref":null,"claimed_at":null,"block":"block:c","registered":true,` +
			`"pane":{"block":"block:c","state":"working","paused_until":null,"refresh":true}}`,
		"lanes.4":                 "nothing",
		"conductors.0.pane.block": `"block:new"`,
	})
	b.remove("bin/rex")
	t.Setenv("PATH", b.home+"/bin")
	b.has(b.json("machine"), map[string]string{
		"lanes.2":      `{"repo":"o/app","lane":null,"ref":"o/app#3","claimed_at":"T3","block":null,"registered":false}`,
		"conductors.0": `{"repo":"o/app","registered":true,"train":null,"phase":null}`,
	})
}

// reviewOf is one of rex-pair's reviews, of the repo that dir is a clone of.
func reviewOf(id, dir, started string, n int) string {
	return fmt.Sprintf(`{"run":%q,"repo":%q,"reviewer":"agy","item":{"kind":"round","n":%d,"outcome":"ok","verdict":"SHIP","started_at":%q}}`, id, dir, n, started)
}

func (b *box) clone(dir, url string) {
	b.t.Helper()
	for _, args := range [][]string{{"init", "-q", dir}, {"-C", dir, "remote", "add", "origin", url}} {
		if out, err := exec.CommandContext(b.t.Context(), "git", args...).CombinedOutput(); err != nil {
			b.t.Fatalf("git %q: %v\n%s", args, err, out)
		}
	}
}

func TestReviews(t *testing.T) {
	b := newBox(t)
	b.clone("app", "https://github.com/O/App.git")
	b.clone("other", "git@github.com:x/app.git")
	b.enable("o/app", "20261210-4", `{"id":"20261210-4","status":"open","phase":"ci","review_id":"train-1"}`)
	b.claim(1, "")
	b.register("c", `,"role":"lane"`)
	newest := func(want string, reviews ...string) {
		t.Helper()
		b.write("reviews", "["+strings.Join(reviews, ",")+"]")
		doc := b.json("machine")
		b.has(doc, map[string]string{"lanes.0.review.n": want, "lanes.1.review": "null"})
		if want == "nothing" {
			b.has(doc, map[string]string{"lanes.0.review": "null"})
		}
	}
	app := b.home + "/app"
	newest("nothing")
	newest("nothing", `{"run":7,"item":{}}`, `{"run":"hopper-app-1"}`, "5", reviewOf("hopper-app-1", "", "T", 1), reviewOf("hopper-app-1", b.home+"/gone", "T", 1),
		reviewOf("hopper-app-1-2", b.home+"/other", "T", 1), reviewOf("hopper-app-1-1", app, "T", 1), reviewOf("hopper-web-1-2", app, "T", 1), reviewOf("hopper-app-11", app, "T", 1))
	newest("3", reviewOf("hopper-app-1", app, "T1", 1), reviewOf("hopper-app-1-2", app, "T2", 2), reviewOf("hopper-app-1-3", app, "T2", 3), reviewOf("hopper-app-1-4", app, "", 4))
	newest("2", reviewOf("train-1", app, "T", 9), reviewOf("hopper-app-1-12", app, "T", 2))
	b.has(b.json("machine"), map[string]string{
		"conductors.0.review": `{"run":"train-1","kind":"round","n":9,"outcome":"ok","verdict":"SHIP","reviewer":"agy"}`,
	})
	// With as many as were asked for, there can be older ones.
	many := make([]string, searched)
	for i := range many {
		many[i] = reviewOf("x", app, "T", 1)
	}
	newest("nothing", many...)
	b.has(b.json("machine"), map[string]string{"lanes.0.review_limit": "50", "lanes.1.review_limit": "null", "conductors.0.review_limit": "50"})
	newest("nothing", many[1:]...)
	b.has(b.json("machine"), map[string]string{"lanes.0.review_limit": "null"})
	for _, text := range []string{"", "nope", "{}", "[] []"} {
		b.write("reviews", text)
		if doc := b.json("machine"); strings.Contains(b.stdout.String(), `"review"`) {
			t.Errorf("with %q there are reviews: %v", text, doc)
		}
	}
	if ofItem("hopper-app-1", "o/app#99999999999999999999") {
		t.Error("no item has that number")
	}
}

// A part that can't be read is a failure, never an empty list or a missing review (#98).
func TestPartsThatCantBeRead(t *testing.T) {
	fails := func(b *box, why string) {
		b.t.Helper()
		code := b.desk("machine", "--json")
		last := "hopper: couldn't put together the state of this machine; check " + b.home + "/state/hopper/trains and " + b.home + "/state/hopper/lanes.\n"
		if code != run.Error || b.stdout.String() != "" || !strings.Contains(b.stderr.String(), why) || !strings.HasSuffix(b.stderr.String(), last) {
			b.t.Errorf("got %d\n%s%s", code, &b.stdout, &b.stderr)
		}
	}
	t.Run("the registered panes", func(t *testing.T) {
		b := newBox(t)
		b.write(kept+"wake", "not a folder")
		fails(b, "can't read the registered panes")
	})
	t.Run("an open train's state", func(t *testing.T) {
		b := newBox(t)
		b.write("reviews", "[]")
		b.enable("o/app", "20261210-4", `{"id":"20261210-5","status":"open"}`)
		fails(b, "can't read the state of the open train in ")
		b.enable("o/app", "20261210-4", `{"id":"20261210-4","status":"open"}`)
		b.has(b.json("machine"), map[string]string{"conductors.0": `{"repo":"o/app","registered":false,"train":"20261210-4","phase":null,"pane":null,"review":null}`})
	})
}

func TestExitCode(t *testing.T) {
	for script, want := range map[string]int{"exit 7": 7, "kill -KILL $$": 137, "kill -TERM $$": 143} {
		if got := exitCode(exec.CommandContext(t.Context(), "sh", "-c", script).Run()); got != want {
			t.Errorf("%s is %d, want %d", script, got, want)
		}
	}
	if got := exitCode(errors.New("no such program")); got != 127 {
		t.Errorf("a program that isn't there is %d", got)
	}
}
