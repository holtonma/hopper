package gh

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/holtonma/hopper/cli/internal/proc"
)

// at gives the fake a clock that stands at now and moves only with its sleeps.
func (f *fake) at(now time.Time) *time.Time {
	t := now
	f.env.Clock.Now = func() time.Time { return t }
	f.env.Clock.Sleep = func(ctx context.Context, d time.Duration) error {
		f.slept = append(f.slept, d)
		t = t.Add(d)
		return ctx.Err()
	}
	return &t
}

// "gh_until: gives gh's output and exit code, and starts nothing when no time is left (#110)", and the same
// without perl (#230): Go needs no perl for it.
func TestWithin(t *testing.T) {
	f := newFake(t, `printf '%s\n' "a  b"; exit 7`)
	now := f.at(time.Unix(5, 0))
	out, err := f.Within(now.Add(10*time.Second)).Run(t.Context(), "o/app", "1", io.Discard)
	if code, _ := proc.ExitCode(err); out != "a  b" || code != 7 {
		t.Errorf("within 10: %q, %v", out, err)
	}
	if _, err := f.Within(*now).Run(t.Context(), "o/app", "1", io.Discard); !errors.Is(err, ErrNoTime) {
		t.Errorf("within 0: %v", err)
	}
	if len(f.calls()) != 1 {
		t.Errorf("calls %q", f.calls())
	}
	// A cut-off says nothing: depart decides what it means.
	f = newFake(t, `exec sleep 30`)
	now = f.at(time.Now())
	if _, err := f.Within(now.Add(time.Second)).Run(t.Context(), "o/app", "1", io.Discard); !errors.Is(err, proc.ErrTimeout) || f.stderr.Len() > 0 {
		t.Errorf("cut off: %v, %q", err, f.stderr.String())
	}
}

// "gh_until: what gh leaves running can't hold its output open (#110)"
func TestWithinEndsWhatGHStarted(t *testing.T) {
	f := newFake(t, `sleep 300 & echo $!`)
	now := f.at(time.Now())
	out, err := f.Within(now.Add(100*time.Second)).Run(t.Context(), "o/app", "1", io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(out)
	if err != nil {
		t.Fatal(out)
	}
	// Killed by now, but a busy machine may take a while to clean it up. By itself it would stay 300 seconds.
	for i := 0; i < 600 && syscall.Kill(pid, 0) == nil; i++ {
		time.Sleep(100 * time.Millisecond)
	}
	if syscall.Kill(pid, 0) == nil {
		t.Errorf("gh's child %d is still running", pid)
	}
}

// "gh_within: a read isn't tried again when the pause before it takes the time that is left (#110)"
func TestWithinRetries(t *testing.T) {
	for seconds, want := range map[int]string{2: "1 0s", 5: "2 2s", 100: "3 6s"} {
		f := newFake(t, `echo "connection refused" >&2; exit 1`)
		start := time.Unix(0, 0)
		now := f.at(start)
		_, err := f.Within(start.Add(time.Duration(seconds)*time.Second)).WorkflowRuns(t.Context(), "o/app", "d.yml", "abc", io.Discard)
		if !errors.Is(err, ErrUnreachable) {
			t.Errorf("%d: %v", seconds, err)
		}
		if got := strconv.Itoa(len(f.calls())) + " " + now.Sub(start).String(); got != want {
			t.Errorf("within %d: %s, want %s", seconds, got, want)
		}
	}
}

// "gh_ask_rerun: a request that is cut off after the first line of a refusal is unknown (#110)", and the rest of
// what the status line says.
func TestAskRerun(t *testing.T) {
	dir := t.TempDir()
	f := newFake(t, `cat "`+dir+`/answer"; [ ! -f "`+dir+`/hangs" ] || exec sleep 300; exit "$(cat "`+dir+`/code")"`)
	now := f.at(time.Now())
	write := func(name, text string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o666); err != nil {
			t.Fatal(err)
		}
	}
	write("hangs", "")
	write("answer", "HTTP/2.0 403 Forbidden\n")
	write("code", "1")
	var said strings.Builder
	if got := f.Within(now.Add(2*time.Second)).AskRerun(t.Context(), "o/app", "10", &said); got != "unknown" {
		t.Errorf("cut off: %s", got)
	}
	if err := os.Remove(filepath.Join(dir, "hangs")); err != nil {
		t.Fatal(err)
	}
	for answer, want := range map[string]string{
		"HTTP/2.0 403 Forbidden\n": "refused", "HTTP/2.0 201 Created\n": "accepted", "HTTP/1.1 408 Timeout\n": "unknown",
		"HTTP/2.0 502 Bad\n": "unknown", "no status\n": "unknown", "HTTP/2.0 422 Unprocessable\n": "refused",
	} {
		write("answer", answer)
		if got := f.Within(now.Add(100*time.Second)).AskRerun(t.Context(), "o/app", "10", &said); got != want {
			t.Errorf("%q: %s, want %s", answer, got, want)
		}
	}
	write("answer", "HTTP/2.0 403 Forbidden\n")
	write("code", "124")
	if got := f.AskRerun(t.Context(), "o/app", "10", &said); got != "unknown" {
		t.Errorf("exit 124: %s", got)
	}
	if !strings.Contains(said.String(), "HTTP/2.0 201 Created\n") {
		t.Errorf("said %q", said.String())
	}
	if calls := f.calls(); strings.Join(calls[0], " ") != "api -i -X POST repos/o/app/actions/runs/10/rerun-failed-jobs" {
		t.Errorf("call %q", calls[0])
	}
}

