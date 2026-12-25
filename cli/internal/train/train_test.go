package train

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/holtonma/hopper/cli/internal/run"
)

// box is an empty folder that we are in, with a gh on PATH that answers from files in it.
type box struct {
	t              *testing.T
	stdout, stderr strings.Builder
}

const fakeGH = `#!/bin/sh
case "$*" in
  *HopperDefaultBranch*) answer=branch ;;
  repo*) answer=repo ;;
  *) answer=settings ;;
esac
[ ! -e $answer.err ] || { cat $answer.err >&2; exit 1; }
cat $answer
`

// exampleSettings is found before any test leaves the package's folder.
var exampleSettings, _ = filepath.Abs("../../../test/fixtures/train/conductor.json")

func newBox(t *testing.T) *box {
	t.Helper()
	b := &box{t: t}
	example, err := os.ReadFile(exampleSettings)
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(t.TempDir())
	b.write("bin/gh", fakeGH)
	b.write("settings", string(example))
	b.write("branch", "main\n")
	b.write("repo", "o/app\n")
	t.Setenv("PATH", filepath.Join(os.Getenv("PWD"), "bin")+":"+os.Getenv("PATH"))
	return b
}

func (b *box) write(name, text string) {
	b.t.Helper()
	if err := os.MkdirAll(filepath.Dir(name), 0o777); err != nil {
		b.t.Fatal(err)
	}
	if err := os.WriteFile(name, []byte(text), 0o777); err != nil {
		b.t.Fatal(err)
	}
}

func (b *box) env() run.Env {
	b.stdout.Reset()
	b.stderr.Reset()
	return run.Env{Getenv: func(string) string { return "" }, Stdout: &b.stdout, Stderr: &b.stderr}
}

// want runs hopper train with these arguments and checks all that comes of it.
func (b *box) want(code int, stdout, stderr string, args ...string) {
	b.t.Helper()
	got := Run(b.t.Context(), args, b.env())
	if got != code || b.stdout.String() != stdout || b.stderr.String() != stderr {
		b.t.Errorf("train %q = %d\n%s%s, want %d\n%s%s", args, got, &b.stdout, &b.stderr, code, stdout, stderr)
	}
}

func TestUnknown(t *testing.T) {
	b := newBox(t)
	for _, args := range [][]string{nil, {"nope"}} {
		if code := Run(t.Context(), args, b.env()); code != run.Usage || !strings.Contains(b.stderr.String(), "no such train command") {
			t.Errorf("%q: %d, %s", args, code, &b.stderr)
		}
	}
}

func TestValidate(t *testing.T) {
	b := newBox(t)
	b.want(0, "ok\n", "", "validate", "settings")
	b.want(0, "{\n  \"ok\": true,\n  \"errors\": []\n}\n", "", "validate", "--json", "settings")
	b.write("bad", `{"a\n\nb": 1}`)
	if code := Run(t.Context(), []string{"validate", "bad", "--json"}, b.env()); code != run.Error ||
		!strings.HasPrefix(b.stdout.String(), "{\n  \"ok\": false,\n  \"errors\": [\n    \"settings: unknown key \\\"a\",\n    \"b\\\"\",\n") {
		t.Errorf("got %d, %s", code, &b.stdout)
	}
	b.write("bad", "[]")
	b.want(1, "the settings must be a JSON object\n", "", "validate", "bad")
	b.want(1, "", "hopper: no settings file at nope. Write one; see docs/conductor.md.\n", "validate", "nope")
	b.want(1, "", "hopper: no settings file at bin. Write one; see docs/conductor.md.\n", "validate", "bin")
	b.want(2, "", "hopper: unknown option for train validate: --x\n", "validate", "--x")
	b.want(2, "", "hopper: train validate takes one file.\n", "validate", "a", "b")
	if os.Getuid() != 0 {
		if err := os.Chmod("bad", 0); err != nil {
			t.Fatal(err)
		}
		b.want(1, "", "hopper: can't read bad\n", "validate", "bad")
	}
}

func TestValidateTheRepos(t *testing.T) {
	b := newBox(t)
	// A git that is in a checkout, and then one that isn't.
	b.write("bin/git", "#!/bin/sh\n[ \"$*\" = 'rev-parse --show-toplevel' ] && pwd\n")
	b.write(".hopper/conductor.json", "5")
	b.want(1, "the settings must be a JSON object\n", "", "validate")
	b.write("bin/git", "#!/bin/sh\necho 'fatal: not a git repository' >&2; exit 128\n")
	b.want(2, "", "hopper: not in a git checkout; give the settings file: hopper train validate FILE\n", "validate", "")
}

