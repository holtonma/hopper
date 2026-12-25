package gh

import (
	"reflect"
	"slices"
	"strings"
	"testing"
)

const onePull = `{"number": 7, "title": "T", "url": "U", "isDraft": false, "mergeable": "MERGEABLE", "headRefOid": "abc", "headRefName": "fix",
  "baseRefName": "main", "isCrossRepository": true, "body": null, "author": null, "labels": {"nodes": [{"name": "l"}]},
  "closingIssuesReferences": {"nodes": [{"number": 3, "body": "B", "repository": {"nameWithOwner": "O/app"}}]},
  "files": {"totalCount": 2, "nodes": [{"path": "a", "changeType": "ADDED"}, {"path": "b", "changeType": "RENAMED"}]},
  "commits": {"nodes": [{"commit": {"oid": "abc", "statusCheckRollup": {"contexts": {"pageInfo": {"hasNextPage": false}, "nodes": [
    {"__typename": "CheckRun", "name": "test", "status": "COMPLETED", "conclusion": "SUCCESS"},
    {"__typename": "CheckRun", "name": "lint", "status": "IN_PROGRESS", "conclusion": null},
    {"__typename": "CheckRun", "name": "odd", "conclusion": null},
    {"__typename": "StatusContext", "context": "old", "state": "ERROR"},
    {"__typename": "StatusContext", "context": "new"}]}}}}]}}`

func trainPullsAnswer(pulls string) string {
	return `{"data": {"repository": {"defaultBranchRef": {"name": "main"}, "pullRequests": {"nodes": ` + pulls + `}}}}`
}

// says is a fake gh that prints a text.
func says(t *testing.T, text string) *fake {
	return newFake(t, "cat <<'TEXT'\n"+text+"\nTEXT")
}

func TestTrainPulls(t *testing.T) {
	f := says(t, trainPullsAnswer("["+onePull+"]"))
	branch, pulls, err := f.TrainPulls(t.Context(), "o/app")
	want := TrainPull{
		Number: 7, Title: "T", URL: "U", Fork: true, Mergeable: "MERGEABLE", Head: "abc", Branch: "fix", Base: "main",
		Labels: []string{"l"}, Closes: []ClosedIssue{{"O/app#3", "B"}}, FileCount: 2,
		Files: []PullFile{{"a", "ADDED"}, {"b", "RENAMED"}}, FilesRead: true, Checked: "abc",
		Checks:    []Check{{"test", "SUCCESS"}, {"lint", "PENDING"}, {"odd", "PENDING"}, {"old", "ERROR"}, {"new", "PENDING"}},
		AllChecks: true,
	}
	if err != nil || branch != "main" || len(pulls) != 1 || !reflect.DeepEqual(pulls[0], want) {
		t.Errorf("got %q, %+v, %v", branch, pulls, err)
	}
	for _, cut := range []string{`{"hasNextPage": true}`, "{}", "null"} { // more checks, or it doesn't say
		_, pulls, err := says(t, trainPullsAnswer("["+strings.Replace(onePull, `{"hasNextPage": false}`, cut, 1)+"]")).TrainPulls(t.Context(), "o/app")
		if err != nil || len(pulls) != 1 || pulls[0].AllChecks {
			t.Errorf("%s: %+v, %v", cut, pulls, err)
		}
	}
	f.want([]string{"api", "graphql", "-f", "query=HopperCars", "-f", "owner=o", "-f", "name=app"})

	if branch, _, err := says(t, `{"data": {"repository": null}}`).TrainPulls(t.Context(), "o/app"); branch != "" || err != nil {
		t.Errorf("no repo: %q, %v", branch, err)
	}
	for _, bad := range []string{"null", "[null]", "[{}]", `[{"number": 1}]`,
		"[" + strings.Replace(onePull, `"isDraft": false`, `"isDraft": null`, 1) + "]",
		"[" + strings.Replace(onePull, `"labels": {"nodes": [{"name": "l"}]}`, `"labels": null`, 1) + "]",
		"[" + strings.Replace(onePull, `"closingIssuesReferences"`, `"other"`, 1) + "]", "x"} {
		if _, _, err := says(t, trainPullsAnswer(bad)).TrainPulls(t.Context(), "o/app"); err == nil {
			t.Errorf("%s isn't an error", bad)
		}
	}
	f = newFake(t, "echo why >&2; exit 1")
	if _, _, err := f.TrainPulls(t.Context(), "o/app"); err == nil || f.stderr.String() != "why\n" {
		t.Errorf("a failure: %v, %q", err, &f.stderr)
	}
}

