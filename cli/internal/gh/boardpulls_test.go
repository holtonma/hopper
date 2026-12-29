package gh

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

func boardPullsAnswer(total, nodes string) string {
	return `echo '{"data":{"repository":{"pullRequests":{"totalCount":` + total + `,"nodes":` + nodes + `}}}}'`
}

func rolled(state string) string {
	return `{"nodes":[{"commit":{"statusCheckRollup":` + state + `}}]}`
}

func TestBoardPulls(t *testing.T) {
	f := newFake(t, boardPullsAnswer("4", `[
		{"number":3,"title":"Fix a","url":"u/3","isDraft":false,"reviewDecision":"APPROVED","commits":`+rolled(`{"state":"SUCCESS"}`)+`},
		{"number":4,"title":"Try b","url":"u/4","isDraft":true,"reviewDecision":null,"commits":`+rolled(`null`)+`},
		{"number":5,"title":"C","url":"u/5","isDraft":false,"reviewDecision":"CHANGES_REQUESTED","commits":`+rolled(`{"state":"ERROR"}`)+`},
		{"number":6,"title":"D","url":"u/6","isDraft":false,"commits":{"nodes":[]}}]`))
	pulls, err := f.BoardPulls(t.Context(), "o/app")
	want := []BoardPull{
		{3, "Fix a", "u/3", false, "passing", "approved"},
		{4, "Try b", "u/4", true, "none", ""},
		{5, "C", "u/5", false, "failing", "changes_requested"},
		{6, "D", "u/6", false, "none", ""},
	}
	if err != nil || !slices.Equal(pulls, want) {
		t.Errorf("got %v, %v", pulls, err)
	}
	f.want([]string{"api", "graphql", "-f", "query=HopperBoardPulls", "-f", "owner=o", "-f", "name=app"})
	if pulls, err := newFake(t, boardPullsAnswer("0", "[]")).BoardPulls(t.Context(), "o/app"); err != nil || pulls == nil || len(pulls) != 0 {
		t.Errorf("none: got %#v, %v", pulls, err)
	}
}

// It only reads.
func TestBoardPullsIsAQuery(t *testing.T) {
	if !strings.HasPrefix(boardPullsQuery, "query HopperBoardPulls(") || strings.Contains(boardPullsQuery, "mutation") {
		t.Errorf("the board's query isn't a named query: %s", boardPullsQuery)
	}
}

func TestChecksWord(t *testing.T) {
	for state, want := range map[string]string{
		"SUCCESS": "passing", "FAILURE": "failing", "ERROR": "failing", "PENDING": "pending", "EXPECTED": "pending", "NEW": "new",
	} {
		if got := checksWord(state); got != want {
			t.Errorf("checksWord(%s) = %s, want %s", state, got, want)
		}
	}
}

// What GitHub left out could be an open pull request: never a shorter list.
func TestBoardPullsThatAreMissing(t *testing.T) {
	one := `{"number":3,"title":"A","url":"u","isDraft":false,"commits":{"nodes":[]}}`
	for _, script := range []string{
		"echo nope", "echo '{}'", `echo '{"data":{"repository":null}}'`, `echo '{"data":{"repository":{"pullRequests":null}}}'`,
		boardPullsAnswer("2", "["+one+"]"), boardPullsAnswer("null", "["+one+"]"), boardPullsAnswer("0", "null"),
		boardPullsAnswer("1", "[null]"),
		boardPullsAnswer("1", `[{"title":"A","url":"u","isDraft":false,"commits":{"nodes":[]}}]`),
		boardPullsAnswer("1", `[{"number":3,"url":"u","isDraft":false,"commits":{"nodes":[]}}]`),
		boardPullsAnswer("1", `[{"number":3,"title":"A","isDraft":false,"commits":{"nodes":[]}}]`),
		boardPullsAnswer("1", `[{"number":3,"title":"A","url":"u","commits":{"nodes":[]}}]`),
		boardPullsAnswer("1", `[{"number":3,"title":"A","url":"u","isDraft":false}]`),
		`echo '{"errors":[{"message":"slow"}],"data":{"repository":{"pullRequests":{"totalCount":0,"nodes":[]}}}}'`,
	} {
		f := newFake(t, script)
		if pulls, err := f.BoardPulls(t.Context(), "o/app"); err == nil || f.stderr.Len() > 0 {
			t.Errorf("%s: got %v, %q", script, pulls, &f.stderr)
		}
	}
	f := newFake(t, "echo 'gh: HTTP 502' >&2; exit 1")
	if _, err := f.BoardPulls(t.Context(), "o/app"); !errors.Is(err, ErrUnreachable) || f.stderr.Len() > 0 {
		t.Errorf("got %v, %q", err, &f.stderr)
	}
}
