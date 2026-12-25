package setup

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"

	"github.com/holtonma/hopper/cli/internal/run"
)

func (d *desk) doctor(trains TrainCheck, args ...string) int {
	return RunDoctor(context.Background(), args, d.env(), trains)
}

func noTrains(context.Context, string, run.Env) int { return run.OK }

func TestDoctor(t *testing.T) {
	d := newDesk(t)
	d.want(2, d.doctor(noTrains, "x"), "", "hopper: doctor takes no arguments.\n")
	// No config yet.
	file := d.home + "/.config/hopper/config"
	if code := d.doctor(noTrains); code != 1 || !strings.HasSuffix(d.stdout.String(),
		"ok       events and trains (built)\nok       gh auth (project scope)\nproblem  no project configured in "+file+". Run: hopper init\n") {
		t.Errorf("no config: %d %q", code, &d.stdout)
	}
	if !strings.HasPrefix(d.stdout.String(), "ok       gh\nok       jq\nok       map (hopper map builds it)\n") {
		t.Errorf("the tools: %q", &d.stdout)
	}
	d.config("owner=o\nproject=1\n")
	d.answer("HopperProject.exit", "1")
	d.want(1, d.doctor(noTrains), strings.Join([]string{"ok       gh", "ok       jq", "ok       map (hopper map builds it)",
		"ok       events and trains (built)", "ok       gh auth (project scope)", "ok       config: o project 1",
		"problem  can't read project 1 of o. Run: hopper init", ""}, "\n"), "")
	d.answer("HopperProject.exit", "0")
	d.project(priority, status)
	if code := d.doctor(noTrains); code != 1 || !strings.HasSuffix(d.stdout.String(),
		"ok       project: https://github.com/users/o/projects/1 (0 items)\nproblem  fields need setting up: Queue. Run: hopper init\n") {
		t.Errorf("a field missing: %d %q", code, &d.stdout)
	}
	d.project(priority, status, `{"id":"G","name":"Queue","dataType":"TEXT"}`)
	if code := d.doctor(noTrains); code != 1 || !strings.Contains(d.stdout.String(), "problem  The Queue field is TEXT") {
		t.Errorf("a field of the wrong type: %d %q", code, &d.stdout)
	}
	// All good, and a repo with trains whose settings can't be read; the map built.
	d.project(priority, status, queue)
	state := d.home + "/.local/state/hopper"
	for _, repo := range []string{"o/app", "o/web"} {
		d.write(state+"/trains/"+repo+"/enabled", "")
	}
	checked := []string{}
	trains := func(_ context.Context, repo string, env run.Env) int {
		checked = append(checked, repo)
		if repo == "o/web" {
			return run.Error
		}
		say(env, "ok       o/app: GitHub requires its CI checks")
		return run.OK
	}
	d.write(state+"/map/hopper-map", "")
	if err := os.Chmod(state+"/map/hopper-map", 0o755); err != nil {
		t.Fatal(err)
	}
	d.write(state+"/map/hopper-map.src", d.vars["HOPPER_HOME"]+"\n")
	if code := d.doctor(trains); code != 0 || !strings.HasSuffix(d.stdout.String(), `ok       fields: Priority, Status, Queue
ok       o/app: GitHub requires its CI checks
warning  o/web: couldn't read its train settings, so not checked whether GitHub requires its CI checks. Run: hopper train check o/web
`) || !strings.Contains(d.stdout.String(), "ok       map (built)\n") {
		t.Errorf("all good: %d %q", code, &d.stdout)
	}
	if strings.Join(checked, " ") != "o/app o/web" {
		t.Errorf("checked %v", checked)
	}
	// Without the project scope, and a config that can't be read.
	d.answer("auth-status.err", "github.com\n  - Token scopes: 'repo'\n")
	if code := d.doctor(noTrains); code != 1 || !strings.Contains(d.stdout.String(), "problem  ") {
		t.Errorf("no project scope: %d %q", code, &d.stdout)
	}
	d.config("owner=o\nproject=x\n")
	if code := d.doctor(noTrains); code != 1 || d.stderr.String() == "" {
		t.Errorf("a bad project number: %d %q", code, &d.stderr)
	}
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	d.write(file+"/x", "")
	if code := d.doctor(noTrains); code != 1 || d.stderr.String() == "" {
		t.Errorf("a config that is a folder: %d %q", code, &d.stderr)
	}
}

// only is a folder for PATH with links to these programs alone.
func only(t *testing.T, tools ...string) string {
	t.Helper()
	bin := t.TempDir()
	for _, tool := range tools {
		path, err := exec.LookPath(tool)
		if err != nil {
			t.Skip(tool + " isn't here")
		}
		if err := os.Symlink(path, bin+"/"+tool); err != nil {
			t.Fatal(err)
		}
	}
	return bin
}

