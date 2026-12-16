#!/usr/bin/env bats
# Which conflicts a repo's merge rules solve, on real git repos: the gate's trial (cli/internal/train/mergerules.go)
# and the merge of assemble (lib/hopper/merge_rules.sh) must always agree.
# The texts are printf formats on purpose.
# shellcheck disable=SC2030,SC2031,SC2059

load '../helpers'
bats_require_minimum_version 1.5.0

setup() {
  use_temp_home
  export GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@example.com
  export GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@example.com
  R="$HOME/r"
  git init -q -b base "$R"
  RAILS='{"db/schema.rb": "rails-schema"}'
  # shellcheck source=../../lib/hopper/merge_rules.sh
  . "$REPO_ROOT/lib/hopper/merge_rules.sh"
  # shellcheck disable=SC2329 # finish_by_rule runs it
  train_git() { rule_git "$@"; }
}

# The gate's trial: 0 when the rules solve every conflict, and 3 when they don't.
rules_solve() { "$REPO_ROOT/.build/hopper-cli" train-rules-solve "$1" "$2" "$3" <<<"$4"; } # DIR OURS THEIRS RULES

commit() { # MESSAGE
  git -C "$R" add -A
  git -C "$R" commit -q --allow-empty -m "$1"
}
start() { git -C "$R" switch -q -c "$1" base; }
put() { # FILE TEXT
  mkdir -p "$(dirname "$R/$1")"
  printf "$2" >"$R/$1"
}

# FILE with these texts on the branches base, ours and theirs.
three() { # FILE BASE OURS THEIRS
  put "$1" "$2"
  commit base
  start ours
  put "$1" "$3"
  commit ours
  start theirs
  put "$1" "$4"
  commit theirs
}

# Stop a merge of theirs into ours at its conflict.
stopped() {
  git -C "$R" merge --abort 2>/dev/null || true
  git -C "$R" switch -q --detach ours
  ! git -C "$R" merge -q theirs >/dev/null 2>&1
}
# The conflicted files in the index, as "STAGE PATH".
unmerged() { git -C "$R" ls-files -u | sed -E 's/^[0-9]+ [0-9a-f]+ ([123])'$'\t''/\1 /'; }

# The gate's trial and the merge both take it.
solved() { # RULES
  needs_merge_tree
  rules_solve "$R" ours theirs "$1"
  stopped
  finish_by_rule "$R" "$1" Merged "$HOME/log"
  assert_equal "$(git -C "$R" status --porcelain)" ''
  assert_equal "$(git -C "$R" rev-parse HEAD^1 HEAD^2)" "$(git -C "$R" rev-parse ours theirs)"
}

# Neither does, and the merge can still be aborted.
refused() { # RULES
  run rules_solve "$R" ours theirs "$1"
  assert_failure 3
  assert_output ''
  stopped
  local before
  before="$(git -C "$R" ls-files -s)"
  MERGED_BY_RULE=x
  run ! finish_by_rule "$R" "$1" Merged "$HOME/log"
  assert_equal "$(git -C "$R" ls-files -s)" "$before"
  git -C "$R" merge --abort
}

schema() { # VERSION [LINE]
  printf '%s\\n' "ActiveRecord::Schema[7.1].define(version: $1) do" '  one' '  two' '  three'
  printf '%s' "${2:-}"
  # Long enough for git to see a renamed file as the same one.
  printf '%s\\n' '  four' '  create_table "cars", force: :cascade do |t|' '    t.string "name"' \
    '    t.datetime "created_at", null: false' '    t.datetime "updated_at", null: false' '  end' 'end'
}

@test "rails-schema: the higher version wins, and both sides' changes stay" {
  three db/schema.rb "$(schema 2026_01_01_000000)" "$(schema 2026_03_01_000000)  ours\n" \
    "$(schema 2026_02_01_000000 '  theirs\n')"
  solved "$RAILS"
  assert_equal "$(cat "$R/db/schema.rb")" "$(printf "$(schema 2026_03_01_000000 '  theirs\n')  ours\n")"
  assert_equal "$MERGED_BY_RULE" '[{"path":"db/schema.rb","rule":"rails-schema"}]'
  assert_equal "$(git -C "$R" log -1 --format=%B)" $'Merged\n\nMerged by rule: db/schema.rb (rails-schema)'
}

# merge_rails_schema on these three texts.
merge_three() { # BASE OURS THEIRS
  needs_merge_tree
  printf "$1" >"$HOME/b"
  printf "$2" >"$HOME/o"
  printf "$3" >"$HOME/t"
  run merge_rails_schema rule_git "$R" "$HOME/b" "$HOME/o" "$HOME/t" "$HOME/out"
}

