package gh

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

// What each write sends, and that a failed one is an error that isn't tried again.
func TestWrites(t *testing.T) {
	tests := []struct {
		name string
		do   func(context.Context, *Client) error
		want []string
	}{
		{"option", func(ctx context.Context, c *Client) error { return c.SetOption(ctx, "P", "I", "F", "o") },
			[]string{"api", "graphql", "-f", "query=mutation HopperSetOption", "-f", "project=P", "-f", "item=I", "-f", "field=F", "-f", "option=o"}},
		{"number", func(ctx context.Context, c *Client) error { return c.SetNumber(ctx, "P", "I", "F", "3") },
			[]string{"api", "graphql", "-f", "query=mutation HopperSetNumber", "-f", "project=P", "-f", "item=I", "-f", "field=F", "-F", "number=3"}},
		{"clear", func(ctx context.Context, c *Client) error { return c.ClearField(ctx, "P", "I", "F") },
			[]string{"api", "graphql", "-f", "query=mutation HopperClear", "-f", "project=P", "-f", "item=I", "-f", "field=F"}},
		{"move", func(ctx context.Context, c *Client) error { return c.Move(ctx, "P", "I", "") },
			[]string{"api", "graphql", "-f", "query=mutation HopperMove", "-f", "project=P", "-f", "item=I"}},
		{"move after", func(ctx context.Context, c *Client) error { return c.Move(ctx, "P", "I", "J") },
			[]string{"api", "graphql", "-f", "query=mutation HopperMove", "-f", "project=P", "-f", "item=I", "-f", "after=J"}},
		{"block", func(ctx context.Context, c *Client) error { return c.Block(ctx, "A", "B") },
			[]string{"api", "graphql", "-f", "query=mutation HopperBlock", "-f", "issue=A", "-f", "blocker=B"}},
		{"unblock", func(ctx context.Context, c *Client) error { return c.Unblock(ctx, "A", "B") },
			[]string{"api", "graphql", "-f", "query=mutation HopperUnblock", "-f", "issue=A", "-f", "blocker=B"}},
		{"assign", func(ctx context.Context, c *Client) error { return c.AssignMe(ctx, "pr", "o/app", "1") },
			[]string{"pr", "edit", "1", "-R", "o/app", "--add-assignee", "@me"}},
		{"comment", func(ctx context.Context, c *Client) error { return c.Comment(ctx, "issue", "o/app", "1", "-x $(y)\nz") },
			[]string{"issue", "comment", "1", "-R", "o/app", "--body", "-x $(y)\nz"}},
		{"reopen", func(ctx context.Context, c *Client) error { return c.Reopen(ctx, "o/app", "1") },
			[]string{"issue", "reopen", "1", "-R", "o/app"}},
		{"close", func(ctx context.Context, c *Client) error { _, err := c.Close(ctx, "o/app", "1"); return err },
			[]string{"issue", "close", "1", "-R", "o/app", "--reason", "completed"}},
	}
	for _, tt := range tests {
		f := newFake(t, "echo '{}'")
		if err := tt.do(t.Context(), f.Client); err != nil {
			t.Errorf("%s: %v", tt.name, err)
		}
		f.want(tt.want)
		f = newFake(t, "echo 'HTTP 502' >&2; exit 1")
		if err := tt.do(t.Context(), f.Client); err == nil {
			t.Errorf("%s: a failure must be an error", tt.name)
		}
		f.want(tt.want)
		if said := f.stderr.String(); tt.name != "close" && said != "HTTP 502\n" {
			t.Errorf("%s: said %q", tt.name, said)
		}
		// After a signal, nothing more is sent.
		ctx, cancel := context.WithCancelCause(t.Context())
		stopped := errors.New("stopped")
		cancel(stopped)
		f = newFake(t, "")
		if err := tt.do(ctx, f.Client); !errors.Is(err, stopped) {
			t.Errorf("%s: after a signal: %v", tt.name, err)
		}
		if _, err := os.Stat(f.log); err == nil {
			t.Errorf("%s: sent after a signal", tt.name)
		}
	}
}

