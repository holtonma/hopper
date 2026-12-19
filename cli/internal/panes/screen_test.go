package panes

import (
	"strings"
	"testing"
)

const limit = "You've hit your 5-hour limit · resets 3pm (America/New_York)"

const rule = "────────"

func TestReadScreen(t *testing.T) {
	const rule = "──────"
	empty := "\n" + rule + "\n❯\u00a0\n" + rule
	for _, tt := range []struct {
		name, in string
		want     Screen
	}{
		{"nothing", "", Screen{}},
		{
			"a banner", "a\n\n  ⎿\u00a0 " + limit + "  " + empty + "\n\n",
			Screen{Prompt: true, Above: "a\n\n  ⎿  " + limit, Line: limit, Near: "  ⎿  " + limit},
		},
		{"a box", "⏺ hi\n╭────╮\n│ >  │\n╰────╯\n  ? for shortcuts", Screen{Prompt: true, Above: "⏺ hi", Line: "hi"}},
		{
			"hints", "● one\n  ⎿ /upgrade now\n✻ Worked for 3m 2s" + empty,
			Screen{Prompt: true, Above: "● one\n  ⎿ /upgrade now\n✻ Worked for 3m 2s", Line: "one"},
		},
		{"hints only", "/upgrade" + empty, Screen{Prompt: true, Above: "/upgrade"}},
		{"a draft", "usage limit\n" + rule + "\n❯ hi\n" + rule, Screen{Line: "usage limit", Near: "usage limit"}},
		{"a box without spaces", "usage limit\n────\n│❯│\n────", Screen{Prompt: true, Above: "usage limit", Line: "usage limit", Near: "usage limit"}},
		{"an odd space in the box", "a\n────\n\u2003❯\u2003\u2003│\n────", Screen{Prompt: true, Above: "a", Line: "a"}},
		{"a draft after an odd space", "a\n────\n❯\u2003hi\n────", Screen{Line: "a"}},
		{"a menu", "a" + empty + "\n❯ 1. Stop", Screen{Line: "a"}},
		{"a long footer", "a" + empty + strings.Repeat("\nx", 9), Screen{Line: "a"}},
		{
			"going on by itself", "Continuing automatically at 3" + empty,
			Screen{Prompt: true, Auto: true, Above: "Continuing automatically at 3", Line: "Continuing automatically at 3"},
		},
		{"working", "a" + empty + "\n  ESC to interrupt", Screen{Prompt: true, Auto: true, Interrupt: true, Above: "a", Line: "a"}},
		{"working, with a draft", rule + "\n❯ hi\n" + rule + "\nesc to interrupt", Screen{Interrupt: true}},
		{"far up it proves nothing", "esc to interrupt" + strings.Repeat("\nx", 10), Screen{Line: "x"}},
		{
			"60 lines, and 40 above the box", "usage limit" + strings.Repeat("\nx", 80) + empty,
			Screen{Prompt: true, Above: strings.Repeat("x\n", 39) + "x", Line: "x"},
		},
		{"odd bytes", "nul \x00here \xff" + empty, Screen{Prompt: true, Above: "nul here \ufffd", Line: "nul here \ufffd"}},
	} {
		if got := ReadScreen(tt.in); got != tt.want {
			t.Errorf("%s:\n got %+v\nwant %+v", tt.name, got, tt.want)
		}
	}
}

// The menu of commands is above the box while /clear is in it (Claude Code 2.1.347, as rex captured it).
func TestReadBoxUnderTheCommandMenu(t *testing.T) {
	scr, box := ReadBox("⏺ Done.\n\n  ❯ /clear                          Start a new session with empty context;\n" +
		"                                    loops carry over, and the old one stays i…\n" +
		rule + "\n❯ /clear\n" + rule + "\n  ⏵⏵ auto mode on (shift+tab to cycle)\n")
	if box != "/clear" || !scr.Prompt || scr.Auto {
		t.Errorf("box %q, prompt %t, auto %t", box, scr.Prompt, scr.Auto)
	}
}

// As rex captured them from Claude Code 2.1.347.
func TestReadBox(t *testing.T) {
	const bar, footer = "\x1b[0m\x1b[38;2;136;136;136m────────────\x1b[0m\r\n", "\x1b[2C\x1b[0m\x1b[38;2;255;193;7m⏵⏵ auto mode on\x1b[0m\x1b[38;2;168;168;168m (shift+tab to cycle)\x1b[0m"
	for name, tt := range map[string]struct {
		in, box string
		prompt  bool
	}{
		"empty":           {"❯ \r\n", "", true},
		"a hint":          {"❯ \x1b[0m\x1b[2mTry \"edit cmd_depart.sh to…\"\x1b[0m\r\n", "", true},
		"the same, typed": {"❯ Try \"a thing\"\r\n", `Try"athing"`, true},
		"wrapped":         {"❯ /hopper:conductor o/a-long-name\r\n\x1b[2C--since 1\r\n", "/hopper:conductoro/a-long-name--since1", true},
		"colors":          {"❯ \x1b[38;2;2;2;2ma\x1b[48;5;2mb\x1b[1;2mc\x1b[22md\x1b[C\x1b[Ke\r\n", "abde", true},
		"an unsent clear": {"❯ /clear\r\n", "/clear", true},
		"no box":          {"$ ls\r\n", "", false},
	} {
		t.Run(name, func(t *testing.T) {
			scr, box := ReadBox("⏺ Done.\r\n\r\n" + bar + tt.in + bar + footer)
			if box != tt.box || scr.Prompt != tt.prompt {
				t.Errorf("box %q, prompt %t; want %q, %t", box, scr.Prompt, tt.box, tt.prompt)
			}
			if tt.prompt && scr.Line != "Done." {
				t.Errorf("the last message is %q", scr.Line)
			}
		})
	}
}
