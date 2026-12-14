package board

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/holtonma/hopper/cli/internal/config"
	"github.com/holtonma/hopper/cli/internal/gh"
	"github.com/holtonma/hopper/cli/internal/refs"
	"github.com/holtonma/hopper/cli/internal/run"
)

var project = config.Project{Owner: "o", Number: "1"}

// load loads a board whose pages are these answers of gh. It returns what went to stderr too.
func load(t *testing.T, pages ...string) (*Board, string, error) {
	t.Helper()
	dir := t.TempDir()
	for i, text := range pages {
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprint(i+1)), []byte(text), 0o666); err != nil {
			t.Fatal(err)
		}
	}
	program := filepath.Join(dir, "gh")
	script := "#!/bin/sh\ncd '" + dir + "'\necho x >>calls\ncat $(grep -c x calls)\n"
	if err := os.WriteFile(program, []byte(script), 0o777); err != nil {
		t.Fatal(err)
	}
	var stderr strings.Builder
	env := run.Env{Getenv: func(string) string { return program }, Stderr: &stderr}
	b, err := Load(t.Context(), env, gh.New(env), project)
	return b, stderr.String(), err
}

// answer is one page of the project, with these items and this pageInfo.
func answer(pageInfo, items string) string {
	return `{"data":{"repositoryOwner":{"projectV2":{"id":"PROJ","title":"Hopper","url":"https://x/1",
	"fields":{"nodes":[{"id":"F_ST","name":"Status","dataType":"SINGLE_SELECT","options":[
	{"id":"o_todo","name":"Todo","color":"GRAY","description":""},{"id":"o_prog","name":"In Progress","color":"RED","description":"d"}]},
	{"id":"F_Q","name":"Queue","dataType":"NUMBER"},{}]},
	"items":{"pageInfo":` + pageInfo + `,"nodes":` + items + `}}}}}`
}

const last = `{"hasNextPage":false,"endCursor":null}`

func item(number int, state, more string) string {
	return fmt.Sprintf(`{"id":"I%[1]d","isArchived":false,"content":{"__typename":"Issue","id":"C%[1]d","number":%[1]d,
	"title":"T \"%[1]d\" é","url":"u","state":%[2]q,"repository":{"nameWithOwner":"O/App"},
	"labels":{"totalCount":1,"nodes":[{"name":"bug"}]},"blockedBy":{"nodes":[]}},
	"priority":null,"status":null,"queue":null%[3]s}`, number, state, more)
}

func blocked(number int, status, blockers string) string {
	return strings.Replace(item(number, "OPEN", `,"status":`+status), `"blockedBy":{"nodes":[]}`, `"blockedBy":{"nodes":[`+blockers+`]}`, 1)
}

const (
	openBlocker   = `{"id":"B1","number":8,"state":"OPEN","repository":{"nameWithOwner":"o/lib"}}`
	closedBlocker = `{"id":"B2","number":9,"state":"CLOSED","repository":{"nameWithOwner":"o/app"}}`
)

// manyLabels are the labels of an item that has count of them, when names of them came. The first two
// are a and B, so that a change of case shows, whichever way it goes (#200).
func manyLabels(count, names int) string {
	var nodes []string
	for i := range names {
		name := fmt.Sprintf("L%d", i+1)
		if i < 2 {
			name = []string{"a", "B"}[i]
		}
		nodes = append(nodes, fmt.Sprintf(`{"name":%q}`, name))
	}
	return fmt.Sprintf(`{"totalCount":%d,"nodes":[%s]}`, count, strings.Join(nodes, ","))
}

