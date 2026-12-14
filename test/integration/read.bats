#!/usr/bin/env bats
# list, next, queue (show), brief: ordering and filtering through the mock gh.

load '../helpers'
bats_require_minimum_version 1.5.0

setup() {
  use_temp_home
  use_mock_gh
  write_config owner=o project=1
}

# Board order: I1..I7. Priorities and queue deliberately disagree.
ITEMS='[
  {"id": "I1", "ref": "o/app#1", "title": "Low thing", "priority": "P3", "status": "Todo", "queue": 1},
  {"id": "I2", "ref": "o/app#2", "title": "Urgent", "priority": "P0", "status": "Todo", "labels": ["security"]},
  {"id": "I3", "ref": "o/web#3", "title": "No priority", "status": "Todo", "labels": ["feature"]},
  {"id": "I4", "ref": "o/app#4", "title": "Also P0", "priority": "P0", "status": "In Progress", "queue": 2},
  {"id": "I5", "ref": "o/app#5", "title": "Old scheme", "priority": "High", "labels": ["Security", "feature"]},
  {"id": "I6", "ref": "o/app#6", "title": "Finished", "priority": "P0", "status": "Done"},
  {"id": "I7", "ref": "o/app#7", "title": "Closed", "priority": "P1", "status": "Todo", "state": "CLOSED"},
  {"id": "D1", "ref": "o/app#99", "draft": true},
  {"id": "I8", "ref": "o/app#8", "title": "Archived", "priority": "P0", "archived": true}
]'

@test "list: priority then board order; Done, closed, drafts and archived left out" {
  with_project "$ITEMS"
  run "$HOPPER" list --all
  assert_success
  assert_output 'P0  o/app#2  Urgent  [security]  (Todo)
P0  o/app#4  Also P0  (In Progress)
P3  o/app#1  Low thing  (Todo)
-  o/web#3  No priority  [feature]  (Todo)
High  o/app#5  Old scheme  [Security, feature]  (Todo)'
}

@test "list --done includes Done and closed" {
  with_project "$ITEMS"
  run "$HOPPER" list --all --done --json
  assert_success
  assert_equal "$(jq -r 'map(.ref) | join(" ")' <<<"$output")" \
    "o/app#2 o/app#4 o/app#6 o/app#7 o/app#1 o/web#3 o/app#5"
}

@test "list filters: labels (all must match, any case), repo, status, limit" {
  with_project "$ITEMS"
  run "$HOPPER" list --all --label security --json
  assert_equal "$(jq -r 'map(.ref) | join(" ")' <<<"$output")" "o/app#2 o/app#5"
  run "$HOPPER" list --all --label security --label FEATURE --json
  assert_equal "$(jq -r 'map(.ref) | join(" ")' <<<"$output")" "o/app#5"
  run "$HOPPER" list --repo O/Web --json
  assert_equal "$(jq -r 'map(.ref) | join(" ")' <<<"$output")" "o/web#3"
  run "$HOPPER" list --all --status in-progress --json
  assert_equal "$(jq -r 'map(.ref) | join(" ")' <<<"$output")" "o/app#4"
  run "$HOPPER" list --all --limit 2 --json
  assert_equal "$(jq -r 'map(.ref) | join(" ")' <<<"$output")" "o/app#2 o/app#4"
}

@test "list --json has the stable public shape" {
  with_project "$ITEMS"
  run "$HOPPER" list --all --limit 1 --json
  assert_success
  assert_equal "$(jq -c '.[0] | keys' <<<"$output")" \
    '["kind","labels","number","position","priority","queue","ref","repo","state","status","title","url","waiting_for"]'
  assert_equal "$(jq -c '.[0] | [.ref, .number, .url]' <<<"$output")" \
    '["o/app#2",2,"https://github.com/o/app/issues/2"]'
}

@test "list: bad options are usage errors" {
  with_project "$ITEMS"
  run "$HOPPER" list --all --status nope
  assert_failure 2
  run "$HOPPER" list --all --limit x
  assert_failure 2
  run "$HOPPER" list --all --frob
  assert_failure 2
  run "$HOPPER" list --all --label
  assert_failure 2
}

@test "list without config says run init" {
  rm -f "$XDG_CONFIG_HOME/hopper/config"
  run "$HOPPER" list --all
  assert_failure 1
  assert_output --partial 'hopper init'
}

