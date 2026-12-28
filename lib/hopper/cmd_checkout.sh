# shellcheck shell=bash
# Sourced by bin/hopper. What the trains still need of a checkout, until they move to Go. checkout-state
# and worktree are in cli/internal/worktree, and DefaultBranch in cli/internal/checkout and noPrompt in
# cli/internal/worktree do the same as these.

# The default branch of the checkout at DIR (main, master, ...), from origin/HEAD, else
# origin/main or origin/master. Nothing when it can't tell. No network.
default_branch() { # DIR
  local ref b
  if ref="$(git -C "$1" symbolic-ref -q --short refs/remotes/origin/HEAD 2>/dev/null)" && [ -n "$ref" ]; then
    printf '%s' "${ref#origin/}"
    return 0
  fi
  for b in main master; do
    if git -C "$1" rev-parse -q --verify "refs/remotes/origin/$b" >/dev/null 2>&1; then
      printf '%s' "$b"
      return 0
    fi
  done
  return 1
}
