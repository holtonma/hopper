# shellcheck shell=bash
# Sourced by bin/hopper. Merge rules (trains.merge_rules in .hopper/conductor.json): files a repo
# says can be merged without judgment when git finds a conflict in them. Each rule takes only the
# conflicts it is sure of; with any other, the car goes back to its lane as without rules.

# 0 when every conflict in a --diff3 merge on stdin (markers 40 long) only adds lines: its base
# part is empty. The markers are compared as text, since mawk doesn't know {40}. The text can hold a
# line of 40 or more "=" too: a longer one is no separator, and a second separator is refused.
only_additions() {
  LC_ALL=C awk '
    BEGIN {
      for (i = 0; i < 40; i++) { l = l "<"; b = b "|"; s = s "="; r = r ">" }
      part = 0; n = 0; bad = 0
    }
    { sub(/\r$/, "") }
    part == 0 && index($0, l " ") == 1 { part = 1; next }
    part == 1 && index($0, b " ") == 1 { part = 2; next }
    part == 2 { if ($0 == s) part = 3; else bad = 1; next }
    part == 3 && $0 == s { bad = 1 }
    part == 3 && index($0, r " ") == 1 { part = 0; n++ }
    END { exit !(n > 0 && part == 0 && !bad) }'
}

# union: both sides added lines at the same spot; keep both, ours first.
merge_union() { # DIR BASE OURS THEIRS OUT
  local rc=0
  git -C "$1" merge-file -p -q --diff3 --marker-size=40 "$3" "$2" "$4" >"$5" 2>/dev/null || rc=$?
  [ "$rc" -ge 1 ] && [ "$rc" -le 127 ] || return 1
  only_additions <"$5" || return 1
  # Again, because --diff3 repeats the lines both sides added, like a new heading.
  git -C "$1" merge-file -p -q --union "$3" "$2" "$4" >"$5" 2>/dev/null
}

# The N of a schema file's one define(version: N), as written; fails without exactly one.
schema_version() { # FILE
  local v
  v="$(LC_ALL=C sed -nE 's/.*define\(version: ([0-9][0-9_]*)\).*/\1/p' "$1")" || return 1
  [[ "$v" =~ ^[0-9][0-9_]*$ ]] || return 1
  printf '%s' "$v"
}

# rails-schema: db/schema.rb, where both sides changed the version. The higher one is right, since
# both migrations are there after the merge. Everything else must merge cleanly.
merge_rails_schema() { # DIR BASE OURS THEIRS OUT
  local a b an bn f
  schema_version "$2" >/dev/null || return 1
  a="$(schema_version "$3")" || return 1
  b="$(schema_version "$4")" || return 1
  an="${a//_/}"
  bn="${b//_/}"
  [ "${#an}" -le 18 ] && [ "${#bn}" -le 18 ] || return 1
  [ "$((10#$an))" -ge "$((10#$bn))" ] || a="$b"
  for f in "$2" "$3" "$4"; do
    LC_ALL=C sed -E "s/(define\(version: )[0-9][0-9_]*\)/\1$a)/" "$f" >"$f.v" || return 1
  done
  git -C "$1" merge-file -p -q "$3.v" "$2.v" "$4.v" >"$5" 2>/dev/null
}

# Merge every conflicted file by its rule, or fail. Takes git's unmerged entries on stdin ("MODE
# OID STAGE<tab>PATH", by path and stage), writes the merged files into TMP, and prints
# "MODE<tab>FILE<tab>RULE<tab>PATH" for each. All three stages must be there, as the same kind of
# regular file: an added, deleted or renamed file, a symlink or a submodule needs judgment.
resolve_by_rule() { # DIR RULES TMP
  local meta path mode oid stage want=0 n=0 rule="" first_path="" first_mode="" f
  while IFS=$'\t' read -r meta path; do
    IFS=' ' read -r mode oid stage <<<"$meta"
    want=$((want % 3 + 1))
    [ "$stage" = "$want" ] || return 1
    if [ "$want" = 1 ]; then
      n=$((n + 1))
      first_path="$path"
      first_mode="$mode"
      case "$mode" in 100644 | 100755) ;; *) return 1 ;; esac
      rule="$(jq -r --arg p "$path" '.[$p] // empty' <<<"$2")" || return 1
      [ -n "$rule" ] || return 1
    fi
    [ "$path" = "$first_path" ] && [ "$mode" = "$first_mode" ] || return 1
    f="$3/$n"
    git -C "$1" cat-file blob "$oid" >"$f.$stage" 2>/dev/null </dev/null || return 1
    [ "$want" = 3 ] || continue
    case "$rule" in
      union) merge_union "$1" "$f.1" "$f.2" "$f.3" "$f.out" || return 1 ;;
      rails-schema) merge_rails_schema "$1" "$f.1" "$f.2" "$f.3" "$f.out" || return 1 ;;
      *) return 1 ;;
    esac
    printf '%s\t%s\t%s\t%s\n' "$mode" "$f.out" "$rule" "$path"
  done
  [ "$n" -gt 0 ] && [ "$want" = 3 ]
}

