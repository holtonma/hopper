package setup

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/holtonma/hopper/cli/internal/run"
)

// desk is a HOME, a state folder and the repo's own mock gh (test/fixtures/bin/gh) on PATH, which answers
// by GraphQL operation name from files and logs every call.
type desk struct {
	t               *testing.T
	home, mock, log string
	vars            map[string]string
	stdout, stderr  strings.Builder
}

func newDesk(t *testing.T) *desk {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	fixtures, err := filepath.Abs("../../../test/fixtures/bin")
	if err != nil {
		t.Fatal(err)
	}
	d := &desk{t: t, home: root + "/home", mock: root + "/gh", log: root + "/gh.log"}
	d.vars = map[string]string{"HOME": d.home, "MOCK_GH_DIR": d.mock, "MOCK_GH_LOG": d.log,
		"HOPPER_HOME": root + "/checkout"}
	for _, name := range []string{"MOCK_GH_DIR", "MOCK_GH_LOG"} { // the mock is another process
		t.Setenv(name, d.vars[name])
	}
	t.Setenv("PATH", fixtures+":"+os.Getenv("PATH"))
	d.answer("auth-status.err", "github.com\n  - Token scopes: 'project', 'repo'\n")
	d.write(root+"/checkout/map/main.go", "package main\n")
	return d
}

func (d *desk) write(path, text string) {
	d.t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o777); err != nil {
		d.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o666); err != nil {
		d.t.Fatal(err)
	}
}

func (d *desk) answer(file, text string) { d.write(d.mock+"/"+file, text) }

func (d *desk) config(text string) { d.write(d.home+"/.config/hopper/config", text) }

const (
	priority = `{"id":"F_PRI","name":"Priority","dataType":"SINGLE_SELECT","options":[
	{"id":"o_p0","name":"P0","color":"RED","description":""},{"id":"o_p1","name":"P1","color":"ORANGE","description":""},
	{"id":"o_p2","name":"P2","color":"YELLOW","description":""},{"id":"o_p3","name":"P3","color":"GRAY","description":""}]}`
	status = `{"id":"F_ST","name":"Status","dataType":"SINGLE_SELECT","options":[
	{"id":"o_todo","name":"Todo","color":"GRAY","description":""},{"id":"o_prog","name":"In Progress","color":"YELLOW","description":""},
	{"id":"o_need","name":"Needs you","color":"RED","description":""},{"id":"o_rev","name":"In review","color":"BLUE","description":""},
	{"id":"o_done","name":"Done","color":"GREEN","description":""}]}`
	queue = `{"id":"F_Q","name":"Queue","dataType":"NUMBER"}`
)

// project answers the board read with these fields and no items.
func (d *desk) project(fields ...string) {
	d.answer("HopperProject.out", `{"data":{"repositoryOwner":{"projectV2":{"id":"PROJ","title":"Hopper",
	"url":"https://github.com/users/o/projects/1","fields":{"nodes":[`+strings.Join(append(fields, "{}"), ",")+`]},
	"items":{"pageInfo":{"hasNextPage":false,"endCursor":null},"nodes":[]}}}}}`)
}

func (d *desk) env() run.Env {
	d.stdout.Reset()
	d.stderr.Reset()
	return run.Env{Getenv: func(k string) string { return d.vars[k] }, Stdout: &d.stdout, Stderr: &d.stderr}
}

func (d *desk) calls() string {
	text, _ := os.ReadFile(d.log)
	return string(text)
}

func (d *desk) want(code, got int, stdout, stderr string) {
	d.t.Helper()
	if got != code || d.stdout.String() != stdout || d.stderr.String() != stderr {
		d.t.Errorf("exit %d\nstdout %q\nstderr %q\nwant %d\nstdout %q\nstderr %q", got, &d.stdout, &d.stderr, code, stdout, stderr)
	}
}

func (d *desk) init(args ...string) int { return RunInit(context.Background(), args, d.env()) }

func TestInitFindsTheProject(t *testing.T) {
	d := newDesk(t)
	d.config("# mine\nowner=x\nproject=9\nbin=/b\n")
	d.answer("HopperOwner.out", `{"data":{"repositoryOwner":{"id":"U","projectsV2":{"nodes":[
	{"number":7,"title":"Hopper"},{"number":3,"title":"Hopper"},{"number":2,"title":"Other"}]}}}}`)
	d.project(priority, status, queue)
	file := d.home + "/.config/hopper/config"
	d.want(0, d.init("--owner", "o"), `found project "Hopper" (#3) of o
ready: https://github.com/users/o/projects/1
config: `+file+"\n", "")
	if text, _ := os.ReadFile(file); string(text) != "# mine\nbin=/b\nowner=o\nproject=3\n" {
		t.Errorf("config = %q", text)
	}
	if strings.Contains(d.calls(), "HopperCreate") || strings.Contains(d.calls(), "HopperUpdate") {
		t.Errorf("wrote to GitHub:\n%s", d.calls())
	}
}

