package train

import (
	"os"
	"slices"
	"strings"
	"testing"
)

func TestTrainIDs(t *testing.T) {
	b := newBox(t)
	want := []string{"20261209-11", "20261210", "20261210-x", "20261210-2", "20261210-10", "20261210-10b", "20261211-1"}
	for _, id := range want {
		b.write("repo-dir/runs/"+id+"/x", "")
	}
	b.write("repo-dir/runs/20270101-1", "a file")
	if got := trainIDs("repo-dir"); !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
	if got := trainIDs("nowhere"); got != nil {
		t.Errorf("without trains: %q", got)
	}
}

func TestReleaseFolderProblem(t *testing.T) {
	b := newBox(t)
	dir, _ := b.home()
	problem := func() string { return releaseFolderProblem("r", "o/app", dir+"/app", "the config") }
	state := func(id, text string) { b.write("r/runs/"+id+"/state.json", text) }
	in := func(folder string) string { return `{"worktree": "` + dir + "/" + folder + `"}` }
	wants := func(folder string) {
		t.Helper()
		if got := problem(); folder == "" && got != "" || !strings.Contains(got, folder) {
			t.Errorf("got %q, want %q in it", got, folder)
		}
	}
	wants("")
	b.write("a-train/x", "")
	b.write("b-train/x", "")
	state("20261210-10", in("b-train"))
	state("20261210-2", in("a-train"))
	wants("last train, 20261210-10, was built in " + dir + "/b-train, but this would build in " + dir + "/app-train. Set checkout.o/app=" + dir + "/b in the config")
	// Trains that say nothing about it don't count.
	for i, text := range []string{"", "nope", "5", `{"worktree": null}`, `{"worktree": ""}`} {
		state("20261211-"+string(rune('1'+i)), text)
	}
	b.write("r/runs/20261212-1/x", "")
	wants(dir + "/b-train")
	if err := os.Symlink(dir+"/b-train", "app-train"); err != nil {
		t.Fatal(err)
	}
	wants("") // the same folder
	state("20261213-1", in("gone"))
	wants("")
	state("20261213-1", in("a-train/x"))
	wants("")
}
