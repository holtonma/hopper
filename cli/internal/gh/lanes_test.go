package gh

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
)

func TestLaneItems(t *testing.T) {
	f := newFake(t, `cat >/dev/null; echo '{"data":{"nodes":[null,
		{"__typename":"Issue","id":"A","comments":{"nodes":[{"body":"one","createdAt":"T1"},null,{"body":"two"}]},
		 "closedByPullRequestsReferences":{"nodes":[null,{"number":7,"state":"OPEN"}]}},
		{"__typename":"PullRequest","id":"B","comments":{"nodes":[]}}]}}'`)
	items, err := f.LaneItems(t.Context(), []string{"A", "B", "C"})
	if err != nil || len(items) != 2 {
		t.Fatalf("got %v, %v", items, err)
	}
	a := items["A"]
	if len(a.Comments) != 2 || a.Comments[0].Body != "one" || *a.Comments[0].CreatedAt != "T1" || a.Comments[1].CreatedAt != nil {
		t.Errorf("comments = %+v", a.Comments)
	}
	if len(a.Pulls) != 1 || a.Pulls[0].Number != 7 || len(items["B"].Comments) != 0 {
		t.Errorf("got %+v", items)
	}
	f.want([]string{"api", "graphql", "--input", "-"})
}

// GitHub takes 100 at a time.
func TestLaneItemsInParts(t *testing.T) {
	ids := make([]string, 101)
	for i := range ids {
		ids[i] = fmt.Sprintf("id%d", i)
	}
	// The answer has the number of IDs that the call sent.
	f := newFake(t, `n=$(grep -o '"id[0-9]*"' | wc -l); echo "{\"data\":{\"nodes\":[{\"id\":\"call$N-$((n))\"}]}}"`)
	items, err := f.LaneItems(t.Context(), ids)
	_, first := items["call1-100"]
	_, second := items["call2-1"]
	if err != nil || len(items) != 2 || !first || !second {
		t.Errorf("got %v, %v", items, err)
	}
	if items, err := newFake(t, "exit 1").LaneItems(t.Context(), nil); err != nil || len(items) != 0 {
		t.Errorf("no items need no call: %v, %v", items, err)
	}
}

// An answer that isn't whole is never an item without comments or pull requests.
func TestLaneItemsThatAreMissing(t *testing.T) {
	tests := []struct {
		script string
		want   error
	}{
		{`echo 'gh: HTTP 502' >&2; exit 1`, ErrUnreachable},
		{`echo '{}'`, ErrNoNodes},
		{`echo '{"data":{"nodes":null}}'`, ErrNoNodes},
		{`echo '{"data":{"nodes":{}}}'`, ErrNoNodes},
		{`echo 'no JSON'`, ErrNoNodes},
		{`echo '{"data":{"nodes":["x"]}}'`, ErrOddNode},
		{`echo '{"data":{"nodes":[{"id":"A","comments":{"nodes":[{"body":3}]}}]}}'`, ErrOddNode},
	}
	for _, tt := range tests {
		f := newFake(t, "cat >/dev/null; "+tt.script)
		if items, err := f.LaneItems(t.Context(), []string{"A"}); !errors.Is(err, tt.want) {
			t.Errorf("%s: got %v, %v, want %v", tt.script, items, err, tt.want)
		}
		if _, err := f.Comments(t.Context(), []string{"A"}); !errors.Is(err, tt.want) {
			t.Errorf("%s: Comments gave %v, want %v", tt.script, err, tt.want)
		}
	}
	_, err := newFake(t, "cat >/dev/null; echo refused >&2; exit 1").LaneItems(t.Context(), []string{"A"})
	if err == nil || errors.Is(err, ErrUnreachable) || errors.Is(err, ErrNoNodes) || errors.Is(err, ErrOddNode) {
		t.Errorf("a refusal is an error of its own: %v", err)
	}
}

