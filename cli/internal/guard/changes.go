package guard

import (
	"slices"
	"strings"
)

// changes are what the commands before this one in the line may have changed by the time it runs. The
// guard asks git now, before any of them ran.
type changes struct {
	// branches may be checked out by then, besides the one that is now; "" is one that can't be told.
	branches []string
	settings bool // git's remotes or push settings may be others
	mapping  bool // and so may the branch that a pushed one goes to
	gh       bool // gh may use another repo
}

func (a changes) and(b changes) changes {
	for _, name := range b.branches {
		a.add(name)
	}
	return changes{branches: a.branches, settings: a.settings || b.settings, mapping: a.mapping || b.mapping, gh: a.gh || b.gh}
}

// add adds a branch once. The list may be shared with a copy of a, so it is never written to.
func (a *changes) add(name string) {
	if !slices.Contains(a.branches, name) {
		a.branches = append(slices.Clip(a.branches), name)
	}
}

// remaps says that a git setting may change which branch a pushed one goes to. name is in lower case.
func remaps(name string) bool {
	area, _, _ := strings.Cut(name, ".")
	switch {
	case strings.ContainsAny(area, "$`"), area == "push", area == "branch", area == "include", area == "includeif":
		return true
	case area == "remote":
		return !strings.HasSuffix(name, "url") && !strings.HasSuffix(name, ".fetch")
	}
	return false
}

// branch notes a branch that may be checked out.
func (a *changes) branch(w word) {
	name := w.text
	if !w.known() || w.globs() || strings.HasPrefix(name, "-") || strings.Contains(name, "@{") {
		name = ""
	}
	a.add(name)
}

// noteGit notes what a git command changes for the ones after it.
func (a *changes) noteGit(name string, args []word) {
	switch name {
	case "checkout", "switch":
		a.noteCheckout(args)
	case "branch":
		flags, names := splitArgs(args, "-u", "--set-upstream-to")
		switch {
		case slices.ContainsFunc(flags, func(w word) bool {
			return strings.HasPrefix(w.text, "-u") || shortened(flagName(w), "--set-upstream-to") || unknownFlag(w)
		}):
			a.branch(word{})
		case slices.ContainsFunc(flags, func(w word) bool {
			return !strings.HasPrefix(w.text, "--") && strings.ContainsAny(w.text, "mM") || shortened(w.text, "--move")
		}) && len(names) > 0:
			a.branch(names[len(names)-1])
		}
	case "symbolic-ref": // with one name it only reads
		if flags, names := splitArgs(args, "-m"); len(names) != 1 || slices.ContainsFunc(append(flags, names...), word.splits) {
			a.branch(word{})
		}
	case "bisect", "stash": // git bisect reset BRANCH, git stash branch BRANCH
		if _, names := splitArgs(args); len(names) > 1 && (names[0].text == "reset" || names[0].text == "branch") {
			a.branch(names[1])
		}
	case "rebase": // git rebase UPSTREAM BRANCH checks BRANCH out
		if _, names := splitArgs(args, "--onto", "-s", "--strategy", "-X", "--strategy-option", "-x", "--exec", "-C"); len(names) > 1 {
			a.branch(names[1])
		}
	case "remote":
		a.noteRemote(args)
	case "config":
		a.noteConfig(args)
	}
}