@test "list: a missing project says so" {
  answer HopperProject '{"data":{"repositoryOwner":{"projectV2":null}}}'
  run "$HOPPER" list --all
  assert_failure 1
  assert_output --partial 'was not found'
}

@test "list reads every page" {
  answer HopperProject.1 "$(project_page '[{"id": "I1", "ref": "o/app#1", "priority": "P2"}]' "$STD_FIELDS" true CUR1)"
  answer HopperProject.2 "$(project_page '[{"id": "I2", "ref": "o/app#2", "priority": "P1"}]')"
  run "$HOPPER" list --all --json
  assert_success
  assert_equal "$(jq -r 'map(.ref) | join(" ")' <<<"$output")" "o/app#2 o/app#1"
  assert_equal "$(count_op HopperProject)" 2
  grep -q '^arg=cursor=CUR1$' "$MOCK_GH_LOG"
}

@test "queue shows the chosen order, not priority order" {
  with_project "$ITEMS"
  run "$HOPPER" queue
  assert_success
  assert_output '1. P3  o/app#1  Low thing  (Todo)
2. P0  o/app#4  Also P0  (In Progress)'
  run "$HOPPER" queue --json
  assert_equal "$(jq -r 'map("\(.ref)@\(.queue)") | join(" ")' <<<"$output")" "o/app#1@1 o/app#4@2"
}

@test "next: the first queued Todo item beats a higher priority" {
  with_project "$ITEMS"
  run "$HOPPER" next --all
  assert_success
  assert_output 'P3  o/app#1  Low thing  (Todo)'
  run "$HOPPER" next --all --json
  assert_equal "$(jq -r .ref <<<"$output")" "o/app#1"
}

@test "next: with nothing queued in Todo, the top Todo of the backlog" {
  with_project '[
    {"id": "I4", "ref": "o/app#4", "priority": "P0", "status": "In Progress", "queue": 1},
    {"id": "I3", "ref": "o/app#3", "priority": "P2", "status": "Needs you"},
    {"id": "I2", "ref": "o/app#2", "priority": "P1"},
    {"id": "I1", "ref": "o/app#1", "priority": "P1", "status": "Todo"}
  ]'
  run "$HOPPER" next --all --json
  assert_success
  assert_equal "$(jq -r .ref <<<"$output")" "o/app#2"
}

@test "next: filters apply; nothing left exits 3" {
  with_project "$ITEMS"
  run "$HOPPER" next --all --label security --json
  assert_equal "$(jq -r .ref <<<"$output")" "o/app#2"
  run "$HOPPER" next --all --label nothing-has-this
  assert_failure 3
  assert_output --partial 'nothing to do'
  run "$HOPPER" next --all --status todo
  assert_failure 2
}

@test "next: blockers that GitHub left out are an error, not a ready issue (#190)" {
  local page change
  page="$(project_page '[{"id": "I1", "ref": "o/app#1", "status": "Todo"}]')"
  for change in '.blockedBy = null' '.blockedBy.nodes = null' 'del(.blockedBy)'; do
    answer HopperProject "$(jq ".data.repositoryOwner.projectV2.items.nodes[0].content |= ($change)" <<<"$page")"
    run --separate-stderr "$HOPPER" next --all
    assert_failure 1
    assert_output ''
    [[ "$stderr" == *"can't read all of project 1 of o: the blockers of o/app#1 are missing"* ]] || false
    run "$HOPPER" list --all --json
    assert_failure 1
  done
  # The query doesn't ask for what blocks a pull request.
  with_project '[{"id": "I1", "ref": "o/app#1", "kind": "pr"}]'
  run "$HOPPER" list --all
  assert_success
  assert_output --partial 'o/app#1'
}

@test "a board without its fields is an error, not an empty one (audit, #95)" {
  local change
  for change in '.fields = null' 'del(.fields)' '.fields.nodes = null'; do
    answer HopperProject "$(project_page '[]' | jq ".data.repositoryOwner.projectV2 |= ($change)")"
    run "$HOPPER" next --all
    assert_failure 1
    assert_output --partial "can't read all of project 1 of o"
    run "$HOPPER" list --all --json
    assert_failure 1
  done
}