@test "rails-schema: versions are compared as whole numbers, and kept as written" {
  local base ours theirs want
  while read -r base ours theirs want; do
    merge_three "$(schema "$base")" "$(schema "$ours")" "$(schema "$theirs")"
    assert_success
    grep -qF "(version: $want) do" "$HOME/out"
  done <<'CASES'
1 20260101000000 2026_02_01_000000 2026_02_01_000000
1 2026_02_01_000000 20260101000000 2026_02_01_000000
07 08 9 9
1 123456789012345678 123456789012345679 123456789012345679
CASES
}

@test "rails-schema: the line of an older Rails and CRLF line ends work" {
  local v
  old() { schema "$1" "${2:-}" | sed 's/\[7\.1\]//'; }
  crlf() { old "$1" | sed 's/\\n/\\r\\n/g'; }
  merge_three "$(old 1)" "$(old 2)" "$(old 3)"
  assert_success
  assert_equal "$(head -n 1 "$HOME/out")" 'ActiveRecord::Schema.define(version: 3) do'
  merge_three "$(crlf 1)" "$(crlf 2)" "$(crlf 3)"
  assert_success
  printf "$(crlf 3)" | cmp - "$HOME/out"
}

@test "rails-schema: another conflict needs judgment" {
  merge_three "$(schema 1)" "$(schema 2 '  ours\n')" "$(schema 3 '  theirs\n')"
  assert_failure
}

@test "rails-schema: a version rolled back on either side needs judgment" {
  merge_three "$(schema 5)" "$(schema 4)" "$(schema 6)"
  assert_failure
  merge_three "$(schema 5)" "$(schema 6)" "$(schema 4)"
  assert_failure
}

@test "rails-schema: anything but one version line in each file needs judgment" {
  local good bad i
  good="$(schema 1)"
  for bad in 'none\n' "$(schema 2)$(schema 2)" "# $(schema 2)" "$(schema 1234567890123456789)" \
    "$(schema 2 | sed 's/) do/, x: 1) do/')" "$(schema 2)no line end"; do
    for i in 1 2 3; do
      case "$i" in
        1) merge_three "$bad" "$(schema 2)" "$(schema 3)" ;;
        2) merge_three "$good" "$bad" "$(schema 3)" ;;
        3) merge_three "$good" "$(schema 3)" "$bad" ;;
      esac
      assert_failure
    done
  done
}

@test "a path without a rule sends everything back" {
  put a.txt 'x\n'
  three db/schema.rb "$(schema 1)" "$(schema 2)" "$(schema 3)"
  solved "$RAILS"
  refused '{}'
  refused '{"db/other.rb": "rails-schema"}'
  refused '{"db/schema.rb": "union"}'
  git -C "$R" switch -q ours
  put a.txt 'ours\n'
  commit more
  git -C "$R" switch -q theirs
  put a.txt 'theirs\n'
  commit more
  refused "$RAILS"
}

@test "two listed files are both merged, and one bad one sends both back" {
  local rules='{"db/a.rb": "rails-schema", "db/b.rb": "rails-schema"}'
  put db/a.rb "$(schema 1)"
  three db/b.rb "$(schema 1)" "$(schema 2)" "$(schema 3)"
  git -C "$R" switch -q ours
  put db/a.rb "$(schema 5)"
  commit more
  git -C "$R" switch -q theirs
  put db/a.rb "$(schema 4)"
  commit more
  solved "$rules"
  assert_equal "$(grep -h version "$R/db/a.rb" "$R/db/b.rb" | tr -dc '0-9\n' | paste -sd, -)" 715,713
  git -C "$R" switch -q theirs
  put db/a.rb "$(schema 0)"
  commit back
  refused "$rules"
}

@test "a file both sides added, or one deleted, needs judgment" {
  commit base
  start ours
  put db/schema.rb "$(schema 2)"
  commit ours
  start theirs
  put db/schema.rb "$(schema 3)"
  commit theirs
  refused "$RAILS"
  git -C "$R" switch -q base
  put db/schema.rb "$(schema 1)"
  commit schema
  git -C "$R" switch -q -C ours base
  git -C "$R" rm -q db/schema.rb
  commit deleted
  git -C "$R" switch -q -C theirs base
  put db/schema.rb "$(schema 3)"
  commit theirs
  refused "$RAILS"
}

