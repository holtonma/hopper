package train

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/holtonma/hopper/cli/internal/run"
)

func TestReviewProblem(t *testing.T) {
	b := newGate(t)
	const dir = reviews + "x"
	of := reviewed{repo: "O/App", head: b.head, branch: "main", checkout: "git/app"}
	says := func(want string) {
		t.Helper()
		if got, err := reviewProblem(t.Context(), dir, of); got != want || err != nil {
			t.Errorf("got %q, %v, want %q", got, err, want)
		}
	}
	round := func(text string) { b.write(dir+"/round-2.status.json", text) }
	diff := func(old, new string) {
		text, err := os.ReadFile(dir + "/diff-1.status.json")
		if err != nil || !strings.Contains(string(text), old) {
			t.Fatalf("%v: no %s in %s", err, old, text)
		}
		b.write(dir+"/diff-10.status.json", strings.Replace(string(text), old, new, 1))
	}
	const ship = `{"outcome": "ok", "verdict": "SHIP", "plan_sha": "p"}`

	b.write(dir+"/round-x.status.json", ship)
	b.write(dir+"/diff-1.status.json/x", "") // a folder is no record
	says("no plan review")
	round("{")
	says("unreadable plan review status")
	round(ship + ship)
	says("unreadable plan review status")
	round(`{"outcome": "ok", "verdict": "HOLD"}`)
	says("plan review is HOLD")
	round(`{"outcome": "timeout", "verdict": null}`)
	says("plan review is timeout")
	round(ship)
	says("no diff audit")
	if err := os.RemoveAll(dir + "/diff-1.status.json"); err != nil {
		t.Fatal(err)
	}
	b.review("x", b.head)
	says("")

	diff("{", "")
	says("unreadable diff audit status")
	diff("SHIP", "HOLD") // the last audit counts, and 10 comes after 1
	says("diff audit is HOLD")
	diff(`"p"`, `"q"`)
	says("the plan changed after its review")
	diff(`"plan_sha":"p"`, `"a":1`)
	says("the plan changed after its review")
	diff(`"dirty":false`, `"dirty":true`)
	says("diff audit ran on uncommitted changes")
	diff(`"dirty":false`, `"a":1`)
	says("diff audit ran on uncommitted changes")
	diff(b.head, b.base) // a review of an older head (#99)
	says("diff audit was of " + b.base[:7] + ", PR head is " + b.head[:7])
	diff(`"head":"`+b.head+`"`, `"a":1`)
	says("diff audit was of ?, PR head is " + b.head[:7])
	diff(`"base_commit":"`+b.base+`"`, `"a":1`)
	says("diff audit has no base commit")
	diff(`"base_commit":"`+b.base, `"base_commit":"`+b.head)
	says("diff audit started at " + b.head[:7] + ", after the PR's base")
	diff("{", "{")
	of.branch = "nowhere"
	says("can't find the PR's base in git/app; fetch it")
	of.branch = "main"

	for text, want := range map[string]string{
		"{": "unreadable review run record", "{}": "", `{"repo": "/gone"}`: "", `{"repo": "` + b.dir + `/git/app"}`: "",
		`{"repo": "` + b.dir + `/git"}`: "review ran in a checkout of another repo",
	} {
		b.write(dir+"/run.json", text)
		b.git("git/app", "config", "--unset-all", "url."+b.dir+"/origin.git.insteadOf")
		says(want)
		b.git("git/app", "config", "url."+b.dir+"/origin.git.insteadOf", "https://github.com/O/App.git")
	}
	b.remove(dir + "/run.json")

	problem := func(checkout string, code int, want string) {
		t.Helper()
		if got := RunReviewProblem(t.Context(), []string{dir, "o/app", b.head, "main", checkout}, b.env()); got != code || b.stdout.String() != want {
			t.Errorf("train-review-problem = %d, %s%s, want %d, %s", got, &b.stdout, &b.stderr, code, want)
		}
	}
	problem("git/app", run.OK, "")
	problem("", run.OK, "no local checkout of o/app\n")

	// A look that is cut off is an error, never a SHIP (#211).
	stopped, cancel := context.WithCancel(t.Context())
	cancel()
	for _, record := range []string{"", `{"repo": "` + b.dir + `/git/app"}`} {
		if record != "" {
			b.write(dir+"/run.json", record)
		}
		if got, err := reviewProblem(stopped, dir, of); err == nil {
			t.Errorf("a look that was cut off says %q", got)
		}
	}
	if code := RunReviewProblem(stopped, []string{dir, "o/app", b.head, "main", "git/app"}, b.env()); code != run.Error || b.stdout.Len() > 0 {
		t.Errorf("a look that was cut off = %d, %s", code, &b.stdout)
	}
	b.review("hopper-app-9", b.head)
	if id, why := reviewVerdict(stopped, b.env(), 9, of); id != "" || why != "couldn't check the review (hopper-app-9)" {
		t.Errorf("a look that was cut off: %q, %q", id, why)
	}
}

// A second review of the same item counts, and the first one's problem is named when none does.
func TestReviewVerdict(t *testing.T) {
	b := newGate(t)
	of := reviewed{repo: "o/App", head: b.head, branch: "main", checkout: "git/app"}
	verdict := func(id, why string) {
		t.Helper()
		if gotID, gotWhy := reviewVerdict(t.Context(), b.env(), 9, of); gotID != id || gotWhy != why {
			t.Errorf("got %q, %q, want %q, %q", gotID, gotWhy, id, why)
		}
	}
	const none = "no rex-pair review found for hopper-app-9"
	verdict("", none)
	// hopper-app-9-1 is no ID of this item's: the first has no suffix. It can be one of the repo app-9.
	b.review("hopper-app-9-1", b.head)
	verdict("", none+"; there is a hopper-app-9-1, but the first review's ID has no suffix")
	b.write(reviews+"hopper-app-9-1/run.json", `{"repo": "`+b.dir+`/git"}`)
	verdict("", none)
	b.remove(reviews + "hopper-app-9-1/run.json")
	b.review("hopper-app-9", b.base)
	b.write(reviews+"hopper-app-9-2/x", "")
	b.write(reviews+"hopper-app-9-3", "a file")
	verdict("", "diff audit was of "+b.base[:7]+", PR head is "+b.head[:7]+" (hopper-app-9)")
	b.review("hopper-app-9-20", b.head)
	verdict("hopper-app-9-20", "")
	e := b.env()
	e.Getenv = func(name string) string { return map[string]string{"REX_PAIR_PLANS": b.dir + "/other"}[name] }
	if id, _ := reviewVerdict(t.Context(), e, 9, of); id != "" {
		t.Errorf("found %s in another folder", id)
	}
}