// pages have everything that a board can have.
func pages() []string {
	pr := `{"id":"P5","isArchived":true,"content":{"__typename":"PullRequest","id":"CP","number":5,"title":"A PR","url":"u",
	"state":"MERGED","repository":{"nameWithOwner":"o/app"},"labels":` + manyLabels(101, 100) + `},
	"priority":{"name":"P1"},"status":{"name":"In review"},"queue":{"number":2.5}}`
	first := []string{
		item(1, "OPEN", `,"priority":{"name":"P2"},"queue":{"number":3}`),
		item(2, "CLOSED", `,"status":{"name":"Todo"}`),
		`{"id":"D","isArchived":false,"content":{"__typename":"DraftIssue"}}`, `{"id":"N","content":null}`,
		blocked(3, "null", openBlocker+","+closedBlocker+",null"), blocked(4, `{"name":"TODO"}`, openBlocker),
	}
	second := []string{
		pr, blocked(6, `{"name":"In progress"}`, openBlocker), blocked(7, "null", closedBlocker),
		item(8, "OPEN", `,"priority":{"name":"p0"},"queue":{"number":1}`),
	}
	return []string{
		answer(`{"hasNextPage":true,"endCursor":"c1"}`, "["+strings.Join(first, ",")+"]"),
		answer(last, "["+strings.Join(second, ",")+"]"),
	}
}

func text(s *string) string {
	if s == nil {
		return "-"
	}
	return *s
}

func refsOf(items []Item) (out []string) {
	for _, i := range items {
		out = append(out, i.Ref)
	}
	return out
}

func TestLoad(t *testing.T) {
	b, stderr, err := load(t, pages()...)
	if err != nil {
		t.Fatal(err)
	}
	if stderr != "hopper: o/app#5 has more than 100 labels; only the first 100 are used.\n" {
		t.Errorf("stderr was %q", stderr)
	}
	var got []string
	for _, i := range b.Items {
		got = append(got, fmt.Sprint(i.Position, " ", i.Ref, " ", text(i.Status), " ", text(i.BoardStatus), " ", i.Done(), " ", i.WaitingFor()))
	}
	want := []string{
		"0 O/App#1 - - false []", "1 O/App#2 Done Todo true []", "4 O/App#3 Waiting - false [o/lib#8]",
		"5 O/App#4 Waiting TODO false [o/lib#8]", "6 o/app#5 Done In review true []",
		"7 O/App#6 In progress In progress false []", "8 O/App#7 - - false []", "9 O/App#8 - - false []",
	}
	if !slices.Equal(got, want) {
		t.Errorf("items are\n%q, want\n%q", got, want)
	}
	if got := refsOf(ByPriority(b.Items)); !slices.Equal(got, []string{
		"O/App#8", "o/app#5", "O/App#1", "O/App#2", "O/App#3", "O/App#4", "O/App#6", "O/App#7",
	}) {
		t.Errorf("by priority: %q", got)
	}
	if got := refsOf(ByQueue(b.Items)); !slices.Equal(got, []string{"O/App#8", "o/app#5", "O/App#1"}) {
		t.Errorf("in the queue: %q", got)
	}
	if len(b.Items) != 8 || b.Items[0].Ref != "O/App#1" {
		t.Error("sorting must leave the board as it is")
	}
}

func TestLookups(t *testing.T) {
	b, _, err := load(t, pages()...)
	if err != nil {
		t.Fatal(err)
	}
	if i, ok := b.Find(refs.Ref{Repo: "O/APP", Number: 5}); !ok || i.ItemID != "P5" || !i.Archived || i.Kind != "pr" {
		t.Errorf("Find = %+v, %v", i, ok)
	}
	if _, ok := b.Find(refs.Ref{Repo: "o/app", Number: 50}); ok {
		t.Error("there is no o/app#50")
	}
	if id, err := b.FieldID("Queue"); err != nil || id != "F_Q" {
		t.Errorf("FieldID = %q, %v", id, err)
	}
	if _, err := b.FieldID("queue"); err == nil || err.Error() != "the project has no queue field. Run: hopper init" {
		t.Errorf("a field that isn't there: %v", err)
	}
	if id, err := b.OptionID("Status", "in progress"); err != nil || id != "o_prog" {
		t.Errorf("OptionID = %q, %v", id, err)
	}
	for _, field := range []string{"Status", "Nope"} {
		if _, err := b.OptionID(field, "Gone"); err == nil || err.Error() != "the "+field+` field has no option "Gone". Run: hopper init` {
			t.Errorf("an option that isn't there: %v", err)
		}
	}
}

