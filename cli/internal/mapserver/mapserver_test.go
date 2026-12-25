package mapserver

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/holtonma/hopper/cli/internal/run"
)

// box is a checkout with a map/ folder, a state folder, and a fake go on PATH that logs and builds a script.
type box struct {
	t                   *testing.T
	home, dir, bin, log string
	stdout, stderr      strings.Builder
}

func newBox(t *testing.T) *box {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	b := &box{t: t, home: root + "/checkout", dir: root + "/state/hopper/map", bin: root + "/bin", log: root + "/go.log"}
	b.write(b.home+"/map/main.go", "package main\n")
	b.write(b.bin+"/go", `#!/bin/sh
echo "go $*" >>`+b.log+`
[ ! -e `+b.log+`.broken ] || { echo broken >&2; exit 1; }
echo built
while [ "$1" != -o ]; do shift; done
printf '#!/bin/sh\n' >"$2"
chmod +x "$2"
`)
	if err := os.Chmod(b.bin+"/go", 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", b.bin+":"+os.Getenv("PATH"))
	old := time.Now().Add(-time.Hour)
	for _, p := range []string{b.home + "/map/main.go", b.home + "/map"} {
		if err := os.Chtimes(p, old, old); err != nil {
			t.Fatal(err)
		}
	}
	return b
}

func (b *box) write(path, text string) {
	b.t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o777); err != nil {
		b.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o666); err != nil {
		b.t.Fatal(err)
	}
}

func (b *box) env() run.Env {
	vars := map[string]string{"XDG_STATE_HOME": filepath.Dir(filepath.Dir(b.dir))}
	return run.Env{Getenv: func(k string) string { return vars[k] }, Stdout: &b.stdout, Stderr: &b.stderr}
}

func (b *box) builds() int {
	text, _ := os.ReadFile(b.log)
	return strings.Count(string(text), "go build")
}

func TestDir(t *testing.T) {
	dir, err := Dir(run.Env{Getenv: func(k string) string { return map[string]string{"HOME": "/h"}[k] }})
	if dir != "/h/.local/state/hopper/map" || err != nil {
		t.Errorf("Dir = %q, %v", dir, err)
	}
	if _, err := Dir(run.Env{Getenv: func(string) string { return "" }}); err == nil {
		t.Error("no HOME must be an error")
	}
}

func TestBuild(t *testing.T) {
	b := newBox(t)
	ctx := context.Background()
	if !Outdated(b.home, b.dir) {
		t.Fatal("nothing built must be outdated")
	}
	if err := Build(ctx, b.env(), b.home, b.dir); err != nil {
		t.Fatal(err)
	}
	if b.builds() != 1 || Outdated(b.home, b.dir) {
		t.Fatalf("builds = %d, outdated = %v", b.builds(), Outdated(b.home, b.dir))
	}
	if !strings.Contains(b.stderr.String(), "hopper: building the map.") || b.stdout.String() != "built\n" {
		t.Errorf("stdout %q, stderr %q", &b.stdout, &b.stderr)
	}
	log, _ := os.ReadFile(b.log)
	if want := "go build -C " + b.home + "/map -trimpath -buildvcs=false -o " + Binary(b.dir) + ".new."; !strings.HasPrefix(string(log), want) {
		t.Errorf("go got %q, want it to start with %q", log, want)
	}
	src, _ := os.ReadFile(Binary(b.dir) + ".src")
	if string(src) != b.home+"\n" {
		t.Errorf(".src = %q", src)
	}
	entries, _ := os.ReadDir(b.dir)
	if len(entries) != 2 {
		t.Errorf("left %v", entries)
	}
	// Built: nothing to do, until map/ changes or the server is another checkout's.
	if err := Build(ctx, b.env(), b.home, b.dir); err != nil || b.builds() != 1 {
		t.Errorf("a second build: %v, %d", err, b.builds())
	}
	b.write(b.home+"/map/new.go", "package main\n")
	if !Outdated(b.home, b.dir) {
		t.Error("a newer file must make it outdated")
	}
	if !Outdated(b.home+"x", b.dir) {
		t.Error("another checkout's server must be outdated")
	}
	// A failed build keeps the old server and leaves nothing.
	b.write(b.log+".broken", "")
	err := Build(ctx, b.env(), b.home, b.dir)
	if err == nil || err.Error() != "couldn't build the map (see above); fix that and run hopper map again." {
		t.Errorf("a failed build: %v", err)
	}
	if entries, _ := os.ReadDir(b.dir); len(entries) != 2 {
		t.Errorf("a failed build left %v", entries)
	}
}

func TestBuildFails(t *testing.T) {
	b := newBox(t)
	b.write(b.dir, "") // a file where the folder goes
	if err := Build(context.Background(), b.env(), b.home, b.dir); err == nil || err.Error() != "can't write in "+b.dir+"." {
		t.Errorf("a state folder that is a file: %v", err)
	}
	// The server can't be put in place: a folder is in its way.
	b = newBox(t)
	if err := os.MkdirAll(Binary(b.dir)+"/x", 0o777); err != nil {
		t.Fatal(err)
	}
	if err := Build(context.Background(), b.env(), b.home, b.dir); err == nil || err.Error() != "couldn't put the map's server in "+Binary(b.dir)+"." {
		t.Errorf("a folder in the server's place: %v", err)
	}
	// The checkout's name can't be dropped: a folder that isn't empty is in its way.
	b = newBox(t)
	if err := os.MkdirAll(Binary(b.dir)+".src/x", 0o777); err != nil {
		t.Fatal(err)
	}
	if err := Build(context.Background(), b.env(), b.home, b.dir); err == nil || err.Error() != "couldn't put the map's server in "+Binary(b.dir)+"." {
		t.Errorf("a folder in the .src file's place: %v", err)
	}
	b = newBox(t)
	t.Setenv("PATH", "/nowhere")
	err := Build(context.Background(), b.env(), b.home, b.dir)
	if err == nil || !strings.HasPrefix(err.Error(), "the map needs Go") {
		t.Errorf("without go: %v", err)
	}
}
