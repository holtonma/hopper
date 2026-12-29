package gh

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

func boardItemAnswer(node string) string {
	return `cat <<'END'
{"data":{"repository":{"issueOrPullRequest":` + node + `}}}
END`
}

const itemPullJSON = `{"number":44,"title":"Fix","state":"OPEN","isDraft":false,"reviewDecision":"REVIEW_REQUIRED",
  "commits":{"nodes":[{"commit":{"statusCheckRollup":{"state":"FAILURE","contexts":{"totalCount":7,"nodes":[
    {"__typename":"CheckRun","name":"lint","status":"COMPLETED","conclusion":"FAILURE"},
    {"__typename":"CheckRun","name":"test","status":"COMPLETED","conclusion":"SUCCESS"},
    {"__typename":"CheckRun","name":"mac","status":"IN_PROGRESS","conclusion":null},
    {"__typename":"CheckRun","name":"skip","status":"COMPLETED","conclusion":"SKIPPED"},
    {"__typename":"CheckRun","name":"odd","status":null,"conclusion":null},
    null,
    {"__typename":"StatusContext","context":"deploy","state":"PENDING"}]}}}}]}}`

func TestBoardItemIssue(t *testing.T) {
	f := newFake(t, boardItemAnswer(`{"__typename":"Issue","number":13,"title":"Pick","state":"OPEN","createdAt":"2026-12-20T10:00:00Z",
	  "body":"Text\nmore","author":null,"labels":{"nodes":[{"name":"needs-owner"},null]},
	  "comments":{"totalCount":9,"nodes":[{"createdAt":"2026-12-21T10:00:00Z","body":"Yes","author":{"login":"ann"}},null]},
	  "closedByPullRequestsReferences":{"nodes":[`+itemPullJSON+`]}}`))
	item, err := f.BoardItem(t.Context(), "o/app", 13)
	if err != nil {
		t.Fatal(err)
	}
	want := BoardItem{Kind: "issue", Number: 13, Title: "Pick", State: "open", Author: "ghost", CreatedAt: "2026-12-20T10:00:00Z",
		Body: "Text\nmore", Labels: []string{"needs-owner"}, CommentsTotal: 9,
		Comments: []BoardComment{{"ann", "2026-12-21T10:00:00Z", "Yes"}},
		Pulls: []BoardItemPull{{Number: 44, Title: "Fix", State: "open", Checks: "failing", Review: "review_required", CheckRunsTotal: 7,
			CheckRuns: []BoardCheck{{"lint", "failing"}, {"test", "passing"}, {"mac", "pending"}, {"skip", "skipped"}, {"odd", "none"}, {"deploy", "pending"}}}}}
	if !reflect.DeepEqual(item, want) {
		t.Errorf("got  %+v\nwant %+v", item, want)
	}
	f.want([]string{"api", "graphql", "-f", "query=HopperBoardItem", "-f", "owner=o", "-f", "name=app", "-F", "number=13"})
}

func TestBoardItemPull(t *testing.T) {
	pr := strings.Replace(itemPullJSON, `"number":44,`, `"__typename":"PullRequest","number":44,"createdAt":"x","body":"","author":{"login":"bo"},
	  "labels":{"nodes":[]},"comments":{"totalCount":0,"nodes":[]},`, 1)
	item, err := newFake(t, boardItemAnswer(pr)).BoardItem(t.Context(), "o/app", 44)
	if err != nil || item.Kind != "pr" || item.Author != "bo" || len(item.Pulls) != 1 || item.Pulls[0].Number != 44 || len(item.Comments) != 0 {
		t.Errorf("got %+v, %v", item, err)
	}
	// Without checks, and a draft.
	bare := `{"__typename":"PullRequest","number":5,"title":"T","state":"MERGED","isDraft":true,"reviewDecision":null,
	  "commits":{"nodes":[{"commit":{"statusCheckRollup":null}},{"commit":{"statusCheckRollup":{"state":"SUCCESS","contexts":null}}}]},
	  "createdAt":"x","body":"","author":{"login":""},"labels":{"nodes":[]},"comments":{"totalCount":0,"nodes":[]}}`
	item, err = newFake(t, boardItemAnswer(bare)).BoardItem(t.Context(), "o/app", 5)
	if err != nil || item.Author != "ghost" || item.Pulls[0].Checks != "passing" || !item.Pulls[0].Draft || item.State != "merged" {
		t.Errorf("bare: %+v, %v", item, err)
	}
}

func TestBoardItemIsAQuery(t *testing.T) {
	if !strings.HasPrefix(boardItemQuery, "query HopperBoardItem(") || strings.Contains(boardItemQuery, "mutation") {
		t.Errorf("the board's query isn't a named query: %s", boardItemQuery)
	}
}

func TestBoardItemThatIsMissing(t *testing.T) {
	issue := `{"__typename":"Issue","number":1,"title":"T","state":"OPEN","createdAt":"x","body":"","author":null,
	  "labels":{"nodes":[]},"comments":{"totalCount":0,"nodes":[]},"closedByPullRequestsReferences":{"nodes":[]}}`
	for _, script := range []string{
		"echo nope", `echo '{"data":{"repository":null}}'`, boardItemAnswer("null"),
		`echo '{"errors":[{"message":"no"}],"data":{"repository":null}}'`,
		boardItemAnswer(strings.Replace(issue, `"title":"T",`, "", 1)),
		boardItemAnswer(strings.Replace(issue, `"labels":{"nodes":[]},`, "", 1)),
		boardItemAnswer(strings.Replace(issue, `,"closedByPullRequestsReferences":{"nodes":[]}`, "", 1)),
		boardItemAnswer(strings.Replace(issue, `"nodes":[]}}`, `"nodes":[null]}}`, 1)),
		boardItemAnswer(strings.Replace(issue, `"Issue"`, `"Discussion"`, 1)),
		boardItemAnswer(strings.Replace(issue, `"Issue"`, `"PullRequest"`, 1)),
	} {
		f := newFake(t, script)
		if item, err := f.BoardItem(t.Context(), "o/app", 1); err == nil || f.stderr.Len() > 0 {
			t.Errorf("%s: got %+v, %q", script, item, &f.stderr)
		}
	}
	if _, err := newFake(t, boardItemAnswer("null")).BoardItem(t.Context(), "o/app", 9); err == nil || err.Error() != "o/app has no issue or pull request #9" {
		t.Errorf("none: %v", err)
	}
	f := newFake(t, "echo 'gh: HTTP 502' >&2; exit 1")
	if _, err := f.BoardItem(t.Context(), "o/app", 1); !errors.Is(err, ErrUnreachable) {
		t.Errorf("got %v", err)
	}
}