func TestInitCreatesWhatIsMissing(t *testing.T) {
	d := newDesk(t)
	d.answer("HopperViewer.out", `{"data":{"viewer":{"login":"me"}}}`)
	d.answer("HopperOwner.out", `{"data":{"repositoryOwner":{"id":"U","projectsV2":{"nodes":[]}}}}`)
	d.answer("HopperCreateProject.out", `{"data":{"createProjectV2":{"projectV2":{"number":4}}}}`)
	d.project(`{"id":"F_ST","name":"Status","dataType":"SINGLE_SELECT","options":[
	{"id":"o_todo","name":"todo","color":"GRAY","description":"mine"}]}`)
	d.want(0, d.init("--title", "Q"), `created project "Q" (#4) for me
created field Priority
added to Status: In progress, Needs you, In review, Done
created field Queue
ready: https://github.com/users/o/projects/1
config: `+d.home+"/.config/hopper/config\n", "")
	calls := d.calls()
	for _, want := range []string{
		`input={"query":"HopperCreateField","variables":{"project":"PROJ","name":"Priority","type":"SINGLE_SELECT","options":[{"name":"P0","color":"RED","description":"Drop everything"}`,
		`input={"query":"HopperUpdateOptions","variables":{"field":"F_ST","options":[{"id":"o_todo","name":"todo","color":"GRAY","description":"mine"},{"name":"In progress","color":"YELLOW","description":""}`,
		`input={"query":"HopperCreateField","variables":{"project":"PROJ","name":"Queue","type":"NUMBER","options":null}}`, // as the shell sent it
		"arg=ownerId=U\n", "arg=title=Q\n",
	} {
		if !strings.Contains(calls, want) {
			t.Errorf("no %s in\n%s", want, calls)
		}
	}
}

// A line that another hopper writes into the config while init asks GitHub stays (#347 audit).
func TestInitKeepsWhatWasWrittenMeanwhile(t *testing.T) {
	d := newDesk(t)
	file := d.home + "/.config/hopper/config"
	d.config("owner=x\n")
	d.answer("HopperOwner.sh", "#!/bin/sh\nprintf 'owner=x\\nbin=/b\\n' >'"+file+"'\n"+
		`echo '{"data":{"repositoryOwner":{"id":"U","projectsV2":{"nodes":[{"number":3,"title":"Hopper"}]}}}}'`+"\n")
	d.project(priority, status, queue)
	if code := d.init("--owner", "o"); code != 0 {
		t.Fatalf("init: %d %s", code, &d.stderr)
	}
	if text, _ := os.ReadFile(file); string(text) != "bin=/b\nowner=o\nproject=3\n" {
		t.Errorf("config = %q", text)
	}
}

func TestInitStops(t *testing.T) {
	d := newDesk(t)
	for _, c := range []struct {
		args   []string
		code   int
		stderr string
	}{
		{[]string{"--owner"}, 2, "hopper: --owner needs a value.\n"},
		{[]string{"--title", ""}, 2, "hopper: --title can't be empty.\n"},
		{[]string{"-x"}, 2, "hopper: unknown option for init: -x (see hopper init --help)\n"},
		{nil, 1, "hopper: can't find the GitHub user or organization null.\n"}, // the shell's jq said null too
		{[]string{"--owner", "o"}, 1, "hopper: can't find the GitHub user or organization o.\n"},
	} {
		d.want(c.code, d.init(c.args...), "", c.stderr)
	}
	d.answer("HopperViewer.exit", "1")
	d.want(1, d.init(), "", "hopper: can't tell who you are on GitHub. Pass --owner.\n")
	// An owner without an ID, a project that can't be made, then one whose fields hopper can't use.
	d.answer("HopperOwner.out", `{"data":{"repositoryOwner":{"projectsV2":{"nodes":[]}}}}`)
	d.want(1, d.init("--owner", "o"), "", "hopper: can't find the GitHub user or organization o.\n")
	d.answer("HopperOwner.out", `{"data":{"repositoryOwner":{"id":"U","projectsV2":{"nodes":[]}}}}`)
	d.want(1, d.init("--owner", "o"), "", "hopper: couldn't create the project \"Hopper\" for o.\n")
	d.answer("HopperOwner.out", `{"data":{"repositoryOwner":{"id":"U","projectsV2":{"nodes":[{"number":1,"title":"Hopper"}]}}}}`)
	d.answer("HopperProject.out", `{"data":{}}`)
	d.want(1, d.init("--owner", "o"), "found project \"Hopper\" (#1) of o\n",
		"hopper: project 1 of o was not found. Check: hopper doctor\n")
	d.project(`{"id":"F","name":"Priority","dataType":"TEXT"}`, `{"id":"G","name":"Queue","dataType":"TEXT"}`, status)
	d.want(1, d.init("--owner", "o"), "found project \"Hopper\" (#1) of o\n", `hopper: The Priority field is TEXT, but Hopper needs SINGLE_SELECT. Rename or delete it in the project settings, then run hopper init again.
The Queue field is TEXT, but Hopper needs NUMBER. Rename or delete it in the project settings, then run hopper init again. Nothing was changed.
`)
	// Writes that fail.
	d.project(status, queue)
	d.answer("HopperCreateField.exit", "1")
	d.want(1, d.init("--owner", "o"), "found project \"Hopper\" (#1) of o\n", "hopper: couldn't create the Priority field.\n")
	d.project(priority, `{"id":"F_ST","name":"Status","dataType":"SINGLE_SELECT","options":[]}`, queue)
	d.answer("HopperUpdateOptions.exit", "1")
	d.want(1, d.init("--owner", "o"), "found project \"Hopper\" (#1) of o\n", "hopper: couldn't add options to the Status field.\n")
	// A config that can't be written.
	d.project(priority, status, queue)
	d.write(d.home+"/.config/hopper/config/x", "")
	if code := d.init("--owner", "o"); code != 1 || !strings.Contains(d.stderr.String(), "hopper: ") {
		t.Errorf("an unwritable config: %d %q", code, &d.stderr)
	}
}

func TestInitNeedsAuth(t *testing.T) {
	d := newDesk(t)
	d.answer("auth-status.err", "github.com\n  - Token scopes: 'repo'\n")
	if code := d.init(); code != 1 || !strings.Contains(d.stderr.String(), "project") {
		t.Errorf("without the project scope: %d %q", code, &d.stderr)
	}
	t.Setenv("PATH", "/nowhere")
	d.want(1, d.init(), "", "hopper: jq is needed (brew install jq, or apt install jq).\n")
}
