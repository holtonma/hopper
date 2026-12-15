package events

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/holtonma/hopper/cli/internal/run"
)

// day is an event n days before the box's clock, which is on Friday 2027-01-15.
func day(n int, fields string) string {
	return fmt.Sprintf(`{"time":%q,%s}`, time.Unix(epoch, 0).UTC().AddDate(0, 0, -n).Format(time.RFC3339), fields)
}

func reviewed(n int, ref string) string {
	return day(n, fmt.Sprintf(`"kind":"in-review","repo":"o/app","ref":%q`, ref))
}

func bumped(n int, ref, more string) string {
	return day(n, fmt.Sprintf(`"kind":"bumped","repo":"O/App","ref":%q,%s`, ref, more))
}

func old(n int, text string) string {
	return bumped(n, "o/app#7", fmt.Sprintf(`"text":%q`, "o/app#70 bumped from train x-1: "+text))
}

func (b *box) collisions(args ...string) int {
	b.stdout.Reset()
	b.stderr.Reset()
	return RunCollisions(b.t.Context(), append([]string{"collisions"}, args...), b.env())
}

func (b *box) report(args ...string) report {
	b.t.Helper()
	if code := b.collisions(append(args, "--json")...); code != run.OK {
		b.t.Fatalf("exit %d, %s", code, &b.stderr)
	}
	var r report
	if err := json.Unmarshal([]byte(b.stdout.String()), &r); err != nil {
		b.t.Fatal(err)
	}
	return r
}

func TestCollisions(t *testing.T) {
	b := newBox(t,
		reviewed(15, "O/App#1"), reviewed(1, "o/app#1"), reviewed(1, "o/app#2"), reviewed(1, "o/app#3"), reviewed(40, "o/app#4"),
		bumped(15, "o/app#1", `"reason":"conflict","conflict":{"real":true,"paths":["b","a","a",7],"with":[{"pr":"O/App#90","train":"t"},{"pr":"o/app#90"},{"pr":5},6]}`),
		bumped(1, "o/app#1", `"reason":"ci","conflict":{"real":true,"paths":["a","b\u001b[1m"],"with":[]}`),
		bumped(1, "o/app#2", `"reason":"conflict","conflict":{"real":null,"paths":[]}`),
		bumped(1, "o/app#3", `"reason":"conflict","conflict":{"real":false,"paths":[]}`),
		bumped(1, "o/app#3", `"reason":"review","text":"o/app#70 bumped from train x-1: o/app#70 conflicts with the default branch. Bring "`),
		day(1, `"kind":"duplicate","repo":"o/app","ref":"o/app#5","duplicate_of":"O/App#1"`),
		day(1, `"kind":"in-review","repo":"o/web","ref":"o/web#1"`),
		day(-1, `"kind":"in-review","repo":"o/later","ref":"o/later#1"`),
		day(1, `"kind":"bumped","repo":"o/none","ref":"o/none#1","reason":"ci"`),
		`{"time":"nonsense","kind":"in-review","repo":"o/app"}`, `not json`, day(1, `"kind":"in-review","repo":["o/app"]`),
	)
	r := b.report()
	if len(r.Repos) != 2 || r.Repos[0].Repo != "o/app" || r.Repos[1].Repo != "o/web" {
		t.Fatalf("the repos are %s", &b.stdout)
	}
	got, err := json.Marshal(b.report("O/app").Repos[0])
	if err != nil {
		t.Fatal(err)
	}
	want := `{"repo":"o/app","collisions":3,"without_files":1,"main_only_moved":1,"in_review":4,"rate":0.75,` +
		`"items_collided":2,"items_in_review":3,"item_rate":0.6666666666666666,` +
		`"files":[{"path":"a","count":2},{"path":"b","count":1},{"path":"b\u001b[1m","count":1}],` +
		`"pairs":[{"paths":["a","b"],"count":1},{"paths":["a","b\u001b[1m"],"count":1}],` +
		`"causes":[{"pr":"o/app#90","count":1}],` +
		`"items":[{"ref":"o/app#1","collisions":2,"in_review":2},{"ref":"o/app#2","collisions":1,"in_review":1},{"ref":"o/app#3","collisions":0,"in_review":1}],` +
		`"duplicates":[{"ref":"o/app#5","duplicate_of":"o/app#1"}],` +
		`"weeks":[{"week":"2026-12-28","collisions":1,"without_files":0,"main_only_moved":0,"in_review":1,"rate":1},` +
		`{"week":"2027-01-04","collisions":0,"without_files":0,"main_only_moved":0,"in_review":0,"rate":null},` +
		`{"week":"2027-01-11","collisions":2,"without_files":1,"main_only_moved":1,"in_review":3,"rate":0.6666666666666666}]}`
	if string(got) != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
	if n := b.report("o/app", "--days", "2").Repos[0].Collisions; n != 2 {
		t.Errorf("%d collisions in 2 days, want 2", n)
	}

	if code := b.collisions("o/app"); code != run.OK {
		t.Fatal(code, &b.stderr)
	}
	wantText := `o/app, the last 28 days
  collisions: 3, for 4 times an item went In review (75%)
  items that collided: 2, of 3 that went In review (67%)
  sent back though only the default branch had moved: 1 (not counted above)
  collisions with no files recorded: 1 (some of them may have merged cleanly)
  files that collide most:
     2  a
     1  b
     1  b?[1m
  files that collide together:
     1  a + b
     1  a + b?[1m
  merged PRs that others collided with:
     1  o/app#90
  items that collided most:
     2  o/app#1
     1  o/app#2
  duplicates:
    o/app#5 of o/app#1
  by week (from Monday, UTC):
    2026-12-28    1 of   1  100%
    2027-01-04    0 of   0  -
    2027-01-11    2 of   3  67%  (1 with no files recorded)
`
	if b.stdout.String() != wantText {
		t.Errorf("got\n%s\nwant\n%s", &b.stdout, wantText)
	}
	if b.collisions(); !strings.Contains(b.stdout.String(), "\n\no/web, the last 28 days\n") {
		t.Errorf("two repos print %s", &b.stdout)
	}
}