func TestFilesThatDidntCome(t *testing.T) {
	for _, tt := range []struct {
		files string
		read  bool
	}{
		{`{"totalCount": 1, "nodes": [{"path": "a", "changeType": "ADDED"}]}`, true},
		{`{"totalCount": 0, "nodes": []}`, true},
		{`{"totalCount": 2, "nodes": [{"path": "a", "changeType": "ADDED"}]}`, false},
		{`{"totalCount": 1, "nodes": [{"path": "a"}]}`, false},
		{`{"totalCount": 1, "nodes": null}`, false},
		{`null`, false},
	} {
		at := strings.Index(onePull, `"files": `)
		end := strings.Index(onePull, `"commits"`)
		text := onePull[:at] + `"files": ` + tt.files + ", " + onePull[end:]
		_, pulls, err := says(t, trainPullsAnswer("["+text+"]")).TrainPulls(t.Context(), "o/app")
		if err != nil || pulls[0].FilesRead != tt.read {
			t.Errorf("%s: %+v, %v", tt.files, pulls, err)
		}
	}
}

func TestRenames(t *testing.T) {
	f := says(t, `{"path": "new", "previous": "old"}`+"\n"+`{"path": "b", "previous": "a"}`)
	if got, err := f.Renames(t.Context(), "o/app", 7); err != nil || !slices.Equal(got, []Rename{{"new", "old"}, {"b", "a"}}) {
		t.Errorf("got %v, %v", got, err)
	}
	f.want([]string{"api", "--paginate", "repos/o/app/pulls/7/files?per_page=100", "--jq", renamesFilter})
	for _, script := range []string{"exit 1", "echo '{'"} {
		if _, err := newFake(t, script).Renames(t.Context(), "o/app", 7); err == nil {
			t.Errorf("%s isn't an error", script)
		}
	}
}

func TestPullDiff(t *testing.T) {
	f := newFake(t, "echo '+x'; echo noise >&2")
	if got, err := f.PullDiff(t.Context(), "o/app", 7); err != nil || got != "+x" || f.stderr.String() != "noise\n" {
		t.Errorf("got %q, %v, %q", got, err, &f.stderr)
	}
	f.want([]string{"pr", "diff", "7", "-R", "o/app"})
}

func TestRequiredByRules(t *testing.T) {
	checks := func(list string) string {
		return `{"type": "required_status_checks", "parameters": {"required_status_checks": ` + list + `}}`
	}
	f := says(t, `[{"type": "deletion"}, `+checks(`[{"context": "a"}]`)+"]["+checks(`[{"context": "b"}]`)+"]")
	if got, err := f.RequiredByRules(t.Context(), "o/app", "release/1#x"); err != nil || !slices.Equal(got, []string{"a", "b"}) {
		t.Errorf("got %v, %v", got, err)
	}
	f.want([]string{"api", "--paginate", "repos/o/app/rules/branches/release%2F1%23x?per_page=100"})
	for _, bad := range []string{"", "{}", "null", "[{}]", "[null]", `["x"]`, `[{"type": 1}]`, `[{"type": "required_status_checks"}]`,
		"[" + checks(`"lint"`) + "]", "[" + checks(`[{"context": 1}]`) + "]", "[" + checks(`[{}]`) + "]", "[" + checks(`[null]`) + "]",
		"[" + checks(`[{"context": "a"}]`) + ", {}]"} {
		if got, err := says(t, bad).RequiredByRules(t.Context(), "o/app", "main"); err == nil {
			t.Errorf("%s: %v", bad, got)
		}
	}
	f = newFake(t, "echo 'HTTP 403' >&2; exit 1")
	if _, err := f.RequiredByRules(t.Context(), "o/app", "main"); err == nil || f.stderr.Len() > 0 {
		t.Errorf("a failure: %v, %q", err, &f.stderr)
	}
}

