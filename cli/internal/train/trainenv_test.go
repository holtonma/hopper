package train

import (
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/holtonma/hopper/cli/internal/jsontext"
	"github.com/holtonma/hopper/cli/internal/run"
)

// A git that assemble runs in the train's environment can run a hook or a filter: neither gets the HOPPER_HOME
// that hopper gives its own program, as shell never exported it. A repo that sets one in env.set gets its own (#355).
func TestTrainGitHasNoHopperHome(t *testing.T) {
	dir := t.TempDir()
	if out, err := exec.Command("git", "init", "-q", dir).CombinedOutput(); err != nil {
		t.Fatalf("%s: %v", out, err)
	}
	t.Setenv("HOPPER_HOME", dir+"/hopper")
	env := run.Env{Getenv: os.Getenv}
	probe := func(settings string) string {
		t.Helper()
		out := dir + "/env.out"
		te := newTrainEnv(env, jsontext.ParseObject([]byte(settings)))
		if _, err := te.run(t.Context(), dir, nil, nil, nil, "-c", "alias.probe=!env >'"+out+"'", "probe"); err != nil {
			t.Fatal(err)
		}
		text, err := os.ReadFile(out)
		if err != nil {
			t.Fatal(err)
		}
		return "\n" + string(text)
	}
	if got := probe(`{}`); strings.Contains(got, "\nHOPPER_HOME=") || !strings.Contains(got, "\nHOPPER_SLOT=train\n") {
		t.Errorf("git's environment:%s", got)
	}
	if got := probe(`{"env": {"set": {"HOPPER_HOME": "mine"}}}`); !strings.Contains(got, "\nHOPPER_HOME=mine\n") {
		t.Errorf("git's environment with the repo's own:%s", got)
	}
}
