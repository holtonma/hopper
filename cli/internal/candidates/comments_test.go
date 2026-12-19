package candidates

import (
	"fmt"
	"strings"
	"testing"

	"github.com/holtonma/hopper/cli/internal/board"
	"github.com/holtonma/hopper/cli/internal/gh"
)

// hear gives comments to listen, and returns bump, prep and the answers in short.
func hear(labels []string, bodies ...string) string {
	var comments []gh.Comment
	for i, body := range bodies {
		comments = append(comments, gh.Comment{Body: body, CreatedAt: new(fmt.Sprint(i))})
	}
	s := listen(comments, board.Item{Labels: labels})
	var parts []string
	if s.Bump != nil {
		parts = append(parts, "bump "+*s.Bump.At)
	}
	if s.Prep != nil {
		parts = append(parts, fmt.Sprintf("prep %s [%s %s %s]", *s.Prep.At, s.Prep.Verdict, s.Prep.PlannedAt, s.Prep.Replaces))
	}
	for _, answer := range s.Answers {
		parts = append(parts, "answer "+*answer.At)
	}
	return strings.Join(parts, ", ")
}

func TestWhatTheCommentsSay(t *testing.T) {
	const prep = "Duet prep:"
	tests := []struct {
		name     string
		comments []string
		want     string
	}{
		{"none", nil, ""},
		{"a bump", []string{"Train bump: CI"}, "bump 0"},
		{"a bump after white space", []string{"\r\n  Train bump: CI"}, "bump 0"},
		{"the newest bump", []string{"Train bump: a", "Train bump: b"}, "bump 1"},
		{"a bump that was answered", []string{"Train bump: CI", "fixed"}, ""},
		{"a hold that ended after a bump", []string{"Train bump: CI", "No longer waiting: o/app#1 shipped."}, "bump 0"},
		{"a bump that isn't at the start", []string{"The Train bump: CI"}, ""},
		{"no prep, so no answers but a marked one", []string{"hello", "\n Owner answer: yes"}, "answer 1"},
		{"a prep", []string{prep + "\n**Verdict:** Ready-For-Claude\nPlanned at: ABCDEF0"}, "prep 0 [ready-for-claude abcdef0 ]"},
		{"a prep with its marks", []string{prep + "\r\n> - _Verdict_: `needs-owner`.\r\n- **Planned at**: `0123456789abcdef` (main)"}, "prep 0 [needs-owner 0123456789abcdef ]"},
		{"white space that isn't ASCII", []string{prep + "\n Verdict: ready\n　Planned at: abcdef0 "}, "prep 0 [ready abcdef0 ]"},
		{"a commit that is too long", []string{prep + "\nPlanned at: " + strings.Repeat("a", 41)}, "prep 0 [  ]"},
		{"a commit that goes on", []string{prep + "\nPlanned at: abcdef0x\nPlanned at: abcdef1"}, "prep 0 [ abcdef1 ]"},
		{"the first verdict counts", []string{prep + "\nno Verdict: a\nVerdict: b\nVerdict: c"}, "prep 0 [b  ]"},
		{"one that replaces another", []string{prep, "Duet prep (supersedes the one from 2026-12-01):"}, "prep 1 [  2026-12-01]"},
		{"no prep", []string{"Duet prep", "Duet prep: x", "Duet prep (supersedes the one from 1 May):"}, ""},
		{"what people say after a prep", []string{"before", prep, "Use blue.", "and green"}, "prep 1 [  ], answer 2, answer 3"},
		{"a new prep has what was said, except marked answers", []string{prep, "a", "Owner answer: b", prep, "c"}, "prep 3 [  ], answer 2, answer 4"},
		{"what machines say", []string{prep, "Lane park: q", "Train bump: x", "Train revert: x", "Train exclusion: x", "Implemented in #3",
			"Shipped in v1", "Merged in abcdef0.", "No longer waiting: x", "Duet prep notes"}, "prep 0 [  ]"},
		{"nearly a machine", []string{prep, "Merged in abcdef0. Thanks", "Merged in abc."}, "prep 0 [  ], answer 1, answer 2"},
	}
	for _, tt := range tests {
		if got := hear(nil, tt.comments...); got != tt.want {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}
	// Without a verdict in it, the label is the verdict.
	for labels, want := range map[string]string{"Needs-Owner": "needs-owner", "bug": "", "needs-owner,Ready-for-Claude": "ready-for-claude"} {
		if got := hear(strings.Split(labels, ","), prep); got != "prep 0 ["+want+"  ]" {
			t.Errorf("%s: got %q", labels, got)
		}
	}
	if got := hear([]string{"needs-owner"}, prep+"\nVerdict: ready"); got != "prep 0 [ready  ]" {
		t.Errorf("its own verdict comes first: %q", got)
	}
}
