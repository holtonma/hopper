package command

import (
	"os"
	"strings"
	"testing"

	"github.com/holtonma/hopper/cli/internal/clock"
	"github.com/holtonma/hopper/cli/internal/run"
)

// stubs puts a jq and a gh that fail first on PATH: what hopper checks is there, and GitHub is never asked.
func stubs(t *testing.T) string {
	t.Helper()
	bin := t.TempDir()
	for _, name := range []string{"jq", "gh"} {
		if err := os.WriteFile(bin+"/"+name, []byte("#!/bin/sh\necho \"$*\" >>\"$0.log\"\nexit 1\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	return bin
}

func TestRun(t *testing.T) {
	stubs(t)
	dir := t.TempDir()
	tests := []struct {
		name   string
		args   []string
		code   int
		stdout string
		stderr string
	}{
		{"nothing", nil, run.Usage, "", "no such command"},
		{"unknown", []string{"nope"}, run.Usage, "", `no such command: ["nope"]`},
		{"proc id", []string{"train-proc-id", "x"}, run.Usage, "", "train-proc-id takes one pid."},
		{"status", []string{"train-status"}, run.Usage, "", "takes one owner/repo"},
		{"append", []string{"events-append", "k", "", "", "text", "", ""}, run.OK, "", ""},
		{"lane next", []string{"lane", "next"}, run.Usage, "", "usage: hopper lane next"},
		{"lane collisions", []string{"lane", "collisions", "--x"}, run.Usage, "", "unknown option for lane collisions"},
		{"no lane command", []string{"lane"}, run.Usage, "", "unknown lane command"},
		{"events", []string{"events", "--end"}, run.OK, "1\n\n", ""},
		{"doctor", []string{"doctor", "x"}, run.Usage, "", "doctor takes no arguments."},
		{"slot", []string{"slot"}, run.Usage, "", "usage: hopper slot run"},
	}
	for _, tt := range tests { // in this order: the last reads what the one before wrote
		var stdout, stderr strings.Builder
		code := Run(t.Context(), tt.args, Env{
			Getenv: func(name string) string { return map[string]string{"XDG_STATE_HOME": dir}[name] },
			Stdout: &stdout, Stderr: &stderr, Clock: clock.Real(),
		})
		if code != tt.code || stdout.String() != tt.stdout || !strings.Contains(stderr.String(), tt.stderr) {
			t.Errorf("%s: got %d, %q, %q", tt.name, code, &stdout, &stderr)
		}
	}
}

func TestTrainDoctor(t *testing.T) {
	// A gh of our own, which logs and fails: never the developer's, logged in to GitHub.
	bin := stubs(t)
	var stdout, stderr strings.Builder
	state := t.TempDir()
	env := Env{Getenv: func(name string) string { return map[string]string{"XDG_STATE_HOME": state}[name] },
		Stdout: &stdout, Stderr: &stderr, Clock: clock.Real()}
	code := trainDoctor(t.Context(), "o/app", env)
	if code != run.OK || stdout.String() != "warning  o/app: couldn't read its train settings, so not checked whether GitHub requires its CI checks. Run: hopper train check o/app\n" {
		t.Errorf("got %d, %q, %q", code, &stdout, &stderr)
	}
	if calls, err := os.ReadFile(bin + "/gh.log"); err != nil || !strings.Contains(string(calls), "query HopperDefaultBranch") || !strings.Contains(string(calls), "-f owner=o -f name=app") {
		t.Errorf("our gh got %q, %v", calls, err)
	}
}
