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
	gh       bool // gh may use another repo
}

func (a changes) and(b changes) changes {
	return changes{branches: slices.Concat(a.branches, b.branches), settings: a.settings || b.settings, gh: a.gh || b.gh}
}

// branch notes a branch that may be checked out.
func (a *changes) branch(w word) {
	name := w.text
	if !w.known() || w.globs() || strings.HasPrefix(name, "-") || strings.Contains(name, "@{") {
		name = ""
	}
	a.branches = append(a.branches, name)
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
	case "symbolic-ref":
		a.branch(word{})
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
	flags, names := splitArgs(args)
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
	for _, w := range args {
		area, _, _ := strings.Cut(strings.ToLower(w.text), ".")
		if strings.ContainsAny(area, "$`") ||
			slices.Contains([]string{"remote", "url", "branch", "push", "include", "includeif", "core"}, area) && area != strings.ToLower(w.text) ||
			slices.Contains([]string{"remove-section", "rename-section", "--remove-section", "--rename-section"}, w.text) {
			a.settings = true
		}
	}
}

// noteGh notes the gh commands that change which repo gh or a remote means.
func (a *changes) noteGh(args []word) {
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
