package ci

import (
	"strings"
	"testing"

	"github.com/holtonma/hopper/cli/internal/run"
)

// fullJobs are the jobs of a full Mac run that passed.
const fullJobs = `{"total": 4, "items": [{"name": "test (macos-latest) part 1", "conclusion": "success"},
  {"name": "test (macos-latest) part 2", "conclusion": "success"}, {"name": "test (macos-latest)", "conclusion": "success"},
  {"name": "test (macos-latest) short", "conclusion": "skipped"}]}`

// trainMerge is a train's merge into main as the cases of scripts/ci-repeats had it (#247): main has a, the release
// branch adds b, and main merges it. GitHub says that one good run of the release PR was full.
func trainMerge(t *testing.T) (b *box, release, merge string) {
	b = newBox(t)
	b.git("switch", "-q", "-c", "release/2026-12-15-1")
	release = b.save("b", "b")
	b.git("switch", "-q", "main")
	b.git("merge", "-q", "--no-ff", "-m", "merge", "release/2026-12-15-1")
	merge = b.git("rev-parse", "HEAD")
	b.answer("heads", `[{"base": "main", "head_repo": "o/app", "head_sha": "`+release+`"}]`)
	b.answer("runs", `{"total": 1, "items": [{"id": 9, "head_sha": "`+release+`", "event": "pull_request", "conclusion": "success", "head_repo": "o/app"}]}`)
	b.answer("jobs", fullJobs)
	return b, release, merge
}

func (b *box) repeats(sha string) string {
	b.t.Helper()
	if code := b.run("repeats", sha, "main"); code != run.OK {
		b.t.Fatalf("exit %d: %s", code, b.err.String())
	}
	return strings.TrimSpace(b.out.String())
}

func TestRepeatsATrainsFullRun(t *testing.T) {
	b, _, merge := trainMerge(t)
	if got := b.repeats(merge); got != "true" || b.err.String() != "" {
		t.Errorf("got %q, %q", got, b.err.String())
	}
	if got := b.asked(); got != "heads\nruns\njobs" {
		t.Errorf("asked %q", got)
	}
	// A push to main gives the same answer as plan's tested=.
	b.vars["GITHUB_SHA"] = merge
	b.event("push", map[string]any{"ref": "refs/heads/main"})
	if d := b.plan(); d != (decision{tested: true, full: true, why: whyRepeated}) {
		t.Errorf("plan: got %+v", d)
	}
	b.answer("jobs", `{"total": 0, "items": []}`)
	if d := b.plan(); d != (decision{full: true, why: whyPush}) {
		t.Errorf("plan without a full run: got %+v", d)
	}
}

// A merge without a train counts too, when its pull request got the full run.
func TestRepeatsAFullRunOfAnyPullRequest(t *testing.T) {
	b := newBox(t)
	head, _ := b.branch("fix", "x", "x")
	b.git("merge", "-q", "--no-ff", "-m", "merge", "fix")
	b.answer("heads", `[{"base": "main", "head_repo": "o/app", "head_sha": "`+head+`"}, {"base": "dev", "head_repo": "o/app", "head_sha": "older"},
	  {"base": "dev", "head_repo": "x/app", "head_sha": "`+head+`"}]`)
	b.answer("runs", `{"total": 2, "items": [{"id": 8, "head_sha": "`+head+`", "event": "pull_request", "conclusion": "success", "head_repo": "x/app"},
	  {"id": 9, "head_sha": "`+head+`", "event": "pull_request", "conclusion": "success", "head_repo": "o/app"}]}`)
	b.answer("jobs", fullJobs)
	if got := b.repeats(b.git("rev-parse", "HEAD")); got != "true" {
		t.Errorf("got %q, %q", got, b.err.String())
	}
}

func TestRepeatsNotWithoutAFullRun(t *testing.T) {
	for name, jobs := range map[string]string{
		"a short run": `{"total": 3, "items": [{"name": "test (macos-latest) part 1", "conclusion": "skipped"},
		  {"name": "test (macos-latest) short", "conclusion": "success"}, {"name": "test (macos-latest)", "conclusion": "success"}]}`,
		"no parts":        `{"total": 1, "items": [{"name": "test (macos-latest)", "conclusion": "success"}]}`,
		"a failed part":   strings.Replace(fullJobs, `part 2", "conclusion": "success"`, `part 2", "conclusion": "failure"`, 1),
		"a failed check":  strings.Replace(fullJobs, `(macos-latest)", "conclusion": "success"`, `(macos-latest)", "conclusion": "failure"`, 1),
		"no check at all": `{"total": 1, "items": [{"name": "test (macos-latest) part 1", "conclusion": "success"}]}`,
	} {
		b, _, merge := trainMerge(t)
		b.answer("jobs", jobs)
		if got := b.repeats(merge); got != "false" || b.err.String() != "" {
			t.Errorf("%s: got %q, %q", name, got, b.err.String())
		}
	}
}

