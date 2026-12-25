# shellcheck shell=bash
# hopper train worktree, the release folder of a repo's trains, for scripts/same-output (#343).
# shellcheck disable=SC2034,SC2153,SC2154 # read by scripts/same-output, or set by it; the rest is in gate.bash
COMMAND="train worktree"
# shellcheck source=gate.bash
[ -z "${SAME_ROOT:-}" ] || . "$SAME_ROOT/test/same-output/gate.bash"

WT="$HOME/git/app-train"

# What is in the release folder, besides git's own files, which differ between any two runs.
look() {
  if [ -d "$WT" ]; then
    (cd "$WT" && find . -name .git -prune -o -print | LC_ALL=C sort) >>"$HOME/release-folder.txt"
    printf '%s\n' "branch: $(git -C "$WT" rev-parse --abbrev-ref HEAD) mark: $(git -C "$WT" config hopper.releaseFolder)" \
      >>"$HOME/release-folder.txt"
  else
    echo 'no release folder' >>"$HOME/release-folder.txt"
  fi
}

case_arguments() {
  gate
  hopper_run train worktree --x
  hopper_run train worktree o/app o/web
  hopper_run train worktree app
  hopper_run train worktree o/other
  no_git
}

case_made_and_reused() {
  gate
  hopper_run train worktree o/app
  look
  hopper_run train worktree o/app
  look
  # With a change in it, it isn't used.
  echo x >"$WT/new.txt"
  hopper_run train worktree o/app
  rm "$WT/new.txt"
  # Broken: moved aside, and made again. The name it gets has the time.
  rm "$WT/.git/HEAD"
  hopper_run train worktree o/app
  sed -E 's/\.broken-[0-9]{14}/.broken-SOMETIME/' "$SAME_OUT/$CALL.stderr" >"$HOME/said" &&
    cat "$HOME/said" >"$SAME_OUT/$CALL.stderr" && rm "$HOME/said"
  look
  find "$HOME/git" -mindepth 1 -maxdepth 1 | sed -e "s|^$HOME/git/||" -e 's/\.broken-.*/.broken-SOMETIME/' | LC_ALL=C sort \
    >"$HOME/git-folders.txt"
  no_git
}

case_not_ours() {
  gate
  mkdir -p "$WT"
  echo x >"$WT/file"
  hopper_run train worktree o/app
  rm -rf "$WT"
  git init -q "$WT"
  hopper_run train worktree o/app
  no_git
}

# A worktree from before #28 becomes a clone, and keeps its ignored files.
case_worktree() {
  gate
  echo '*.local' >>git/app/.git/info/exclude
  git -C git/app worktree add -q --detach "$WT" main
  echo keep >"$WT/ignored.local"
  hopper_run train worktree o/app
  look
  no_git
}

case_no_checkout() {
  gate
  write_config owner=o project=1 "checkout.o/app=$HOME/nowhere"
  hopper_run train worktree o/app
  no_git
}
