package guard

import (
	"errors"
	"maps"
	"strings"

	"mvdan.cc/sh/v3/syntax"
)

// A script is a command line taken apart: the simple commands in it, wherever they are.
type script struct {
	commands []command
	// words are all its words: redirection targets and the values of assignments too.
	words []word
	// subs are the texts of its $(...), `...` and <(...), which are checked on their own.
	subs     []string
	comments []string
	// compound says that it has more than simple commands joined by && || | & ; and newlines, or a
	// <(...), so the folder isn't followed.
	compound bool
	// assigned are the variables that stay set for later commands.
	assigned map[string]bool
}

type command struct {
	// before is what stands between it and the command before: "" ; && || | & or ( for a compound one.
	before  string
	negated bool
	assigns []assign
	words   []word
	writes  []redirect
	input
}

// input is what a command reads: stdin is the text that a here-document or <<< gives it, or the
// block around it; piped says that it reads another command.
type input struct {
	stdin *word
	piped bool
}

type assign struct {
	name  string
	value word
}

// redirect is an output redirection; toFD says that its target is another descriptor, not a file.
type redirect struct {
	target word
	toFD   bool
}

var dialects = []syntax.LangVariant{syntax.LangBash, syntax.LangZsh}

// parse reads text as every shell that Claude Code may hand it to, and returns what could be read.
func parse(text, home, state string, assigned map[string]bool) []*script {
	var scripts []*script
	for _, dialect := range dialects {
		file, err := syntax.NewParser(syntax.Variant(dialect), syntax.KeepComments(true)).Parse(strings.NewReader(text), "")
		if err != nil {
			continue
		}
		f := &flattener{
			script: &script{assigned: map[string]bool{}},
			read:   reader{src: text, home: home, state: state, assigned: maps.Clone(assigned)},
		}
		if f.read.assigned == nil {
			f.read.assigned = map[string]bool{}
		}
		f.findAssigned(file)
		f.collect(file)
		f.stmts(file.Stmts, "", input{})
		if f.err == nil {
			scripts = append(scripts, f.script)
		}
	}
	return scripts
}

type flattener struct {
	*script
	read reader
	err  error
}

// findAssigned notes the variables that the script sets for itself.
func (f *flattener) findAssigned(file *syntax.File) {
	note := func(assigns []*syntax.Assign) {
		for _, a := range assigns {
			if a.Name != nil && !a.Naked {
				f.assigned[a.Name.Value] = true
				f.read.assigned[a.Name.Value] = true
			}
		}
	}
	syntax.Walk(file, func(node syntax.Node) bool {
		switch node := node.(type) {
		case *syntax.CallExpr:
			if len(node.Args) == 0 {
				note(node.Assigns)
			}
		case *syntax.DeclClause:
			note(node.Args)
		}
		return true
	})
}

// collect gathers what matters wherever it stands: words, comments and commands inside words.
func (f *flattener) collect(file *syntax.File) {
	var visit func(node syntax.Node) bool
	visit = func(node syntax.Node) bool {
		switch node := node.(type) {
		case *syntax.Comment:
			f.comments = append(f.comments, node.Text)
		case *syntax.Redirect:
			if node.Word != nil && node.Op != syntax.Hdoc && node.Op != syntax.DashHdoc {
				syntax.Walk(node.Word, visit)
			}
			if node.Hdoc != nil { // text, not words; but commands in it run
				syntax.Walk(node.Hdoc, func(inner syntax.Node) bool {
					switch inner.(type) {
					case *syntax.CmdSubst, *syntax.ProcSubst:
						return visit(inner)
					}
					return true
				})
			}
			return false
		case *syntax.CmdSubst:
			f.subs = append(f.subs, f.inside(node, node.Backquotes))
			return false
		case *syntax.ProcSubst:
			f.subs = append(f.subs, f.inside(node, false))
			f.compound = true
			return false
		case *syntax.Word:
			f.words = append(f.words, f.read.words(node)...)
		}
		return true
	}
	syntax.Walk(file, visit)
}

