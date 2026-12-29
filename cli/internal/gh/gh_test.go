package gh

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/holtonma/hopper/cli/internal/clock"
	"github.com/holtonma/hopper/cli/internal/proc"
	"github.com/holtonma/hopper/cli/internal/run"
)

// fake is a gh that runs a script, and keeps the arguments of its calls.
type fake struct {
	*Client
	t      *testing.T
	log    string
	stderr strings.Builder
	slept  []time.Duration
}

// newFake's script sees gh's arguments, and $N, the number of the call.
func newFake(t *testing.T, script string) *fake {
	t.Helper()
	dir := t.TempDir()
	f := &fake{t: t, log: filepath.Join(dir, "log")}
	program := filepath.Join(dir, "my gh")
	text := "#!/bin/sh\nlog='" + f.log + "'\nprintf '%s\\0' \"$@\" '--end' >>\"$log\"\n" +
		"N=$(tr '\\0\\n' '\\n ' <\"$log\" | grep -c '^--end$')\n" + script + "\n"
	if err := os.WriteFile(program, []byte(text), 0o777); err != nil {
		t.Fatal(err)
	}
	f.Client = New(run.Env{
		Getenv: func(name string) string { return map[string]string{"HOPPER_GH": program}[name] },
		Stderr: &f.stderr,
		Clock: clock.Clock{Sleep: func(ctx context.Context, d time.Duration) error {
			f.slept = append(f.slept, d)
			return ctx.Err()
		}},
	})
	return f
}

// calls returns the arguments of each call, with a query shortened to its name, and a mutation to that word and
// its name.
func (f *fake) calls() [][]string {
	f.t.Helper()
	text, err := os.ReadFile(f.log)
	if err != nil {
		f.t.Fatal(err)
	}
	var calls [][]string
	for call := range strings.SplitSeq(strings.TrimSuffix(string(text), "--end\x00"), "--end\x00") {
		args := strings.Split(strings.TrimSuffix(call, "\x00"), "\x00")
		for i, arg := range args {
			if query, ok := strings.CutPrefix(arg, "query=query "); ok {
				name, _, _ := strings.Cut(query, "(")
				args[i] = "query=" + name
			} else if strings.HasPrefix(arg, "query=mutation ") {
				args[i], _, _ = strings.Cut(arg, "(")
			}
		}
		calls = append(calls, args)
	}
	return calls
}

func (f *fake) want(calls ...[]string) {
	f.t.Helper()
	if got := f.calls(); !slices.EqualFunc(got, calls, slices.Equal) {
		f.t.Errorf("calls were\n%q, want\n%q", got, calls)
	}
}

// A Client made without a clock uses the real one, so Within doesn't panic (review hopper-hopper-346-2, round 2).
func TestNewWithoutAClockCanCountADeadline(t *testing.T) {
	c := New(run.Env{Getenv: func(string) string { return "" }}).Within(time.Now().Add(time.Hour))
	if left := c.left(); left <= 59*time.Minute || left > time.Hour {
		t.Errorf("left %v of an hour", left)
	}
}

func TestTheProgram(t *testing.T) {
	if c := New(run.Env{Getenv: func(string) string { return "" }}); c.program != "gh" {
		t.Errorf("runs %q", c.program)
	}
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	if Installed() {
		t.Error("there is no gh on PATH")
	}
	if err := os.WriteFile(filepath.Join(dir, "gh"), nil, 0o777); err != nil {
		t.Fatal(err)
	}
	if !Installed() {
		t.Error("there is a gh on PATH")
	}
}

func TestCurrentRepo(t *testing.T) {
	f := newFake(t, "echo o/app; echo noise >&2")
	if repo, err := f.CurrentRepo(t.Context()); err != nil || repo != "o/app" || f.stderr.Len() > 0 {
		t.Errorf("got %q, %v, %q", repo, err, &f.stderr)
	}
	f.want([]string{"repo", "view", "--json", "nameWithOwner", "-q", ".nameWithOwner"})
	if _, err := newFake(t, "exit 1").CurrentRepo(t.Context()); err == nil {
		t.Error("a failure must be an error")
	}
}

func TestDefaultBranch(t *testing.T) {
	f := newFake(t, "echo trunk")
	if branch, err := f.DefaultBranch(t.Context(), "o/app"); err != nil || branch != "trunk" {
		t.Errorf("got %q, %v", branch, err)
	}
	f.want([]string{
		"api", "graphql", "-f", "query=HopperDefaultBranch", "-f", "owner=o", "-f", "name=app",
		"--jq", ".data.repository.defaultBranchRef.name // empty",
	})
	if _, err := newFake(t, "").DefaultBranch(t.Context(), "o/app"); err == nil {
		t.Error("no branch must be an error")
	}
	f = newFake(t, "echo 'not logged in' >&2; exit 4")
	if _, err := f.DefaultBranch(t.Context(), "o/app"); err == nil || f.stderr.String() != "not logged in\n" {
		t.Errorf("gh's own words must reach the user: %v, %q", err, &f.stderr)
	}
}

