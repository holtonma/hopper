package gh

import (
	"slices"
	"strings"
	"testing"
)

func TestReportIssues(t *testing.T) {
	f := newFake(t, `cat <<'END'
{"data":{"search":{"nodes":[{"number":7,"url":"u","body":"a\r\nb","authorAssociation":"OWNER","repository":{"nameWithOwner":"O/App"}}]}}}
END`)
	found, err := f.ReportIssues(t.Context(), "o/app")
	want := []ReportIssue{{Number: 7, URL: "u", Body: "a\r\nb", Author: "OWNER", Repo: "O/App"}}
	if err != nil || !slices.Equal(found, want) {
		t.Errorf("found %+v, %v", found, err)
	}
	f.want([]string{"api", "graphql", "-f", "query=HopperReportIssues", "-f",
		`search=repo:o/app is:issue is:open in:body sort:created-desc "Made from hopper report slow"`})
}

func TestReportIssuesFailures(t *testing.T) {
	for script, want := range map[string]string{
		`echo 'gh: Bad credentials (HTTP 401)' >&2; exit 1`: "gh: Bad credentials (HTTP 401)",
		`exit 1`:     "gh couldn't search o/app",
		`echo hello`: "can't be read",
	} {
		f := newFake(t, script)
		if _, err := f.ReportIssues(t.Context(), "o/app"); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", script, err, want)
		}
		if f.stderr.Len() > 0 {
			t.Errorf("%s: the user saw %q", script, &f.stderr)
		}
	}
}