// gh's own words go where the answer goes, as gh_ask_rerun's caller sent its stderr to train.log (agy's diff audit 1
// of review hopper-hopper-346); without a place for them, they go nowhere.
func TestAskRerunSaysWhatGHSaid(t *testing.T) {
	f := newFake(t, `echo "gh: it went wrong" >&2; echo "HTTP/2.0 403 Forbidden"; exit 1`)
	var said strings.Builder
	if got := f.AskRerun(t.Context(), "o/app", "10", &said); got != "refused" || said.String() != "gh: it went wrong\nHTTP/2.0 403 Forbidden\n" {
		t.Errorf("%s, said %q", got, said.String())
	}
	if got := f.AskRerun(t.Context(), "o/app", "10", nil); got != "refused" {
		t.Errorf("without stderr: %s", got)
	}
}

// Each call has the arguments that its function in lib/hopper/gh.sh had.
func TestActionsCalls(t *testing.T) {
	f := newFake(t, `cat; echo '{"n": 1}'`)
	ctx := t.Context()
	var out strings.Builder
	check := func(what string, err error) {
		t.Helper()
		if err != nil {
			t.Errorf("%s: %v", what, err)
		}
	}
	_, err := f.WorkflowRuns(ctx, "o/app", "d.yml", "abc", io.Discard)
	check("runs", err)
	_, err = f.Run(ctx, "o/app", "7", io.Discard)
	check("run", err)
	_, err = f.WorkflowFile(ctx, "o/app", "ci.yml", "", io.Discard)
	check("file", err)
	_, err = f.WorkflowFile(ctx, "o/app", "ci.yml", "main", io.Discard)
	check("file at", err)
	check("rerun", f.RunRerun(ctx, "o/app", "7", &out))
	check("cancel", f.RunCancel(ctx, "o/app", "7", &out))
	_, err = f.RunJobsView(ctx, "o/app", "7", io.Discard)
	check("jobs", err)
	_, err = f.PullForBranch(ctx, "o/app", "revert/1", "main", io.Discard)
	check("pr list", err)
	check("pr create", f.CreatePullLogged(ctx, "o/app", "main", "revert/1", "Revert", "the body", &out))
	f.want(
		[]string{"run", "list", "-R", "o/app", "--workflow", "d.yml", "--commit", "abc", "--json", "databaseId,status,conclusion,event"},
		[]string{"api", "repos/o/app/actions/runs/7"},
		[]string{"api", "-H", "Accept: application/vnd.github.raw", "repos/o/app/contents/.github/workflows/ci.yml"},
		[]string{"api", "-H", "Accept: application/vnd.github.raw", "repos/o/app/contents/.github/workflows/ci.yml?ref=main"},
		[]string{"run", "rerun", "7", "--failed", "-R", "o/app"},
		[]string{"run", "cancel", "7", "-R", "o/app"},
		[]string{"run", "view", "7", "-R", "o/app", "--json", "jobs"},
		[]string{"pr", "list", "-R", "o/app", "--head", "revert/1", "--base", "main", "--state", "all",
			"--json", "number,state,url,headRefOid,isCrossRepository", "--jq", branchPullFilter},
		[]string{"pr", "create", "-R", "o/app", "--base", "main", "--head", "revert/1", "--title", "Revert", "--body-file", "-"},
	)
	if got := out.String(); got != "{\"n\": 1}\n{\"n\": 1}\nthe body\n{\"n\": 1}\n" {
		t.Errorf("logged %q", got)
	}
	// A change isn't started once depart was stopped.
	stopped, cancel := context.WithCancel(ctx)
	cancel()
	if err := f.RunCancel(stopped, "o/app", "7", &out); !errors.Is(err, context.Canceled) {
		t.Errorf("stopped cancel: %v", err)
	}
	if err := f.CreatePullLogged(stopped, "o/app", "main", "x", "t", "b", &out); !errors.Is(err, context.Canceled) {
		t.Errorf("stopped create: %v", err)
	}
	var said strings.Builder
	if _, err := f.WithStderr(&said).RunsSinceSaying(ctx, "o/app", "main", time.Unix(0, 0), "", &said); err == nil {
		t.Error("runs since read a page without a total")
	}
}

