package train

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/holtonma/hopper/cli/internal/run"
)

// test/unit/merge_rules.bats has the many cases, and compares the answer with the merge that assemble makes. These are
// the ways of every look.

const schema = "db/schema.rb"

func schemaFile(version, tables string) string {
	return "ActiveRecord::Schema[8.0].define(version: " + version + ") do\n" + tables + "end\n"
}

// sides makes the branches ours and theirs of git/app, each with its text of the schema, from a base.
func (b *gateBox) sides(base, ours, theirs string) {
	b.t.Helper()
	b.git("git/app", "switch", "-q", "main")
	b.commit(schema, base)
	for name, text := range map[string]string{"ours": ours, "theirs": theirs} {
		b.git("git/app", "switch", "-q", "-C", name, "main")
		b.commit(schema, text)
	}
}

const (
	tables = "  a\n  b\n  c\n  d\n  e\n  f\n  g\n"
	added  = "  a\n  b\n  c\n  d\n  e\n  f\n  g\n  h\n"
)

func TestRulesSolve(t *testing.T) {
	b := newGate(t)
	rules := map[string]string{schema: "rails-schema"}
	solves := func(name string, want bool, rules map[string]string) {
		t.Helper()
		if got := rulesSolve(t.Context(), "git/app", "ours", "theirs", rules); got != want {
			t.Errorf("%s: %v, want %v", name, got, want)
		}
	}
	one := schemaFile("2026_01_01_000001", tables)
	two := schemaFile("2026_01_01_000002", "  z\n"+tables)
	b.sides(one, two, schemaFile("2026_01_01_000003", added))
	solves("both add a table", true, rules)
	solves("no rules", false, nil)
	solves("no rule for it", false, map[string]string{"x": "rails-schema"})
	if rulesSolve(t.Context(), "git/app", "ours", "nowhere", rules) {
		t.Error("a commit that isn't there was merged")
	}
	b.sides(schemaFile("5", tables), schemaFile("4", tables), schemaFile("6", added))
	solves("a version rolled back", false, rules)
	b.sides("x\n", "y\n", "z\n")
	solves("no schema", false, rules)
	b.sides(one, schemaFile("2026_01_01_000002", "  x\n"), schemaFile("2026_01_01_000003", "  y\n"))
	solves("another conflict", false, rules)
	b.git("git/app", "switch", "-q", "main")
	b.git("git/app", "rm", "-q", schema)
	b.git("git/app", "commit", "-q", "-m", "gone")
	for name, text := range map[string]string{"ours": one, "theirs": two} {
		b.git("git/app", "switch", "-q", "-C", name, "main")
		b.commit(schema, text)
	}
	solves("added on both sides", false, rules)

	// What a look that fails can't prove is a no.
	b.sides(one, two, schemaFile("2026_01_01_000003", added))
	b.write("bin/git", `#!/bin/sh
case "$*" in *"$FAIL"*) n=$(cat n); n=$((n + 1)); echo $n >n; [ $n != "$AT" ] || exit 5 ;; esac
PATH=${PATH#*:} exec git "$@"
`)
	for _, tt := range []struct {
		fail string
		runs int
	}{{"merge-tree", 2}, {"merge-base", 1}, {"cat-file -e", 1}, {"rev-parse", 2}, {"cat-file blob", 3}, {"hash-object", 3}, {"mktree", 3}, {"commit-tree", 3}} {
		for at := 1; at <= tt.runs; at++ {
			b.write("n", "0")
			t.Setenv("FAIL", tt.fail)
			t.Setenv("AT", fmt.Sprint(at))
			solves(fmt.Sprintf("%s %d", tt.fail, at), false, rules)
			if n, err := os.ReadFile("n"); err != nil || strings.TrimSpace(string(n)) != fmt.Sprint(at) {
				t.Errorf("%s ran %s times (%v), want %d", tt.fail, n, err, at)
			}
		}
	}
}

func TestReadConflicts(t *testing.T) {
	rules := map[string]string{"a": "rails-schema"}
	const info = "\x00\x001\x00a\x00CONFLICT (contents)\x00text\x00"
	line := func(mode, stage string) string { return "\x00" + mode + " abc " + stage + "\ta" }
	all := line("100644", "1") + line("100644", "2") + line("100644", "3")
	for _, tt := range []struct {
		name, out string
		want      bool
	}{
		{"fine", "tree" + all + info, true},
		{"with a merge beside it", "tree" + all + "\x00\x001\x00a\x00Auto-merging\x00text" + info[1:], true},
		{"nothing", "", false}, {"no files", "tree" + info, false}, {"no messages", "tree" + all + "\x00\x00", false},
		{"two stages", "tree" + line("100644", "1") + line("100644", "2") + info, false},
		{"a new mode", "tree" + line("100644", "1") + line("100755", "2") + line("100644", "3") + info, false},
		{"links", "tree" + line("120000", "1") + line("120000", "2") + line("120000", "3") + info, false},
		{"an odd line", "tree\x00odd" + info, false},
		{"another conflict", "tree" + all + info + "1\x00b\x00CONFLICT (directory rename split)\x00text\x00", false},
		{"cut off", "tree" + all + "\x00\x007\x00a\x00CONFLICT (contents)\x00text\x00", false},
	} {
		if _, ok := readConflicts(tt.out, rules); ok != tt.want {
			t.Errorf("%s: %v, want %v", tt.name, ok, tt.want)
		}
	}
}

func TestSchemaVersion(t *testing.T) {
	for text, want := range map[string]bool{
		schemaFile("2026_01_01_000001", ""): true, "ActiveRecord::Schema.define(version: 7) do\r\nend\r\n": true,
		schemaFile("1", "") + schemaFile("2", ""): false, strings.TrimSuffix(schemaFile("1", ""), "\n"): false,
		schemaFile("1234567890123456789", ""): false, "": false,
	} {
		if _, _, ok := schemaVersion(text); ok != want {
			t.Errorf("%q: %v, want %v", text, ok, want)
		}
	}
}

func TestRunRulesSolve(t *testing.T) {
	b := newGate(t)
	b.sides(schemaFile("1", tables), schemaFile("2", "  z\n"+tables), schemaFile("3", added))
	for text, want := range map[string]int{`{"` + schema + `": "rails-schema"}`: run.OK, "{}": run.Nothing, "nope": run.Error} {
		e := b.env()
		e.Stdin = strings.NewReader(text)
		if code := RunRulesSolve(t.Context(), []string{"git/app", "ours", "theirs"}, e); code != want {
			t.Errorf("with %s: %d, want %d: %s", text, code, want, &b.stderr)
		}
	}
	e := b.env()
	e.Stdin = iotest.ErrReader(os.ErrClosed)
	if code := RunRulesSolve(t.Context(), []string{"git/app", "ours", "theirs"}, e); code != run.Error {
		t.Errorf("without stdin: %d", code)
	}
}

// With a merge rule, a conflict that GitHub sees doesn't hold the car back.
func TestConflictWithARule(t *testing.T) {
	b := newGate(t)
	b.sides(schemaFile("1", tables), schemaFile("2", "  z\n"+tables), schemaFile("3", added))
	b.git("git/app", "push", "-q", "origin", "+ours:main", "+theirs:fix")
	b.head = b.git("git/app", "rev-parse", "theirs")
	b.readyCar(fields{"mergeable": "CONFLICTING"})
	b.notReady(conflicting)
	b.write("settings", strings.Replace(gateSettings, `"trains": {`, `"trains": {"merge_rules": {"db/schema.rb": "rails-schema"}, `, 1))
	b.notReady()
}
