package train

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/holtonma/hopper/cli/internal/clock"
	"github.com/holtonma/hopper/cli/internal/gh"
	"github.com/holtonma/hopper/cli/internal/jsontext"
	"github.com/holtonma/hopper/cli/internal/lanes"
	"github.com/holtonma/hopper/cli/internal/run"
)

// The small helpers of depart, as jq had them: odd values are read as jq read them.
func TestDepartHelpers(t *testing.T) {
	if got := jsontext.Compact(uniqueNumbers([]any{json.Number("3"), json.Number("1"), json.Number("3"), json.Number("2.5")})); got != "[1,2.5,3]" {
		t.Errorf("uniqueNumbers = %s", got)
	}
	for _, c := range []struct {
		v    any
		want bool
	}{{nil, true}, {false, true}, {json.Number("1"), true}, {json.Number("2"), false}, {json.Number("x"), false},
		{1.5, true}, {2.5, false}, {1, true}, {3, false}, {"1", false}} {
		if got := below(c.v, 2); got != c.want {
			t.Errorf("below(%v, 2) = %v", c.v, got)
		}
	}
	for _, c := range []struct {
		v    any
		want string
	}{{nil, "1"}, {json.Number("2"), "3"}, {json.Number("2.5"), "3.5"}, {"x", `"x"`}} {
		if got := jsontext.Compact(addOne(c.v)); got != c.want {
			t.Errorf("addOne(%v) = %s", c.v, got)
		}
	}
	for _, c := range []struct {
		v    any
		want int64
	}{{json.Number("7"), 7}, {json.Number("7.9"), 7}, {json.Number("x"), -1}, {"7", -1}, {nil, -1}} {
		if got := number(c.v, -1); got != c.want {
			t.Errorf("number(%v) = %d", c.v, got)
		}
	}

	st := jsontext.ParseObject([]byte(`{"reverted_cars": [], "items_shipped": true, "returned": [1, 2], "unreturned": [{"number": 2}, {"number": 3}, 4]}`))
	carsOut(st, []any{jsontext.ParseObject([]byte(`{"number": 2}`)), jsontext.ParseObject([]byte(`{"number": 3}`))})
	if got := jsontext.Compact(st); got != `{"reverted_cars":[{"number":2},{"number":3}],"items_shipped":false,"returned":[2],"unreturned":[{"number":2},{"number":3}]}` {
		t.Errorf("carsOut = %s", got)
	}
	carsOut(st, []any{jsontext.ParseObject([]byte(`{"number": 2}`)), jsontext.ParseObject([]byte(`{"number": 3}`))})
	st.Set("items_shipped", true)
	carsOut(st, []any{jsontext.ParseObject([]byte(`{"number": 2}`)), jsontext.ParseObject([]byte(`{"number": 3}`))})
	if st.Get("items_shipped") != true {
		t.Error("carsOut with the same cars unset items_shipped")
	}
}

func TestCommandWorkflowRepoAndRef(t *testing.T) {
	for _, c := range []struct{ command, want string }{
		{`["gh", "workflow", "run", "deploy.yml"]`, "deploy.yml"},
		{`["gh", "workflow", "run", "deploy.yml", "--ref", "main"]`, "deploy.yml"},
		{`["gh", "workflow", "run", "deploy.yml", "--ref", "other"]`, ""},
		{`["gh", "workflow", "run", "deploy.yml", "-r"]`, ""},
		{`["gh", "workflow", "run", "deploy.yml", "-R", "o/app"]`, "deploy.yml"},
		{`["gh", "workflow", "run", "deploy.yml", "-R", "o/other"]`, ""},
		{`["gh", "workflow", "run", "deploy.yml", "--repo=o/other"]`, ""},
		{`["gh", "workflow", "run", "deploy.yml", "-Ro/app"]`, "deploy.yml"},
		{`["gh", "workflow", "run", "deploy.yml", "-R"]`, ""},
		{`["gh", "workflow", "run", 1]`, ""},
		{`["make", "deploy"]`, ""},
		{`"gh workflow run deploy.yml"`, ""},
	} {
		command := jsontext.ParseObject([]byte(`{"c": ` + c.command + `}`)).Get("c")
		if got := commandWorkflow("o/app", command, "main"); got != c.want {
			t.Errorf("%s: %q, want %q", c.command, got, c.want)
		}
	}
}