@test "next --label: labels that GitHub left out are an error, not nothing to do (train audit, #95)" {
  local page labels
  page="$(project_page '[{"id": "I1", "ref": "o/app#1", "labels": ["bug"]}]')"
  for labels in null '{"totalCount": 1, "nodes": null}' '{"totalCount": 1, "nodes": [null]}' \
    '{"totalCount": 1, "nodes": []}'; do
    answer HopperProject "$(jq --argjson l "$labels" '.data.repositoryOwner.projectV2.items.nodes[0].content.labels = $l' <<<"$page")"
    run "$HOPPER" next --all --label bug
    assert_failure 1
    assert_output --partial "can't read all of project 1 of o"
    refute_output --partial 'more than 100 labels' # it has one (#189)
  done
  with_project '[{"id": "I1", "ref": "o/app#1"}]'
  run "$HOPPER" next --all --label bug
  assert_failure 3
}

@test "brief: issue, Hopper fields and comments as plain text" {
  with_project "$ITEMS"
  answer issue-view '{"number": 2, "title": "Urgent", "url": "https://github.com/o/app/issues/2",
    "state": "OPEN", "body": "Fix the thing.\nCarefully.", "labels": [{"name": "security"}],
    "author": {"login": "alice"}, "createdAt": "2026-12-01T10:00:00Z",
    "comments": [{"author": {"login": "bob"}, "createdAt": "2026-12-02T10:00:00Z", "body": "Seen it."}]}'
  run "$HOPPER" brief 2
  assert_success
  assert_output 'o/app#2: Urgent
URL: https://github.com/o/app/issues/2
State: OPEN   Priority: P0   Status: Todo
Labels: security
Opened by alice on 2026-12-01T10:00:00Z

Fix the thing.
Carefully.

--- Comments (1)

@bob, 2026-12-02T10:00:00Z:
Seen it.'
  grep -q '^arg=-R$' "$MOCK_GH_LOG"
  grep -q '^arg=o/app$' "$MOCK_GH_LOG"
}

@test "brief: works for an issue outside Hopper and without config" {
  rm -f "$XDG_CONFIG_HOME/hopper/config"
  answer issue-view '{"number": 9, "title": "T", "url": "u", "state": "OPEN", "body": "",
    "labels": [], "author": {"login": "a"}, "createdAt": "d", "comments": []}'
  run "$HOPPER" brief o/x#9
  assert_success
  assert_line 'State: OPEN   Priority: -   Status: not in Hopper'
  assert_line '(no description)'
  assert_equal "$(count_op HopperProject)" 0
}

@test "brief: an unreadable issue is an error" {
  answer_exit issue-view 1 'not found'
  run "$HOPPER" brief o/x#9
  assert_failure 1
  assert_output --partial "can't read o/x#9"
}

@test "list: lower-case priority options rank like upper-case" {
  with_project '[
    {"id": "I1", "ref": "o/app#1", "priority": "P3"},
    {"id": "I2", "ref": "o/app#2", "priority": "p0"},
    {"id": "I3", "ref": "o/app#3", "priority": "p2"}
  ]'
  run "$HOPPER" list --all --json
  assert_equal "$(jq -r 'map("\(.ref)=\(.priority)") | join(" ")' <<<"$output")" "o/app#2=p0 o/app#3=p2 o/app#1=P3"
  run "$HOPPER" next --all --json
  assert_equal "$(jq -r .ref <<<"$output")" "o/app#2"
}

@test "a closed issue is Done everywhere, whatever the board says" {
  with_project '[
    {"id": "I1", "ref": "o/app#1", "status": "Todo", "state": "CLOSED"},
    {"id": "I2", "ref": "o/app#2", "status": "Todo"}
  ]'
  run "$HOPPER" list --all --done --status "done" --json
  assert_equal "$(jq -c 'map([.ref, .status, .state])' <<<"$output")" '[["o/app#1","Done","CLOSED"]]'
  run "$HOPPER" list --all --json
  assert_equal "$(jq -r 'map(.ref) | join(" ")' <<<"$output")" "o/app#2"
}

@test "list: archived items are hidden" {
  with_project '[{"id": "I1", "ref": "o/app#1", "archived": true}, {"id": "I2", "ref": "o/app#2"}]'
  run "$HOPPER" list --all --done --json
  assert_equal "$(jq -r 'map(.ref) | join(" ")' <<<"$output")" "o/app#2"
}

@test "list: more than 100 labels on an issue is a warning, not silent" {
  with_project '[{"id": "I1", "ref": "o/app#1", "labels": ["a"], "label_count": 150}]'
  run "$HOPPER" list --all
  assert_success
  assert_output --partial 'o/app#1 has more than 100 labels'
}