func TestRequiredByProtection(t *testing.T) {
	classic := func(checks string) string {
		return `{"protection": {"enabled": true, "required_status_checks": ` + checks + `}}`
	}
	f := says(t, classic(`{"enforcement_level": "everyone", "contexts": ["a"], "checks": [{"context": "b"}]}`))
	if got, err := f.RequiredByProtection(t.Context(), "o/app", "a b/c"); err != nil || !slices.Equal(got, []string{"b", "a"}) {
		t.Errorf("got %v, %v", got, err)
	}
	f.want([]string{"api", "repos/o/app/branches/a+b%2Fc"})
	for text, want := range map[string][]string{
		classic(`{"contexts": ["a"]}`):                             {"a"},
		classic(`{"checks": [{"context": "b"}]}`):                  {"b"},
		classic("null"):                                            nil,
		`{"protection": {"enabled": true}}`:                        nil,
		classic(`{"enforcement_level": "off", "contexts": ["a"]}`): nil,
		`{"protection": {"enabled": false, "required_status_checks": {"contexts": ["a"]}}}`: nil,
	} {
		if got, err := says(t, text).RequiredByProtection(t.Context(), "o/app", "main"); err != nil || !slices.Equal(got, want) {
			t.Errorf("%s: %v, %v", text, got, err)
		}
	}
	for _, bad := range []string{"", "x", "{}", `{"protection": {}}`, `{"protection": {"enabled": 1}}`, classic("{}"), classic("[]"),
		classic(`{"contexts": "lint"}`), classic(`{"contexts": [null]}`), classic(`{"checks": [{}]}`), classic(`{"contexts": false}`),
		classic(`{"contexts": ["a"], "enforcement_level": true}`)} {
		if got, err := says(t, bad).RequiredByProtection(t.Context(), "o/app", "main"); err == nil {
			t.Errorf("%s: %v", bad, got)
		}
	}
	if _, err := newFake(t, "exit 1").RequiredByProtection(t.Context(), "o/app", "main"); err == nil {
		t.Error("a failure must be an error")
	}
}

func TestBranchHead(t *testing.T) {
	f := newFake(t, "echo abc")
	if got, err := f.BranchHead(t.Context(), "o/app", "main"); err != nil || got != "abc" {
		t.Errorf("got %q, %v", got, err)
	}
	f.want([]string{"api", "graphql", "-f", "query=HopperBranchHead", "-f", "owner=o", "-f", "name=app", "-f", "ref=refs/heads/main",
		"--jq", ".data.repository.ref.target.oid // empty"})
	if _, err := newFake(t, "").BranchHead(t.Context(), "o/app", "main"); err == nil {
		t.Error("no such branch must be an error")
	}
}

func history(page, nodes string) string {
	return `{"data": {"repository": {"defaultBranchRef": {"target": {"history": {"pageInfo": ` + page + `, "nodes": ` + nodes + `}}}}}}`
}

const actionsRun = `{"__typename": "CheckRun", "name": "test", "status": "COMPLETED", "conclusion": "SUCCESS",
  "checkSuite": {"workflowRun": {"databaseId": 5, "event": "push", "workflow": {"databaseId": 9}}}}`

func TestBranchHistory(t *testing.T) {
	f := says(t, history(`{"hasNextPage": true, "endCursor": "c"}`, `[{"oid": "a", "parents": {"nodes": [{"oid": "b"}]},
      "statusCheckRollup": {"contexts": {"pageInfo": {"hasNextPage": false}, "nodes": [`+actionsRun+`,
        {"__typename": "CheckRun", "name": "busy", "status": "QUEUED"}, {"__typename": "StatusContext", "context": "s", "state": "EXPECTED"}]}}},
      {"oid": "b", "parents": {"nodes": []}, "statusCheckRollup": null},
      {"oid": "c", "statusCheckRollup": {"contexts": {"nodes": []}}}]`))
	got, next, err := f.BranchHistory(t.Context(), "o/app", "from")
	want := []BranchCommit{
		{Oid: "a", Parent: "b", Checks: []CommitCheck{
			{Check: Check{"test", "SUCCESS"}, Done: true, Event: "push", Workflow: 9, Run: 5},
			{Check: Check{"busy", "PENDING"}},
			{Check: Check{"s", "EXPECTED"}, Workflow: -1},
		}},
		{Oid: "b"},
		{Oid: "c", More: true},
	}
	if err != nil || next != "c" || !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, %q, %v", got, next, err)
	}
	f.want([]string{"api", "graphql", "-f", "query=HopperBranchChecks", "-f", "owner=o", "-f", "name=app", "-f", "after=from"})
	if _, next, err := says(t, history(`{"hasNextPage": false, "endCursor": "c"}`, "[]")).BranchHistory(t.Context(), "o/app", ""); err != nil || next != "" {
		t.Errorf("the last page: %q, %v", next, err)
	}
	for _, bad := range []string{"", "{}", history("{}", "[]"), history(`{"hasNextPage": false}`, "null"),
		history(`{"hasNextPage": true}`, "[]"), history(`{"hasNextPage": false}`, "[{}]")} {
		if _, _, err := says(t, bad).BranchHistory(t.Context(), "o/app", ""); err == nil {
			t.Errorf("%s isn't an error", bad)
		}
	}
	if _, _, err := newFake(t, "exit 1").BranchHistory(t.Context(), "o/app", ""); err == nil {
		t.Error("a failure must be an error")
	}
}

