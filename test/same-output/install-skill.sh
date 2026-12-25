# shellcheck shell=bash
# hopper install-skill, for scripts/same-output. Links aren't compared, so each case also says where its link goes.
# shellcheck disable=SC2034 # read by scripts/same-output
COMMAND="install-skill"

where() { # where the skill's link goes, in the version's own tree
  local dest="${CLAUDE_CONFIG_DIR:-$HOME/.claude}/skills/hopper" to
  to="$(readlink "$dest" || true)"
  case "$to" in
    '') echo 'no link' ;;
    "${SAME_HOPPER%/bin/hopper}/skill/hopper") echo 'its own skill' ;;
    *) echo "elsewhere: $to" ;;
  esac >>"$BATS_TEST_TMPDIR/where"
}

case_link_and_copy() {
  hopper_run install-skill
  where
  hopper_run install-skill
  where
  hopper_run install-skill --copy
  where
  hopper_run install-skill --copy --copy
  where
  hopper_run install-skill
  where
}

case_not_its_own() {
  mkdir -p "$HOME/.claude/skills" "$HOME/other"
  ln -s "$HOME/other" "$HOME/.claude/skills/hopper"
  hopper_run install-skill
  where
  rm "$HOME/.claude/skills/hopper"
  mkdir "$HOME/.claude/skills/hopper"
  echo mine >"$HOME/.claude/skills/hopper/SKILL.md"
  hopper_run install-skill --copy
  where
}

case_elsewhere() {
  local note
  export CLAUDE_CONFIG_DIR="$HOME/claude dir"
  write_config owner=o 'bin=/old'
  hopper_run install-skill
  where
  hopper_run install-skill --link
  mkdir -p "$XDG_CONFIG_HOME/hopper"
  rm "$XDG_CONFIG_HOME/hopper/config"
  mkdir "$XDG_CONFIG_HOME/hopper/config"
  hopper_run install-skill --copy
  note="hopper: couldn't record hopper's path in $XDG_CONFIG_HOME/hopper/config; the plugin's guard will look on PATH."
  differs stderr '' "$note" "a folder in the config's place is no longer written into"
  where
  export CLAUDE_CONFIG_DIR="$HOME/file"
  : >"$HOME/file"
  hopper_run install-skill
  differs_like stderr "mkdir: *
hopper: can't create $HOME/file/skills" "$note
hopper: can't create $HOME/file/skills" "mkdir's own words are gone, and the note about the config is said"
  rm -r "$XDG_CONFIG_HOME/hopper/config" # the old version left its temporary files in it
}
