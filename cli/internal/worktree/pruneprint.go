package worktree

import (
	"fmt"
	"io"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/holtonma/hopper/cli/internal/jsontext"
	"github.com/holtonma/hopper/cli/internal/run"
)

func write(env run.Env, text string) error {
	if _, err := io.WriteString(env.Stdout, text); err != nil {
		return fmt.Errorf("can't print the answer: %w", err)
	}
	return nil
}

func clean(text string) string { return string(jsontext.Clean([]byte(text))) }

// public is the worktree in --json.
func (i *item) public() *jsontext.Object {
	orNull := func(text string) any {
		if text == "" {
			return nil
		}
		return clean(text)
	}
	reasons := []any{}
	for _, reason := range i.reasons {
		reasons = append(reasons, clean(reason))
	}
	var size any
	if i.size != nil {
		size = *i.size
	}
	var o jsontext.Object
	o.Set("path", clean(i.path))
	o.Set("repo", i.repo)
	o.Set("checkout", clean(i.checkout))
	o.Set("branch", orNull(i.branch))
	o.Set("head", i.head)
	o.Set("issue", orNull(i.issue))
	o.Set("main", i.main)
	o.Set("missing", i.missing)
	o.Set("removable", i.removable())
	o.Set("reasons", reasons)
	o.Set("why", clean(i.why))
	o.Set("size", size)
	o.Set("removed", i.removed)
	o.Set("branch_deleted", i.branchDeleted)
	o.Set("note", clean(i.note))
	o.Set("error", orNull(i.failed))
	return &o
}

// human is a size for people.
func human(size *int64) string {
	if size == nil {
		return "size unknown"
	}
	switch bytes := float64(*size); {
	case bytes < 1<<20:
		return fmt.Sprintf("%.0f KB", math.Ceil(bytes/(1<<10)))
	case bytes < 1<<30:
		return fmt.Sprintf("%.0f MB", math.Round(bytes/(1<<20)))
	default:
		return strconv.FormatFloat(math.Round(bytes/(1<<30)*10)/10, 'f', -1, 64) + " GB"
	}
}

// summary is how many worktrees can go and how big they are, or "" for none.
func (p *pruner) summary() string {
	count, total := 0, int64(0)
	for _, i := range p.items {
		if i.removable() {
			count++
			if i.size != nil {
				total += *i.size
			}
		}
	}
	switch count {
	case 0:
		return ""
	case 1:
		return "1 worktree, " + human(&total)
	}
	return fmt.Sprintf("%d worktrees, %s", count, human(&total))
}

// line is a worktree in the list for people.
func (i *item) line() string {
	state, about := "kept", strings.Join(i.reasons, "; ")
	if i.removable() {
		state, about = "removable", i.why+", "+human(i.size)
		if i.branchDeleted {
			about += "; branch deleted"
		} else if i.note != "" {
			about += "; " + i.note
		}
	}
	if i.removed {
		state = "removed"
	} else if i.failed != "" {
		state, about = "failed", i.failed
	}
	branch := "(detached)"
	if i.branch != "" {
		branch = "(" + i.branch + ")"
	}
	return fmt.Sprintf("  %-9s  %s  %s  %s\n", state, i.path, branch, about)
}

// text is the list for people: by checkout, and those that can go first.
func (p *pruner) text() string {
	items := slices.DeleteFunc(slices.Clone(p.items), func(i *item) bool { return p.only == "" && i.main })
	slices.SortStableFunc(items, func(a, b *item) int {
		if order := strings.Compare(a.checkout, b.checkout); order != 0 {
			return order
		}
		switch {
		case a.removable() && !b.removable():
			return -1
		case b.removable() && !a.removable():
			return 1
		}
		return 0
	})
	var text strings.Builder
	for n, i := range items {
		if n == 0 || items[n-1].checkout != i.checkout {
			text.WriteString(i.repo + "  " + i.checkout + "\n")
		}
		text.WriteString(i.line())
	}
	if len(items) > 0 && p.only == "" {
		if summary := p.summary(); summary == "" {
			text.WriteString("Nothing can be removed.\n")
		} else {
			text.WriteString("Can be removed: " + summary + ". Nothing was removed; hopper worktree prune --remove PATH removes one.\n")
		}
	}
	return clean(text.String())
}
