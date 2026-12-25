package train

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/holtonma/hopper/cli/internal/jsontext"
	"github.com/holtonma/hopper/cli/internal/run"
)

func carsJSON(heads ...string) string {
	cars := []string{}
	for i, head := range heads {
		cars = append(cars, fmt.Sprintf(`{"pr": "o/app#%d", "head": %q}`, i+1, head))
	}
	return "[" + strings.Join(cars, ",") + "]"
}

func TestTrainTests(t *testing.T) {
	const (
		withSetup = `{"trains": {}, "setup": [["deps"]], "tests": [["check"]]}`
		noSetup   = `{"trains": {"reuse_checks": true}, "tests": [["check"]]}`
		both      = `{"run":[["deps"],["check"]],"reused":null}`
	)
	b := newGate(t)
	b.git("git/app", "switch", "-q", "main")
	b.git("git/app", "merge", "-q", "--no-ff", "-m", "Train", b.head)
	tree := b.git("git/app", "rev-parse", "HEAD^{tree}")
	same := func(commands string, tests bool) string {
		return fmt.Sprintf(`{"run":%s,"reused":{"pr":"o/app#1","head":"%s","tree":"%s","tests":%t,"ci":false}}`, commands, b.head, tree, tests)
	}
	check := func(name, base, cars, settings, want, note string) {
		t.Helper()
		b.stdout.Reset()
		b.stderr.Reset()
		var riders []riding
		if err := json.Unmarshal([]byte(cars), &riders); err != nil {
			t.Fatal(err)
		}
		commands, reused := testsToRun(t.Context(), b.env(), b.dir+"/git/app", base, riders, jsontext.ParseObject([]byte(settings)))
		var o jsontext.Object
		o.Set("run", commands)
		o.Set("reused", nil)
		if reused != nil {
			o.Set("reused", reused)
		}
		if got := jsontext.Compact(&o); got != want || !strings.Contains(b.stderr.String(), note) || note == "" && b.stderr.Len() > 0 {
			t.Errorf("%s = %s%s, want %s", name, got, &b.stderr, want)
		}
	}
	one := carsJSON(b.head)
	check("the same tree", b.base, one, withSetup, same(`[["deps"]]`, true), "")
	check("an empty setup", b.base, one, `{"setup": [], "tests": [["check"]]}`, same(`[]`, true), "")
	check("without setup", b.base, one, noSetup, same(`[["check"]]`, false), "")
	check("turned off", b.base, one, `{"trains": {"reuse_checks": false}, "setup": [["deps"]], "tests": [["check"]]}`, both, "")
	check("two cars", b.base, carsJSON(b.head, b.head), withSetup, both, "")
	check("no car", b.base, "[]", withSetup, both, "")
	check("an unknown head", b.base, carsJSON(strings.Repeat("0", 40)), withSetup, both, "couldn't compare the train with its car")
	check("no head", b.base, carsJSON("--x"), withSetup, both, "isn't a commit")

	// The default branch got a change and its revert, which the car doesn't have: its CI didn't see this tree alone.
	b.git("git/app", "switch", "-q", "--detach", b.base)
	b.commit("b.txt", "1\n")
	b.git("git/app", "revert", "--no-edit", "HEAD")
	moved := b.git("git/app", "rev-parse", "HEAD")
	b.git("git/app", "merge", "-q", "--no-ff", "-m", "Train", b.head)
	if got := b.git("git/app", "rev-parse", "HEAD^{tree}"); got != tree {
		t.Fatalf("the tree is %s, want %s", got, tree)
	}
	check("a base that the car lacks", moved, one, withSetup, both, "")
	b.commit("b.txt", "1\n")
	check("one more file", b.base, one, withSetup, both, "")
}

func TestReuseCI(t *testing.T) {
	b := newGate(t)
	b.git("git/app", "switch", "-q", "main")
	b.git("git/app", "merge", "-q", "--no-ff", "-m", "Train", b.head)
	release := b.git("git/app", "rev-parse", "HEAD")
	other := b.commit("b.txt", "1\n")
	const id = "20270106-1"
	state := func(release, cars, record string) {
		b.write(app+"/runs/"+id+"/state.json", fmt.Sprintf(`{"default_branch": "main", "worktree": "%s/git/app",
			"release": {"pr": 9, "head": %q}, "cars": %s, "checks_reused": %s}`, b.dir, release, cars, record))
	}
	check := func(name, want, note string) {
		t.Helper()
		b.stdout.Reset()
		b.stderr.Reset()
		code := RunReuseCI(t.Context(), []string{"O/App", id}, b.env())
		if code != run.OK || b.stdout.String() != want || !strings.Contains(b.stderr.String(), note) || note == "" && b.stderr.Len() > 0 {
			t.Errorf("%s = %d, %q, %s", name, code, &b.stdout, &b.stderr)
		}
	}
	one, record := carsJSON(b.head), fmt.Sprintf(`{"head": %q}`, b.head)
	check("no state", "", "can't read the train's state")
	b.write(app+"/runs/"+id+"/state.json", "{")
	check("a broken state", "", "can't read the train's state")

	state(release, one, record)
	check("a ruleset's check", "", "GitHub requires checks on main (test)")
	b.write("rules", "[]")
	check("nothing required", "yes\n", "")
	b.write("classic", `{"protection": {"enabled": true, "required_status_checks": {"contexts": ["lint"], "checks": [{"context": "lint"}]}}}`)
	check("a protected branch", "", "GitHub requires checks on main (lint)")
	b.write("classic", "{}")
	check("unknown protection", "", "can't read GitHub's protection of main")
	b.write("rules", "{}")
	check("unknown rules", "", "can't read GitHub's rules for main")
	b.write("rules", "[]")
	b.write("classic", `{"protection": {"enabled": false}}`)

	state(release, one, "null")
	check("no record", "", "")
	state(release, one, `{"head": "x"}`)
	check("the record of another head", "", "")
	state(release, carsJSON(b.head, b.head), record)
	check("two cars", "", "")
	state(other, one, record)
	check("another tree", "", "")
	state("HEAD", one, record)
	check("no commit", "", "isn't a commit")
	state(release, one, fmt.Sprintf(`{"head": %q, "ci": true, "ci_refused": true}`, b.head))
	check("a refused merge", "", "GitHub refused to merge it without them")

	if code := RunReuseCI(t.Context(), []string{"o/app", "../x"}, b.env()); code != run.Usage {
		t.Errorf("a wrong ID = %d", code)
	}
	if code := RunReuseCI(t.Context(), []string{"o/app", id}, b.box.env()); code != run.Error {
		t.Errorf("without HOME = %d", code)
	}
}
