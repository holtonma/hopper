# shellcheck shell=bash
# Sourced by bin/hopper. Merge rules (trains.merge_rules in .hopper/conductor.json): files a repo
# says can be merged without judgment when git finds a conflict in them. A rule takes only the
# conflicts it is sure of; with any other, the car goes back to its lane as without rules.
# GIT below is the function that runs git: rule_git, or train_git for the train's environment.

rule_git() { # DIR GIT-ARGS...
  local dir="$1"
  shift
  git -C "$dir" "$@"
}

# The N of a schema file's one "ActiveRecord::Schema[7.1].define(version: N) do" line, as written;
# fails without exactly one.
schema_version() { # FILE
  local v
  v="$(LC_ALL=C sed -nE "s/$SCHEMA_LINE/\\3/p" "$1")" || return 1
  [[ "$v" =~ ^[0-9][0-9_]*$ ]] || return 1
  printf '%s' "$v"
}
SCHEMA_LINE='^(ActiveRecord::Schema(\[[0-9.]+\])?\.define\(version: )([0-9][0-9_]*)(\) do'$'\r''?)$'

# rails-schema: db/schema.rb, where both sides changed the version. The higher one is right, since
# both migrations are there after the merge. Everything else must merge cleanly, as git merge
# would: so git's own merge takes the three files with that version, not git merge-file, whose
# diff can differ. A version below the base's is a migration rolled back, which needs judgment.
merge_rails_schema() { # GIT DIR BASE OURS THEIRS OUT
  local v=() nums=() f i high
  for f in "$3" "$4" "$5"; do
    # sed on a Mac ends the last line; Rails always has.
    [ "$(tail -c 1 "$f" | wc -l)" -eq 1 ] || return 1
    i="$(schema_version "$f")" || return 1
    v+=("$i")
    i="${i//_/}"
    [ "${#i}" -le 18 ] || return 1
    nums+=("$((10#$i))")
  done
  [ "${nums[1]}" -ge "${nums[0]}" ] && [ "${nums[2]}" -ge "${nums[0]}" ] || return 1
  high="${v[1]}"
  [ "${nums[1]}" -ge "${nums[2]}" ] || high="${v[2]}"
  local c=() blob tree out
  for f in "$3" "$4" "$5"; do
    LC_ALL=C sed -E "s/$SCHEMA_LINE/\\1$high\\4/" "$f" >"$f.v" || return 1
    blob="$("$1" "$2" hash-object -w --no-filters "$f.v" 2>/dev/null </dev/null)" || return 1
    tree="$(printf '100644 blob %s\tschema.rb\n' "$blob" | "$1" "$2" mktree 2>/dev/null)" || return 1
    # Ours and theirs are children of the base. Names, since the machine may have none.
    out="$("$1" "$2" -c user.name=hopper -c user.email=hopper@localhost \
      commit-tree -m schema ${c[0]+-p "${c[0]}"} "$tree" 2>/dev/null </dev/null)" || return 1
    c+=("$out")
  done
  out="$("$1" "$2" merge-tree --write-tree "${c[1]}" "${c[2]}" 2>/dev/null </dev/null)" || return 1
  "$1" "$2" cat-file blob "$out:schema.rb" >"$6" 2>/dev/null </dev/null
}

