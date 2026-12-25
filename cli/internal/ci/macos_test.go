package ci

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/holtonma/hopper/cli/internal/run"
)

func (b *box) write(file, text string) {
	b.t.Helper()
	if err := os.MkdirAll(filepath.Dir(filepath.Join(b.root, file)), 0o777); err != nil {
		b.t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(b.root, file), []byte(text), 0o666); err != nil {
		b.t.Fatal(err)
	}
}

func TestMacTests(t *testing.T) {
	b := newBox(t)
	b.write("test/unit/a.bats", "#!/usr/bin/env bats\n@test \"one\" {\n}\n  @test 'two { x' {\r\n}\n@test \"three\" { true; }\n")
	b.write("test/integration/b.bats", "@test \"b1\" {\n}\n@test \"b2\" {\n}\n")
	b.write(MacTests, "# why\n\ntest/unit/a.bats\n  # indented\ntest/integration/b.bats\tb2\ntest/unit/a.bats\tone\n \t \n")
	out := filepath.Join(b.gh, "list")
	if code := b.run("macos-tests", out); code != run.OK || b.err.String() != "ci: 4 Mac tests from test/macos-tests.\n" {
		t.Fatalf("exit %d, %q", code, b.err.String())
	}
	text, _ := os.ReadFile(out)
	if want := "test/unit/a.bats\tone\ntest/unit/a.bats\ttwo { x\ntest/unit/a.bats\tthree\ntest/integration/b.bats\tb2\n"; string(text) != want {
		t.Errorf("got %q, want %q", text, want)
	}
	if code := b.run("macos-tests", filepath.Join(b.gh, "no", "list")); code != run.Error ||
		!strings.Contains(b.err.String(), "couldn't write the list of Mac tests") {
		t.Errorf("an unwritable list: exit %d, %q", code, b.err.String())
	}

	b.write("test/unit/twice.bats", "@test \"x\" {\n}\n@test \"x\" {\n}\n")
	b.write("test/unit/none.bats", "# nothing\n")
	for list, want := range map[string]string{
		"test/unit/gone.bats\n":       "test/macos-tests line 1 names a test file that isn't there: test/unit/gone.bats",
		"#\ntest/unit/a.bats\tfour\n": "test/macos-tests line 2 names a test that isn't in test/unit/a.bats exactly once: four",
		"test/unit/twice.bats\n":      "names a test that isn't in test/unit/twice.bats exactly once: x",
		"test/unit/twice.bats\tx\n":   "exactly once: x",
		"test/unit/none.bats\n":       "test/macos-tests line 1 names test/unit/none.bats, which has no tests",
		"# only comments\n\n":         "test/macos-tests names no tests; name some",
		"./test/unit/a.bats\n":        `names "./test/unit/a.bats"; name a bats file as test/DIR/FILE.bats`,
		"test/unit/a.sh\n":            "name a bats file",
		"lib/a.bats\n":                "name a bats file",
		"test/unit/a.bats one\n":      "name a bats file",
	} {
		b.write(MacTests, list)
		if code := b.run("macos-tests", out); code != run.Error || !strings.Contains(b.err.String(), want) {
			t.Errorf("%q: exit %d, %q, want %q", list, code, b.err.String(), want)
		}
	}
	_ = os.Remove(filepath.Join(b.root, MacTests))
	if code := b.run("macos-tests", out); code != run.Error || !strings.Contains(b.err.String(), "can't read test/macos-tests") {
		t.Errorf("no list: exit %d, %q", code, b.err.String())
	}
}

// The repo's own list names only tests that are there, so a rename fails here on Linux, not first on a Mac.
func TestTheRepositorysMacTests(t *testing.T) {
	_, file, _, _ := runtime.Caller(0)
	root := filepath.Join(filepath.Dir(file), "..", "..", "..")
	tests, err := macTests(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(tests) < 20 {
		t.Errorf("only %d Mac tests", len(tests))
	}
}

func TestBashParse(t *testing.T) {
	b := newBox(t)
	b.write("lib/good.sh", "f() { echo \"$1\"; }\n")
	b.write("bin/tool", "#!/bin/bash\nfor x in a b; do echo $x; done\n")
	b.write("scripts/sh-tool", "#!/usr/bin/env sh \r\necho hi\n")
	b.write("test/unit/x.bats", "@test \"not bash\" {\n}\n")
	b.write("notes.txt", "if then fi\n")
	b.write("lib/data.bash", "x=1\n")
	b.write("bin/caf\u00e9 tool", "#!/bin/bash\necho caf\u00e9\n") // a path git quotes without -z
	b.git("add", "-A")
	if code := b.run("bash-parse"); code != run.OK || b.err.String() != "ci: /bin/bash parsed all 5 scripts.\n" {
		t.Errorf("good scripts: exit %d, %q", code, b.err.String())
	}
	b.write("lib/bad.sh", "if then\n")           // untracked files count, as in scripts/lint
	b.write("bin/worse", "#!/bin/sh\ndo done\n") // a shebang ending in sh
	if code := b.run("bash-parse"); code != run.Error || !strings.Contains(b.err.String(), "ci: /bin/bash can't parse lib/bad.sh (above).") ||
		!strings.Contains(b.err.String(), "ci: /bin/bash can't parse bin/worse (above).") ||
		!strings.HasSuffix(b.err.String(), "ci: 2 of 7 scripts don't parse with /bin/bash; fix them.\n") {
		t.Errorf("bad scripts: exit %d, %q", code, b.err.String())
	}
	if script(filepath.Join(b.root, "gone")) || script(filepath.Join(b.root, "lib")) {
		t.Error("a missing file or a folder is a script")
	}
}
