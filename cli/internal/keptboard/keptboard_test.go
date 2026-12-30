package keptboard

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/holtonma/hopper/cli/internal/board"
	"github.com/holtonma/hopper/cli/internal/clock"
	"github.com/holtonma/hopper/cli/internal/config"
	"github.com/holtonma/hopper/cli/internal/files"
	"github.com/holtonma/hopper/cli/internal/run"
)

// kit is a state folder, the repo's mock gh, and a clock the test moves.
type kit struct {
	t           *testing.T
	state, mock string
	vars        map[string]string
	now         time.Time
	stderr      strings.Builder
}

var project = config.Project{Owner: "o", Number: "1"}

func newKit(t *testing.T) *kit {
	t.Helper()
	root := t.TempDir()
	fixtures, err := filepath.Abs("../../../test/fixtures/bin")
	if err != nil {
		t.Fatal(err)
	}
	k := &kit{t: t, state: root + "/state", mock: root + "/gh", now: time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)}
	k.vars = map[string]string{"HOME": root + "/home", "XDG_STATE_HOME": k.state}
	t.Setenv("MOCK_GH_DIR", k.mock)
	t.Setenv("MOCK_GH_LOG", root+"/gh.log")
	t.Setenv("PATH", fixtures+":"+os.Getenv("PATH"))
	k.write(k.mock+"/HopperProject.out", `{"data":{"repositoryOwner":{"projectV2":{"id":"P","title":"Hopper","url":"https://board",
	"fields":{"nodes":[]},"items":{"pageInfo":{"hasNextPage":false,"endCursor":null},"nodes":[
	{"id":"I1","isArchived":false,"content":{"__typename":"Issue","id":"C1","number":1,"title":"T1","url":"u/1","state":"OPEN",
	"repository":{"nameWithOwner":"o/app"},"labels":{"totalCount":0,"nodes":[]},"blockedBy":{"nodes":[]}},
	"queue":{"number":2.0}}]}}}}}`)
	return k
}

func (k *kit) file() string { return k.state + "/hopper/map/board.json" }

func (k *kit) env() run.Env {
	k.stderr.Reset()
	return run.Env{Getenv: func(name string) string { return k.vars[name] }, Stdout: &strings.Builder{}, Stderr: &k.stderr,
		Clock: clock.Clock{Now: func() time.Time { return k.now }, Sleep: func(ctx context.Context, _ time.Duration) error { return ctx.Err() }}}
}

func (k *kit) write(path, text string) {
	k.t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o777); err != nil {
		k.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o666); err != nil {
		k.t.Fatal(err)
	}
}

func (k *kit) load(maxAge int64) (*board.Board, Shown, error) {
	return Load(context.Background(), k.env(), project, maxAge)
}

func TestLoadKeepsTheBoard(t *testing.T) {
	k := newKit(t)
	b, shown, err := k.load(60)
	if err != nil || len(b.Items) != 1 || b.Items[0].Ref != "o/app#1" || !shown.ReadAt.Equal(k.now) || shown.Error != nil {
		t.Fatalf("%v %v %v", b, shown, err)
	}
	// Only its owner can read it, in hopper's state folder, and not in the trains folder.
	info, err := os.Stat(k.file())
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("board.json: %v %v", info, err)
	}
	if dir, err := os.Stat(filepath.Dir(k.file())); err != nil || dir.Mode().Perm() != 0o700 {
		t.Errorf("its folder: %v %v", dir, err)
	}
	if file, _ := File(k.env()); file != k.file() || strings.Contains(file, "/trains") {
		t.Errorf("file %s", file)
	}
	// Kept: GitHub isn't asked again, even when it would fail.
	k.write(k.mock+"/HopperProject.exit", "1")
	k.now = k.now.Add(30 * time.Second)
	if b, _, err := k.load(60); err != nil || len(b.Items) != 1 {
		t.Errorf("kept: %v %v", b, err)
	}
	// Too old: asked again, and the failure comes with the board that was kept.
	k.now = k.now.Add(time.Minute)
	b, shown, err = k.load(60)
	if err != nil || len(b.Items) != 1 || shown.Error != "can't read project 1 of o. Check: hopper doctor" ||
		!shown.ReadAt.Equal(k.now.Add(-90*time.Second)) {
		t.Errorf("failed: %v %v %v", b, shown, err)
	}
	// Kept whatever its age, and the failure is said.
	k.now = k.now.Add(1000 * time.Hour)
	if b, shown, err := Kept(k.env(), project); err != nil || len(b.Items) != 1 || shown.Error == nil {
		t.Errorf("Kept: %v %v %v", b, shown, err)
	}
}

