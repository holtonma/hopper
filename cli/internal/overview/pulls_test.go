package overview

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/holtonma/hopper/cli/internal/clock"
	"github.com/holtonma/hopper/cli/internal/run"
	"github.com/holtonma/hopper/cli/internal/screens"
)

// fakeGH puts a gh on PATH that runs script.
func fakeGH(t *testing.T, script string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "gh"), []byte("#!/bin/sh\n"+script+"\n"), 0o777); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
}

func pullsEnv() (run.Env, *bytes.Buffer, *bytes.Buffer) {
	var stdout, stderr bytes.Buffer
	return run.Env{Getenv: os.Getenv, Stdout: &stdout, Stderr: &stderr, Clock: clock.Real()}, &stdout, &stderr
}

func TestRunPulls(t *testing.T) {
	fakeGH(t, `case "$*" in *HopperBoardPulls*'owner=o '*'name=app'*) ;; *) exit 9 ;; esac
echo '{"data":{"repository":{"pullRequests":{"totalCount":1,"nodes":[
  {"number":7,"title":"Fix <b>","url":"u/7","isDraft":false,"reviewDecision":"APPROVED","commits":{"nodes":[{"commit":{"statusCheckRollup":{"state":"FAILURE"}}}]}}]}}}}'`)
	env, stdout, stderr := pullsEnv()
	if code := RunPulls(t.Context(), []string{"o/app"}, env); code != run.OK || stderr.Len() > 0 {
		t.Fatalf("got %d, %q", code, stderr)
	}
	pulls, err := screens.ParsePulls(stdout.Bytes())
	if err != nil || len(pulls) != 1 || pulls[0] != (screens.Pull{Number: 7, Title: "Fix <b>", Checks: "failing", Review: "approved"}) {
		t.Errorf("printed %s: %v, %v", stdout, pulls, err)
	}
}

func TestRunPullsFails(t *testing.T) {
	fakeGH(t, "echo '{}'")
	for _, args := range [][]string{nil, {"a", "b"}, {"-o/x"}, {"nope"}} {
		env, _, stderr := pullsEnv()
		if code := RunPulls(t.Context(), args, env); code != run.Usage || !strings.Contains(stderr.String(), "takes one owner/repo") {
			t.Errorf("%q: %d, %q", args, code, stderr)
		}
	}
	env, stdout, stderr := pullsEnv()
	if code := RunPulls(t.Context(), []string{"o/app"}, env); code != run.Error || stdout.Len() > 0 ||
		!strings.Contains(stderr.String(), "couldn't read the open pull requests of o/app") {
		t.Errorf("an answer without its parts: %d, %q", code, stderr)
	}
	t.Setenv("PATH", t.TempDir())
	env, _, stderr = pullsEnv()
	if code := RunPulls(t.Context(), []string{"o/app"}, env); code != run.Error || !strings.Contains(stderr.String(), "gh is needed") {
		t.Errorf("without gh: %d, %q", code, stderr)
	}
}