func TestDoctorWithoutTools(t *testing.T) {
	d := newDesk(t)
	fixtures := strings.SplitN(os.Getenv("PATH"), ":", 2)[0]
	t.Setenv("PATH", fixtures+":"+only(t, "jq", "bash", "cat", "sed", "grep", "tr", "head", "mkdir", "printf"))
	if code := d.doctor(noTrains); code != 1 || !strings.Contains(d.stdout.String(), "note     hopper map needs Go (brew install go, or https://go.dev/dl)\n") {
		t.Errorf("without go: %d %q", code, &d.stdout)
	}
	t.Setenv("PATH", "/nowhere")
	d.want(1, d.doctor(noTrains), "", "hopper: jq is needed (brew install jq, or apt install jq).\n")
	t.Setenv("PATH", only(t, "jq"))
	d.want(1, d.doctor(noTrains), "", "hopper: gh is needed (https://cli.github.com).\n")
}

func (d *desk) skill(args ...string) int { return RunSkill(context.Background(), args, d.env()) }

func TestSkill(t *testing.T) {
	d := newDesk(t)
	home := d.vars["HOPPER_HOME"]
	d.want(2, d.skill("--link"), "", "hopper: unknown option for install-skill: --link\n")
	d.want(1, d.skill(), "", "hopper: the skill isn't in this install: "+home+"/skill/hopper/SKILL.md is missing.\n")
	d.write(home+"/skill/hopper/SKILL.md", "skill\n")
	d.write(home+"/skill/hopper/parts/a.md", "a\n")
	if err := os.Symlink("a.md", home+"/skill/hopper/parts/b.md"); err != nil {
		t.Fatal(err)
	}
	src, dest := home+"/skill/hopper", d.home+"/.claude/skills/hopper"
	d.want(0, d.skill(), "linked "+dest+" -> "+src+"\n", "")
	d.want(0, d.skill(), "already installed: "+dest+" -> "+src+"\n", "")
	if text, _ := os.ReadFile(d.home + "/.config/hopper/config"); string(text) != "bin="+home+"/bin/hopper\n" {
		t.Errorf("config = %q", text)
	}
	d.want(0, d.skill("--copy"), "copied the skill to "+dest+"\n", "")
	if text, _ := os.ReadFile(dest + "/parts/a.md"); string(text) != "a\n" {
		t.Errorf("the copy has %q", text)
	}
	if target, _ := os.Readlink(dest + "/parts/b.md"); target != "a.md" {
		t.Errorf("the link in the copy goes to %q", target)
	}
	d.want(0, d.skill("--copy"), "copied the skill to "+dest+"\n", "")
	d.want(0, d.skill(), "linked "+dest+" -> "+src+"\n", "")
	// What it didn't install, it leaves.
	if err := os.Remove(dest); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(d.home, dest); err != nil {
		t.Fatal(err)
	}
	d.want(1, d.skill(), "", "hopper: "+dest+" links somewhere else. Remove it first if it's an old Hopper skill.\n")
	if err := os.Remove(dest); err != nil {
		t.Fatal(err)
	}
	d.write(dest+"/SKILL.md", "another\n")
	d.want(1, d.skill(), "", "hopper: a different skill is already at "+dest+". Move it away first.\n")
	// CLAUDE_CONFIG_DIR, and a config that can't be written.
	d.vars["CLAUDE_CONFIG_DIR"] = d.home + "/claude"
	if err := os.Remove(d.home + "/.config/hopper/config"); err != nil {
		t.Fatal(err)
	}
	d.write(d.home+"/.config/hopper/config/x", "")
	d.want(0, d.skill(), "linked "+d.home+"/claude/skills/hopper -> "+src+"\n",
		"hopper: couldn't record hopper's path in "+d.home+"/.config/hopper/config; the plugin's guard will look on PATH.\n")
	// A skills folder that can't be made.
	d.vars["CLAUDE_CONFIG_DIR"] = d.home + "/file"
	d.write(d.home+"/file", "")
	if code := d.skill(); code != 1 || !strings.HasSuffix(d.stderr.String(), "hopper: can't create "+d.home+"/file/skills\n") {
		t.Errorf("a skills folder under a file: %d %q", code, &d.stderr)
	}
}

func TestCopyTree(t *testing.T) {
	dir := t.TempDir()
	if err := copyTree(dir+"/none", dir+"/to"); err == nil {
		t.Error("a missing folder must fail")
	}
	if err := os.Mkdir(dir+"/from", 0o777); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(dir+"/from/pipe", 0o600); err != nil {
		t.Skip(err)
	}
	if err := copyTree(dir+"/from", dir+"/to"); err == nil || !strings.Contains(err.Error(), "neither a file") {
		t.Errorf("a named pipe: %v", err)
	}
	if err := copyFile(dir+"/none", dir+"/x", 0o600); err == nil {
		t.Error("a missing file must fail")
	}
}
