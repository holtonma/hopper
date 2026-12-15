package guard

import (
	"strings"

	"mvdan.cc/sh/v3/expand"
	"mvdan.cc/sh/v3/syntax"
)

// A word is one word of a command after quote removal. What only the shell can know (a variable, the
// output of a command) stays in it as its source text, marked unknown.
type word struct {
	text   string
	pieces []piece
	// output says that the word stands for what a command prints: <(...).
	output bool
}

type piece struct {
	text    string
	unknown bool
	quoted  bool // one word whatever it holds; never a pattern
}

func plain(text string) word {
	return word{text: text, pieces: []piece{{text: text, quoted: true}}}
}

func unknownWord(text string) word {
	return word{text: text, pieces: []piece{{text: text, unknown: true}}}
}

func (w word) known() bool {
	for _, p := range w.pieces {
		if p.unknown {
			return false
		}
	}
	return true
}

// onlyUnknown says that nothing of the word is known.
func (w word) onlyUnknown() bool {
	for _, p := range w.pieces {
		if !p.unknown && p.text != "" {
			return false
		}
	}
	return !w.known()
}

// splits says that the shell may make several words of it.
func (w word) splits() bool {
	for _, p := range w.pieces {
		if p.unknown && !p.quoted {
			return true
		}
	}
	return false
}

// globs says that file names may take its place.
func (w word) globs() bool {
	for _, p := range w.pieces {
		if !p.unknown && !p.quoted && strings.ContainsAny(p.text, "*?[") {
			return true
		}
	}
	return false
}

// isFlag says that it starts with a dash, whatever follows.
func (w word) isFlag() bool { return strings.HasPrefix(w.text, "-") }

// program is the name of the program the word runs, without its folder and in lower case, as macOS
// finds it in any case. False when it can't be told.
func (w word) program() (string, bool) {
	tail := ""
	for i := len(w.pieces) - 1; i >= 0; i-- {
		p := w.pieces[i]
		if p.unknown {
			return "", false
		}
		if at := strings.LastIndexByte(p.text, '/'); at >= 0 {
			tail = p.text[at+1:] + tail
			return strings.ToLower(tail), tail != ""
		}
		tail = p.text + tail
	}
	return strings.ToLower(strings.TrimPrefix(tail, "=")), true // zsh: =git is the path of git
}

// reader turns the parser's words into ours.
type reader struct {
	src string
	// home and state are the values of $HOME and $XDG_STATE_HOME.
	home, state string
	// assigned are the variables that the command itself sets, so those values no longer hold.
	assigned map[string]bool
}

// Braces make at most this many words of one; a word with more stays one unknown word.
const maxBraces = 64

// words reads one word of the source, which braces can make several.
func (r reader) words(w *syntax.Word) []word {
	if w == nil {
		return nil
	}
	split := &syntax.Word{Parts: append([]syntax.WordPart(nil), w.Parts...)}
	if !syntax.SplitBraces(split) || braceCount(split.Parts) > maxBraces {
		return []word{r.word(w)}
	}
	var out []word
	for one, err := range expand.BracesSeq(nil, split) {
		if err != nil {
			return []word{r.word(w)}
		}
		out = append(out, r.word(one))
	}
	return out
}

// braceCount is how many words the braces make, or more than maxBraces for a sequence.
func braceCount(parts []syntax.WordPart) int {
	n := 1
	for _, part := range parts {
		brace, ok := part.(*syntax.BraceExp)
		if !ok {
			continue
		}
		if brace.Sequence {
			return maxBraces + 1
		}
		sum := 0
		for _, elem := range brace.Elems {
			sum += braceCount(elem.Parts)
		}
		if n *= sum; n > maxBraces {
			return n
		}
	}
	return n
}

// word reads a word without looking at braces.
func (r reader) word(w *syntax.Word) word {
	var out word
	if w == nil {
		return out
	}
	r.parts(&out, w.Parts, false)
	if len(out.pieces) > 0 && !out.pieces[0].quoted && !out.pieces[0].unknown {
		if first := &out.pieces[0]; r.assigned["HOME"] && strings.HasPrefix(first.text, "~") {
			first.unknown = true
		} else {
			first.text = r.tilde(first.text)
		}
	}
	// Braces that weren't expanded: too many, or a sequence.
	if len(w.Parts) > 0 && !out.output {
		split := &syntax.Word{Parts: append([]syntax.WordPart(nil), w.Parts...)}
		if syntax.SplitBraces(split) && braceCount(split.Parts) > maxBraces {
			for i := range out.pieces {
				out.pieces[i].unknown, out.pieces[i].quoted = true, false
			}
		}
	}
	var text strings.Builder
	for _, p := range out.pieces {
		text.WriteString(p.text)
	}
	out.text = text.String()
	return out
}

