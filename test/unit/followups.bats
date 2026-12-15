#!/usr/bin/env bats
# What hopper reads out of a train's reviews (#171): review_findings in lib/hopper/cmd_followups.sh.
# shellcheck disable=SC2016 # Markdown backticks, not expansions

load '../helpers'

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

@test "findings: no folders of this machine, no control characters, and long ones are cut" {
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
  run findings '.[] | (.title | length), (.text | length), (.text | split("\n") | last)' <<EOF2
1. **Low — $(printf 'é%.0s' {1..300})**
$(printf 'x%.0s' {1..11000})
EOF2
  assert_output '200
10033
[cut here: the review says more]'
}

@test "no train state edit is given a process substitution: bash 3.2 closes it before the jq runs (#110)" {
  run awk '/^[[:space:]]*#/ { next }
    { line = line $0 }
    /\\$/ { sub(/\\$/, "", line); next }
    { if (line ~ /state_edit/ && index(line, "<(")) print FILENAME ": " line; line = "" }' "$REPO_ROOT"/lib/hopper/*.sh
  assert_success
  assert_output ''
}