func TestDoneByTheBoard(t *testing.T) {
	if !(Item{State: "OPEN", Status: new("DONE")}).Done() || (Item{State: "OPEN", Status: new("Todo")}).Done() {
		t.Error("an open item is done when the board says so")
	}
}

func TestGitHubCantBeReached(t *testing.T) {
	program := filepath.Join(t.TempDir(), "gh")
	if err := os.WriteFile(program, []byte("#!/bin/sh\necho 'gh: HTTP 502' >&2\nexit 1\n"), 0o777); err != nil {
		t.Fatal(err)
	}
	var stderr strings.Builder
	env := run.Env{
		Getenv: func(name string) string {
			return map[string]string{"HOPPER_GH": program, "HOPPER_RETRY_SECONDS": "0"}[name]
		},
		Stderr: &stderr,
	}
	const want = "can't reach GitHub to read project 1 of o; try again in a few minutes."
	if _, err := Load(t.Context(), env, gh.New(env), project); err == nil || err.Error() != want || stderr.String() != "gh: HTTP 502\n" {
		t.Errorf("got %v, %q", err, &stderr)
	}
}

// A board that wasn't read whole is an error, never an empty or a shorter one.
func TestAReadThatIsCutOff(t *testing.T) {
	const try = "Try again, or check: hopper doctor"
	more := answer(`{"hasNextPage":true,"endCursor":"c1"}`, "["+item(1, "OPEN", "")+"]")
	tests := []struct {
		name  string
		pages []string
		want  string
	}{
		{"gh fails", nil, "can't read project 1 of o. Check: hopper doctor"},
		{"the second page fails", []string{more}, "can't read project 1 of o. Check: hopper doctor"},
		{"the second page is empty", []string{more, ""}, try},
		{"cut in the middle", []string{more[:len(more)/2]}, try},
		{"errors beside the data", []string{`{"errors":[{"message":"timed out"}],` + strings.TrimPrefix(answer(last, "[]"), "{")}, "timed out"},
		{"no such project", []string{`{"data":{"repositoryOwner":{"projectV2":null}}}`}, "project 1 of o was not found. Check: hopper doctor"},
		{"no such owner", []string{`{"data":{"repositoryOwner":null}}`}, "was not found"},
		{"no data", []string{`{"data":{}}`}, "was not found"},
		{"no items", []string{answer(last, "null")}, try},
		{"no pageInfo", []string{answer("null", "[]")}, try},
		{"an empty pageInfo", []string{answer("{}", "[]")}, try},
		{"more, but no cursor", []string{answer(`{"hasNextPage":true,"endCursor":null}`, "[]")}, try},
		{"more, with the same cursor", []string{more, more}, try},
		{"more, with cursors in a circle", []string{more, strings.Replace(more, `"c1"`, `"c2"`, 1), more}, "not where"},
	}
	for _, tt := range tests {
		if b, _, err := load(t, tt.pages...); err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s: got %+v, %v", tt.name, b, err)
		}
	}
	whole := answer(last, "[]")
	start, end := strings.Index(whole, `"fields":`), strings.Index(whole, `"items":`)
	for fields, want := range map[string]string{
		``: "the project's fields are missing", `"fields":null,`: "the project's fields are missing",
		`"fields":{},`: "the project's fields are missing", `"fields":{"nodes":null},`: "the project's fields are missing",
		`"fields":{"nodes":[]},`: "",
	} {
		b, _, err := load(t, whole[:start]+fields+whole[end:])
		if want == "" && err != nil || want != "" && (err == nil || !strings.Contains(err.Error(), want)) {
			t.Errorf("with %q: %+v, %v", fields, b, err)
		}
	}
	if b, _, err := load(t, answer(last, "[]")); err != nil || len(b.Items) != 0 {
		t.Errorf("a board without items: %+v, %v", b, err)
	}
}