func TestCommitContexts(t *testing.T) {
	page := func(nodes, total, next, cursor string) string {
		return `{"data": {"repository": {"object": {"oid": "abc", "statusCheckRollup": {"contexts": {"totalCount": ` + total +
			`, "pageInfo": {"hasNextPage": ` + next + `, "endCursor": "` + cursor + `"}, "nodes": [` + nodes + `]}}}}}}`
	}
	for _, c := range []struct {
		pages []string
		want  string
	}{
		{[]string{page(`{"a": 1}`, "2", "true", "c1"), page(`{"b": 2}`, "2", "false", "")}, `[{"a":1},{"b":2}]`},
		{[]string{`{"data": {"repository": {"object": {"oid": "abc", "statusCheckRollup": null}}}}`}, `[]`},
		{[]string{page(`{"a": 1}`, "3", "false", "")}, "GitHub didn't list all of the commit's checks"},
		{[]string{page(`{"a": 1}`, "3", "true", "")}, "GitHub says the commit has more checks, but not where"},
		{[]string{page(`{"a": 1}`, "3", `"maybe"`, "")}, "GitHub's answer about the commit's checks can't be read"},
		{[]string{`{"data": {"repository": {"object": null}}}`}, "o/app has no commit abc"},
		{[]string{`not json`}, "GitHub's answer about the commit's checks can't be read"},
		{[]string{`{"data": {"repository": {"object": {"oid": "abc", "statusCheckRollup": {"contexts": null}}}}}`}, "GitHub's answer about the commit's checks can't be read"},
	} {
		dir := t.TempDir()
		for i, p := range c.pages {
			if err := os.WriteFile(filepath.Join(dir, strconv.Itoa(i+1)), []byte(p), 0o666); err != nil {
				t.Fatal(err)
			}
		}
		f := newFake(t, `cat "`+dir+`/$N"`)
		got, err := f.CommitContexts(t.Context(), "o/app", "abc", io.Discard)
		if err != nil {
			got = err.Error()
		}
		if got != c.want {
			t.Errorf("%q: %s, want %s", c.pages, got, c.want)
		}
	}
	f := newFake(t, `echo "HTTP 404" >&2; exit 1`)
	if _, err := f.CommitContexts(t.Context(), "o/app", "abc", io.Discard); err == nil {
		t.Error("no error from gh's")
	}
	f = newFake(t, `echo '{}'`)
	calls := func() []string {
		_, _ = f.CommitContexts(t.Context(), "o/app", "abc", io.Discard)
		return f.calls()[0]
	}
	if got := calls(); len(got) != 10 || got[3] != "query=HopperCommitChecks" || got[9] != "oid=abc" {
		t.Errorf("call %q", got)
	}
}
