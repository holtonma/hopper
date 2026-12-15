package lanes

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func read(t *testing.T, file string) string {
	t.Helper()
	text, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	return string(text)
}

func TestRecords(t *testing.T) {
	e, stderr, state := env(t, map[string]string{"REX_BLOCK": "block:9", "REX_PAIR_LANE": "1"})
	r := NewRecords(e)
	dir := filepath.Join(state, "hopper/lanes/o/app")
	r.Set(t.Context(), "O/App#1", "lane-1")
	if got, want := read(t, filepath.Join(dir, "1.json")),
		`{"lane":"lane-1","ref":"O/App#1","claimed_at":"2026-12-14T15:04:05Z","block":"block:9"}`+"\n"; got != want {
		t.Errorf("record = %q, want %q", got, want)
	}
	// For another lane: no pane. The same lane's other record goes; another lane's stays.
	r.Set(t.Context(), "o/app#2", "lane-2")
	if got := read(t, filepath.Join(dir, "2.json")); !strings.Contains(got, `"block":null`) {
		t.Errorf("record 2 = %q", got)
	}
	if err := os.WriteFile(filepath.Join(dir, "5.json"), []byte("not json"), 0o666); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "6.json"), []byte(`["x"]`), 0o666); err != nil {
		t.Fatal(err)
	}
	r.Set(t.Context(), "o/app#3", "lane-1")
	for file, want := range map[string]bool{"1.json": false, "2.json": true, "3.json": true, "5.json": true, "6.json": true} {
		if exists(filepath.Join(dir, file)) != want {
			t.Errorf("%s there: %t, want %t", file, !want, want)
		}
	}
	// Without a lane's name, nothing else goes.
	r.Set(t.Context(), "o/app#4", "")
	if got := read(t, filepath.Join(dir, "4.json")); !strings.HasPrefix(got, `{"lane":null,"ref":"o/app#4"`) {
		t.Errorf("record 4 = %q", got)
	}
	for ref, want := range map[string]string{"o/app#2": "lane-2", "o/app#3": "lane-1", "o/app#4": "", "o/app#5": "", "o/app#6": "", "o/app#7": ""} {
		if got := r.Lane(ref); got != want {
			t.Errorf("Lane(%s) = %q, want %q", ref, got, want)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "8.json"), []byte(`{"lane":"bad name"}`), 0o666); err != nil {
		t.Fatal(err)
	}
	if r.Lane("o/app#8") != "" || !r.Has("o/app#8") || r.Has("o/app#9") {
		t.Error("a bad name, or Has")
	}
	r.Clear("o/app#8")
	r.Clear("o/app#9")
	if r.Has("o/app#8") {
		t.Error("Clear left the record")
	}
	if stderr.String() != "" {
		t.Errorf("stderr = %q", stderr)
	}
	if exists(filepath.Join(dir, ".lock")) {
		t.Error("the records lock is left")
	}
}

func TestRecordsThatCantBeWritten(t *testing.T) {
	e, stderr, state := env(t, nil)
	r := NewRecords(e)
	if err := os.WriteFile(filepath.Join(state, "hopper"), nil, 0o666); err != nil {
		t.Fatal(err)
	}
	r.Set(t.Context(), "o/app#1", "x")
	if !strings.Contains(stderr.String(), "hopper: couldn't record which lane has o/app#1 in "+filepath.Join(state, "hopper/lanes/o/app")+".") {
		t.Errorf("stderr = %q", stderr)
	}
	if os.Getuid() == 0 {
		return
	}
	// A record folder that can't be written in, and one whose record can't be removed.
	e, stderr, state = env(t, nil)
	r = NewRecords(e)
	dir := filepath.Join(state, "hopper/lanes/o/app")
	r.Set(t.Context(), "o/app#1", "x")
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chmod(dir, 0o777) }()
	r.Set(t.Context(), "o/app#2", "x")
	r.Clear("o/app#1")
	want := "hopper: couldn't record which lane has o/app#2 in " + dir + ".\n" +
		"hopper: couldn't remove the lane record " + filepath.Join(dir, "1.json") + "; remove it by hand.\n"
	if stderr.String() != want {
		t.Errorf("stderr = %q, want %q", stderr, want)
	}
	// A records lock held by a live process: the lock times out (the test clock doesn't wait).
	if err := os.Chmod(dir, 0o777); err != nil {
		t.Fatal(err)
	}
	stderr.Reset()
	if err := os.Mkdir(filepath.Join(dir, ".lock"), 0o777); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".lock", "pid."+strconv.Itoa(os.Getppid())), nil, 0o666); err != nil {
		t.Fatal(err)
	}
	r.Set(t.Context(), "o/app#3", "x")
	if !strings.Contains(stderr.String(), "couldn't record which lane has o/app#3") {
		t.Errorf("stderr = %q", stderr)
	}
	// A record where the file must go: a folder.
	stderr.Reset()
	if err := os.Mkdir(filepath.Join(dir, "4.json"), 0o777); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "4.json", "x"), nil, 0o666); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(dir, ".lock")); err != nil {
		t.Fatal(err)
	}
	r.Set(t.Context(), "o/app#4", "x")
	if !strings.Contains(stderr.String(), "couldn't record which lane has o/app#4") {
		t.Errorf("stderr = %q", stderr)
	}
}

func TestRecordsWithoutAStateFolder(t *testing.T) {
	e, stderr, _ := env(t, nil)
	e.Getenv = func(string) string { return "" }
	r := NewRecords(e)
	r.Set(t.Context(), "o/app#1", "x")
	r.Clear("o/app#1")
	if r.Lane("o/app#1") != "" || r.Has("o/app#1") {
		t.Error("a record without a state folder")
	}
	if !strings.Contains(stderr.String(), "couldn't record which lane has o/app#1") {
		t.Errorf("stderr = %q", stderr)
	}
}