// Blockers that GitHub left out are an error: taken for none, a blocked issue would look ready (#190).
// The query doesn't ask for those of a pull request.
func TestBlockersThatAreMissing(t *testing.T) {
	const blockers = `,"blockedBy":{"nodes":[]}`
	const missing, stateless = "the blockers of O/App#1 are missing", "a blocker of O/App#1 has no state"
	issue := item(1, "OPEN", "")
	pr := strings.Replace(issue, `"Issue"`, `"PullRequest"`, 1)
	for _, tt := range []struct{ item, with, want, status string }{
		{issue, ``, missing, ""},
		{issue, `,"blockedBy":null`, missing, ""},
		{issue, `,"blockedBy":{}`, missing, ""},
		{issue, `,"blockedBy":{"nodes":null}`, missing, ""},
		{item(1, "CLOSED", ""), `,"blockedBy":null`, missing, ""},
		{issue, `,"blockedBy":{"nodes":[{"id":"B","number":8}]}`, stateless, ""},
		{issue, `,"blockedBy":{"nodes":[{"id":"B","number":8,"state":null}]}`, stateless, ""},
		{issue, `,"blockedBy":{"nodes":[` + closedBlocker + `,{"id":"B","number":8,"state":""}]}`, stateless, ""},
		{issue, blockers, "", "-"},
		{issue, `,"blockedBy":{"nodes":[null]}`, "", "-"},
		{issue, `,"blockedBy":{"nodes":[` + openBlocker + `]}`, "", "Waiting"},
		{issue, `,"blockedBy":{"nodes":[` + closedBlocker + `]}`, "", "-"},
		{pr, ``, "", "-"},
		{pr, `,"blockedBy":null`, "", "-"},
		{pr, `,"blockedBy":{}`, "", "-"},
		{pr, `,"blockedBy":{"nodes":null}`, "", "-"},
	} {
		whole := strings.Replace(tt.item, blockers, tt.with, 1)
		b, _, err := load(t, answer(last, "["+whole+"]"))
		if tt.want != "" {
			if err == nil || !strings.Contains(err.Error(), "can't read all of project 1 of o: "+tt.want+". Try again") {
				t.Errorf("%s: %+v, %v", whole, b, err)
			}
			continue
		}
		if err != nil || len(b.Items) != 1 || text(b.Items[0].Status) != tt.status {
			t.Errorf("%s: %+v, %v", whole, b, err)
		}
	}
}