func TestCommitChecks(t *testing.T) {
	page := func(total, info, nodes string) string {
		return `{"data": {"repository": {"object": {"oid": "a", "statusCheckRollup": {"contexts": {"totalCount": ` + total +
			`, "pageInfo": ` + info + `, "nodes": ` + nodes + `}}}}}}`
	}
	f := newFake(t, `if [ "$N" = 1 ]; then echo '`+page("2", `{"hasNextPage": true, "endCursor": "p"}`, "["+actionsRun+"]")+
		`'; else echo '`+page("2", `{"hasNextPage": false}`, `[{"__typename": "StatusContext", "context": "s", "state": "SUCCESS"}]`)+`'; fi`)
	got, err := f.CommitChecks(t.Context(), "o/app", "a")
	if err != nil || len(got) != 2 || got[0].Name != "test" || got[1].Name != "s" || !got[1].Done {
		t.Errorf("got %+v, %v", got, err)
	}
	first := []string{"api", "graphql", "-f", "query=HopperCommitChecks", "-f", "owner=o", "-f", "name=app", "-f", "oid=a"}
	f.want(first, append(slices.Clone(first), "-f", "after=p"))

	none := `{"data": {"repository": {"object": {"oid": "a", "statusCheckRollup": null}}}}`
	if got, err := says(t, none).CommitChecks(t.Context(), "o/app", "a"); err != nil || len(got) > 0 {
		t.Errorf("a commit without checks: %v, %v", got, err)
	}
	for _, bad := range []string{"", "{}", page("null", `{"hasNextPage": false}`, "[]"), page("1", "{}", "[]"),
		page("1", `{"hasNextPage": false}`, "[]"), page("1", `{"hasNextPage": true}`, "[]"),
		page("9", `{"hasNextPage": true, "endCursor": "same"}`, "[]")} {
		if got, err := says(t, bad).CommitChecks(t.Context(), "o/app", "a"); err == nil {
			t.Errorf("%s: %v", bad, got)
		}
	}
}

func TestOwnIssues(t *testing.T) {
	f := says(t, `{"ref":"o/app#1"}`)
	if got, err := f.OwnIssues(t.Context(), "o/app", "me", "2027-01-06T09:00:00Z"); err != nil || got != `{"ref":"o/app#1"}` {
		t.Errorf("got %q, %v", got, err)
	}
	f.want([]string{"api", "--paginate", "-X", "GET", "repos/o/app/issues", "-f", "state=all", "-f", "creator=me",
		"-f", "since=2027-01-06T09:00:00Z", "-f", "per_page=100", "--jq", `.[] | select(.pull_request == null)
      | {ref: "\(.html_url | split("/") | .[-4:-2] | join("/"))#\(.number)", author: .user.login, body} | tojson`})
}

func TestCreateIssue(t *testing.T) {
	f := says(t, "https://github.com/o/app/issues/5")
	if got, err := f.CreateIssue(t.Context(), "o/app", "T", "B\nC"); err != nil || got != "https://github.com/o/app/issues/5" {
		t.Errorf("got %q, %v", got, err)
	}
	f.want([]string{"issue", "create", "-R", "o/app", "--title", "T", "--body", "B\nC"})
	f = newFake(t, "echo why >&2; exit 1")
	if _, err := f.CreateIssue(t.Context(), "o/app", "T", "B"); err == nil || f.stderr.String() != "why\n" || len(f.calls()) != 1 {
		t.Errorf("a failure is sent once and said: %v, %q", err, &f.stderr)
	}
}

// gh never gets the HOPPER_HOME that hopper gives its own program alone: shell never exported it (#355).
func TestGHGetsNoHopperHome(t *testing.T) {
	t.Setenv("HOPPER_HOME", "/somewhere")
	t.Setenv("KEPT", "yes")
	f := newFake(t, `env | grep -E '^(HOPPER_HOME|KEPT)=' | sort | tr '\n' ' '`)
	answers := map[string]func() (string, error){
		"read":  func() (string, error) { return f.CurrentRepo(t.Context()) },
		"write": func() (string, error) { return f.CreateIssue(t.Context(), "o/app", "T", "B") },
		"pull": func() (string, error) {
			return f.CreatePull(t.Context(), "o/app", "main", "x", "T", "B")
		},
	}
	for name, answer := range answers {
		if got, err := answer(); err != nil || got != "KEPT=yes " {
			t.Errorf("%s: gh's environment is %q, %v", name, got, err)
		}
	}
}
