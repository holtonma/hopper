package train

import (
	"testing"

	"github.com/holtonma/hopper/cli/internal/run"
)

func TestNote(t *testing.T) {
	b := newBox(t)
	dir, env := b.home()
	const usage = "hopper: usage: hopper train note OWNER/REPO [\"TEXT\" | --done N]\n"
	b.does(env(), run.Usage, "", usage, "note")
	b.does(env(), run.Usage, "", usage, "note", "app")
	const none = "hopper: o/app has no trains; the owner turns them on with hopper train enable o/app.\n"
	b.does(env(), run.Error, "", none, "note", "O/App")
	b.does(env(), run.Error, "", none, "note", "o/app", "text")
	b.write(app+"/enabled", "main\n")
	b.does(env(), run.Nothing, "", "hopper: no notes for o/app.\n", "note", "o/app")
	b.does(env(), run.OK, "note 1: one\n", "", "note", "O/App", "one")
	b.does(env(), run.OK, "note 2: --help\n", "", "note", "o/app", "--", "--help")
	b.does(env(), run.OK, "1. one (2027-01-06T10:00:00Z)\n2. --help (2027-01-06T10:00:00Z)\n", "", "note", "o/app")
	b.does(env(), run.Nothing, "", "hopper: there is no open note 3; hopper train note o/app lists them.\n", "note", "o/app", "--done", "3")
	b.write(app+"/notes.json", "nope")
	b.does(env(), run.Error, "", "hopper: the notes in "+dir+"/"+app+"/notes.json are damaged; fix the file or move it away.\n", "note", "o/app")
	nowhere := env()
	nowhere.Getenv = func(string) string { return "" }
	b.does(nowhere, run.Error, "", "hopper: neither XDG_STATE_HOME nor HOME is set, so there is no place for hopper's state; set HOME.\n", "note", "o/app")
}