// subshell is the shell's ( ... ) || true: what died in it is said, and only a stop goes on.
func TestSubshell(t *testing.T) {
	var stderr bytes.Buffer
	env := run.Env{Stderr: &stderr}
	d := &departure{trainOps: &trainOps{ctx: t.Context(), env: env}}
	for _, err := range []error{nil, errNoTimeToAsk, lanes.Fail(run.Error, "it failed"), &lanes.Failure{Code: 1}, errors.New("plain")} {
		if got := d.subshell(err); got != nil {
			t.Errorf("subshell(%v) = %v", err, got)
		}
	}
	if stderr.String() != "hopper: it failed\nhopper: plain\n" {
		t.Errorf("stderr %q", stderr.String())
	}
}

func TestSubshellStopped(t *testing.T) {
	ctx, stop := context.WithCancelCause(t.Context())
	cause := errors.New("stopped")
	stop(cause)
	d := &departure{trainOps: &trainOps{ctx: ctx}}
	if got := d.subshell(nil); !errors.Is(got, cause) {
		t.Errorf("subshell = %v", got)
	}
}

// branchChecks is JQ_BRANCH_CHECKS: the newest run of each check, without those of PRs and schedules.
func TestBranchChecksNewest(t *testing.T) {
	run := func(name, status, conclusion string, steps, workflow, id int, event string) string {
		c := `null`
		if conclusion != "" {
			c = `"` + conclusion + `"`
		}
		return `{"__typename": "CheckRun", "name": "` + name + `", "status": "` + status + `", "conclusion": ` + c +
			`, "steps": {"totalCount": ` + itoa(steps) + `}, "checkSuite": {"app": {"slug": "github-actions"}, "workflowRun": {"databaseId": ` +
			itoa(id) + `, "event": "` + event + `", "workflow": {"databaseId": ` + itoa(workflow) + `}}}}`
	}
	contexts := `[` + run("test", "COMPLETED", "FAILURE", 3, 7, 10, "push") + `, ` + run("test", "COMPLETED", "SUCCESS", 3, 7, 11, "push") + `, ` +
		run("build", "IN_PROGRESS", "", 3, 8, 12, "push") + `, ` + run("lint", "COMPLETED", "FAILURE", 0, 9, 13, "push") + `, ` +
		run("pr", "COMPLETED", "FAILURE", 3, 9, 14, "pull_request") + `, ` + run("test", "COMPLETED", "FAILURE", 3, 6, 9, "push") + `, ` +
		`{"__typename": "StatusContext", "context": "ci/x", "state": "PENDING"}, {"__typename": "StatusContext", "context": "ci/y", "state": "ERROR"}]`
	checks, ok := branchChecks(contexts)
	if !ok {
		t.Fatal("not read")
	}
	var got []string
	for _, c := range checks {
		got = append(got, c.name+"="+c.state)
	}
	if want := "build=running ci/x=running ci/y=red lint=notrun test=red test=green"; strings.Join(got, " ") != want {
		t.Errorf("got %q, want %q", strings.Join(got, " "), want)
	}
	for _, bad := range []string{`not json`, `[1]`} {
		if _, ok := branchChecks(bad); ok {
			t.Errorf("%s read", bad)
		}
	}
}

func TestCancelledRuns(t *testing.T) {
	list := func(text string) []any {
		l, _ := jsontext.ParseObject([]byte(`{"l": ` + text + `}`)).Get("l").([]any)
		return l
	}
	for _, c := range []struct {
		runs string
		ids  []int64
		want string
	}{
		{`[]`, nil, "running"},
		{`[{"databaseId": 1, "status": "completed", "conclusion": "cancelled"}]`, []int64{2}, "running"},
		{`[{"databaseId": 1, "status": "in_progress"}]`, nil, "running"},
		{`[{"databaseId": 1, "status": "completed", "conclusion": "cancelled"}, {"databaseId": 2, "status": "completed", "conclusion": "success"}]`, []int64{1}, "yes"},
		{`[{"databaseId": 1, "status": "completed", "conclusion": "cancelled"}, {"databaseId": 2, "status": "completed", "conclusion": "success"}]`, nil, "finished success"},
	} {
		if got := cancelledRuns(list(c.runs), c.ids); got != c.want {
			t.Errorf("%s %v: %q, want %q", c.runs, c.ids, got, c.want)
		}
	}
	if got := cancelledRuns(nil, nil); got != "" {
		t.Errorf("unread: %q", got)
	}
}