func TestWindow(t *testing.T) {
	b := newBox(t)
	b.want(0, "open\n", "", "window", "settings", "--at", "1799247600")
	b.want(0, "closed: outside the deploy windows (sat 10:00 America/New_York)\n", "", "window", "--at", "01799506800", "settings")
	for _, at := range []string{"67768036191676800", "99999999999999999999"} {
		b.want(1, "", "hopper: couldn't work out the deploy window.\n", "window", "settings", "--at", at)
	}
	const usage = "hopper: usage: hopper train window FILE --at EPOCH\n"
	b.want(2, "", usage, "window", "settings")
	b.want(2, "", usage, "window", "--at", "5")
	b.want(2, "", "hopper: --at needs a time in epoch seconds.\n", "window", "settings", "--at")
	b.want(2, "", "hopper: --at takes epoch seconds: soon\n", "window", "settings", "--at", "soon")
	b.want(2, "", "hopper: unknown option for train window: -x\n", "window", "-x")
	b.want(2, "", "hopper: train window takes one file.\n", "window", "a", "b")
	b.want(1, "", "hopper: can't read nope\n", "window", "nope", "--at", "5")
	b.write("bad", "{}")
	b.want(1, "", "hopper: the settings in bad aren't valid; run hopper train validate bad\n", "window", "bad", "--at", "5")
}

func TestSettings(t *testing.T) {
	b := newBox(t)
	const line = "o/app (main): valid; lanes 5, reviewers codex, agy\n"
	b.want(0, line, "", "settings")
	b.want(0, strings.Replace(line, "o/app", "O/App", 1), "", "settings", "O/App")
	if code := Run(t.Context(), []string{"settings", "--json"}, b.env()); code != run.OK ||
		!strings.HasPrefix(b.stdout.String(), "{\n  \"repo\": \"o/app\",\n  \"branch\": \"main\",\n  \"settings\": {\n    \"version\": 1,\n") {
		t.Errorf("got %d, %s", code, &b.stdout)
	}
	const resolved = `"reviewers":["codex","agy"]`
	if got := strings.Join(strings.Fields(b.stdout.String()), ""); !strings.Contains(got, resolved) {
		t.Errorf("the order isn't resolved: %s", got)
	}
	example, err := os.ReadFile("settings")
	if err != nil {
		t.Fatal(err)
	}
	b.write("settings", strings.Replace(string(example), `"reviewer": "codex", "fallback": ["agy"]`, `"reviewers": ["claude", "agy"]`, 1))
	b.want(0, strings.Replace(line, "codex, agy", "claude, agy", 1), "", "settings")
	b.want(2, "", "hopper: unknown option for train settings: -x\n", "settings", "-x")
	b.want(2, "", "hopper: train settings takes one owner/repo.\n", "settings", "a/b", "c/d")
	b.want(2, "", "hopper: train settings takes owner/repo: o/app#1\n", "settings", "o/app#1")
	b.write("settings", "5")
	b.want(1, "", "the settings must be a JSON object\nhopper: the settings on o/app's main aren't valid; fix them and commit.\n", "settings")
	b.write("settings.err", "reset\n")
	b.want(1, "", "hopper: can't read .hopper/conductor.json from o/app. Check gh auth status and try again.\n", "settings")
	b.write("settings.err", "gh: Not Found (HTTP 404)\n")
	b.want(1, "", "hopper: o/app has no .hopper/conductor.json on main. Write one; see docs/conductor.md.\n", "settings")
	b.write("branch.err", "gh says why\n")
	b.want(1, "", "gh says why\nhopper: can't read o/app's default branch. Check the repo name and gh auth status.\n", "settings")
	b.write("repo.err", "no repo\n")
	b.want(2, "", "hopper: not in a GitHub repo; give it: hopper train settings OWNER/REPO\n", "settings")
	t.Setenv("PATH", "")
	b.want(1, "", "hopper: gh is needed (https://cli.github.com).\n", "settings", "-x")
}

func TestErrors(t *testing.T) {
	b := newBox(t)
	check := func(stdin, stdout string) {
		t.Helper()
		env := b.env()
		env.Stdin = strings.NewReader(stdin)
		if code := RunErrors(t.Context(), nil, env); code != run.OK || b.stdout.String() != stdout || b.stderr.Len() > 0 {
			t.Errorf("%q: %d, %q, %q", stdin, code, &b.stdout, &b.stderr)
		}
	}
	text, err := os.ReadFile("settings")
	if err != nil {
		t.Fatal(err)
	}
	check(string(text), "")
	check("", "the settings are not valid JSON\n")
	if code := RunErrors(t.Context(), []string{"x"}, b.env()); code != run.Usage {
		t.Errorf("with an argument: %d", code)
	}
	// Nothing on stdout would mean valid, so whatever goes wrong needs an exit code.
	env := b.env()
	env.Stdin = iotest.ErrReader(errors.New("broken"))
	if code := RunErrors(t.Context(), nil, env); code != run.Error {
		t.Errorf("without its stdin: %d", code)
	}
	env = b.env()
	env.Stdin, env.Stdout = strings.NewReader(""), closed{}
	if code := RunErrors(t.Context(), nil, env); code != run.Error {
		t.Errorf("without its stdout: %d", code)
	}
	if code := Run(t.Context(), []string{"validate", "settings"}, env); code != run.Error {
		t.Errorf("validate without its stdout: %d", code)
	}
}

type closed struct{}

func (closed) Write([]byte) (int, error) { return 0, errors.New("closed") }