@test "the project query reads fields by name and includes archived items" {
  with_project '[]'
  run "$HOPPER" list --all
  assert_success
  # The mock logs the operation name; check the real query text in gh.sh instead.
  grep -q 'fieldValueByName(name: "Status")' "$REPO_ROOT/lib/hopper/gh.sh"
  # GitHub leaves archived items out unless asked; add needs them to keep their Status.
  grep -q 'archivedStates: \[ARCHIVED, NOT_ARCHIVED\]' "$REPO_ROOT/lib/hopper/gh.sh"
  run ! grep -q "fieldValues(first" "$REPO_ROOT/lib/hopper/gh.sh"
}

# ---- Scope: the current repo by default (#5) -------------------------------------------
# use_mock_gh answers repo-view with o/app. ITEMS has o/app items and one o/web item.

repo_view_calls() { cat "$MOCK_GH_DIR/.count.repo-view" 2>/dev/null || echo 0; }

@test "scope: list in a checkout shows that repo only, says so, and asks gh once" {
  with_project "$ITEMS"
  run --separate-stderr "$HOPPER" list --json
  assert_success
  assert_equal "$(jq -r 'map(.ref) | join(" ")' <<<"$output")" "o/app#2 o/app#4 o/app#1 o/app#5"
  assert_equal "$stderr" "hopper: showing o/app only (--all for the whole board)"
  assert_equal "$(repo_view_calls)" 1
}

@test "scope: --all is the whole board and --repo wins, both without the note" {
  with_project "$ITEMS"
  run --separate-stderr "$HOPPER" list --all --json
  assert_success
  assert_equal "$(jq -r 'map(.ref) | join(" ")' <<<"$output")" "o/app#2 o/app#4 o/app#1 o/web#3 o/app#5"
  assert_equal "$stderr" ""
  run --separate-stderr "$HOPPER" list --repo o/web --json
  assert_success
  assert_equal "$(jq -r 'map(.ref) | join(" ")' <<<"$output")" "o/web#3"
  assert_equal "$stderr" ""
}

@test "scope: --all with --repo is a usage error" {
  with_project "$ITEMS"
  run "$HOPPER" list --all --repo o/web
  assert_failure 2
  assert_output --partial "not both"
  run "$HOPPER" next --repo o/web --all
  assert_failure 2
}

@test "scope: outside a repo, the whole board without a note" {
  with_project "$ITEMS"
  answer_exit repo-view 1 "not a git repository"
  run --separate-stderr "$HOPPER" list --json
  assert_success
  assert_equal "$(jq -r 'map(.ref) | join(" ")' <<<"$output")" "o/app#2 o/app#4 o/app#1 o/web#3 o/app#5"
  assert_equal "$stderr" ""
}

@test "scope: --done adds Done and closed, in this repo or across the board" {
  with_project "$ITEMS"
  run --separate-stderr "$HOPPER" list --done --json
  assert_equal "$(jq -r 'map(.ref) | join(" ")' <<<"$output")" "o/app#2 o/app#4 o/app#6 o/app#7 o/app#1 o/app#5"
  run --separate-stderr "$HOPPER" list --all --done --json
  assert_equal "$(jq -r 'map(.ref) | join(" ")' <<<"$output")" "o/app#2 o/app#4 o/app#6 o/app#7 o/app#1 o/web#3 o/app#5"
}

@test "scope: next in o/web skips the o/app queue head for o/web's backlog" {
  with_project "$ITEMS"
  answer repo-view '{"nameWithOwner":"o/web"}'
  run --separate-stderr "$HOPPER" next --json
  assert_success
  assert_equal "$(jq -r .ref <<<"$output")" "o/web#3"
}

@test "scope: next --all keeps the queue head across repos" {
  with_project "$ITEMS"
  answer repo-view '{"nameWithOwner":"o/web"}'
  run --separate-stderr "$HOPPER" next --all --json
  assert_success
  assert_equal "$(jq -r .ref <<<"$output")" "o/app#1"
}

@test "scope: next with nothing in this repo exits 3 and points at --all" {
  with_project "$ITEMS"
  answer repo-view '{"nameWithOwner":"o/empty"}'
  run --separate-stderr "$HOPPER" next
  assert_failure 3
  [[ "$stderr" == *"nothing to do in o/empty"*"hopper next --all"* ]]
}
