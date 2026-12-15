package guard

import (
	"maps"
	"regexp"
	"slices"
	"strings"

	"mvdan.cc/sh/v3/syntax"
)

// values are the values that a command line gives to each variable, wherever it does. One that can't be
// told is an unknown word. They are used only to refuse more: where a variable is refused anyway, as in a
// push, it stays refused whatever it holds.
type values map[string][]word

// findValues notes what the script sets. A name that also stands as a word, as in read NAME or
// unset NAME, may hold anything.
func (f *flattener) findValues(file *syntax.File) {
	f.values = values{}
	note := func(name string, value word) { f.values[name] = append(f.values[name], value) }
	assigns := func(list []*syntax.Assign) {
		for _, a := range list {
			switch {
			case a.Name == nil || a.Naked:
			case a.Append || a.Array != nil || a.Index != nil:
				note(a.Name.Value, unknownWord("$"))
			default:
				note(a.Name.Value, f.read.word(a.Value))
			}
		}
	}
	syntax.Walk(file, func(node syntax.Node) bool {
		switch node := node.(type) {
		case *syntax.CallExpr:
			assigns(node.Assigns)
		case *syntax.DeclClause:
			assigns(node.Args)
			if slices.ContainsFunc(node.Args, func(a *syntax.Assign) bool { return isReference(f.read.word(a.Value)) }) {
				for _, a := range node.Args { // each name now means another variable
					if a.Name != nil {
						note(a.Name.Value, unknownWord("$"))
						note(f.read.word(a.Value).text, unknownWord("$"))
					}
				}
			}
		case *syntax.ParamExp: // ${NAME:=value}
			if node.Param != nil && node.Exp != nil && (node.Exp.Op == syntax.AssignUnset || node.Exp.Op == syntax.AssignUnsetOrNull) {
				note(node.Param.Value, unknownWord("$"))
			}
		case *syntax.ForClause:
			each, ok := node.Loop.(*syntax.WordIter)
			if !ok {
				break
			}
			for _, name := range each.Names {
				note(name.Value, unknownWord("$"))
			}
			if each.Name == nil {
				break
			}
			if node.Select || len(each.Items) == 0 {
				note(each.Name.Value, unknownWord("$"))
			}
			for _, item := range each.Items {
				for _, w := range f.read.words(item) {
					if w.globs() {
						w = unknownWord("$")
					}
					note(each.Name.Value, w)
				}
			}
		}
		return true
	})
	for name := range f.values {
		if slices.ContainsFunc(f.words, func(w word) bool { return mayBeSet(w.text, name) }) {
			note(name, unknownWord("$"))
		}
	}
}

// isReference says that a word is the -n of declare -n.
func isReference(w word) bool {
	return w.isFlag() && !strings.HasPrefix(w.text, "--") && strings.Contains(w.text, "n")
}

// mayBeSet says that a word may be the name of a variable to set: NAME, the end of printf -vNAME or
// read -aNAME, or zsh's read NAME?prompt.
func mayBeSet(text, name string) bool {
	flag := strings.HasPrefix(text, "-") && !strings.HasPrefix(text, "--") && len(text) > len(name)+1 && strings.HasSuffix(text, name)
	return text == name || flag || strings.HasPrefix(text, name+"?")
}

func (v values) and(more values) values {
	both := maps.Clone(v)
	if both == nil {
		both = values{}
	}
	for name, list := range more {
		both[name] = append(slices.Clip(both[name]), list...)
	}
	return both
}

// followed keeps the variables whose value at a command is certainly one that the command line gives
// them, and not the environment's.
type followed struct {
	sure  map[string]bool // set by a statement of its own that ran before
	chain map[string]bool // set earlier in the same a && b && c
	line  int
	off   bool // too much is going on to tell
}

func startFollowing(s *script, steps []step, sure map[string]bool) *followed {
	f := &followed{sure: maps.Clone(sure), chain: map[string]bool{}}
	if f.sure == nil {
		f.sure = map[string]bool{}
	}
	f.off = s.background || slices.ContainsFunc(steps, func(st step) bool { return st.nested && setsAnything(st) })
	if f.off {
		f.sure = map[string]bool{}
	}
	return f
}