func (r reader) tilde(text string) string {
	name, rest, _ := strings.Cut(text, "/")
	if name == "~" || (strings.HasPrefix(name, "~") && strings.HasSuffix(r.home, "/"+name[1:])) {
		if len(text) > len(name) {
			return r.home + "/" + rest
		}
		return r.home
	}
	return text
}

func (r reader) parts(out *word, parts []syntax.WordPart, quoted bool) {
	for _, part := range parts {
		switch part := part.(type) {
		case *syntax.Lit:
			r.literal(out, part.Value, quoted)
		case *syntax.SglQuoted:
			text := part.Value
			if part.Dollar {
				if decoded, err := expand.Literal(nil, &syntax.Word{Parts: []syntax.WordPart{part}}); err == nil {
					text = decoded
				}
			}
			out.pieces = append(out.pieces, piece{text: text, quoted: true})
		case *syntax.DblQuoted:
			if len(part.Parts) == 0 {
				out.pieces = append(out.pieces, piece{quoted: true})
			}
			r.parts(out, part.Parts, true)
		case *syntax.ParamExp:
			if value, ok := r.variable(part); ok {
				out.pieces = append(out.pieces, piece{text: value, quoted: true})
			} else {
				r.unknown(out, part, quoted)
			}
		case *syntax.ProcSubst:
			out.output = true
			r.unknown(out, part, quoted)
		default: // $(...), $((...)), patterns of ksh
			r.unknown(out, part, quoted)
		}
	}
}

func (r reader) unknown(out *word, part syntax.Node, quoted bool) {
	out.pieces = append(out.pieces, piece{text: r.source(part), unknown: true, quoted: quoted})
}

func (r reader) source(node syntax.Node) string {
	from, to := int(node.Pos().Offset()), int(node.End().Offset())
	if from < 0 || to > len(r.src) || from >= to {
		return "$?"
	}
	return r.src[from:to]
}

// hereDoc reads a here-document. A backslash is only special before another, $, ` and a line end, and
// nowhere when a part of the delimiter is quoted.
func (r reader) hereDoc(out *word, redirect *syntax.Redirect) {
	raw := strings.ContainsAny(r.source(redirect.Word), "'\"\\")
	for _, part := range redirect.Hdoc.Parts {
		lit, ok := part.(*syntax.Lit)
		switch {
		case !ok:
			r.parts(out, []syntax.WordPart{part}, true)
		case raw:
			out.pieces = append(out.pieces, piece{text: lit.Value, quoted: true})
		default:
			r.escaped(out, lit.Value, true, "\\$`\n")
		}
	}
}

// literal adds the text of a word, or of a part of it in double quotes.
func (r reader) literal(out *word, text string, quoted bool) {
	special := ""
	if quoted {
		special = "\"\\$`\n"
	}
	r.escaped(out, text, quoted, special)
}

// escaped adds text with its backslashes resolved, as pieces: an escaped character is quoted. special
// are the characters that a backslash works on; "" is all of them.
func (r reader) escaped(out *word, text string, quoted bool, special string) {
	start := 0
	add := func(text string, quoted bool) {
		if text != "" {
			out.pieces = append(out.pieces, piece{text: text, quoted: quoted})
		}
	}
	for i := 0; i+1 < len(text); i++ {
		if text[i] != '\\' || special != "" && strings.IndexByte(special, text[i+1]) < 0 {
			continue
		}
		add(text[start:i], quoted)
		if text[i+1] != '\n' {
			add(text[i+1:i+2], true)
		}
		i++
		start = i + 1
	}
	add(text[start:], quoted)
}

// variable is the value of $HOME or $XDG_STATE_HOME, also with a default: ${XDG_STATE_HOME:-...}.
func (r reader) variable(p *syntax.ParamExp) (string, bool) {
	if p.Param == nil || r.assigned[p.Param.Value] || p.Excl || p.Length || p.Width || p.IsSet ||
		p.Flags != nil || p.NestedParam != nil || p.Index != nil || len(p.Subscripts) > 0 ||
		len(p.Modifiers) > 0 || p.Slice != nil || p.Repl != nil {
		return "", false
	}
	if p.Exp != nil && p.Exp.Op != syntax.DefaultUnset && p.Exp.Op != syntax.DefaultUnsetOrNull {
		return "", false
	}
	switch p.Param.Value {
	case "HOME":
		return r.home, true
	case "XDG_STATE_HOME":
		return r.state, true
	}
	return "", false
}
