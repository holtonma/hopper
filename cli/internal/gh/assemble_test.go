package gh

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
)

func TestPullState(t *testing.T) {
	f := newFake(t, `echo '{"state": "MERGED"}'`)
	if got, err := f.PullState(t.Context(), "o/app", 7); err != nil || got != `{"state": "MERGED"}` {
		t.Errorf("got %q, %v", got, err)
	}
	f.want([]string{"api", "graphql", "-f", "query=HopperPullState", "-f", "owner=o", "-f", "name=app", "-F", "number=7",
		"--jq", ".data.repository.pullRequest"})
}

func page(next, cursor string, nodes ...string) string {
	return `{"data": {"repository": {"pullRequests": {"pageInfo": {"hasNextPage": ` + next + `, "endCursor": "` + cursor + `"}, "nodes": [` +
		strings.Join(nodes, ",") + `]}}}}`
}

func pr(created, branch string, fork bool) string {
	f := "false"
	if fork {
		f = "true"
	}
	return `{"createdAt": "` + created + `", "headRefName": "` + branch + `", "isCrossRepository": ` + f + `}`
}

func TestReleaseBranches(t *testing.T) {
	const since = "2027-01-03T10:00:00Z"
	first := page("true", "c1", pr("2027-01-06T09:00:00Z", "release/2027-01-06-2", false),
		pr("2027-01-05T09:00:00Z", "release/2027-01-06-9", true), pr("2027-01-05T08:00:00Z", "fix", false))
	second := page("true", "c2", pr("2027-01-04T09:00:00Z", "release/2027-01-06-1", false), pr("2027-01-02T09:00:00Z", "release/old", false))
	f := newFake(t, `case "$N" in 1) echo '`+first+`' ;; *) echo '`+second+`' ;; esac`)
	got, err := f.ReleaseBranches(t.Context(), "o/app", since, nil)
	// The second page has one from before since: no third is read.
	if want := []string{"release/2027-01-06-2", "release/2027-01-06-1", "release/old"}; err != nil || !slices.Equal(got, want) {
		t.Errorf("got %q, %v, want %q", got, err, want)
	}
	query := []string{"api", "graphql", "-f", "query=HopperReleasePrs", "-f", "owner=o", "-f", "name=app"}
	f.want(query, append(slices.Clone(query), "-f", "after=c1"))

	last := page("false", "", pr("2027-01-06T09:00:00Z", "release/2027-01-06-3", false))
	if got, err := newFake(t, `echo '`+last+`'`).ReleaseBranches(t.Context(), "o/app", since, nil); err != nil ||
		!slices.Equal(got, []string{"release/2027-01-06-3"}) {
		t.Errorf("the last page: %q, %v", got, err)
	}
	for name, script := range map[string]string{
		"a failure":       "exit 1",
		"not JSON":        "echo '{'",
		"errors":          `echo '{"errors": [{"message": "x"}], "data": {"repository": {"pullRequests": {"nodes": []}}}}'`,
		"no list":         `echo '{"data": {"repository": {"pullRequests": null}}}'`,
		"no nodes":        `echo '{"data": {"repository": {"pullRequests": {"pageInfo": {"hasNextPage": false}}}}}'`,
		"no page info":    `echo '{"data": {"repository": {"pullRequests": {"nodes": []}}}}'`,
		"no cursor":       `echo '` + page("true", "") + `'`,
		"the same cursor": `echo '` + page("true", "c1") + `'`,
	} {
		if _, err := newFake(t, script).ReleaseBranches(t.Context(), "o/app", since, nil); err == nil {
			t.Errorf("%s isn't an error", name)
		}
	}
}

func TestCreatePull(t *testing.T) {
	f := newFake(t, `cat >"$log.body"; echo https://github.com/o/app/pull/12`)
	url, err := f.CreatePull(t.Context(), "o/app", "main", "release/x", "Train x", "the body")
	if err != nil || url != "https://github.com/o/app/pull/12" {
		t.Errorf("got %q, %v", url, err)
	}
	f.want([]string{"pr", "create", "-R", "o/app", "--base", "main", "--head", "release/x", "--title", "Train x", "--body-file", "-"})
	if body, err := os.ReadFile(f.log + ".body"); err != nil || string(body) != "the body\n" {
		t.Errorf("the body was %q, %v", body, err)
	}
	ctx, cancel := context.WithCancelCause(t.Context())
	cancel(errors.New("stopped"))
	if _, err := f.CreatePull(ctx, "o/app", "main", "release/x", "Train x", "b"); err == nil || err.Error() != "stopped" {
		t.Errorf("a cancelled one: %v", err)
	}
}

func TestClosePull(t *testing.T) {
	f := newFake(t, "")
	if err := f.ClosePull(t.Context(), "o/app", 12, "Train x abandoned: y", nil); err != nil {
		t.Fatal(err)
	}
	f.want([]string{"pr", "close", "12", "-R", "o/app", "--comment", "Train x abandoned: y"})
}

// depart's merge: the argv of gh_pr_merge, with all gh says in the train's log, and never once depart was stopped.
func TestMergePull(t *testing.T) {
	f := newFake(t, `echo merged; echo said >&2; [ "$N" = 1 ]`)
	var out strings.Builder
	if err := f.MergePull(t.Context(), "o/app", 7, "abc", &out); err != nil || out.String() != "merged\nsaid\n" {
		t.Errorf("got %q, %v", &out, err)
	}
	f.want([]string{"pr", "merge", "7", "-R", "o/app", "--merge", "--match-head-commit", "abc"})
	if err := f.MergePull(t.Context(), "o/app", 7, "abc", &out); err == nil {
		t.Error("a refusal is no merge")
	}
	stopped, cancel := context.WithCancel(t.Context())
	cancel()
	if err := f.MergePull(stopped, "o/app", 7, "abc", &out); !errors.Is(err, context.Canceled) || len(f.calls()) != 2 {
		t.Errorf("stopped: %v, %d calls", err, len(f.calls()))
	}
}

// What gh says about a failed read goes to depart's stderr, as gh_read's did.
func TestSaying(t *testing.T) {
	f := newFake(t, `echo 'HTTP 404' >&2; exit 1`)
	var said strings.Builder
	if _, err := f.PullStateSaying(t.Context(), "o/app", 7, &said); err == nil || !strings.Contains(said.String(), "HTTP 404") {
		t.Errorf("pull state: %v, %q", err, &said)
	}
	said.Reset()
	if _, err := f.BranchHeadSaying(t.Context(), "o/app", "main", &said); err == nil || !strings.Contains(said.String(), "HTTP 404") {
		t.Errorf("branch head: %v, %q", err, &said)
	}
}
