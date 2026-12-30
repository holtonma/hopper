package gh

import (
	"reflect"
	"strconv"
	"strings"
	"testing"
)

func boardIssuesAnswer(total, next, cursor, nodes string) string {
	return `echo '{"data":{"repository":{"issues":{"totalCount":` + total + `,"pageInfo":{"hasNextPage":` + next +
		`,"endCursor":` + cursor + `},"nodes":` + nodes + `}}}}'`
}

func labelled(names ...string) string {
	var nodes []string
	for _, n := range names {
		nodes = append(nodes, `{"name":"`+n+`"}`)
	}
	return `{"totalCount":` + strconv.Itoa(len(names)) + `,"nodes":[` + strings.Join(nodes, ",") + `]}`
}

func TestBoardIssues(t *testing.T) {
	f := newFake(t, boardIssuesAnswer("212", "true", `"Y3Vy+c29y/MQ=="`, `[
		{"number":48,"title":"Filter by colour","labels":`+labelled("search")+`},
		{"number":47,"title":"Many","labels":{"totalCount":25,"nodes":[{"name":"a"},{"name":"b"}]}},
		{"number":46,"title":"None","labels":`+labelled()+`}]`))
	page, err := f.BoardIssues(t.Context(), "o/app", "")
	want := BoardIssuesPage{Total: 212, Next: "Y3Vy+c29y/MQ==", Issues: []BoardIssue{
		{48, "Filter by colour", []string{"search"}, 1},
		{47, "Many", []string{"a", "b"}, 25},
		{46, "None", []string{}, 0},
	}}
	if err != nil || !reflect.DeepEqual(page, want) {
		t.Errorf("got %#v, %v", page, err)
	}
	f.want([]string{"api", "graphql", "-f", "query=HopperBoardIssues", "-f", "owner=o", "-f", "name=app"})

	f = newFake(t, boardIssuesAnswer("212", "false", "null", `[{"number":3,"title":"Old","labels":`+labelled()+`}]`))
	page, err = f.BoardIssues(t.Context(), "o/app", "Y3Vy")
	if err != nil || page.Next != "" || len(page.Issues) != 1 || page.Total != 212 {
		t.Errorf("the last page: got %#v, %v", page, err)
	}
	f.want([]string{"api", "graphql", "-f", "query=HopperBoardIssues", "-f", "owner=o", "-f", "name=app", "-f", "after=Y3Vy"})

	if page, err := newFake(t, boardIssuesAnswer("0", "false", "null", "[]")).BoardIssues(t.Context(), "o/app", ""); err != nil || page.Issues == nil || len(page.Issues) != 0 {
		t.Errorf("none: got %#v, %v", page, err)
	}
}

// It only reads.
func TestBoardIssuesIsAQuery(t *testing.T) {
	if !strings.HasPrefix(boardIssuesQuery, "query HopperBoardIssues(") || strings.Contains(boardIssuesQuery, "mutation") {
		t.Errorf("the board's query isn't a named query: %s", boardIssuesQuery)
	}
}

// What GitHub left out could be an open issue: never a shorter page.
func TestBoardIssuesThatAreMissing(t *testing.T) {
	one := `{"number":3,"title":"A","labels":` + labelled() + `}`
	for _, script := range []string{
		"echo nope", "echo '{}'", `echo '{"data":{"repository":null}}'`, `echo '{"data":{"repository":{"issues":null}}}'`,
		boardIssuesAnswer("null", "false", "null", "["+one+"]"),
		boardIssuesAnswer("1", "false", "null", "null"),
		boardIssuesAnswer("1", "null", "null", "["+one+"]"),
		`echo '{"data":{"repository":{"issues":{"totalCount":1,"nodes":[]}}}}'`,
		boardIssuesAnswer("5", "true", "null", "["+one+"]"),
		boardIssuesAnswer("5", "true", `""`, "["+one+"]"),
		boardIssuesAnswer("5", "false", "null", "[]"),
		boardIssuesAnswer("1", "false", "null", "[null]"),
		boardIssuesAnswer("1", "false", "null", `[{"title":"A","labels":`+labelled()+`}]`),
		boardIssuesAnswer("1", "false", "null", `[{"number":3,"labels":`+labelled()+`}]`),
		boardIssuesAnswer("1", "false", "null", `[{"number":3,"title":"A"}]`),
		boardIssuesAnswer("1", "false", "null", `[{"number":3,"title":"A","labels":{"nodes":[]}}]`),
		boardIssuesAnswer("1", "false", "null", `[{"number":3,"title":"A","labels":{"totalCount":0}}]`),
		boardIssuesAnswer("1", "false", "null", `[{"number":3,"title":"A","labels":{"totalCount":1,"nodes":[null]}}]`),
		boardIssuesAnswer("1", "false", "null", `[{"number":3,"title":"A","labels":{"totalCount":1,"nodes":[{}]}}]`),
		`echo '{"errors":[{"message":"slow"}],"data":{"repository":{"issues":{"totalCount":0,"pageInfo":{"hasNextPage":false},"nodes":[]}}}}'`,
	} {
		if page, err := newFake(t, script).BoardIssues(t.Context(), "o/app", ""); err == nil {
			t.Errorf("%s: got %#v, want an error", script, page)
		}
	}
	if _, err := newFake(t, "exit 1").BoardIssues(t.Context(), "o/app", ""); err == nil {
		t.Error("a failed gh gave no error")
	}
}