func TestSettingsFile(t *testing.T) {
	f := newFake(t, "printf '{}\\n\\n'; echo 'a new gh is out' >&2")
	if text, err := f.SettingsFile(t.Context(), "o/app", "main"); err != nil || text != "{}" {
		t.Errorf("got %q, %v", text, err)
	}
	f.want([]string{"api", "-H", "Accept: application/vnd.github.raw", "repos/o/app/contents/.hopper/conductor.json?ref=main"})
	f = newFake(t, "echo '{}'")
	if _, err := f.SettingsFile(t.Context(), "o/app", "fix/a#b+c&d"); err != nil {
		t.Error(err)
	}
	f.want([]string{"api", "-H", "Accept: application/vnd.github.raw", "repos/o/app/contents/.hopper/conductor.json?ref=fix%2Fa%23b%2Bc%26d"})
	for script, missing := range map[string]bool{
		"echo 'gh: Not Found (HTTP 404)' >&2; exit 1": true,
		"echo 'connection reset' >&2; exit 1":         false,
	} {
		f := newFake(t, script)
		_, err := f.SettingsFile(t.Context(), "o/app", "main")
		if err == nil || errors.Is(err, ErrMissing) != missing || f.stderr.Len() > 0 {
			t.Errorf("%s: %v, %q", script, err, &f.stderr)
		}
	}
}

func TestProjectPage(t *testing.T) {
	f := newFake(t, "echo page $N")
	for i, cursor := range []string{"", "c=1"} {
		if page, err := f.ProjectPage(t.Context(), "o", "7", cursor); err != nil || page != []string{"page 1", "page 2"}[i] {
			t.Errorf("got %q, %v", page, err)
		}
	}
	first := []string{"api", "graphql", "-f", "query=HopperProject", "-f", "owner=o", "-F", "number=7"}
	f.want(first, append(slices.Clone(first), "-f", "cursor=c=1"))
}

func TestASlowAnswer(t *testing.T) {
	f := newFake(t, "exec sleep 60")
	if _, err := f.call(t.Context(), 300*time.Millisecond, nil, "api"); !errors.Is(err, ErrUnreachable) || !errors.Is(err, proc.ErrTimeout) ||
		f.stderr.String() != "hopper: gh didn't answer in 300ms; check your network and try again.\n" {
		t.Errorf("got %v, %q", err, &f.stderr)
	}
	// hopper's own limit was a long wait already.
	if len(f.calls()) != 1 || len(f.slept) != 0 {
		t.Errorf("asked %d times, slept %v", len(f.calls()), f.slept)
	}
}

// What lane next reads before it claims: it can ask again later (#296).
func TestAReadThatHangs(t *testing.T) {
	for name, read := range map[string]func(*fake) error{
		"board": func(f *fake) error {
			_, err := f.ProjectPage(t.Context(), "o", "7", "")
			return err
		},
		"comments": func(f *fake) error {
			_, err := f.LaneItems(t.Context(), []string{"A"})
			return err
		},
	} {
		f := newFake(t, "exec sleep 60")
		f.one = 300 * time.Millisecond
		if err := read(f); !errors.Is(err, ErrUnreachable) ||
			f.stderr.String() != "hopper: gh didn't answer in 300ms; check your network and try again.\n" {
			t.Errorf("%s: got %v, %q", name, err, &f.stderr)
		}
		if len(f.calls()) != 1 || len(f.slept) != 0 {
			t.Errorf("%s: asked %d times, slept %v", name, len(f.calls()), f.slept)
		}
	}
}

// GitHub may have made the change, so it isn't the same as a read that can be sent again.
func TestAWriteThatHangs(t *testing.T) {
	f := newFake(t, "exec sleep 60")
	f.one = 300 * time.Millisecond
	if _, err := f.GraphQL(t.Context(), "mutation HopperX { x }"); !errors.Is(err, proc.ErrTimeout) || errors.Is(err, ErrUnreachable) {
		t.Errorf("got %v", err)
	}
}