# What git merge-tree -z says, as "MODE BASE-BLOB OUR-BLOB THEIR-BLOB RULE<tab>PATH" for each
# conflicted file. Fails unless the only conflicts are in the contents of regular files that both
# sides and their base have, with one mode and a rule. git also reports some conflicts (a folder
# renamed to two places, say) with no conflicted file, only as a message.
# shellcheck disable=SC2016 # jq's variables
JQ_CONFLICTS='
  def types: if length < 2 then empty else (.[0] | tonumber) as $n | .[$n + 1], (.[$n + 3:] | types) end;
  split("\u0000") as $a | ($a | index("")) as $end
  | if [$a[$end + 1:] | types] | any(. == "CONFLICT (contents)")
      and all(. == "CONFLICT (contents)" or . == "Auto-merging") then . else error("another conflict") end
  | [$a[1:$end][] | capture("^(?<mode>[0-9]+) (?<blob>[0-9a-f]+) (?<stage>[0-9])\t(?<path>.*)$"; "s")]
  | if length > 0 and length == $end - 1 then . else error("no file, or one it can'"'"'t read") end
  | group_by(.path)[]
  | sort_by(.stage)
  | if map(.stage) == ["1", "2", "3"] and (map(.mode) | unique | length) == 1
      and (.[0].mode | . == "100644" or . == "100755") and $rules[0][.[0].path] != null then .
    else error("not a conflict for a rule") end
  | "\(.[0].mode) \(map(.blob) | join(" ")) \($rules[0][.[0].path])\t\(.[0].path)"'

# Merge every file that conflicts between the commits OURS and THEIRS by its rule, or fail. Writes
# into TMP: the merged files, "tree" (what git merge-tree says) and "merged", with
# "MODE<tab>FILE<tab>RULE<tab>PATH" for each file. Needs no work tree, but git 2.38 or newer: an
# older one can't, and then the rules solve nothing.
conflicts_by_rule() { # GIT DIR OURS THEIRS RULES TMP
  local git="$1" dir="$2" tmp="$6" rc=0 bases meta path mode base ours theirs rule b n=0
  "$git" "$dir" merge-tree --write-tree -z "$3" "$4" >"$tmp/tree" 2>/dev/null </dev/null || rc=$?
  [ "$rc" = 1 ] || return 1 # 0 is a clean merge, more is an error
  jq -Rsr --slurpfile rules <(printf '%s\n' "$5") "$JQ_CONFLICTS" "$tmp/tree" >"$tmp/conflicts" 2>/dev/null || return 1
  bases="$("$git" "$dir" merge-base --all "$3" "$4" 2>/dev/null </dev/null)" && [ -n "$bases" ] || return 1
  : >"$tmp/merged"
  while IFS=$'\t' read -r meta path; do
    IFS=' ' read -r mode base ours theirs rule <<<"$meta"
    # The file was always at this path. git can also find the conflict in a file that one side
    # renamed onto it, and then the rule isn't meant for what is in it.
    while IFS= read -r b; do
      "$git" "$dir" cat-file -e "$b:$path" 2>/dev/null </dev/null || return 1
    done <<<"$bases"
    [ "$("$git" "$dir" rev-parse -q --verify "$3:$path" 2>/dev/null </dev/null)" = "$ours" ] || return 1
    [ "$("$git" "$dir" rev-parse -q --verify "$4:$path" 2>/dev/null </dev/null)" = "$theirs" ] || return 1
    n=$((n + 1))
    "$git" "$dir" cat-file blob "$base" >"$tmp/$n.1" 2>/dev/null </dev/null || return 1
    "$git" "$dir" cat-file blob "$ours" >"$tmp/$n.2" 2>/dev/null </dev/null || return 1
    "$git" "$dir" cat-file blob "$theirs" >"$tmp/$n.3" 2>/dev/null </dev/null || return 1
    case "$rule" in
      rails-schema) merge_rails_schema "$git" "$dir" "$tmp/$n.1" "$tmp/$n.2" "$tmp/$n.3" "$tmp/$n.out" || return 1 ;;
      *) return 1 ;;
    esac
    printf '%s\t%s\t%s\t%s\n' "$mode" "$tmp/$n.out" "$rule" "$path" >>"$tmp/merged"
  done <"$tmp/conflicts"
  [ "$n" -gt 0 ]
}

# 0 when HEAD conflicts with BASE in DIR, and the rules solve every conflict.
rules_solve() { # DIR BASE HEAD RULES
  local tmp rc=0
  [ "$4" != "{}" ] || return 1
  tmp="$(mktemp -d "${TMPDIR:-/tmp}/hopper-merge.XXXXXX")" || return 1
  conflicts_by_rule rule_git "$1" "$2" "$3" "$4" "$tmp" || rc=1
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
  conflicts_by_rule train_git "$dir" HEAD MERGE_HEAD "$3" "$tmp" || return 1
  # The merge stopped at exactly those conflicts.
  train_git "$dir" ls-files -u -z >"$tmp/index" 2>>"$5" </dev/null || return 1
  jq -en --rawfile tree "$tmp/tree" --rawfile index "$tmp/index" '
    ($tree | split("\u0000")) as $t | $t[1:($t | index(""))] == ($index | split("\u0000"))[:-1]' >/dev/null || return 1
  while IFS=$'\t' read -r mode file rule path; do
    # Through the index, so nothing is ever written through a symlink.
    oid="$(train_git "$dir" hash-object -w --no-filters "$file" 2>>"$5" </dev/null)" || return 1
    train_git "$dir" update-index --cacheinfo "$mode,$oid,$path" >>"$5" 2>&1 </dev/null || return 1
    train_git "$dir" checkout-index -f -- "$path" >>"$5" 2>&1 </dev/null || return 1
    MERGED_BY_RULE="$(jq -c --arg p "$path" --arg r "$rule" '. + [{path: $p, rule: $r}]' <<<"$MERGED_BY_RULE")" || return 1
  done <"$tmp/merged"
  left="$(train_git "$dir" ls-files -u 2>>"$5")" && [ -z "$left" ] || return 1
  # Without the pre-commit and commit-msg hooks: one that edits files or the message would change
  # what the rules made. A clean merge runs pre-merge-commit and commit-msg instead, and the repo's
  # tests run on both.
  train_git "$dir" commit -q --no-verify -m "$4" \
    -m "Merged by rule: $(jq -r 'map("\(.path) (\(.rule))") | join(", ")' <<<"$MERGED_BY_RULE")" >>"$5" 2>&1 </dev/null
}