@test "a file renamed onto a listed path needs judgment, though git finds the conflict there (#66)" {
  put old.rb "$(schema 1)"
  commit base
  start ours
  put old.rb "$(schema 2)"
  commit ours
  start theirs
  mkdir -p "$R/db"
  git -C "$R" mv old.rb db/schema.rb
  put db/schema.rb "$(schema 3)"
  commit theirs
  stopped
  assert_equal "$(unmerged)" $'1 db/schema.rb\n2 db/schema.rb\n3 db/schema.rb'
  refused "$RAILS"
  # The other way round too: main renamed it, and the car changed it.
  git -C "$R" branch -m ours x
  git -C "$R" branch -m theirs ours
  git -C "$R" branch -m x theirs
  refused "$RAILS"
}

@test "a listed file that one side renamed needs judgment (#66)" {
  three db/schema.rb "$(schema 1)" "$(schema 2)" "$(schema 3)"
  solved "$RAILS"
  git -C "$R" switch -q theirs
  git -C "$R" mv db/schema.rb db/new.rb
  commit renamed
  stopped
  assert_equal "$(unmerged)" $'1 db/new.rb\n2 db/new.rb\n3 db/new.rb'
  refused "$RAILS"
  refused '{"db/schema.rb": "rails-schema", "db/new.rb": "rails-schema"}'
}

@test "a conflict that git only reports, with no conflicted file, needs judgment (#66)" {
  put d/a 'a\n1\n2\n'
  put d/b 'b\n3\n4\n'
  three db/schema.rb "$(schema 1)" "$(schema 2)" "$(schema 3)"
  solved "$RAILS"
  # One side moves d's files to two places; the other adds a file to d.
  git -C "$R" switch -q ours
  put d/c 'c\n'
  commit adds
  git -C "$R" switch -q theirs
  mkdir "$R/x" "$R/y"
  git -C "$R" mv d/a x/a
  git -C "$R" mv d/b y/b
  commit moves
  stopped
  assert_equal "$(unmerged)" $'1 db/schema.rb\n2 db/schema.rb\n3 db/schema.rb'
  refused "$RAILS"
}

@test "with two merge bases, the file must be in both (#66)" {
  local both
  for both in true false; do
    rm -rf "$R"
    git init -q -b base "$R"
    [ "$both" = false ] || put db/schema.rb "$(schema 1)"
    commit base
    start one
    [ "$both" = true ] || put db/schema.rb "$(schema 1)"
    put one 1
    commit one
    start two
    put two 2
    commit two
    git -C "$R" switch -q -c ours one
    git -C "$R" merge -q -m m two
    put db/schema.rb "$(schema 2)"
    commit ours
    git -C "$R" switch -q -c theirs two
    git -C "$R" merge -q -m m one
    put db/schema.rb "$(schema 3)"
    commit theirs
    assert_equal "$(git -C "$R" merge-base --all ours theirs | wc -l | tr -d ' ')" 2
    stopped
    assert_equal "$(unmerged)" $'1 db/schema.rb\n2 db/schema.rb\n3 db/schema.rb'
    if [ "$both" = true ]; then solved "$RAILS"; else refused "$RAILS"; fi
  done
}

@test "a changed mode or a symlink needs judgment; an executable file stays one" {
  three db/schema.rb "$(schema 1)" "$(schema 2)" "$(schema 3)"
  solved "$RAILS"
  git -C "$R" switch -q theirs
  chmod +x "$R/db/schema.rb"
  commit mode
  refused "$RAILS"
  git -C "$R" switch -q -C base base
  chmod +x "$R/db/schema.rb"
  commit mode
  git -C "$R" switch -q -C ours base
  put db/schema.rb "$(schema 2)"
  commit ours
  git -C "$R" switch -q -C theirs base
  put db/schema.rb "$(schema 3)"
  commit theirs
  solved "$RAILS"
  assert_equal "$(git -C "$R" ls-files -s db/schema.rb | cut -d' ' -f1)" 100755
  local b
  for b in base ours theirs; do
    git -C "$R" switch -q -C "$b" base
    rm "$R/db/schema.rb"
    ln -s "to-$b" "$R/db/schema.rb"
    commit link
  done
  refused "$RAILS"
}

@test "a path with spaces and other letters works" {
  three 'db/Änderungen neu.rb' "$(schema 1)" "$(schema 2)" "$(schema 3)"
  solved '{"db/Änderungen neu.rb": "rails-schema"}'
  assert_equal "$MERGED_BY_RULE" '[{"path":"db/Änderungen neu.rb","rule":"rails-schema"}]'
}