func TestRunWorkflow(t *testing.T) {
	f := newFake(t, "echo .github/workflows/ci.yml@refs/heads/main")
	if path, err := f.RunWorkflow(t.Context(), "o/app", "12"); err != nil || path != ".github/workflows/ci.yml" {
		t.Errorf("got %q, %v", path, err)
	}
	f.want([]string{"api", "repos/o/app/actions/runs/12", "--jq", ".path"})
	f = newFake(t, "echo 'HTTP 502' >&2; exit 1")
	if _, err := f.RunWorkflow(t.Context(), "o/app", "12"); err == nil || len(f.calls()) != 1 || f.stderr.Len() > 0 {
		t.Errorf("a failure is asked about once, without a word: %v, %q, %q", err, f.calls(), &f.stderr)
	}
	f = newFake(t, "exec sleep 60")
	f.short = 50 * time.Millisecond
	if _, err := f.RunWorkflow(t.Context(), "o/app", "12"); !errors.Is(err, proc.ErrTimeout) || f.stderr.Len() > 0 {
		t.Errorf("no answer in time: got %v, %q", err, &f.stderr)
	}
}

func TestRunsSince(t *testing.T) {
	f := newFake(t, `if [ $N = 1 ]; then
  echo '{"total":3,"runs":[{"id":3,"status":"in_progress","conclusion":null},{"id":2,"status":"completed","conclusion":"success"}]}'
  echo '{"total":3,"runs":[{"id":2,"status":"completed"},{"id":1,"event":"push","created_at":"T","name":"n","path":"p"}]}'
else
  echo '{"total":2,"runs":[{"id":9},{"id":3}]}'
fi`)
	since := time.Date(2027, 1, 6, 10, 0, 0, 0, time.FixedZone("", -5*3600))
	runs, err := f.RunsSince(t.Context(), "o/app", "main", since, "abc")
	var ids []int64
	for _, r := range runs {
		ids = append(ids, r.ID)
	}
	if err != nil || !slices.Equal(ids, []int64{1, 2, 3, 9}) {
		t.Fatalf("got %v, %v", ids, err)
	}
	if runs[0] != (WorkflowRun{ID: 1, Event: "push", CreatedAt: "T", Name: "n", Path: "p"}) || runs[1].Conclusion != "success" {
		t.Errorf("got %+v", runs)
	}
	start := []string{"api", "--paginate", "-X", "GET", "repos/o/app/actions/runs"}
	end := []string{"-f", "per_page=100", "--jq", runsFilter}
	f.want(slices.Concat(start, []string{"-f", "branch=main", "-f", "created=>=2027-01-06T15:00:00Z"}, end),
		slices.Concat(start, []string{"-f", "head_sha=abc"}, end))
}

// A list that was cut off is an error, never "no runs" or fewer.
func TestRunsThatAreMissing(t *testing.T) {
	tests := []struct{ name, script, commit string }{
		{"a page is missing", `echo '{"total":101,"runs":[{"id":1}]}'`, ""},
		{"the same run twice isn't two", `echo '{"total":2,"runs":[{"id":1},{"id":1}]}'`, ""},
		{"no answer", "", ""},
		{"a later page failed", `echo '{"total":1,"runs":[{"id":1}]}'; exit 1`, ""},
		{"a page cut in the middle", `echo '{"total":1,"runs":[{"id"'`, ""},
		{"a run without an id", `echo '{"total":1,"runs":[{"status":"in_progress"}]}'`, ""},
		{"a null id beside a whole run", `echo '{"total":2,"runs":[{"id":1},{"id":null}]}'`, ""},
		{"an id of 0", `echo '{"total":1,"runs":[{"id":0}]}'`, ""},
		{"a negative id", `echo '{"total":1,"runs":[{"id":-1}]}'`, ""},
		{"the commit's run without an id", `[ $N = 1 ] && echo '{"total":0,"runs":[]}' || echo '{"total":1,"runs":[{}]}'`, "abc"},
		{"no list", `echo '{"total":0,"runs":null}'`, ""},
		{"no total", `echo '{"runs":[]}'`, ""},
		{"the commit's runs failed", `[ $N = 1 ] || exit 1; echo '{"total":0,"runs":[]}'`, "abc"},
	}
	for _, tt := range tests {
		if runs, err := newFake(t, tt.script).RunsSince(t.Context(), "o/app", "main", time.Unix(0, 0), tt.commit); err == nil {
			t.Errorf("%s: got %v and no error", tt.name, runs)
		}
	}
	if runs, err := newFake(t, `echo '{"total":0,"runs":[]}'`).RunsSince(t.Context(), "o/app", "main", time.Unix(0, 0), ""); err != nil || len(runs) != 0 {
		t.Errorf("a whole list without runs: %v, %v", runs, err)
	}
}