func TestOpenPulls(t *testing.T) {
	pull := func(number int, repo, state, at string, fork bool) Pull {
		p := Pull{Number: number, State: state, CreatedAt: at, IsCrossRepository: fork}
		p.Repository.NameWithOwner = repo
		return p
	}
	var got []string
	for _, p := range OpenPulls("O/app", []Pull{
		pull(1, "o/app", "OPEN", "2026-01-02", false),
		pull(2, "o/App", "OPEN", "2026-01-03", false),
		pull(3, "o/app", "OPEN", "2026-01-03", false), // the same second as 2
		pull(4, "o/app", "MERGED", "2026-01-09", false),
		pull(5, "o/app", "OPEN", "2026-01-09", true),
		pull(6, "o/web", "OPEN", "2026-01-09", false),
		pull(7, "o/app", "OPEN", "", false),
	}) {
		got = append(got, p.Ref())
	}
	if want := []string{"o/app#3", "o/App#2", "o/app#1", "o/app#7"}; !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestIssuePulls(t *testing.T) {
	f := newFake(t, `echo '{"data":{"repository":{"issue":{"closedByPullRequestsReferences":{"nodes":[{"number":3,"headRefName":"b"},null]}}}}}'`)
	pulls, err := f.IssuePulls(t.Context(), "o/app", "12")
	if err != nil || len(pulls) != 1 || pulls[0].Number != 3 || *pulls[0].HeadRefName != "b" {
		t.Errorf("got %+v, %v", pulls, err)
	}
	f.want([]string{"api", "graphql", "-f", "query=HopperIssuePrs", "-f", "owner=o", "-f", "name=app", "-F", "number=12"})
	for _, script := range []string{"exit 1", "echo no", "echo '{}'", `echo '{"data":{"repository":{"issue":null}}}'`,
		`echo '{"data":{"repository":{"issue":{"closedByPullRequestsReferences":{"nodes":3}}}}}'`} {
		if pulls, err := newFake(t, script).IssuePulls(t.Context(), "o/app", "12"); err == nil {
			t.Errorf("%s: got %v and no error", script, pulls)
		}
	}
}

func TestPullHead(t *testing.T) {
	for script, want := range map[string]bool{"echo 'fix/a false'": false, "echo 'fix/a true'": true} {
		f := newFake(t, script)
		branch, fork, err := f.PullHead(t.Context(), "o/app", "5")
		if err != nil || branch != "fix/a" || fork != want {
			t.Errorf("got %q, %v, %v", branch, fork, err)
		}
		f.want([]string{"pr", "view", "5", "-R", "o/app", "--json", "headRefName,isCrossRepository",
			"-q", `"\(.headRefName) \(.isCrossRepository)"`})
	}
	if _, _, err := newFake(t, "exit 1").PullHead(t.Context(), "o/app", "5"); err == nil {
		t.Error("a failure must be an error")
	}
}

// One item's comments that aren't there whole, or aren't what they should be, cost only that item.
func TestLaneComments(t *testing.T) {
	const good = `{"id":"B","comments":{"nodes":[null,{"body":"one","createdAt":"T1"},{"body":null,"createdAt":null},{}]}}`
	for _, bad := range []string{
		`null`, `"x"`, `7`, `{}`, `{"id":null,"comments":{"nodes":[]}}`, `{"id":7,"comments":{"nodes":[]}}`, `{"comments":{"nodes":[]}}`,
		`{"id":"A"}`, `{"id":"A","comments":null}`, `{"id":"A","comments":"x"}`, `{"id":"A","comments":{}}`, `{"id":"A","comments":{"nodes":null}}`,
		`{"id":"A","comments":{"nodes":{}}}`, `{"id":"A","comments":{"nodes":["x"]}}`, `{"id":"A","comments":{"nodes":[{"body":7}]}}`,
		`{"id":"A","comments":{"nodes":[{"body":"x","createdAt":{}}]}}`,
	} {
		f := newFake(t, `cat >"$log.in"; echo '{"data":{"nodes":[`+bad+`,`+good+`]}}'`)
		items, err := f.LaneComments(t.Context(), []string{"A", "B"})
		if err != nil || len(items) != 1 || len(items["B"].Comments) != 3 || items["B"].Comments[0].Body != "one" || *items["B"].Comments[0].CreatedAt != "T1" {
			t.Errorf("with %s: %+v, %v", bad, items, err)
		}
		asked, err := os.ReadFile(f.log + ".in")
		if err != nil || !strings.Contains(string(asked), "query HopperLaneItems(") || strings.Contains(string(asked), "closedBy") {
			t.Errorf("asked %s, %v", asked, err)
		}
	}
	f := newFake(t, `cat >/dev/null; echo '{"data":{}}'`)
	if _, err := f.LaneComments(t.Context(), []string{"A"}); !errors.Is(err, ErrNoNodes) {
		t.Errorf("without nodes: %v", err)
	}
	if items, err := f.LaneComments(t.Context(), nil); err != nil || len(items) != 0 || len(f.calls()) != 1 {
		t.Errorf("without IDs nothing is asked: %v, %v", items, err)
	}
}