// Bumps from before there was a conflict field, by the sentences hopper wrote.
func TestOldCollisions(t *testing.T) {
	tests := []struct {
		text string
		want int
	}{
		{"o/app#70 can't go in a train: it conflicts with the default branch. Merge the default branch into", 1},
		{"o/app#70 can't go in a train: its required checks failed (a (b) failure), and it conflicts with the default branch. Merge the", 1},
		{"o/app#70 conflicts with the default branch in a.txt, b. c.txt. Bring the branch up to date", 1},
		{"o/app#70 conflicts with the default branch. Bring the branch up to date", 1},
		{"o/app#70 can't go in a train: its required checks failed (test failure). Fix them", 0},
		{"Train audit HOLD: o/app#70 conflicts with the default branch. Bring it", 0},
		{"o/app#71 conflicts with the default branch. Bring the branch up to date", 0},
	}
	for _, tt := range tests {
		b := newBox(t, reviewed(1, "o/app#7"), old(1, tt.text))
		got := b.report().Repos[0]
		if got.Collisions != tt.want || got.WithoutFiles != tt.want {
			t.Errorf("%q counts as %d collisions, %d without files; want %d", tt.text, got.Collisions, got.WithoutFiles, tt.want)
		}
	}
}

func TestLongListsAreCutAsText(t *testing.T) {
	var paths []string
	for i := range 12 {
		paths = append(paths, fmt.Sprintf(`"f%02d"`, i))
	}
	b := newBox(t, bumped(1, "o/app#1", `"conflict":{"real":true,"paths":[`+strings.Join(paths, ",")+`]}`))
	if code := b.collisions(); code != run.OK || !strings.Contains(b.stdout.String(), "f09\n    and 2 more (--json has them all)\n") {
		t.Errorf("exit %d, %s", code, &b.stdout)
	}
	if n := len(b.report().Repos[0].Files); n != 12 {
		t.Errorf("--json has %d files", n)
	}
}

func TestCollisionsProblems(t *testing.T) {
	tests := []struct {
		args []string
		code int
		want string
	}{
		{[]string{"--days"}, run.Usage, "--days needs a value."},
		{[]string{"--days", "0"}, run.Usage, "--days takes a number from 1 to 3650: 0"},
		{[]string{"--days", "+3"}, run.Usage, "--days takes"},
		{[]string{"--days", "3651"}, run.Usage, "--days takes"},
		{[]string{"--nope"}, run.Usage, "unknown option for lane collisions: --nope"},
		{[]string{"app"}, run.Usage, "lane collisions takes owner/repo: app"},
		{[]string{"o/app", "o/web"}, run.Usage, "takes one owner/repo"},
		{nil, run.Nothing, "no item went In review or collided in the last 28 days."},
	}
	b := newBox(t)
	for _, tt := range tests {
		if code := b.collisions(tt.args...); code != tt.code || !strings.Contains(b.stderr.String(), tt.want) || b.stdout.Len() > 0 {
			t.Errorf("%q = %d, %q, %q", tt.args, code, &b.stdout, &b.stderr)
		}
	}
	if code := b.collisions("--json"); code != run.Nothing || !strings.Contains(b.stdout.String(), `"repos": []`) || b.stderr.Len() > 0 {
		t.Errorf("nothing as JSON = %d, %q, %q", code, &b.stdout, &b.stderr)
	}
	for _, args := range [][]string{nil, {"next"}} {
		if code := RunCollisions(t.Context(), args, b.env()); code != run.Usage {
			t.Errorf("%q = %d", args, code)
		}
	}
	if code := RunCollisions(t.Context(), []string{"collisions"}, b.homeless()); code != run.Error {
		t.Errorf("without HOME = %d", code)
	}
	b = newBox(t)
	b.emptyFile(b.path(""))
	if code := b.collisions(); code != run.Error || !strings.Contains(b.stderr.String(), "can't read the events log") {
		t.Errorf("with a log that can't be read = %d, %q", code, &b.stderr)
	}
	b = newBox(t, reviewed(1, "o/app#1"))
	env := b.env()
	env.Stdout = broken{}
	if code := RunCollisions(t.Context(), []string{"collisions"}, env); code != run.Error {
		t.Errorf("with no way to print = %d", code)
	}
}
