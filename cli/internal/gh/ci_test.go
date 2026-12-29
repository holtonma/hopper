package gh

import (
	"context"
	"slices"
	"strings"
	"testing"
)

func TestPull(t *testing.T) {
	f := newFake(t, `echo '{"title": "Train 20261225-1", "head_ref": "release/x", "head_repo": "o/app", "labels": ["full-mac-tests"]}'`)
	got, err := f.Pull(context.Background(), "o/app", 7)
	if err != nil || got.Title != "Train 20261225-1" || got.HeadRef != "release/x" || got.HeadRepo != "o/app" ||
		!slices.Equal(got.Labels, []string{"full-mac-tests"}) {
		t.Errorf("got %+v, %v", got, err)
	}
	f.want([]string{"api", "repos/o/app/pulls/7", "--jq",
		`{title, head_ref: .head.ref, head_repo: (.head.repo.full_name // ""), labels: [.labels[].name]}`})
	for _, answer := range []string{`echo '{"title": "t"}'`, `echo nope`, `echo down >&2; exit 1`} {
		if _, err := newFake(t, answer).Pull(context.Background(), "o/app", 7); err == nil {
			t.Errorf("%s: no error", answer)
		}
	}
}

func TestCIRunsAndJobs(t *testing.T) {
	f := newFake(t, `echo '{"total": 2, "items": [{"id": 1, "head_sha": "abc", "event": "pull_request", "conclusion": "success", "head_repo": "o/app"}]}'
echo '{"total": 2, "items": [{"id": 2}]}'`)
	runs, err := f.CIRuns(context.Background(), "o/app", "abc")
	if err != nil || len(runs) != 2 || runs[0] != (CIRun{1, "abc", "pull_request", "success", "o/app"}) || runs[1].ID != 2 {
		t.Errorf("got %+v, %v", runs, err)
	}
	f.want([]string{"api", "--paginate", "-X", "GET", "repos/o/app/actions/workflows/ci.yml/runs", "-f", "head_sha=abc",
		"-f", "event=pull_request", "-f", "status=success", "-f", "per_page=100", "--jq",
		`{total: .total_count, items: [.workflow_runs[] | {id, head_sha, event, conclusion, head_repo: (.head_repository.full_name // "")}]}`})

	f = newFake(t, `echo '{"total": 1, "items": [{"name": "test (macos-latest)", "conclusion": "success"}]}'`)
	jobs, err := f.RunJobs(context.Background(), "o/app", 42)
	if err != nil || len(jobs) != 1 || jobs[0] != (Job{"test (macos-latest)", "success"}) {
		t.Errorf("got %+v, %v", jobs, err)
	}
	f.want([]string{"api", "--paginate", "-X", "GET", "repos/o/app/actions/runs/42/jobs", "-f", "filter=latest",
		"-f", "per_page=100", "--jq", `{total: .total_count, items: [.jobs[] | {name, conclusion: (.conclusion // "")}]}`})

	for answer, want := range map[string]string{
		`echo '{"total": 3, "items": [{"name": "a"}]}'`: "only 1 of the 3",
		`echo '{"items": []}'`:                          "incomplete",
		`echo '{"total": 1, "items"'`:                   "can't read",
		`true`:                                          "gave no list",
		`echo down >&2; exit 1`:                         "",
	} {
		_, err := newFake(t, answer).RunJobs(context.Background(), "o/app", 1)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got %v, want %q", answer, err, want)
		}
	}
	if _, err := newFake(t, `echo down >&2; exit 1`).CIRuns(context.Background(), "o/app", "abc"); err == nil {
		t.Error("CIRuns: no error")
	}
}

func TestHeadPulls(t *testing.T) {
	f := newFake(t, `echo '[{"base": "main", "head_repo": "o/app", "head_sha": "abc"}]'
echo '[{"base": "dev", "head_repo": "", "head_sha": "abc"}]'`)
	pulls, err := f.HeadPulls(context.Background(), "o/app", "abc")
	if err != nil || !slices.Equal(pulls, []HeadPull{{"main", "o/app", "abc"}, {"dev", "", "abc"}}) {
		t.Errorf("got %+v, %v", pulls, err)
	}
	f.want([]string{"api", "--paginate", "-X", "GET", "repos/o/app/commits/abc/pulls", "-f", "per_page=100", "--jq",
		`[.[] | {base: .base.ref, head_repo: (.head.repo.full_name // ""), head_sha: .head.sha}]`})
	for _, answer := range []string{`true`, `echo '{}'`, `echo null`, `echo down >&2; exit 1`} {
		if _, err := newFake(t, answer).HeadPulls(context.Background(), "o/app", "abc"); err == nil {
			t.Errorf("%s: no error", answer)
		}
	}
}
