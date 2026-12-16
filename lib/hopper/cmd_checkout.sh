# shellcheck shell=bash
# Sourced by bin/hopper. What the trains and worktree prune still need of a checkout, until they move to
# Go. checkout-state and worktree are in cli/internal/worktree, and DefaultBranch and fetch in
# cli/internal/checkout and worktree do the same as these.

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

# Fetch without prompting or hanging: sets the caller's fetch_env array. BatchMode only when
# the user hasn't chosen an ssh command of their own (GIT_SSH_COMMAND or core.sshCommand), so
# their key setup still works.
no_prompt_env() { # DIR
  fetch_env=(GIT_TERMINAL_PROMPT=0)
  if [ -z "${GIT_SSH_COMMAND:-}" ] && [ -z "$(git -C "$1" config --get core.sshCommand 2>/dev/null)" ]; then
    fetch_env+=("GIT_SSH_COMMAND=ssh -o BatchMode=yes -o ConnectTimeout=10")
  fi
}
