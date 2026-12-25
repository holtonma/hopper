package guard

import (
	"slices"
	"strings"
)

// A call is one program that a command runs, with its arguments, after what only starts it (env,
// sudo, xargs) is taken off.
type call struct {
	name string // the program in lower case; "" when it can't be told
	args []word // after the program
	env  []assign
	// moved says that the wrapper changes the folder.
	moved bool
	// guess says that the program is a quoted variable: it is checked as each program the rules know,
	// and only what is certain counts.
	guess bool
}

// wrapper says how to find the program behind one that starts another.
type wrapper struct {
	values string // options that take a value, with spaces around them
	flags  string // options that don't
	before int    // arguments before the program
}

var wrappers = map[string]wrapper{
	"env":        {values: " -u --unset -C --chdir ", flags: " -i --ignore-environment -0 --null -v --debug - "},
	"sudo":       {values: " -u -g -h -p -C -T -r -t -U -D -R --user --group --chdir ", flags: " -n -k -E -H -i -s -b -A -S -v -P -B -e --non-interactive "},
	"doas":       {values: " -u -C ", flags: " -n -s "},
	"command":    {flags: " -p -v -V "},
	"builtin":    {},
	"exec":       {values: " -a ", flags: " -c -l "},
	"nohup":      {},
	"time":       {values: " -f -o ", flags: " -p -l -v -a "},
	"timeout":    {values: " -k -s --kill-after --signal ", flags: " --preserve-status --foreground -v --verbose ", before: 1},
	"gtimeout":   {values: " -k -s --kill-after --signal ", flags: " --preserve-status --foreground -v --verbose ", before: 1},
	"nice":       {values: " -n --adjustment "},
	"stdbuf":     {values: " -i -o -e "},
	"setsid":     {flags: " -c -f -w --fork --wait "},
	"caffeinate": {values: " -t -w ", flags: " -d -i -m -s -u "},
	"xargs":      {values: " -I -n -P -L -d -s -a -E -J -R ", flags: " -0 -r -t -p -x -o --null --no-run-if-empty "},
	"noglob":     {},
	"nocorrect":  {},
	"-":          {},
}

var (
	shells   = []string{"bash", "sh", "zsh", "dash", "ksh", "fish"}
	removers = []string{"rm", "rmdir", "mv", "cp", "ln", "rsync", "find", "chmod", "chown", "unlink", "trash"}
	known    = slices.Concat([]string{"git", "gh", "hopper", "hopper-cli", "rex", "tmux", "eval", "trap", "su", ".", "source",
		"cd", "pushd", "popd"}, shells, removers)
)

// resolve returns the programs that words run. More than one when it can't be told where the program
// is, or when one runs others, as find does.
func resolveCalls(words []word, env []assign) []call {
	env = slices.Clone(env)
	moved := false
	for len(words) > 0 {
		name, ok := words[0].program()
		wrap, starts := wrappers[name]
		if !ok || !starts {
			return programCalls(words, env, moved)
		}
		if (name == "sudo" || name == "doas") && onlyShell(wrap, words[1:]) {
			return []call{{name: "sh", env: env, moved: true}}
		}
		o := readOptions(name, wrap, words[1:])
		moved = moved || o.moved
		words = o.rest
		if o.lost {
			return scan(words, env, moved)
		}
		if o.line {
			return []call{{name: "eval", args: words, env: env, moved: moved}}
		}
		for len(words) > 0 {
			name, value, ok := assignment(words[0])
			if !ok {
				break
			}
			env = append(env, assign{name: name, value: value})
			words = words[1:]
		}
		words = words[min(wrap.before, len(words)):]
		if name == "xargs" && len(words) > 0 { // without a program it only prints
			words = fromStdin(words, o.token)
		}
	}
	return nil
}

// options is what stands between a wrapper and its program.
type options struct {
	rest  []word
	moved bool
	token string // what xargs replaces
	line  bool   // env -S: the rest is a command line
	lost  bool   // an option isn't known, so the program may be anywhere in the rest
}

func readOptions(name string, wrap wrapper, words []word) options {
	var o options
	for len(words) > 0 && words[0].isFlag() && words[0].text != "-" {
		text := words[0].text
		option, value, attached := strings.Cut(text, "=")
		if !strings.HasPrefix(text, "--") && len(text) > 2 && strings.Contains(wrap.values, " "+text[:2]+" ") {
			option, value, attached = text[:2], text[2:], true // -u0, -I{}
		}
		if name == "env" && (strings.HasPrefix(text, "-S") || option == "--split-string") {
			rest := slices.Clone(words[1:])
			if !attached {
				value = strings.TrimPrefix(text, "-S")
			}
			if value != "" && value != option {
				rest = append([]word{part(words[0], value)}, rest...)
			}
			o.rest, o.line = rest, true
			return o
		}
		words = words[1:]
		switch {
		case option == "--":
			o.rest = words
			return o
		case strings.Contains(wrap.values, " "+option+" "):
			if !attached && len(words) > 0 {
				value, words = words[0].text, words[1:]
			}
			o.moved = o.moved || option == "--chdir" || name == "env" && option == "-C" || name == "sudo" && option == "-D"
			if name == "xargs" && option == "-I" {
				o.token = value
			}
		case strings.Contains(wrap.flags, " "+option+" "), attached:
		case name == "nice" && strings.Trim(option, "-0123456789") == "":
		default:
			o.rest, o.lost = words, true
			return o
		}
	}
	o.rest = words
	return o
}

