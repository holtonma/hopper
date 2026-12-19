package train

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/holtonma/hopper/cli/internal/jsontext"
	"github.com/holtonma/hopper/cli/internal/trainstate"
)

// releaseFolderProblem says that a checkout's release folder isn't the one that the repo's newest
// train was built in, as long as that folder exists; or nothing. dir is the repo's folder in the
// registry. It is release_folder_problem in lib/hopper/cmd_depart.sh, which depart uses until #100.
func releaseFolderProblem(dir, repo, checkout, configFile string) string {
	last, old := "", ""
	for _, id := range trainstate.IDs(dir) {
		if folder := worktree(dir + "/runs/" + id + "/state.json"); folder != "" {
			last, old = id, folder
		}
	}
	was, err := os.Stat(old)
	if err != nil || !was.IsDir() {
		return ""
	}
	if old, err = filepath.EvalSymlinks(old); err != nil {
		return ""
	}
	// The same folder, even through a link.
	if would, err := os.Stat(checkout + "-train"); err == nil && os.SameFile(was, would) {
		return ""
	}
	return fmt.Sprintf("%s's last train, %s, was built in %s, but this would build in %s. Set checkout.%s=%s in %s, or rename the old folder to change it for good.",
		repo, last, old, checkout+"-train", repo, strings.TrimSuffix(old, "-train"), configFile)
}

// worktree returns the folder that a train was built in, from its state file, or nothing when that
// can't be read.
func worktree(file string) string {
	text, err := os.ReadFile(file)
	if err != nil {
		return ""
	}
	v, err := jsontext.NewDecoder(text).Next()
	if err != nil {
		return ""
	}
	state, ok := v.(*jsontext.Object)
	if !ok {
		return ""
	}
	folder, _ := state.Get("worktree").(string)
	return folder
}
