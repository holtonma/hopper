package command

import (
	"strings"
	"testing"

	"github.com/holtonma/hopper/cli/internal/clock"
	"github.com/holtonma/hopper/cli/internal/run"
)

func TestRun(t *testing.T) {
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
		{"gate", []string{"train-gate"}, run.Usage, "", "takes one owner/repo"},
		{"status", []string{"train-status"}, run.Usage, "", "takes one owner/repo"},
		{"append", []string{"events-append", "k", "", "", "text", "", ""}, run.OK, "", ""},
		{"lane next", []string{"lane", "next"}, run.Usage, "", "usage: hopper lane next"},
		{"lane collisions", []string{"lane", "collisions", "--x"}, run.Usage, "", "unknown option for lane collisions"},
		{"no lane command", []string{"lane"}, run.Usage, "", "unknown lane command"},
		{"events", []string{"events", "--end"}, run.OK, "1\n\n", ""},
		{"doctor", []string{"doctor", "x"}, run.Usage, "", "doctor takes no arguments."},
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
	var stdout, stderr strings.Builder
	env := Env{Getenv: func(name string) string { return map[string]string{"XDG_STATE_HOME": t.TempDir()}[name] },
		Stdout: &stdout, Stderr: &stderr, Clock: clock.Real()}
	// A repo whose settings were never saved here: train-doctor says it couldn't check it.
	if code := trainDoctor(t.Context(), "o/app", env); code != run.OK || !strings.HasPrefix(stdout.String(), "warning  o/app: couldn't read its train settings") {
		t.Errorf("got %d, %q, %q", code, &stdout, &stderr)
	}
}