// onlyShell says that sudo -i or -s has no program after its options, so it starts a shell.
func onlyShell(wrap wrapper, words []word) bool {
	shell := false
	for len(words) > 0 && words[0].isFlag() {
		text := words[0].text
		words = words[1:]
		if text == "--" {
			break
		}
		values := 0
		if option, _, attached := strings.Cut(text, "="); strings.HasPrefix(text, "--") {
			shell = shell || shortened(option, "--shell") || shortened(option, "--login")
			if !attached && strings.Contains(wrap.values, " "+option+" ") {
				values = 1
			}
		} else {
			for i := 1; i < len(text); i++ {
				if strings.Contains(wrap.values, " -"+text[i:i+1]+" ") {
					if i+1 == len(text) {
						values = 1
					}
					break
				}
				shell = shell || text[i] == 's' || text[i] == 'i'
			}
		}
		words = words[min(values, len(words)):]
	}
	for len(words) > 0 {
		if _, _, ok := assignment(words[0]); !ok {
			return false
		}
		words = words[1:]
	}
	return shell
}

// part is a piece of a word's text, known only when the whole word is.
func part(w word, text string) word {
	if w.known() {
		return plain(text)
	}
	return unknownWord(text)
}

// assignment splits NAME=VALUE, as env takes it.
func assignment(w word) (string, word, bool) {
	name, value, ok := strings.Cut(w.text, "=")
	if !ok || name == "" || strings.ContainsAny(name, "/-.$`( ") {
		return "", word{}, false
	}
	return name, part(w, value), true
}

// fromStdin adds what xargs does to the words: something unknown at the end, or in place of token.
func fromStdin(words []word, token string) []word {
	words = slices.Clone(words)
	if token == "" {
		return append(words, unknownWord("$stdin"))
	}
	for i, w := range words {
		if strings.Contains(w.text, token) {
			words[i] = unknownWord(strings.ReplaceAll(w.text, token, "$stdin"))
		}
	}
	return words
}

// scan takes every word that names a program the rules know as one that may run.
func scan(words []word, env []assign, moved bool) []call {
	var found []call
	for i, w := range words {
		name, ok := w.program()
		if !ok && w.onlyUnknown() || ok && slices.Contains(known, name) {
			found = append(found, programCalls(words[i:], env, moved)...)
		}
	}
	return found
}

func programCalls(words []word, env []assign, moved bool) []call {
	name, ok := words[0].program()
	one := call{name: name, args: words[1:], env: env, moved: moved}
	if !ok {
		one.name = ""
		one.guess = !words[0].splits()
	}
	found := []call{one}
	if rest, ok := slotCommand(name, words[1:]); ok {
		inner := resolveCalls(rest, env)
		for i := range inner { // in the folder that hopper was moved to
			inner[i].moved = inner[i].moved || moved
		}
		return append(found, inner...)
	}
	if name != "find" {
		return found
	}
	for i, w := range words {
		if !slices.Contains([]string{"-exec", "-execdir", "-ok", "-okdir"}, w.text) {
			continue
		}
		rest := words[i+1:]
		if end := slices.IndexFunc(rest, func(w word) bool { return w.text == ";" || w.text == "+" }); end >= 0 {
			rest = rest[:end]
		}
		found = append(found, resolveCalls(fromStdin(rest, "{}"), env)...)
	}
	return found
}

// slotCommand is the command that hopper slot run, or the slot-exec it starts, runs in a build slot.
func slotCommand(name string, args []word) ([]word, bool) {
	if name != "hopper" && name != "hopper-cli" {
		return nil, false
	}
	switch {
	case len(args) > 1 && args[0].text == "slot" && args[1].text == "run":
		args = args[2:]
	case len(args) > 0 && args[0].text == "slot-exec":
		args = args[1:]
	default:
		return nil, false
	}
	args = afterDashes(args)
	return args, len(args) > 0
}

// is says whether the call may be one of the programs.
func (c call) is(names ...string) bool { return c.guess || slices.Contains(names, c.name) }

// arg is the text of an argument, or "" when there is none.
func (c call) arg(i int) string {
	if i >= len(c.args) {
		return ""
	}
	return c.args[i].text
}

// unsure says that an argument that decides something can't be told. Of a program that is only
// guessed at, it doesn't count.
func (c call) unsure(i int) bool {
	return !c.guess && i < len(c.args) && !c.args[i].known()
}

func join(words []word) string {
	texts := make([]string, len(words))
	for i, w := range words {
		texts[i] = w.text
	}
	return strings.Join(texts, " ")
}
