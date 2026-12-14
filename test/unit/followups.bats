#!/usr/bin/env bats
# What hopper reads out of a train's reviews (#171): review_findings in lib/hopper/cmd_followups.sh.
# Each test edits its own copy of ST.
# shellcheck disable=SC2016,SC2030,SC2031 # SC2016: Markdown backticks, not expansions

load '../helpers'
bats_require_minimum_version 1.5.0

setup() {
  use_temp_home
  ST="$(jq -nc --arg wt "$HOME/git/app-train" '{repo: "o/app", id: "20261213-1", worktree: $wt, cars: [
    {pr: "o/app#301", item: "o/app#1", files: [{path: "lib/a.sh"}]},
    {pr: "o/app#302", item: "o/web#2", files: [{path: "b.txt", previous: "old.txt"}]}]}')"
}

findings() { # JQ  (the review on stdin)
  bash -c '. "$1/lib/hopper/cmd_followups.sh"; review_findings diff-1 "$2"' _ "$REPO_ROOT" "$ST" | jq -r "$1"
}

@test "findings: codex's form, with unindented details, up to the verdict" {
  run findings '.[] | [.key, .severity, .title, (.where | join(" ")), (.cars | join(" ")), .text] | join("|")' <<'EOF2'
1. **Medium — The cutoff can miss a train**

Severity: Medium  
Files: `lib/a.sh:1574–1577`, `b.txt:4,7-9`

If it was deleted, it is missed.

2. **Low — Docs omit recovery**

In o/app#302. High hopes for this one.

VERDICT: SHIP
after the verdict
EOF2
  assert_success
  assert_line --index 0 'diff-1.1|Medium|The cutoff can miss a train|lib/a.sh:1574–1577 b.txt:4,7-9|o/app#301 o/app#302|1. **Medium — The cutoff can miss a train**'
  assert_line 'diff-1.2|Low|Docs omit recovery||o/app#302|2. **Low — Docs omit recovery**'
  refute_line --partial 'after the verdict'
  refute_line --partial 'VERDICT'
}

@test "findings: indented details end at the first unindented text (claude's and agy's form)" {
  run findings '.[] | "\(.severity)|\(.title)|\(.text | split("\n") | last)"' <<'EOF2'
The branch is fine, and I found one Low issue.

- Earlier 1: resolved.

1. **Low: Help pages show the link**
   - **Severity:** Low. It was raised before.
   - **Fix:** hide it.

```sh
not part of it? A fence is kept with its finding
```

**Checked against the plan**

- **Caching:** fine.

### Medium - a heading as headline

   the details

Nothing else.
VERDICT: SHIP
EOF2
  assert_success
  assert_output 'Low|Help pages show the link|```
Medium|a heading as headline|   the details'
}

@test "findings: empty headings and lines that say none aren't findings" {
  run findings 'length' <<'EOF2'
### High:
- **High**: None
**Medium:** None.
- **Low** — n/a
* Low: No findings.
Highly unlikely: nothing. Severity: Medium
No findings.
VERDICT: SHIP
EOF2
  assert_output 0
}

@test "findings: nothing in a code fence starts or ends one; a fence that never closes isn't one" {
  run findings '.[] | "\(.title)|\(.text | split("\n") | last)"' <<'EOF2'
1. **Medium — quotes a review**

It prints:
~~~~text
1. **High — a quoted one**
```sh
VERDICT: HOLD
~~~~
the end of one

2. **Low — opens a fence**

```sh
never closed

3. **Low — comes after it**

```sh
x
```
the end of three
VERDICT: SHIP
EOF2
  assert_success
  assert_output 'quotes a review|the end of one
opens a fence|never closed
comes after it|the end of three'
  run findings '.[].title' <<'EOF2'
1. **Low — quotes with tildes**

~~~text
```sh
x
```
1. **High — a quoted one**
```sh
y
```
~~~
EOF2
  assert_output 'quotes with tildes'
}

