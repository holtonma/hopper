// Package rex is everything hopper board knows about Rex, so that a change in Rex's unfinished block
// interface touches only this file.
//
// Today the board is an ordinary terminal program, and in Rex it runs in an ordinary pane. Rex's block
// plugins (an external process with a terminal UI, declared in init.lua with rex.plugin) are only in the
// Rex Server 1.1.0 previews and not documented yet, so nothing here uses them. A native block will need:
//
//   - resizing: the block's size when it opens and each time it changes, as SIGWINCH and TIOCGWINSZ give
//     it in a pane today;
//   - keys: the keys Rex keeps for itself inside a block, listed in Reserved, so the board binds none of
//     them (it uses plain keys, Esc and Ctrl-C only);
//   - a restart: Rex restoring the block after it restarts, and handing the board back its place (screen,
//     repo, cursor), which the board would then keep in the block's own state instead of in memory.
package rex

import "github.com/holtonma/hopper/cli/internal/screens"

// Place is where the board runs.
type Place struct {
	InRex bool
	Block string // the Rex block, in a Rex pane
}

// Detect says where the board runs, from the settings Rex gives the processes in its panes.
func Detect(getenv func(string) string) Place {
	block := getenv("REX_BLOCK")
	return Place{InRex: block != "", Block: block}
}

// Words says where the board runs, for its help.
func (p Place) Words() string {
	if p.InRex {
		return "in a Rex pane"
	}
	return "in a terminal"
}

// Places are where the board can run, for its messages.
const Places = "a terminal or a Rex pane"

// Reserved are the keys that Rex takes for itself in a block. None are documented yet.
var Reserved []screens.Key