// setsAnything says that a command runs text that may set variables in this shell.
func setsAnything(st step) bool { return runs(st, "eval", "source", ".", "trap") }

// at returns the names to follow in a command.
func (f *followed) at(st step) map[string]bool {
	if f.off {
		return nil
	}
	names := maps.Clone(f.sure)
	if !st.nested && st.line == f.line {
		maps.Copy(names, f.chain)
	}
	for _, name := range st.loops {
		names[name] = true
	}
	return names
}

// note notes what a command sets for the ones after it.
func (f *followed) note(st step, either bool) {
	if st.line != f.line {
		f.line, f.chain = st.line, map[string]bool{}
	}
	if setsAnything(st) {
		clear(f.sure)
		clear(f.chain)
	}
	if f.off || !st.sets || st.nested {
		return
	}
	for _, a := range st.assigns {
		switch {
		case a.naked:
		case st.before == "" || st.before == ";":
			f.sure[a.name] = true
		case !either:
			f.chain[a.name] = true
		}
	}
}

// Variables with many values make at most this many argument lists.
const maxLists = 16

var variableName = regexp.MustCompile(`^\$(?:([A-Za-z_][A-Za-z0-9_]*)|\{([A-Za-z_][A-Za-z0-9_]*)\})$`)

// follow returns the variable that a piece of a word is, when its values are known here.
func (sc scope) follow(p piece) (string, bool) {
	found := variableName.FindStringSubmatch(p.text)
	if !p.unknown || found == nil {
		return "", false
	}
	name := found[1] + found[2]
	// $stdin is what fromStdin writes for the words that xargs adds.
	if name == "stdin" || !sc.followed[name] || len(sc.values[name]) == 0 || !p.quoted && len(sc.values["IFS"]) > 0 {
		return "", false
	}
	return name, !slices.ContainsFunc(sc.values[name], func(w word) bool {
		return !w.known() || !p.quoted && strings.ContainsAny(w.text, "*?[")
	})
}

// expand returns the argument lists that args stand for, with each value of the variables in them
// that are followed. What isn't stays in them as it is.
func (sc scope) expand(args []word) [][]word {
	var names []string
	lists := 1
	for _, w := range args {
		for _, p := range w.pieces {
			if name, ok := sc.follow(p); ok && !slices.Contains(names, name) {
				names = append(names, name)
				if lists *= len(sc.values[name]); lists > maxLists {
					return [][]word{args}
				}
			}
		}
	}
	chosen := []map[string]string{{}}
	for _, name := range names {
		var more []map[string]string
		for _, one := range chosen {
			for _, value := range sc.values[name] {
				next := maps.Clone(one)
				next[name] = value.text
				more = append(more, next)
			}
		}
		chosen = more
	}
	var found [][]word
	for _, one := range chosen {
		var list []word
		for _, w := range args {
			list = append(list, sc.fill(w, one)...)
		}
		found = append(found, list)
	}
	return found
}

// fill puts the chosen values into a word. Without quotes, one makes as many words as there are in it.
func (sc scope) fill(w word, chosen map[string]string) []word {
	var found []word
	one := word{output: w.output}
	add := func(p piece) {
		one.text += p.text
		one.pieces = append(one.pieces, p)
	}
	end := func() {
		if len(one.pieces) > 0 {
			found = append(found, one)
		}
		one = word{output: w.output}
	}
	if len(w.pieces) == 0 {
		return []word{w}
	}
	for _, p := range w.pieces {
		name, ok := sc.follow(p)
		value := chosen[name]
		switch {
		case !ok:
			add(p)
		case p.quoted:
			add(piece{text: value, quoted: true})
		default:
			if strings.TrimLeft(value, " \t\n") != value {
				end()
			}
			for i, text := range strings.Fields(value) {
				if i > 0 {
					end()
				}
				add(piece{text: text, quoted: true})
			}
			if strings.TrimRight(value, " \t\n") != value {
				end()
			}
		}
	}
	end()
	return found
}