func TestRepeatsNotWithoutAGoodRunOfThisRepo(t *testing.T) {
	for name, edit := range map[string][2]string{
		"no runs":       {`"total": 1, "items": [{`, `"total": 0, "items": [], "x": [{`},
		"a failed run":  {`"conclusion": "success"`, `"conclusion": "failure"`},
		"a push run":    {`"event": "pull_request"`, `"event": "push"`},
		"another head":  {`"head_sha": "`, `"head_sha": "0123`},
		"a fork's run":  {`"head_repo": "o/app"`, `"head_repo": "x/app"`},
		"no repository": {`"head_repo": "o/app"`, `"head_repo": ""`},
	} {
		b, release, merge := trainMerge(t)
		b.answer("runs", strings.Replace(`{"total": 1, "items": [{"id": 9, "head_sha": "`+release+`", "event": "pull_request", "conclusion": "success", "head_repo": "o/app"}]}`, edit[0], edit[1], 1))
		if got := b.repeats(merge); got != "false" {
			t.Errorf("%s: got %q", name, got)
		}
	}
}

func TestRepeatsNotIntoAnotherBranch(t *testing.T) {
	b, release, merge := trainMerge(t)
	for name, heads := range map[string]string{
		"none":          `[]`,
		"only a fork's": `[{"base": "main", "head_repo": "x/app", "head_sha": "` + release + `"}]`,
	} {
		b.answer("heads", heads)
		if got := b.repeats(merge); got != "false" || b.err.String() != "" {
			t.Errorf("%s: got %q, %q", name, got, b.err.String())
		}
	}
	for name, heads := range map[string]string{
		"only into another branch": `[{"base": "dev", "head_repo": "o/app", "head_sha": "` + release + `"}]`,
		"into two branches":        `[{"base": "main", "head_repo": "o/app", "head_sha": "` + release + `"}, {"base": "dev", "head_repo": "o/app", "head_sha": "` + release + `"}]`,
	} {
		b.answer("heads", heads)
		if got := b.repeats(merge); got != "false" || b.err.String() != "ci: "+release+" is the head of a pull request into another branch too, so the tests run again.\n" {
			t.Errorf("%s: got %q, %q", name, got, b.err.String())
		}
	}
}

func TestRepeatsNotForOtherFiles(t *testing.T) {
	// Not a merge: GitHub isn't asked.
	b, release, _ := trainMerge(t)
	if got := b.repeats(release); got != "false" || b.asked() != "" {
		t.Error("a commit that isn't a merge")
	}
	// main had moved, so the merge has other files.
	b = newBox(t)
	b.git("switch", "-q", "-c", "release/1")
	release = b.save("b", "b")
	b.git("switch", "-q", "main")
	b.save("c", "c")
	b.git("merge", "-q", "--no-ff", "-m", "merge", "release/1")
	b.answer("heads", `[{"base": "main", "head_repo": "o/app", "head_sha": "`+release+`"}]`)
	b.answer("runs", `{"total": 1, "items": [{"id": 9, "head_sha": "`+release+`", "event": "pull_request", "conclusion": "success", "head_repo": "o/app"}]}`)
	b.answer("jobs", fullJobs)
	if got := b.repeats(b.git("rev-parse", "HEAD")); got != "false" {
		t.Error("main had moved")
	}
	// main had moved, even if the files are the same.
	b.git("reset", "-q", "--hard", "HEAD^")
	b.git("rm", "-q", "c")
	b.git("commit", "-q", "-m", "remove c")
	b.git("merge", "-q", "--no-ff", "-m", "merge", "release/1")
	if b.git("diff", release, "HEAD") != "" {
		t.Fatal("the files differ")
	}
	if got := b.repeats(b.git("rev-parse", "HEAD")); got != "false" {
		t.Error("main had moved, to the same files")
	}
	// The merge itself changed a file.
	b, _, _ = trainMerge(t)
	b.save("b", "other")
	b.git("reset", "-q", "--soft", "HEAD^")
	b.git("commit", "-q", "--amend", "-m", "merge")
	if got := b.repeats(b.git("rev-parse", "HEAD")); got != "false" {
		t.Error("the merge changed a file")
	}
}

func TestRepeatsSaysWhenItCantTell(t *testing.T) {
	for route, want := range map[string]string{
		"heads": "can't read the pull requests of RELEASE, so the tests run again.",
		"runs":  "can't read the CI runs of RELEASE, so the tests run again.",
		"jobs":  "can't read the jobs of a CI run of RELEASE, so the tests run again.",
	} {
		b, release, merge := trainMerge(t)
		b.fails(route)
		if got := b.repeats(merge); got != "false" || !strings.HasSuffix(b.err.String(), "ci: "+strings.ReplaceAll(want, "RELEASE", release)+"\n") {
			t.Errorf("%s: got %q, %q", route, got, b.err.String())
		}
	}
	b, _, _ := trainMerge(t)
	unknown := strings.Repeat("0", 40)
	if got := b.repeats(unknown); got != "false" || b.err.String() != "ci: can't read commit "+unknown+", so its tests run.\n" {
		t.Errorf("an unknown commit: got %q, %q", got, b.err.String())
	}
}
