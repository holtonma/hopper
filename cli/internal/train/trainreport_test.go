package train

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/holtonma/hopper/cli/internal/jsontext"
)

// Each state in testdata/report has, beside it, the head that report_head (the jq of lib/hopper/cmd_depart.sh before
// #344) wrote for it: every section, the merge-only and revert-failed texts, each kind of car reverted by hand, the
// CI re-runs and deploy retries of every outcome, and a stop whose time isn't one, where jq stopped.
func TestReportHeadIsJQs(t *testing.T) {
	states, err := filepath.Glob("testdata/report/*.json")
	if err != nil || len(states) < 10 {
		t.Fatalf("the states: %v, %v", states, err)
	}
	for _, file := range states {
		t.Run(filepath.Base(file), func(t *testing.T) {
			state, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			want, err := os.ReadFile(strings.TrimSuffix(file, ".json") + ".txt")
			if err != nil {
				t.Fatal(err)
			}
			var got strings.Builder
			for _, line := range reportHead(jsontext.ParseObject(state)) {
				got.WriteString(line + "\n")
			}
			if got.String() != string(want) {
				t.Errorf("Go:\n%s\njq:\n%s", got.String(), want)
			}
		})
	}
}