func TestLoadFails(t *testing.T) {
	k := newKit(t)
	k.write(k.mock+"/HopperProject.exit", "1")
	if _, _, err := k.load(60); err == nil || err.Error() != "can't read project 1 of o. Check: hopper doctor" {
		t.Errorf("no board: %v", err)
	}
	k.write(k.file(), `{"owner":"o","project":"1","tried_at":`+strconv.FormatInt(k.now.Unix(), 10)+`,"read_at":null,"error":"","board":null}`+"\n")
	if _, _, err := k.load(60); err == nil {
		t.Error("an empty failure")
	}
	k.write(k.file(), `{"owner":"o","project":"1","tried_at":`+strconv.FormatInt(k.now.Unix(), 10)+`.0,"read_at":1,"error":null,"board":{"items":[],"fields":3}}`+"\n")
	if _, _, err := k.load(60); err == nil || err.Error() != "can't read the board kept in "+k.file()+"; remove it, and run this again." {
		t.Errorf("damaged: %v", err)
	}
	delete(k.vars, "HOME")
	delete(k.vars, "XDG_STATE_HOME")
	if _, _, err := k.load(60); err == nil {
		t.Error("without a state folder")
	}
	if _, _, err := Kept(k.env(), project); err == nil {
		t.Error("Kept without a state folder")
	}
}

func TestKeptNeverAsksGitHub(t *testing.T) {
	k := newKit(t)
	for _, saved := range []string{
		"",
		`{"owner":"o","project":"2","tried_at":1,"read_at":1,"error":null,"board":{"items":[]}}`,
		`nope`,
		`{"owner":"o","project":"1","tried_at":1,"read_at":1,"error":null,"board":{"items":3}}`,
		`{"owner":"o","project":"1","tried_at":"x"}`,
	} {
		if saved != "" {
			k.write(k.file(), saved+"\n")
		}
		if _, _, err := Kept(k.env(), project); err == nil || err.Error() != "no board is kept yet; hopper map --json reads one" {
			t.Errorf("%s: %v", saved, err)
		}
	}
	if text, _ := os.ReadFile(filepath.Join(filepath.Dir(k.mock), "gh.log")); len(text) != 0 {
		t.Errorf("GitHub was asked: %s", text)
	}
	k.write(k.file(), `{"owner":"o","project":"1","tried_at":1,"read_at":1,"error":"down","board":null}`+"\n")
	if _, _, err := Kept(k.env(), project); err == nil || err.Error() != "down" {
		t.Errorf("a failure kept: %v", err)
	}
}

func TestNotSaved(t *testing.T) {
	k := newKit(t)
	publishPrivate = func(string, string) error { return errors.New("no") }
	t.Cleanup(func() { publishPrivate = files.PublishPrivate })
	if _, _, err := k.load(60); err != nil {
		t.Fatal(err)
	}
	if k.stderr.String() != "hopper: couldn't save the board in "+k.file()+", so every snapshot reads it from GitHub.\n" {
		t.Errorf("not saved: %q", k.stderr.String())
	}
}

func TestNumber(t *testing.T) {
	k := newKit(t)
	for _, tried := range []string{"1", "1.5", `"x"`} {
		k.write(k.file(), `{"owner":"o","project":"1","tried_at":`+tried+`,"read_at":1,"error":null,"board":{"items":[]}}`+"\n")
		_, _, err := Kept(k.env(), project)
		if (tried == `"x"`) != (err != nil) {
			t.Errorf("tried_at %s: %v", tried, err)
		}
	}
	if n, ok := number(nil, "x"); n != 0 || ok {
		t.Error("no object, no number")
	}
}
