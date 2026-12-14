# shellcheck shell=bash
# Sourced by bin/hopper. Merge rules (trains.merge_rules in .hopper/conductor.json): files a repo
# says can be merged without judgment when git finds a conflict in them. Each rule takes only the
# conflicts it is sure of; with any other, the car goes back to its lane as without rules.

# Read a --diff3 merge on stdin (markers 40 long) and print it with both sides of every conflict kept
# whole, ours first. Fails unless each conflict only adds lines: its base part is empty. Headings
# ("#" lines, or a line over a row of "=" or "-") and blank lines that both sides start with are kept
# once. Fails too when:
# - both sides then go on with the same line: one entry, written twice or changed;
# - ours has a heading, and theirs doesn't start with one as high: its lines would move under ours;
# - both sides have the same heading further on.
# The markers are compared as text, since mawk doesn't know {40}. A line of the files that looks
# like a marker is refused, but a longer row of "=" is only text.
keep_both() { # NO-NEWLINE-AT-END (1 or 0)
  LC_ALL=C awk -v bare="$1" '
    function out(line) { printf "%s%s", (lines++ ? "\n" : ""), line }
    function plain(line) { sub(/\r$/, "", line); return line }
    function row(line) { return line ~ /^(==+|--+) *$/ }
    # The level of heading that LINE is, with NEXT-LINE under it; 0 for other text.
    function level(line, below) {
      sub(/^ ? ? ?/, "", line)
      if (match(line, /^#+/) && substr(line, RLENGTH + 1) ~ /^( |$)/) return RLENGTH
      if (line == "" || row(line) || !row(below)) return 0
      return below ~ /^=/ ? 1 : 2
    }
    function both(   i, j, k, h, top, first, had) {
      o[no + 1] = t[nt + 1] = ""
      for (i = 1; i <= no && i <= nt; i++) {
        k = plain(o[i])
        if (k != plain(t[i])) break
        h = level(k, plain(o[i + 1]))
        if (h != level(k, plain(t[i + 1]))) return 0 # a heading on one side only
        if (k != "" && !h && !row(k)) return 0
        out(o[i])
      }
      if (i <= no && i <= nt && row(plain(t[i]))) return 0 # it would underline our last line
      top = 0
      for (j = i; j <= no; j++) {
        k = plain(o[j])
        h = level(k, plain(o[j + 1]))
        if (h) { had[k] = 1; if (!top || h < top) top = h }
        out(o[j])
      }
      first = 1
      for (j = i; j <= nt; j++) {
        k = plain(t[j])
        h = level(k, plain(t[j + 1]))
        if (top && first && k != "") { if (!h || h > top) return 0; first = 0 }
        if (h && (k in had)) return 0
        out(t[j])
      }
      return 1
    }
    BEGIN {
      for (i = 0; i < 40; i++) { l = l "<"; b = b "|"; s = s "="; r = r ">" }
      part = 0; n = 0; bad = 0; lines = 0
    }
    { p = plain($0) }
    part == 0 && index(p, l " ") == 1 { part = 1; no = 0; nt = 0; next }
    part == 0 { if (index(p, r " ") == 1) bad = 1; out($0); next }
    part == 1 && index(p, b " ") == 1 { part = 2; next }
    part == 1 { o[++no] = $0; next }
    part == 2 { if (p == s) part = 3; else bad = 1; next }
    part == 3 && p == s { bad = 1 }
    part == 3 && index(p, r " ") == 1 { part = 0; n++; if (!both()) bad = 1; next }
    part == 3 { t[++nt] = $0 }
    END {
      if (!bare) printf "\n"
      exit !(n > 0 && part == 0 && !bad)
    }'
}

# 0 when FILE is BASE with lines added, none of them a heading or a row that may underline one.
only_adds_text() { # BASE FILE
  diff "$1" "$2" | LC_ALL=C awk '
    { sub(/\r$/, "") }
    /^</ || /^> ? ? ?#/ || /^> (==+|--+) *$/ { bad = 1 }
    END { exit bad }'
}

# Print a --diff3 merge on stdin without its conflict; fails when there are more.
outside_conflict() {
  LC_ALL=C awk '
    BEGIN { for (i = 0; i < 40; i++) { l = l "<"; r = r ">" } }
    !inside && index($0, l " ") == 1 { inside = 1; n++; next }
    inside { if (index($0, r " ") == 1) inside = 0; next }
    { print }
    END { exit n != 1 }'
}

# union: both sides added lines at the same spot; keep both, ours first. Not with git merge-file
# --union, which keeps a line once when the entries of both sides have it.
merge_union() { # DIR BASE OURS THEIRS OUT
  local rc=0 bare=0
  git -C "$1" merge-file -p -q --diff3 --marker-size=40 "$3" "$2" "$4" >"$5.diff3" 2>/dev/null || rc=$?
  [ "$rc" -ge 1 ] && [ "$rc" -le 127 ] || return 1
  [ "$(tail -c 1 "$5.diff3" | wc -l)" -eq 1 ] || bare=1
  keep_both "$bare" <"$5.diff3" >"$5" || return 1
  # A new or moved heading also takes in what the other side added further down, where git saw no
  # conflict. So unless both sides only add text, the one conflict must be all that either changed.
  if ! only_adds_text "$2" "$3" || ! only_adds_text "$2" "$4"; then
    outside_conflict <"$5.diff3" >"$5.rest" || return 1
    LC_ALL=C awk '{ print }' "$2" | cmp -s - "$5.rest" || return 1
  fi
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
