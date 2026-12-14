package guard

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// registry is what the owner enabled: the default branch of each repo, by its name in lower case,
// and the command texts that only train depart may run.
type registry struct {
	branches map[string]string
	blocks   []string
	deploys  []deploy
}

// deploy is a workflow that a block text starts with gh workflow run.
type deploy struct {
	workflow, repo, block string // the workflow's file in lower case
}

// deployOf reads a block text as gh workflow run, for the enabled repo that it belongs to. False when
// it is another command, or doesn't name the workflow's file.
func deployOf(repo, block string) (deploy, bool) {
	var words []word
	for text := range strings.FieldsSeq(block) {
		words = append(words, plain(text))
	}
	if len(words) == 0 || words[0].text != "gh" {
		return deploy{}, false
	}
	repos, args := skipFlags(words[1:])
	if len(args) == 0 || args[0].text != "workflow" {
		return deploy{}, false
	}
	more, args := skipFlags(args[1:])
	if len(args) == 0 || args[0].text != "run" {
		return deploy{}, false
	}
	which, last := readWorkflow(args[1:])
	for _, named := range slices.Concat(repos, more, last) {
		repo = named
	}
	file, ok := workflowFile(which)
	return deploy{workflow: file, repo: repo, block: block}, ok
}

// loadRegistry reads the trains folder. Anything there that can't be read is an error: a repo that
// is enabled must never look as if it weren't.
func loadRegistry(trains string) (registry, error) {
	reg := registry{branches: map[string]string{}}
	owners, err := os.ReadDir(trains)
	if errors.Is(err, fs.ErrNotExist) {
		return reg, nil
	}
	if err != nil {
		return reg, err
	}
	for _, owner := range owners {
		if ok, err := holdsMore(filepath.Join(trains, owner.Name())); err != nil {
			return reg, err
		} else if !ok {
			continue
		}
		repos, err := os.ReadDir(filepath.Join(trains, owner.Name()))
		if err != nil {
			return reg, err
		}
		for _, repo := range repos {
			name := owner.Name() + "/" + repo.Name()
			if ok, err := holdsMore(filepath.Join(trains, name)); err != nil {
				return reg, err
			} else if !ok {
				continue
			}
			if err := reg.add(trains, name); err != nil {
				return reg, err
			}
		}
	}
	return reg, nil
}

func (r *registry) add(trains, name string) error {
	text, err := os.ReadFile(filepath.Join(trains, name, "enabled"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	branch, _, _ := strings.Cut(string(text), "\n")
	if branch == "" {
		return fmt.Errorf("%s is enabled without a default branch", name)
	}
	r.branches[strings.ToLower(name)] = branch
	text, err = os.ReadFile(filepath.Join(trains, name, "block"))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	for line := range strings.Lines(string(text)) {
		if line = strings.TrimSuffix(line, "\n"); line != "" {
			r.blocks = append(r.blocks, line)
			if d, ok := deployOf(name, line); ok {
				r.deploys = append(r.deploys, d)
			}
		}
	}
	return nil
}

// holdsMore says whether an entry of the trains folder is a folder. Not being able to tell is an error.
func holdsMore(path string) (bool, error) {
	info, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) { // gone since, or a link to nothing
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return info.IsDir(), nil
}

func isDir(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

func (r registry) any() bool { return len(r.branches) > 0 }

func (r registry) enabled(repo string) bool {
	_, ok := r.branches[strings.ToLower(repo)]
	return ok
}

// defaults are the branches that a push to repo must not touch: every enabled repo's when it is
// unknown, none when it isn't enabled.
func (r registry) defaults(repo string) []string {
	if repo != unknownRepo {
		if branch, ok := r.branches[strings.ToLower(repo)]; ok {
			return []string{branch}
		}
		return nil
	}
	var all []string
	for _, branch := range r.branches {
		all = append(all, branch)
	}
	return all
}

// blockIn returns the block text that is in text, if any.
func (r registry) blockIn(text string) string {
	for _, block := range r.blocks {
		if strings.Contains(text, block) {
			return block
		}
	}
	return ""
}
