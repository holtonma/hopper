#!/bin/bash
# Install hopper from this checkout:
#
#   ./install.sh [--prefix DIR] [--no-skill]   link DIR/bin/hopper to this checkout (DIR: ~/.local)
#                                              and link the /hopper skill into ~/.claude/skills
#   ./install.sh [--prefix DIR] --uninstall    remove both links again
#
# Links, not copies: pulling this checkout upgrades hopper and the skill. Nothing is
# downloaded, and no shell startup file is edited.
set -euo pipefail

prefix="${PREFIX:-$HOME/.local}"
uninstall=0
skill=1
while [ $# -gt 0 ]; do
  case "$1" in
    --prefix)
      [ $# -ge 2 ] || {
        echo "install.sh: --prefix needs a folder." >&2
        exit 2
      }
      prefix="$2"
      shift
      ;;
    --no-skill) skill=0 ;;
    --uninstall) uninstall=1 ;;
    -h | --help)
      sed -n '2,9p' "$0" | sed 's/^# \{0,1\}//'
      exit 0
      ;;
    *)
      echo "install.sh: unknown option: $1 (see --help)" >&2
      exit 2
      ;;
  esac
  shift
done

case "$prefix" in /*) ;; *) prefix="$PWD/$prefix" ;; esac
src="$(cd "$(dirname "$0")" && pwd -P)"
link="$prefix/bin/hopper"
skill_link="${CLAUDE_CONFIG_DIR:-$HOME/.claude}/skills/hopper"

die() {
  echo "install.sh: $*" >&2
  exit 1
}

# Only ever replace or remove our own link, never a file someone else put there.
[ ! -e "$link" ] || [ -L "$link" ] || die "$link exists and is not a link; not touching it."

if [ "$uninstall" = 1 ]; then
  rm -f "$link"
  if [ -L "$skill_link" ] && [ "$(readlink "$skill_link")" = "$src/skill/hopper" ]; then
    rm -f "$skill_link"
  fi
  echo "hopper removed from $prefix."
  exit 0
fi

command -v jq >/dev/null 2>&1 || echo "install.sh: note: hopper needs jq (brew install jq)." >&2
command -v gh >/dev/null 2>&1 || echo "install.sh: note: hopper needs gh (https://cli.github.com)." >&2

mkdir -p "$prefix/bin"
ln -sfn "$src/bin/hopper" "$link"
echo "linked $link -> $src/bin/hopper"
[ "$skill" = 0 ] || "$link" install-skill
case ":$PATH:" in *":$prefix/bin:"*) ;; *) echo "Add $prefix/bin to your PATH." ;; esac
echo "Next: gh auth refresh -s project, then hopper init"