// Sets in the exclusions' globs, as bash's [[ == ]] has them.
func TestGlobSets(t *testing.T) {
	for _, c := range []struct {
		path, pattern string
		want          bool
	}{
		{"a1", "a[[:digit:]]", true},
		{"a1", "a[[:nope:]]", false},
		{"a1", "a[[:digit]", false},
		{"a]", `a[\]]`, true},
		{`a\`, `a[\`, false},
	} {
		if got := pathMatches(c.path, []string{c.pattern}); got != c.want {
			t.Errorf("%q ~ %q = %v", c.path, c.pattern, got)
		}
	}
}

// verdictOf is wait_checks' jq; the answers are what that jq gave for the same checks (c960757).
func TestVerdictOf(t *testing.T) {
	cr := func(name, status, conclusion string, steps, id int) string {
		c := `null`
		if conclusion != "" {
			c = `"` + conclusion + `"`
		}
		return `{"__typename": "CheckRun", "name": "` + name + `", "status": "` + status + `", "conclusion": ` + c +
			`, "steps": {"totalCount": ` + itoa(steps) + `}, "checkSuite": {"app": {"slug": "github-actions"}, "workflowRun": {"databaseId": ` +
			itoa(id) + `, "event": "push", "workflow": {"databaseId": 7}}}}`
	}
	for _, c := range []struct{ contexts, ci, want string }{
		{cr("test", "IN_PROGRESS", "", 3, 1), `{"required": ["test"]}`, "wait|run|test in progress"},
		{cr("test", "COMPLETED", "FAILURE", 0, 1), `{"required": ["test"]}`, "never|run|test failure without starting"},
		{cr("test", "COMPLETED", "SKIPPED", 3, 1) + ", " + cr("build", "IN_PROGRESS", "", 3, 1), `{"required": ["test"], "optional_when_skipped": ["test"]}`, "wait|run|test pending"},
		{cr("test", "COMPLETED", "SKIPPED", 3, 1), `{"required": ["test"], "optional_when_skipped": ["test"]}`, "green||"},
		{cr("lint", "COMPLETED", "SUCCESS", 3, 1), `{"required": ["test"]}`, "wait|push|test has not run"},
		{cr("test", "COMPLETED", "FAILURE", 3, 1) + ", " + cr("lint", "IN_PROGRESS", "", 3, 2), `{"required": ["test", "lint"]}`, "red||test failure"},
		{cr("test", "COMPLETED", "SKIPPED", 3, 1) + ", " + cr("lint", "COMPLETED", "FAILURE", 3, 2), `{"required": ["test"], "optional_when_skipped": ["test"]}`, "never|run|test skipped"},
	} {
		read, ok := branchChecks("[" + c.contexts + "]")
		if !ok {
			t.Fatalf("%s: not read", c.contexts)
		}
		v := verdictOf(read, jsontext.ParseObject([]byte(c.ci)))
		if got := v.v + "|" + v.fix + "|" + v.why; got != c.want {
			t.Errorf("%s %s: %q, want %q", c.contexts, c.ci, got, c.want)
		}
	}
}

// withinDo looks at the clock once, as gh_within did, so its own deadline and its gh calls' are the same second, and
// a fake clock that moves at each look moves once (agy's diff audit 1 of review hopper-hopper-346).
func TestWithinDoLooksOnce(t *testing.T) {
	looks := 0
	at := time.Unix(1799229600, 0)
	wait := clock.Clock{Now: func() time.Time { looks++; return at.Add(time.Duration(looks) * time.Second) }}
	env := run.Env{Stderr: io.Discard, Getenv: func(string) string { return "" }, Clock: wait}
	d := &departure{trainOps: &trainOps{ctx: t.Context(), env: env, client: gh.New(env)}, wait: wait}
	var until int64
	if err := d.withinDo(60, func() error { until = d.until; return nil }); err != nil {
		t.Fatal(err)
	}
	if looks != 1 || until != 1799229661 || d.until != 0 {
		t.Errorf("looks %d, until %d, after %d", looks, until, d.until)
	}
}