@test "findings: the car is the one it names, else the one whose file it names, whole; several stay several" {
  run findings '.[] | .cars | join(" ")' <<'EOF2'
1. **Low — names the PR** (#301) though it is about b.txt
2. **Low — names an item in another repo, o/web#2**
3. **Low — another number #30, o/web#301 and a#301b** nothing
4. **Low — a file** at the end: b.txt.
5. **Low — other files** sub/b.txt, b.txt.bak, b.txt/x and xb.txt
6. **Low — the old name of a renamed one** `old.txt:3`
7. **Low — both** O/App#302 and https://github.com/o/app/pull/301
EOF2
  assert_success
  assert_output 'o/app#301
o/app#302

o/app#302

o/app#302
o/app#301 o/app#302'
  # At the start of a line too.
  run findings '.[].cars[]' <<'EOF2'
1. **Low — a file**

It fails in
b.txt:3 as well.
EOF2
  assert_output 'o/app#302'
  ST="$(jq -c '.cars |= .[:1]' <<<"$ST")"
  run findings '.[].cars[]' <<<'1. Low — the only car is always it'
  assert_output 'o/app#301'
}

@test "findings: no folders of this machine, no control characters, and long titles are cut" {
  run findings '.[] | .title, (.where | join(" ")), .cars[], .text' <<EOF2
1. **Low — in $HOME/git/app-train/lib/a.sh**
   see [a.sh](file://$HOME/git/app-train/lib/a.sh#L12-L15) and $HOME/x/y.txt:3 but not https://h.test:80 at 12:30$(printf '\033[31m\342\200\256')
EOF2
  assert_success
  assert_output 'in lib/a.sh
lib/a.sh:12-15 ~/x/y.txt:3
o/app#301
1. **Low — in lib/a.sh**
   see [a.sh](lib/a.sh#L12-L15) and ~/x/y.txt:3 but not https://h.test:80 at 12:30[31m'
  # The text stays whole: a lane may get it as its only copy (audit, #184).
  run findings '.[] | (.title | length), (.text | split("\n") | last | length)' <<EOF2
1. **Low — $(printf 'é%.0s' {1..300})**
$(printf 'x%.0s' {1..11000})
EOF2
  assert_output '200
11000'
}

@test "findings: whether one holds the train is a whole line outside code fences; yes wins over no (#184)" {
  run findings '.[] | "\(.title): \(.mark)"' <<'EOF2'
1. **Medium — plain**
   Holds the train: no
   the details
2. **Low — bold, as a list item**
   - **Holds the train:** Yes.
3. **Low — with a reason**
   holds the train: no — only a note
4. **Low — unindented**

Holds the train: no

Files: `b.txt:1`

5. **Low — in a sentence**
   It says Holds the train: no
6. **Low — no idea**
   Holds the train: no idea
7. **Low — not said**
   Holds the train:
8. **Low — in a fence**
   ```
   Holds the train: no
   ```
9. **Low — both**
   Holds the train: no
   Holds the train: yes
10. **Low — unmarked**
11. **Low — either**
    Holds the train: yes or no?
EOF2
  assert_success
  assert_output 'plain: no
bold, as a list item: yes
with a reason: no
unindented: no
in a sentence: null
no idea: null
not said: null
in a fence: null
both: yes
unmarked: null
either: null'
}

@test "findings: the mark doesn't decide where a finding ends, however it is indented (audit, #184)" {
  local got='.[] | [.title, .mark, (.where | join(" ")), (.cars | join(" "))] | join("|")'
  run findings "$got" <<'EOF2'
1. **Low — mark at the margin**
Holds the train: yes
   o/app#301, `lib/a.sh:1`: the details.

o/app#302 looks fine.
VERDICT: HOLD
EOF2
  assert_output 'mark at the margin|yes|lib/a.sh:1|o/app#301'
  run findings "$got" <<'EOF2'
1. **Low — details at the margin**
   Holds the train: no

o/app#302, `b.txt:1`: the details.

2. **Low — mark after the details**
   o/app#301
Holds the train: no
VERDICT: HOLD
EOF2
  assert_output 'details at the margin|no|b.txt:1|o/app#302
mark after the details|no||o/app#301'
}

# What the reviews that says() wrote say together.
reads() { # JQ [STATE-JQ]
  local st
  st="$(jq -c "${2:-.}" <<<"$ST")"
  bash -c '. "$1/lib/hopper/cmd_train.sh"; . "$1/lib/hopper/cmd_followups.sh"; train_findings "$2" "$3"' _ \
    "$REPO_ROOT" "$st" "$BATS_TEST_TMPDIR" | jq -r "$1"
}
says() { # KIND-N VERDICT TEXT
  jq -n --arg v "$2" '{outcome: "ok", verdict: $v}' >"$BATS_TEST_TMPDIR/$1.status.json"
  printf '%s\n' "$3" >"$BATS_TEST_TMPDIR/$1.review.md"
}

MIXED='1. **High — one**
   Holds the train: no
2. **Medium — two**
   Holds the train: no
3. **Low — three**
4. **Low — four**
   Holds the train: yes'

@test "findings: which hold the train, in a HOLD, in a SHIP and with hold_on any (#184)" {
  local all='[.verdict, (.findings[] | "\(.title) \(.holds)")] | join(", ")'
  says round-1 HOLD "$MIXED"
  run --separate-stderr reads "$all"
  assert_output 'HOLD, one true, two false, three true, four true'
  assert_equal "$stderr" '' # no audit yet is nothing to speak of
  run reads "$all" '.settings.trains.hold_on = "any"'
  assert_output 'HOLD, one true, two true, three true, four true'
  # What broke the rule for a SHIP makes it a HOLD.
  says round-1 SHIP "$MIXED"
  run reads "$all"
  assert_output 'HOLD, one true, two false, three false, four true'
  says round-1 SHIP '1. Low — five'
  run reads "$all"
  assert_output 'SHIP, five false'
  # The newer review wins on the same headline, and only its own findings follow its HOLD.
  run reads .verdict '.settings.trains.hold_on = "any"'
  assert_output HOLD
  says diff-1 HOLD '1. Medium — Five
   Holds the train: yes
2. Low — six
   Holds the train: no'
  run reads "$all"
  assert_output 'HOLD, Five true, six false'
}

@test "findings: a HOLD that marks them all no holds for all of them (#184)" {
  says round-1 SHIP '1. Low — five'
  says diff-1 HOLD '1. Low — six
   Holds the train: no
2. Low — seven
   Holds the train: no'
  run reads '.findings[] | "\(.title) \(.holds)"'
  assert_output 'five false
six true
seven true'
}

@test "findings: a failed review has no verdict, and a HOLD that can't be read stays one (#184)" {
  says round-1 SHIP '1. Low — five'
  says diff-1 HOLD x
  rm "$BATS_TEST_TMPDIR/diff-1.review.md"
  run --separate-stderr reads '[.verdict, .unreadable, (.findings | length)] | tojson'
  assert_output '["HOLD",true,1]'
  [[ "$stderr" == *"couldn't read the findings in"* ]] || false
  echo '{"outcome": "timeout"}' >"$BATS_TEST_TMPDIR/diff-1.status.json"
  run --separate-stderr reads '[.verdict, .unreadable] | tojson'
  assert_output '["SHIP",false]'
  [[ "$stderr" == *"diff-1.status.json didn't finish"* ]] || false
  rm "$BATS_TEST_TMPDIR/round-1.status.json"
  run --separate-stderr reads .verdict
  assert_output null
}
