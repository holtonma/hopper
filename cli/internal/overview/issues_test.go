package overview

import (
	"strings"
	"testing"

	"github.com/holtonma/hopper/cli/internal/run"
	"github.com/holtonma/hopper/cli/internal/screens"
)

func TestRunIssues(t *testing.T) {
	fakeGH(t, `case "$*" in *HopperBoardIssues*'owner=o '*'name=app'*'after=Y3Vy') ;; *) exit 9 ;; esac
echo '{"data":{"repository":{"issues":{"totalCount":101,"pageInfo":{"hasNextPage":true,"endCursor":"Y3Vy+Mg=="},"nodes":[
  {"number":7,"title":"Fix <b>","labels":{"totalCount":1,"nodes":[{"name":"bug"}]}}]}}}}'`)
	env, stdout, stderr := pullsEnv()
	if code := RunIssues(t.Context(), []string{"o/app", "Y3Vy"}, env); code != run.OK || stderr.Len() > 0 {
		t.Fatalf("got %d, %q", code, stderr)
	}
	page, err := screens.ParseIssues(stdout.Bytes())
	if err != nil || page.Total != 101 || page.Next != "Y3Vy+Mg==" || len(page.Issues) != 1 || page.Issues[0].Title != "Fix <b>" || page.Issues[0].Labels[0] != "bug" {
		t.Errorf("printed %s: %+v, %v", stdout, page, err)
	}
}

func TestRunIssuesFails(t *testing.T) {
	fakeGH(t, "echo '{}'")
	for _, args := range [][]string{nil, {"a", "b", "c"}, {"-o/x"}, {"nope"}, {"o/app", "-x"}, {"o/app", "a b"}, {"o/app", ""}} {
		env, _, stderr := pullsEnv()
		if code := RunIssues(t.Context(), args, env); code != run.Usage || !strings.Contains(stderr.String(), "takes one owner/repo") {
			t.Errorf("%q: %d, %q", args, code, stderr)
		}
	}
	env, stdout, stderr := pullsEnv()
	if code := RunIssues(t.Context(), []string{"o/app"}, env); code != run.Error || stdout.Len() > 0 ||
		!strings.Contains(stderr.String(), "couldn't read the open issues of o/app") {
		t.Errorf("an answer without its parts: %d, %q", code, stderr)
	}
	t.Setenv("PATH", t.TempDir())
	env, _, stderr = pullsEnv()
	if code := RunIssues(t.Context(), []string{"o/app"}, env); code != run.Error || !strings.Contains(stderr.String(), "gh is needed") {
		t.Errorf("without gh: %d, %q", code, stderr)
	}
}