// A signal while a write is on its way lets it finish.
func TestASignalDoesntCutOffAWrite(t *testing.T) {
	started := filepath.Join(t.TempDir(), "started")
	f := newFake(t, ": >'"+started+"'; sleep 0.3; echo done >>'"+started+"'")
	ctx, cancel := context.WithCancel(t.Context())
	go func() {
		for {
			if _, err := os.Stat(started); err == nil {
				cancel()
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
	}()
	if err := f.SetOption(ctx, "P", "I", "F", "o"); err != nil {
		t.Errorf("the write failed: %v", err)
	}
	if text, _ := os.ReadFile(started); string(text) != "done\n" {
		t.Errorf("gh was cut off: %q", text)
	}
}

func TestWhatCloseSaid(t *testing.T) {
	said, err := newFake(t, "echo no; echo why >&2; exit 1").Close(t.Context(), "o/app", "1")
	if err == nil || said != "why\nno" {
		t.Errorf("got %q, %v", said, err)
	}
}

func TestContentIDAndAddItem(t *testing.T) {
	f := newFake(t, "echo 'PullRequest PR_1'")
	if id, err := f.ContentID(t.Context(), "o/app", "7"); err != nil || id != "PR_1" {
		t.Errorf("got %q, %v", id, err)
	}
	f.want([]string{"api", "graphql", "-f", "query=HopperItemId", "-f", "owner=o", "-f", "name=app", "-F", "number=7",
		"--jq", `.data.repository.issueOrPullRequest | select(. != null) | "\(.__typename) \(.id)"`})
	if _, err := newFake(t, "").ContentID(t.Context(), "o/app", "7"); !errors.Is(err, ErrMissing) {
		t.Errorf("no such issue: %v", err)
	}
	if _, err := newFake(t, "exit 1").ContentID(t.Context(), "o/app", "7"); err == nil {
		t.Error("a failure must be an error")
	}
	for answer, want := range map[string][2]string{"I1 In Progress": {"I1", "In Progress"}, "I1 ": {"I1", ""}} {
		item, status, err := newFake(t, "echo '"+answer+"'").AddItem(t.Context(), "P", "C")
		if err != nil || item != want[0] || status != want[1] {
			t.Errorf("%q: got %q, %q, %v", answer, item, status, err)
		}
	}
	for _, script := range []string{"", "exit 1"} {
		if _, _, err := newFake(t, script).AddItem(t.Context(), "P", "C"); err == nil {
			t.Errorf("%q must be an error", script)
		}
	}
}

func TestReadsForEdits(t *testing.T) {
	f := newFake(t, "echo 1; echo 2")
	issues, err := f.OpenIssues(t.Context(), "o/app")
	if err != nil || !slices.Equal(issues, []string{"1", "2"}) {
		t.Errorf("got %q, %v", issues, err)
	}
	if pulls, err := f.OpenDependabotPulls(t.Context(), "o/app"); err != nil || len(pulls) != 2 {
		t.Errorf("got %q, %v", pulls, err)
	}
	if state, err := f.IssueState(t.Context(), "o/app", "3"); err != nil || state != "1\n2" {
		t.Errorf("got %q, %v", state, err)
	}
	f.want(
		[]string{"api", "--paginate", "repos/o/app/issues?state=open&per_page=100", "--jq", `.[] | select(.pull_request == null) | .number`},
		[]string{"api", "--paginate", "repos/o/app/pulls?state=open&per_page=100", "--jq", `.[] | select(.user.login == "dependabot[bot]") | .number`},
		[]string{"issue", "view", "3", "-R", "o/app", "--json", "state", "-q", ".state"})
}

func TestComments(t *testing.T) {
	in := filepath.Join(t.TempDir(), "in")
	f := newFake(t, "cat >>'"+in+"'\n"+`[ "$N" != 1 ] || { echo 'HTTP 502' >&2; exit 1; }
echo '{"data":{"nodes":[null,{"id":"C0","comments":{"nodes":[null,{"body":"a"},{"body":"b"}]}},{"id":"C1"}]}}'`)
	var ids []string
	for i := range 101 {
		ids = append(ids, fmt.Sprintf("C%d", i))
	}
	got, err := f.Comments(t.Context(), ids)
	if want := map[string][]string{"C0": {"a", "b"}, "C1": {}}; err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("got %q, %v", got, err)
	}
	call := []string{"api", "graphql", "--input", "-"}
	f.want(call, call, call) // the first is tried again, with the same input
	text, _ := os.ReadFile(in)
	if n := strings.Count(string(text), `"C99"`); n != 2 || strings.Count(string(text), `"C100"`) != 1 {
		t.Errorf("sent %s", text)
	}
	for _, script := range []string{"exit 1", "echo x", "echo '{}'"} {
		if _, err := newFake(t, script).Comments(t.Context(), ids[:1]); err == nil {
			t.Errorf("%q must be an error", script)
		}
	}
	if got, err := newFake(t, "exit 1").Comments(t.Context(), nil); err != nil || len(got) != 0 {
		t.Errorf("nothing to ask: %q, %v", got, err)
	}
}