# 0 when HEAD conflicts with BASE in DIR, and the rules solve every conflict. Tried without a work
# tree; a git before 2.38 can't, and then the answer is no.
rules_solve() { # DIR BASE HEAD RULES
  local out tmp rc=0
  [ "$4" != "{}" ] || return 1
  git -C "$1" cat-file -e "$3^{commit}" 2>/dev/null || return 1
  out="$(git -C "$1" -c core.quotePath=false merge-tree --write-tree --no-messages "$2" "$3" 2>/dev/null)" || rc=$?
  [ "$rc" = 1 ] || return 1 # 0 is a clean merge, more is an error
  tmp="$(mktemp -d "${TMPDIR:-/tmp}/hopper-merge.XXXXXX")" || return 1
  rc=0
  # The first line is the tree's ID.
  sed 1d <<<"$out" | sed '/^$/d' | resolve_by_rule "$1" "$4" "$tmp" >/dev/null || rc=1
  rm -rf "$tmp"
  return "$rc"
}

# Finish the merge DIR stopped in, by rule, and commit it. Sets MERGED_BY_RULE to what was merged,
# as [{path, rule}]. On failure the merge is still unfinished: the caller aborts it.
MERGED_BY_RULE="[]"
finish_by_rule() { # DIR RULES MESSAGE LOG
  local tmp rc=0
  MERGED_BY_RULE="[]"
  [ "$2" != "{}" ] || return 1
  tmp="$(mktemp -d "${TMPDIR:-/tmp}/hopper-merge.XXXXXX")" || return 1
  finish_by_rule_in "$tmp" "$@" || rc=1
  rm -rf "$tmp"
  [ "$rc" = 0 ] || MERGED_BY_RULE="[]"
  return "$rc"
}

finish_by_rule_in() { # TMP DIR RULES MESSAGE LOG
  local tmp="$1" dir="$2" mode file rule path oid left
  train_git "$dir" -c core.quotePath=false ls-files -u >"$tmp/unmerged" 2>>"$5" || return 1
  resolve_by_rule "$dir" "$3" "$tmp" <"$tmp/unmerged" >"$tmp/merged" || return 1
  while IFS=$'\t' read -r mode file rule path; do
    # Through the index, so nothing is ever written through a symlink.
    oid="$(train_git "$dir" hash-object -w --no-filters "$file" 2>>"$5" </dev/null)" || return 1
    train_git "$dir" update-index --cacheinfo "$mode,$oid,$path" >>"$5" 2>&1 </dev/null || return 1
    train_git "$dir" checkout-index -f -- "$path" >>"$5" 2>&1 </dev/null || return 1
    MERGED_BY_RULE="$(jq -c --arg p "$path" --arg r "$rule" '. + [{path: $p, rule: $r}]' <<<"$MERGED_BY_RULE")" || return 1
  done <"$tmp/merged"
  left="$(train_git "$dir" ls-files -u 2>>"$5")" && [ -z "$left" ] || return 1
  # No pre-commit hook: a clean merge runs none, and one that edits files would change the result.
  train_git "$dir" commit -q --no-verify -m "$4" \
    -m "Merged by rule: $(jq -r 'map("\(.path) (\(.rule))") | join(", ")' <<<"$MERGED_BY_RULE")" >>"$5" 2>&1 </dev/null
}