// Labels that GitHub left out are an error: taken for none, --label would pass the item over.
func TestLabelsThatAreMissing(t *testing.T) {
	const labels = `"labels":{"totalCount":1,"nodes":[{"name":"bug"}]},`
	issue := item(1, "OPEN", "")
	for _, kind := range []string{"Issue", "PullRequest"} {
		whole := strings.Replace(issue, `"Issue"`, `"`+kind+`"`, 1)
		for with, want := range map[string]string{
			``: "the labels of O/App#1 are missing", `"labels":null,`: "the labels of O/App#1 are missing",
			`"labels":{"totalCount":0},`:                           "the labels of O/App#1 are missing",
			`"labels":{"totalCount":1,"nodes":null},`:              "the labels of O/App#1 are missing",
			`"labels":{"totalCount":1,"nodes":[null]},`:            "a label of O/App#1 has no name",
			`"labels":{"nodes":[]},`:                               "the labels of O/App#1 are missing",
			`"labels":{"totalCount":null,"nodes":[]},`:             "the labels of O/App#1 are missing",
			`"labels":{"totalCount":-1,"nodes":[]},`:               "the labels of O/App#1 are missing",
			`"labels":{"totalCount":1,"nodes":[]},`:                "only 0 of the 1 labels of O/App#1 came",
			`"labels":{"totalCount":2,"nodes":[{"name":"a"}]},`:    "only 1 of the 2 labels of O/App#1 came",
			`"labels":{"totalCount":2,"nodes":[{"name":"a"},{}]},`: "a label of O/App#1 has no name",
			`"labels":{"totalCount":0,"nodes":[]},`:                "",
			`"labels":{"totalCount":1,"nodes":[{"name":""}]},`:     "",
		} {
			b, _, err := load(t, answer(last, "["+strings.Replace(whole, labels, with, 1)+"]"))
			if want == "" {
				if err != nil || len(b.Items) != 1 {
					t.Errorf("%s with %s: %+v, %v", kind, with, b, err)
				}
			} else if err == nil || !strings.Contains(err.Error(), "can't read all of project 1 of o: "+want+". Try again") {
				t.Errorf("%s with %q: %+v, %v", kind, with, b, err)
			}
		}
	}
	none := `[{"id":"D","content":{"__typename":"DraftIssue","labels":null}},{"id":"N","content":null}]`
	if b, _, err := load(t, answer(last, none)); err != nil || len(b.Items) != 0 {
		t.Errorf("a draft and a hidden item have no labels to miss: %+v, %v", b, err)
	}
}

// A page has at most 100 labels of an item. Fewer than that, and fewer than it has, is an answer cut
// short (#189); 100 of more is only worth a warning.
func TestLabelsUpToTheLimit(t *testing.T) {
	const one = `{"totalCount":1,"nodes":[{"name":"bug"}]}`
	for _, tt := range []struct {
		count, names int
		whole, cut   bool
	}{{100, 99, false, false}, {101, 99, false, false}, {100, 100, true, false}, {101, 100, true, true}} {
		b, stderr, err := load(t, answer(last, "["+strings.Replace(item(1, "OPEN", ""), one, manyLabels(tt.count, tt.names), 1)+"]"))
		if !tt.whole {
			want := fmt.Sprintf("only %d of the %d labels of O/App#1 came", tt.names, tt.count)
			if err == nil || !strings.Contains(err.Error(), want) || stderr != "" {
				t.Errorf("%d of %d labels: %+v, %v, stderr %q", tt.names, tt.count, b, err, stderr)
			}
			continue
		}
		if err != nil {
			t.Errorf("%d of %d labels: %v", tt.names, tt.count, err)
			continue
		}
		if got := b.Items[0]; len(got.Labels) != tt.names || got.LabelsCut != tt.cut || (stderr != "") != tt.cut {
			t.Errorf("%d of %d labels: %d read, cut %v, stderr %q", tt.names, tt.count, len(got.Labels), got.LabelsCut, stderr)
		}
	}
}

// The shell commands that haven't moved read the board with normalize_project. Both must see the
// same one, until #95 deletes the shell version and this test.
func TestTheShellSeesTheSame(t *testing.T) {
	if _, err := exec.LookPath("jq"); err != nil && os.Getenv("CI") == "" {
		t.Skip("jq isn't installed; CI runs this")
	}
	b, _, err := load(t, pages()...)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("/bin/bash", "-c", ". ../../../lib/hopper/items.sh; normalize_project")
	cmd.Stdin = strings.NewReader("[" + strings.Join(pages(), ",") + "]")
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	ours, err := json.Marshal(b)
	if err != nil {
		t.Fatal(err)
	}
	var shell, program any
	for text, into := range map[string]*any{string(out): &shell, string(ours): &program} {
		if err := json.Unmarshal([]byte(text), into); err != nil {
			t.Fatal(err)
		}
	}
	if !reflect.DeepEqual(shell, program) {
		t.Errorf("shell:\n%s\ngo:\n%s", out, ours)
	}
}
