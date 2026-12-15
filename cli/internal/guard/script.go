package guard

import (
	"errors"
	"maps"
	"slices"
	"strings"

	"mvdan.cc/sh/v3/syntax"
)

// A script is a command line taken apart: the simple commands in it, wherever they are.
type script struct {
	commands []command
	// words are all its words: redirection targets and the values of assignments too.
	words []word
	// subs are its $(...), `...` and <(...), which are checked on their own.
	subs     []substitution
	comments []string
	// compound says that it has more than simple commands joined by && || | & ; and newlines, or a
	// <(...), so the folder isn't followed.
	compound bool
	// texts are its here-documents and <<< texts, whichever command and descriptor they are for.
	texts []word
	// fed says that something in it reads another command, through a | or a <(...).
	fed bool
	// assigned are the variables that stay set for later commands.
	assigned map[string]bool
	values   values
	// background says that a part of it runs in the background, and either that it has a ||.
	background, either bool
}

type substitution struct {
	text string
	at   uint // where it starts
}

type command struct {
	// end is where it ends, here-documents included: the substitutions before that run before it, or
	// before a command ahead of it.
	end uint
	// before is what stands between it and the command before: "" ; && || | & or ( for a compound one.
	before  string
	negated bool
	// nested says that it stands in a block, a loop, a pipe or the like, so it may not run, or not in this
	// shell. line is the number of the statement it is in.
	nested  bool
	line    int
	loops   []string // the variables of the for loops around it
	sets    bool     // it only sets variables
	assigns []assign
	words   []word
	writes  []redirect
	// stdin is the text that it reads, when that is its only input redirection.
	stdin *word
}

type assign struct {
	name  string
	value word
	naked bool // export NAME: it is given no value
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
		f.findValues(file)
		f.stmts(file.Stmts, "")
		if f.err == nil {
			scripts = append(scripts, f.script)
		}
	}
	return scripts
}

type flattener struct {
	*script
	read  reader
	err   error
	depth int      // how many blocks and pipes we are in
	line  int      // the statement outside of them
	loops []string // the variables of the for loops we are in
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
			f.subs = append(f.subs, substitution{text: f.inside(node, node.Backquotes), at: node.Pos().Offset()})
			return false
		case *syntax.ProcSubst:
			f.subs = append(f.subs, substitution{text: f.inside(node, false), at: node.Pos().Offset()})
			f.compound = true
			f.fed = f.fed || node.Op == syntax.CmdOut // >(...) reads what the command writes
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

func (f *flattener) stmts(stmts []*syntax.Stmt, before string) {
	for i, stmt := range stmts {
		if f.depth == 0 {
			f.line++
		}
		f.background = f.background || stmt.Background || stmt.Disown
		if i > 0 {
			before = ";"
			if stmts[i-1].Background || stmts[i-1].Disown {
				before = "&"
			}
		}
		f.stmt(stmt, before)
	}
}

func (f *flattener) inner(lists ...[]*syntax.Stmt) {
	f.compound = true
	f.depth++
	for _, list := range lists {
		f.stmts(list, "(")
	}
	f.depth--
}

var errNewSyntax = errors.New("a kind of command that the guard doesn't know")

func (f *flattener) stmt(stmt *syntax.Stmt, before string) {
	if stmt == nil {
		return
	}
	out := command{before: before, negated: stmt.Negated, end: stmt.End().Offset(), nested: f.depth > 0, line: f.line, loops: f.loops}
	inputs := 0
	for _, r := range stmt.Redirs {
		if f.redirect(&out, r) {
			inputs++
		}
	}
	if inputs > 1 {
		out.stdin = nil
	}
	switch cmd := stmt.Cmd.(type) {
	case nil:
	case *syntax.CallExpr:
		out.sets = len(cmd.Args) == 0
		for _, a := range cmd.Assigns {
			f.assign(&out, a)
		}
		for _, arg := range cmd.Args {
			out.words = append(out.words, f.read.words(arg)...)
		}
	case *syntax.DeclClause:
		out.sets = true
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
		joint := map[syntax.BinCmdOperator]string{syntax.AndStmt: "&&", syntax.OrStmt: "||"}[cmd.Op]
		f.either = f.either || joint == "||"
		pipe := 0
		if joint == "" {
			joint, f.fed, pipe = "|", true, 1
		}
		f.depth += pipe
		f.stmt(cmd.X, before)
		f.stmt(cmd.Y, joint)
		f.depth -= pipe
	case *syntax.TimeClause:
		f.stmt(cmd.Stmt, before)
	case *syntax.CoprocClause:
		f.background = true
		f.inner([]*syntax.Stmt{cmd.Stmt})
	case *syntax.Subshell:
		f.inner(cmd.Stmts)
	case *syntax.Block:
		f.inner(cmd.Stmts)
	case *syntax.TryClause:
		f.inner(cmd.Try.Stmts, cmd.Always.Stmts)
	case *syntax.IfClause:
		for part := cmd; part != nil; part = part.Else {
			f.inner(part.Cond, part.Then)
		}
	case *syntax.WhileClause:
		f.inner(cmd.Cond, cmd.Do)
	case *syntax.ForClause:
		around := f.loops
		if each, ok := cmd.Loop.(*syntax.WordIter); ok && each.Name != nil {
			f.loops = append(slices.Clip(around), each.Name.Value)
		}
		f.inner(cmd.Do)
		f.loops = around
	case *syntax.RepeatClause:
		f.inner(cmd.Do)
	case *syntax.CaseClause:
		for _, item := range cmd.Items {
			f.inner(item.Stmts)
		}
	case *syntax.FuncDecl:
		f.inner([]*syntax.Stmt{cmd.Body})
	default:
		f.err = errNewSyntax
	}
	if len(out.words)+len(out.assigns)+len(out.writes) > 0 {
		f.commands = append(f.commands, out)
	}
}

func (f *flattener) assign(out *command, a *syntax.Assign) {
	if a.Name != nil {
		out.assigns = append(out.assigns, assign{name: a.Name.Value, value: f.read.word(a.Value), naked: a.Naked})
	}
}

// redirect notes what a redirection reads or writes, and says whether it is about input.
func (f *flattener) redirect(out *command, r *syntax.Redirect) bool {
	toStdin := r.N == nil || r.N.Value == "0"
	switch r.Op {
	case syntax.RdrIn, syntax.DplIn:
		f.fed = f.fed || f.read.word(r.Word).output
	case syntax.Hdoc, syntax.DashHdoc, syntax.WordHdoc:
		var text word
		if r.Op == syntax.WordHdoc {
			text = f.read.word(r.Word)
		} else if r.Hdoc != nil {
			f.read.hereDoc(&text, r)
			for _, p := range text.pieces {
				text.text += p.text
			}
		}
		f.texts = append(f.texts, text)
		if toStdin {
			out.stdin = &text
		}
	default:
		target := f.read.word(r.Word)
		fd := r.Op == syntax.DplOut && target.known() && strings.Trim(target.text, "0123456789-") == ""
		out.writes = append(out.writes, redirect{target: target, toFD: fd})
		return r.N != nil && toStdin || r.Op == syntax.RdrInOut
	}
	return true
}
