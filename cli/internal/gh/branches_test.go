package gh

import (
	"errors"
	"slices"
	"testing"
)

func pullsAnswer(total, nodes string) string {
	return `echo '{"data":{"repository":{"pullRequests":{"totalCount":` + total + `,"nodes":` + nodes + `}}}}'`
}

func TestBranchPulls(t *testing.T) {
	f := newFake(t, pullsAnswer("3", `[{"number":9,"state":"OPEN","headRefOid":"b","isCrossRepository":true},
		{"number":8,"state":"MERGED","headRefOid":"a","isCrossRepository":false},
		{"number":7,"state":"CLOSED","headRefOid":"c","isCrossRepository":false}]`))
	pulls, err := f.BranchPulls(t.Context(), "o/app", "fix/a")
	if err != nil || !slices.Equal(pulls, []BranchPull{{8, "MERGED", "a"}, {7, "CLOSED", "c"}}) {
		t.Errorf("got %v, %v", pulls, err)
	}
	f.want([]string{"api", "graphql", "-f", "query=HopperBranchPrs", "-f", "owner=o", "-f", "name=app", "-f", "branch=fix/a"})
	if pulls, err := newFake(t, pullsAnswer("0", "[]")).BranchPulls(t.Context(), "o/app", "a"); err != nil || len(pulls) != 0 {
		t.Errorf("none: got %v, %v", pulls, err)
	}
}

// A pull request that GitHub left out could be open.
func TestBranchPullsThatAreMissing(t *testing.T) {
	one := `{"number":8,"state":"MERGED","headRefOid":"a","isCrossRepository":false}`
	for _, script := range []string{
		"echo nope", "echo '{}'", pullsAnswer("2", "["+one+"]"), pullsAnswer("null", "["+one+"]"), pullsAnswer("0", "null"),
		pullsAnswer("1", "[null]"), pullsAnswer("1", `[{"number":8,"state":"MERGED","headRefOid":"a"}]`),
		pullsAnswer("1", `[{"number":8,"headRefOid":"a","isCrossRepository":false}]`),
		`echo '{"errors":[{"message":"slow"}],"data":{"repository":{"pullRequests":{"totalCount":0,"nodes":[]}}}}'`,
	} {
		f := newFake(t, script)
		if pulls, err := f.BranchPulls(t.Context(), "o/app", "a"); err == nil || f.stderr.Len() > 0 {
			t.Errorf("%s: got %v, %q", script, pulls, &f.stderr)
		}
	}
	f := newFake(t, "echo 'gh: HTTP 502' >&2; exit 1")
	if _, err := f.BranchPulls(t.Context(), "o/app", "a"); !errors.Is(err, ErrUnreachable) || f.stderr.Len() > 0 {
		t.Errorf("got %v, %q", err, &f.stderr)
	}
}