// inside is the command text of $(...), `...`, <(...) and the like.
func (f *flattener) inside(node syntax.Node, backquotes bool) string {
	text := f.read.source(node)
	if backquotes {
		text = strings.TrimSuffix(strings.TrimPrefix(text, "`"), "`")
		return strings.NewReplacer("\\`", "`", `\\`, `\`, `\$`, `$`).Replace(text)
	}
	if len(text) < 3 {
		return ""
	}
	return text[2 : len(text)-1]
}

func (f *flattener) stmts(stmts []*syntax.Stmt, before string, in input) {
	for i, stmt := range stmts {
		if i > 0 {
			before = ";"
			if stmts[i-1].Background || stmts[i-1].Disown {
				before = "&"
			}
		}
		f.stmt(stmt, before, in)
	}
}

func (f *flattener) inner(lists ...[]*syntax.Stmt) func(input) {
	return func(in input) {
		f.compound = true
		for _, list := range lists {
			f.stmts(list, "(", in)
		}
	}
}

var errNewSyntax = errors.New("a kind of command that the guard doesn't know")

func (f *flattener) stmt(stmt *syntax.Stmt, before string, in input) {
	if stmt == nil {
		return
	}
	out := command{before: before, negated: stmt.Negated, input: in}
	for _, r := range stmt.Redirs {
		f.redirect(&out, r)
	}
	in = out.input // what stands inside reads the same
	switch cmd := stmt.Cmd.(type) {
	case nil:
	case *syntax.CallExpr:
		for _, a := range cmd.Assigns {
			f.assign(&out, a)
		}
		for _, arg := range cmd.Args {
			out.words = append(out.words, f.read.words(arg)...)
		}
	case *syntax.DeclClause:
		out.words = append(out.words, plain(cmd.Variant.Value))
		for _, a := range cmd.Assigns {
			f.assign(&out, a)
		}
		for _, a := range cmd.Args {
			f.assign(&out, a)
			if a.Name == nil && a.Value != nil {
				out.words = append(out.words, f.read.words(a.Value)...)
			}
		}
	case *syntax.TestClause, *syntax.ArithmCmd, *syntax.LetClause:
		// They run nothing but the substitutions in them, which collect found.
	case *syntax.BinaryCmd:
		f.stmt(cmd.X, before, in)
		joint := map[syntax.BinCmdOperator]string{syntax.AndStmt: "&&", syntax.OrStmt: "||"}[cmd.Op]
		if joint == "" {
			joint, in = "|", input{piped: true}
		}
		f.stmt(cmd.Y, joint, in)
	case *syntax.TimeClause:
		f.stmt(cmd.Stmt, before, in)
	case *syntax.CoprocClause:
		f.inner([]*syntax.Stmt{cmd.Stmt})(in)
	case *syntax.Subshell:
		f.inner(cmd.Stmts)(in)
	case *syntax.Block:
		f.inner(cmd.Stmts)(in)
	case *syntax.TryClause:
		f.inner(cmd.Try.Stmts, cmd.Always.Stmts)(in)
	case *syntax.IfClause:
		for part := cmd; part != nil; part = part.Else {
			f.inner(part.Cond, part.Then)(in)
		}
	case *syntax.WhileClause:
		f.inner(cmd.Cond, cmd.Do)(in)
	case *syntax.ForClause:
		f.inner(cmd.Do)(in)
	case *syntax.RepeatClause:
		f.inner(cmd.Do)(in)
	case *syntax.CaseClause:
		for _, item := range cmd.Items {
			f.inner(item.Stmts)(in)
		}
	case *syntax.FuncDecl:
		f.inner([]*syntax.Stmt{cmd.Body})(in)
	default:
		f.err = errNewSyntax
	}
	if len(out.words)+len(out.assigns)+len(out.writes) > 0 {
		f.commands = append(f.commands, out)
	}
}

func (f *flattener) assign(out *command, a *syntax.Assign) {
	if a.Name != nil {
		out.assigns = append(out.assigns, assign{name: a.Name.Value, value: f.read.word(a.Value)})
	}
}

func (f *flattener) redirect(out *command, r *syntax.Redirect) {
	switch r.Op {
	case syntax.RdrIn, syntax.DplIn:
	case syntax.Hdoc, syntax.DashHdoc:
		var text word
		if r.Hdoc != nil {
			f.read.parts(&text, r.Hdoc.Parts, true)
			for _, p := range text.pieces {
				text.text += p.text
			}
		}
		out.stdin = &text
	case syntax.WordHdoc:
		text := f.read.word(r.Word)
		out.stdin = &text
	default:
		target := f.read.word(r.Word)
		fd := r.Op == syntax.DplOut && target.known() && strings.Trim(target.text, "0123456789-") == ""
		out.writes = append(out.writes, redirect{target: target, toFD: fd})
	}
}
