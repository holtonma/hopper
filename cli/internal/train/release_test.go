package train

import (
	"os"
	"strings"
	"testing"
)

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