@test "a merge that stopped at other files than git finds now is left alone (#66)" {
  needs_merge_tree
  three db/schema.rb "$(schema 1)" "$(schema 2)" "$(schema 3)"
  stopped
  # Our side's stage is now the base's blob.
  git -C "$R" ls-files -s db/schema.rb >"$HOME/stages"
  sed "s/^\([0-9]* \)[0-9a-f]* 2/\1$(git -C "$R" rev-parse base:db/schema.rb) 2/" "$HOME/stages" |
    git -C "$R" update-index --index-info
  run ! finish_by_rule "$R" "$RAILS" Merged "$HOME/log"
  assert_equal "$(git -C "$R" rev-parse HEAD)" "$(git -C "$R" rev-parse ours)"
}

@test "the trial says no for a clean merge and for a commit that isn't there" {
  three db/schema.rb "$(schema 1)" "$(schema 1 '  ours\n')" "$(schema 1)  theirs\n"
  run rules_solve "$R" ours theirs "$RAILS"
  assert_failure 3
  run rules_solve "$R" ours 1111111111111111111111111111111111111111 "$RAILS"
  assert_failure 3
}

@test "with a git that can't try a merge, the rules solve nothing (#66)" {
  three db/schema.rb "$(schema 1)" "$(schema 2)" "$(schema 3)"
  # As git before 2.38 answers.
  mkdir "$HOME/old-git"
  # shellcheck disable=SC2016 # for the script to expand
  printf '#!/bin/bash\n[ "${3:-}" != merge-tree ] || exit 129\nexec "%s" "$@"\n' "$(command -v git)" >"$HOME/old-git/git"
  chmod +x "$HOME/old-git/git"
  PATH="$HOME/old-git:$PATH"
  refused "$RAILS"
}

@test "rails-schema: the rest merges as git merge merges it, however alike the tables are (#66)" {
  local t i
  # Many tables with the same lines, where one diff can pair them up differently from another.
  table() { printf '  create_table "%s" do |t|\n    t.string "name"\n%s    t.timestamps\n  end\n\n' "$1" "${2:-}"; }
  body() { # TABLE-WITH-EXTRA EXTRA [NEW-TABLE]
    for i in 1 2 3 4 5 6; do
      [ "$i" != 4 ] || [ -z "${3:-}" ] || table "$3"
      if [ "t$i" = "$1" ]; then table "t$i" "$2"; else table "t$i"; fi
    done
  }
  t="$(body)"
  three db/schema.rb "$(schema 1 "$t")" "$(schema 2 "$(body t2 $'    t.integer "a"\n' new)")" \
    "$(schema 3 "$(body t5 $'    t.integer "b"\n')")"
  solved "$RAILS"
  cp "$R/db/schema.rb" "$HOME/by-rule"
  # git merge on the same files, with the version already the same.
  git -C "$R" switch -q -C base base
  for i in base ours theirs; do
    git -C "$R" switch -q "$i"
    sed -i.bak 's/(version: [0-9]*)/(version: 3)/' "$R/db/schema.rb"
    rm "$R/db/schema.rb.bak"
    commit same
  done
  git -C "$R" switch -q --detach ours
  git -C "$R" merge -q -m m theirs
  cmp "$HOME/by-rule" "$R/db/schema.rb"
  grep -qx '    t.integer "a"' "$HOME/by-rule"
  grep -qx '    t.integer "b"' "$HOME/by-rule"
}

@test "a conflicted file whose name has a line end in it needs judgment (#66)" {
  local f=$'a\nb'
  printf 'x\n' >"$R/$f"
  three db/schema.rb "$(schema 1)" "$(schema 2)" "$(schema 3)"
  solved "$RAILS"
  git -C "$R" switch -q ours
  printf 'ours\n' >"$R/$f"
  commit more
  git -C "$R" switch -q theirs
  printf 'theirs\n' >"$R/$f"
  commit more
  refused "$RAILS"
}

@test "when the rules can't finish a merge, the car's conflict paths are those git found (audit, #66)" {
  sed -n '/^JQ_BRIEF=/,/^}/p' "$REPO_ROOT/lib/hopper/cmd_depart.sh" >"$BATS_TEST_TMPDIR/merge_car.sh"
  # shellcheck source=/dev/null
  source "$BATS_TEST_TMPDIR/merge_car.sh"
  three db/schema.rb "$(schema 1)" "$(schema 2)" "$(schema 3)"
  git -C "$R" switch -q --detach ours
  # The rules resolved the file, then the commit failed.
  finish_by_rule() {
    git -C "$R" add -A
    return 1
  }
  run ! merge_car "$R" theirs Merged "$HOME/log" "$RAILS"
  merge_car "$R" theirs Merged "$HOME/log" "$RAILS" || true
  assert_equal "$CONFLICT_LIST" '["db/schema.rb"]'
  assert_equal "$CONFLICT_PATHS" 'db/schema.rb'
  assert_equal "$(git -C "$R" status --porcelain)" ''
}
