package train

import (
	"fmt"
	"strings"
	"testing"

	"github.com/holtonma/hopper/cli/internal/gh"
)

// page is a page of the history of main: commits as "OID PARENT CHECK...", a check as NAME, or NAME:RESULT, or
// with a + before it, one among more than 100.
func page(next string, commits ...string) string {
	var nodes []string
	for _, commit := range commits {
		words := strings.Fields(commit)
		var checks []string
		more := "false"
		for _, word := range words[2:] {
			if strings.HasPrefix(word, "+") {
				more = "true"
				continue
			}
			name, result, _ := strings.Cut(word, ":")
			status := "COMPLETED"
			if result == "" {
				result = "SUCCESS"
			}
			if result == "RUNS" {
				status, result = "IN_PROGRESS", ""
			}
			checks = append(checks, fmt.Sprintf(`{"__typename": "CheckRun", "name": %q, "status": %q, "conclusion": %q,
				"checkSuite": {"app": {"slug": "github-actions"}, "workflowRun": {"databaseId": 1, "event": "push", "workflow": {"databaseId": 1}}}}`, name, status, result))
		}
		nodes = append(nodes, fmt.Sprintf(`{"oid": %q, "parents": {"nodes": [{"oid": %q}]}, "statusCheckRollup": {"contexts": {"totalCount": %d,
			"pageInfo": {"hasNextPage": %s, "endCursor": "c"}, "nodes": [%s]}}}`, words[0], words[1], len(checks), more, strings.Join(checks, ",")))
	}
	return fmt.Sprintf(`{"data": {"repository": {"defaultBranchRef": {"target": {"history": {"pageInfo": {"hasNextPage": %v, "endCursor": %q}, "nodes": [%s]}}}}}}`,
		next != "", next, strings.Join(nodes, ","))
}

func TestBranchChecks(t *testing.T) {
	b := newGate(t)
	const unseen = "CI: no run of lint was found on pushes to main, so a merge-only train would wait for nothing; run it on pushes to main, or correct ci.required"
	const unread = "hopper: couldn't read the checks on o/app's main, so not checked whether its required checks run there.\n"
	const note = "hopper: no run of lint was found on the latest pushes to o/app's main; a merge-only train waits for it there.\n"
	var optional []string
	says := func(name, history, want, stderr string) {
		t.Helper()
		b.write("history", history)
		e := b.env()
		if got := branchChecksProblem(t.Context(), e, gh.New(e), "o/app", "main", []string{"test", "lint"}, optional); got != want || b.stderr.String() != stderr {
			t.Errorf("%s: %q, %s, want %q, %s", name, got, &b.stderr, want, stderr)
		}
	}
	says("all seen", page("", "c2 c1 test", "c1 c0 lint"), "", "")
	says("whole history", page("", "c2 c1 test", "c1 c0 lint:SKIPPED"), unseen, "")
	optional = []string{"lint"}
	says("may be skipped", page("", "c2 c1 test", "c1 c0 lint:SKIPPED"), "", "")
	says("may be skipped, but isn't there", page("", "c2 c1 test"), unseen, "")
	optional = nil
	says("another one runs", page("", "c2 c1 test:RUNS"), "", "")
	says("few of its own", page("next", "c2 c0 test", "x c0 test"), "", note)
	says("five of its own", page("next", "c5 c4 test", "c4 c3", "c3 c2", "c2 c1", "c1 c0"), unseen, "")
	says("not read", "{}", "", unread)

	one := func(checks string) string {
		return `{"data": {"repository": {"object": {"oid": "c2", "statusCheckRollup": {"contexts": {"totalCount": 1, "pageInfo": {"hasNextPage": false}, "nodes": [` + checks + `]}}}}}}`
	}
	b.write("commit", one(`{"__typename": "StatusContext", "context": "lint", "state": "SUCCESS"}`))
	says("over 100 checks", page("", "c2 c1 test +", "c1 c0 test"), "", "") // lint is among the ones that the page left out
	b.write("commit.err", "no")
	says("over 100 that can't be read", page("", "c2 c1 test +"), "", unread)
}

func TestBranchRuns(t *testing.T) {
	var got []string
	for _, c := range branchRuns([]gh.CommitCheck{
		{Check: gh.Check{Name: "a", Result: "CANCELLED"}, Workflow: 1, Run: 1}, {Check: gh.Check{Name: "a", Result: "SUCCESS"}, Workflow: 1, Run: 2},
		{Check: gh.Check{Name: "a", Result: "FAILURE"}, Workflow: 2, Run: 1}, {Check: gh.Check{Name: "a", Result: "x"}, Event: "pull_request", Workflow: 1, Run: 9},
		{Check: gh.Check{Name: "b", Result: "PENDING"}},
	}) {
		got = append(got, c.Name+" "+c.Result)
	}
	if want := "a SUCCESS,a FAILURE,b PENDING"; strings.Join(got, ",") != want {
		t.Errorf("got %q, want %s", got, want)
	}
}

// A branch name goes into the address as text (#106).
func TestProtectionOfAnOddBranch(t *testing.T) {
	b := newGate(t)
	b.write("bin/gh", "#!/bin/sh\necho \"$*\" >>asked\nexit 1\n")
	e := b.env()
	if got := protectionWarnings(t.Context(), gh.New(e), "o/app", "release/1#x", []string{"test"}); len(got) != 1 || !strings.Contains(got[0], "for release/1#x,") {
		t.Errorf("got %q", got)
	}
	b.contains("asked", "repos/o/app/branches/release%2F1%23x", "repos/o/app/rules/branches/release%2F1%23x?per_page=100")
}
