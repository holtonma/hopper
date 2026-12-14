package gh

import (
	"testing"
	"time"
)

func TestIsPull(t *testing.T) {
	f := newFake(t, "echo 'PullRequest P_1'")
	if !f.IsPull(t.Context(), "o/app", "7") {
		t.Error("it is a pull request")
	}
	f.want([]string{
		"api", "graphql", "-f", "query=HopperItemId", "-f", "owner=o", "-f", "name=app", "-F", "number=7",
		"--jq", `.data.repository.issueOrPullRequest | select(. != null) | "\(.__typename) \(.id)"`,
	})
	for _, script := range []string{"echo 'Issue I_1'", "", "echo 'PullRequest P_1'; echo 'went wrong' >&2; exit 1"} {
		f := newFake(t, script)
		if f.IsPull(t.Context(), "o/app", "7") || f.stderr.Len() > 0 {
			t.Errorf("%s: taken for a pull request, or said %q", script, &f.stderr)
		}
	}
}

// The caller goes on without the answer, so the user isn't told about a slow one either.
func TestIsPullThatTakesTooLong(t *testing.T) {
	f := newFake(t, "exec sleep 60")
	if f.isPull(t.Context(), 300*time.Millisecond, "o/app", "7") || f.stderr.Len() > 0 {
		t.Errorf("taken for a pull request, or said %q", &f.stderr)
	}
}

// Without the second try, a pull request would be shown as an issue.
func TestIsPullIsAskedAgain(t *testing.T) {
	f := newFake(t, "[ $N != 1 ] || { echo 'HTTP 502' >&2; exit 1; }; echo 'PullRequest P_1'")
	if !f.IsPull(t.Context(), "o/app", "7") || len(f.calls()) != 2 || f.stderr.Len() > 0 {
		t.Errorf("not taken for a pull request after %d calls, or said %q", len(f.calls()), &f.stderr)
	}
}

func TestIssues(t *testing.T) {
	f := newFake(t, `echo "answer $N"; echo said >&2; [ $N != 4 ]`)
	title, err := f.IssueTitle(t.Context(), "o/app", "7")
	if err != nil || title != "answer 1" {
		t.Errorf("got %q, %v", title, err)
	}
	issue, err := f.IssueView(t.Context(), "o/app", "7")
	if err != nil || issue != "answer 2" {
		t.Errorf("got %q, %v", issue, err)
	}
	pull, err := f.PullView(t.Context(), "o/app", "8")
	if err != nil || pull != "answer 3" {
		t.Errorf("got %q, %v", pull, err)
	}
	if _, err := f.IssueView(t.Context(), "o/app", "9"); err == nil {
		t.Error("a failure must be an error")
	}
	const fields = "number,title,url,state,body,labels,author,createdAt,comments"
	f.want(
		[]string{"issue", "view", "7", "-R", "o/app", "--json", "title", "-q", ".title"},
		[]string{"issue", "view", "7", "-R", "o/app", "--json", fields},
		[]string{"pr", "view", "8", "-R", "o/app", "--json", fields + ",headRefName,baseRefName,isDraft,isCrossRepository,files"},
		[]string{"issue", "view", "9", "-R", "o/app", "--json", fields},
	)
	if f.stderr.String() != "said\nsaid\nsaid\nsaid\n" {
		t.Errorf("gh's own words must reach the user: %q", &f.stderr)
	}
}