func (a *changes) noteCheckout(args []word) {
	for i, w := range args {
		text := w.text
		if text == "--" && i+1 < len(args) { // files
			return
		}
		name := flagName(w)
		creates := shortened(name, "--create") || shortened(name, "--force-create") || shortened(name, "--orphan")
		if strings.HasPrefix(text, "--") {
			_, value, attached := strings.Cut(text, "=")
			switch {
			case creates && attached:
				a.branch(part(w, value))
				return
			case creates:
				a.branch(slices.Concat(args[i+1:], []word{{}})[0])
				return
			}
			continue
		}
		if at := strings.IndexAny(text, "bBcC"); w.isFlag() && at > 0 {
			if text[at+1:] != "" {
				a.branch(part(w, text[at+1:]))
			} else {
				a.branch(slices.Concat(args[i+1:], []word{{}})[0])
			}
			return
		}
	}
	flags, names := splitArgs(args, "--conflict")
	for _, w := range flags { // --track origin/x makes a branch x
		if len(names) != 1 || !shortened(flagName(w), "--track") && (strings.HasPrefix(w.text, "--") || !strings.Contains(w.text, "t")) {
			continue
		}
		// A remote's name can have a / too, so every end of the name counts.
		name := strings.TrimPrefix(strings.TrimPrefix(names[0].text, "refs/"), "remotes/")
		for found := true; found; {
			if _, name, found = strings.Cut(name, "/"); found {
				a.branch(part(names[0], name))
			}
		}
	}
	if slices.ContainsFunc(flags, unknownFlag) || slices.ContainsFunc(names, word.splits) {
		a.branch(word{})
		return
	}
	for _, w := range args {
		if w.text == "-" { // the branch before
			a.branch(w)
		}
	}
	if len(names) == 1 { // with more, the others are files
		a.branch(names[0])
	}
}

func (a *changes) noteRemote(args []word) {
	_, names := splitArgs(args)
	if len(names) == 0 {
		return
	}
	switch names[0].text {
	case "show", "get-url", "update", "prune", "set-head":
	case "add": // a new name changes nothing for the others
		a.gh = true
	default:
		a.settings = true
	}
}

func (a *changes) noteConfig(args []word) {
	for _, w := range args {
		if strings.HasPrefix(w.text, "--get") || slices.Contains([]string{"--list", "-l", "get", "list"}, w.text) {
			return
		}
	}
	if flags, names := splitArgs(args, "--type", "-f", "--file"); len(names) == 1 && !names[0].splits() && // git config NAME reads
		!slices.ContainsFunc(flags, func(w word) bool {
			return unknownFlag(w) || strings.HasPrefix(w.text, "--un") || strings.HasPrefix(w.text, "--re")
		}) {
		return
	}
	for _, w := range args {
		name := strings.ToLower(w.text)
		area, _, _ := strings.Cut(name, ".")
		if strings.ContainsAny(area, "$`") ||
			slices.Contains([]string{"remote", "url", "branch", "push", "include", "includeif", "core"}, area) && area != name ||
			slices.Contains([]string{"remove-section", "rename-section", "--remove-section", "--rename-section"}, w.text) {
			a.settings = true
			a.mapping = a.mapping || remaps(name) || strings.HasSuffix(name, "-section")
		}
	}
}

// noteGh notes the gh commands that change which repo gh or a remote means.
func (a *changes) noteGh(args []word) {
	if len(args) > 1 && args[0].text == "pr" && (args[1].text == "checkout" || args[1].text == "co") {
		for i, w := range args {
			if name, ok := strings.CutPrefix(w.text, "--branch="); ok {
				a.branch(part(w, name))
			} else if name, ok := strings.CutPrefix(w.text, "-b"); ok && name != "" {
				a.branch(part(w, strings.TrimPrefix(name, "=")))
			} else if (ok || w.text == "--branch") && i+1 < len(args) {
				a.branch(args[i+1])
			}
		}
	}
	if len(args) < 2 || args[0].text != "repo" {
		return
	}
	switch args[1].text {
	case "set-default":
		a.gh = true
	case "fork", "rename":
		a.settings = true
	}
}

// flagName is a flag without the value after its =.
func flagName(w word) string {
	name, _, _ := strings.Cut(w.text, "=")
	return name
}

// splitArgs splits a command's arguments into flags and the others. The values of the named options
// are left out, and so is a lone dash.
func splitArgs(args []word, values ...string) (flags, others []word) {
	for i := 0; i < len(args); i++ {
		w := args[i]
		switch {
		case w.text == "--":
			return flags, append(others, args[i+1:]...)
		case w.text == "-":
		case !w.isFlag():
			others = append(others, w)
		default:
			flags = append(flags, w)
			if slices.Contains(values, w.text) {
				i++
			}
		}
	}
	return flags, others
}
