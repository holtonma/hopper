package guard

import (
	"slices"
	"strings"
)

// started is what a shell's arguments make it run: the texts, or else its input, or else a script.
type started struct {
	texts  []word
	starts []word // files that it runs before anything else
	input  bool
	script []word // the script's file and its arguments
}

// readShell reads the arguments of a shell, of su, or of a program that is only guessed to be one.
func readShell(one call) started {
	switch one.name {
	case "su":
		texts := suTexts(one.args)
		return started{texts: texts, input: len(texts) == 0}
	case "fish":
		return readFish(one.args)
	}
	return readPosix(one)
}

// mayBeOptions says that a word is an unquoted variable, which may hold options, several words or nothing.
func (w word) mayBeOptions() bool { return w.onlyUnknown() && w.splits() && !w.output }

// bashLong are bash's long options, which it also takes with a single dash.
var bashLong = []string{"debugger", "dump-po-strings", "dump-strings", "help", "init-file", "login", "noediting",
	"noprofile", "norc", "posix", "pretty-print", "rcfile", "restricted", "verbose", "version"}

func readPosix(one call) started {
	var s started
	args, command, reads := one.args, false, false
options:
	for len(args) > 0 {
		w := args[0]
		long := strings.TrimLeft(w.text, "-")
		switch {
		case w.text == "-", w.text == "--":
			args = args[1:]
			break options
		case strings.HasPrefix(w.text, "--"), w.isFlag() && slices.Contains(bashLong, long) && one.name != "zsh":
			args = args[1:]
			name, value, attached := strings.Cut(long, "=")
			starts := name == "rcfile" || name == "init-file"
			switch {
			case attached && starts:
				s.starts = append(s.starts, word{text: value, pieces: w.pieces, output: w.output})
			case !attached && (starts || name == "emulate" && one.name == "zsh") && len(args) > 0:
				if starts {
					s.starts = append(s.starts, args[0])
				}
				args = args[1:]
			}
		case w.isFlag(), strings.HasPrefix(w.text, "+"):
			letters, values := shellLetters(one.name, w)
			if w.isFlag() {
				command = command || strings.Contains(letters, "c")
				reads = reads || strings.Contains(letters, "s")
			}
			args = args[min(1+values, len(args)):]
		case w.mayBeOptions() && !one.guess:
			if command { // or the text itself
				s.texts = append(s.texts, w)
			}
			args = args[1:]
		default:
			break options
		}
	}
	switch {
	case command:
		s.texts = append(s.texts, args[:min(1, len(args))]...)
	case !one.guess && (reads || len(args) == 0):
		s.input = true
	default:
		s.script = args
	}
	return s
}

// shellLetters returns the options in a group like -euo, and how many of the next words are their values.
func shellLetters(shell string, w word) (string, int) {
	letters := w.text[1:]
	if !w.known() {
		return letters, 0
	}
	if shell == "zsh" { // -o takes the rest of the word
		before, value, found := strings.Cut(letters, "o")
		if !found || value != "" {
			return before, 0
		}
		return before, 1
	}
	return letters, strings.Count(letters, "o") + strings.Count(letters, "O")
}

// nextText takes the text that an option needs from the words after it. An unquoted variable may be
// the text or nothing, so the word after it counts as well.
func nextText(args []word) (texts, rest []word) {
	for len(args) > 0 {
		w := args[0]
		texts, args = append(texts, w), args[1:]
		if !w.mayBeOptions() {
			break
		}
	}
	return texts, args
}

func readFish(args []word) started {
	var s started
	command := false
	for len(args) > 0 {
		w := args[0]
		if w.text == "--" {
			args = args[1:]
			break
		}
		if !w.isFlag() && !w.mayBeOptions() || w.text == "-" {
			break
		}
		args = args[1:]
		if !w.isFlag() {
			continue
		}
		option, value, attached := splitOption(w.text, "cCfdop", "--command", "--init-command", "--features", "--debug", "--debug-output", "--profile")
		switch option {
		case "c", "C", "--command", "--init-command":
			command = command || option == "c" || option == "--command"
			if attached {
				s.texts = append(s.texts, part(w, value))
				continue
			}
			var texts []word
			texts, args = nextText(args)
			s.texts = append(s.texts, texts...)
		case "f", "d", "o", "p", "--features", "--debug", "--debug-output", "--profile":
			if !attached {
				args = args[min(1, len(args)):]
			}
		}
	}
	switch {
	case command:
	case len(args) == 0:
		s.input = true
	default:
		s.script = args
	}
	return s
}

// splitOption finds the option that takes a value: one of the long ones, which may be shortened, or
// the first of letters in a group.
func splitOption(text, letters string, long ...string) (option, value string, attached bool) {
	if strings.HasPrefix(text, "--") {
		option, value, attached = strings.Cut(text, "=")
		if i := slices.IndexFunc(long, func(name string) bool { return shortened(option, name) }); i >= 0 {
			option = long[i]
		}
		return option, value, attached
	}
	at := strings.IndexAny(text, letters)
	if at < 0 {
		return text, "", false
	}
	value = text[at+1:]
	return text[at : at+1], value, value != ""
}

// suTexts are the texts that su gives to the user's shell. Its options may stand after the user.
func suTexts(args []word) []word {
	var found []word
	for len(args) > 0 {
		w := args[0]
		args = args[1:]
		if !w.isFlag() {
			continue
		}
		option, value, attached := splitOption(w.text, "cgGsw", "--command", "--session-command")
		switch option {
		case "c", "--command", "--session-command":
			if attached {
				found = append(found, part(w, value))
				continue
			}
			var texts []word
			texts, args = nextText(args)
			found = append(found, texts...)
		}
	}
	return found
}
