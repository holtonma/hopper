#!/usr/bin/env bats
# hopper train enable, disable, stop, start: the registry and the kill switch.

load '../helpers'
bats_require_minimum_version 1.5.0

EXAMPLE="$REPO_ROOT/test/fixtures/train/conductor.json"

setup() {
  use_temp_home
  use_mock_gh
  export XDG_STATE_HOME="$HOME/state"
  STATE="$XDG_STATE_HOME/hopper/trains"
  answer HopperDefaultBranch '{"data":{"repository":{"defaultBranchRef":{"name":"main"}}}}'
}

@test "enable: writes the block list, then enabled, from the committed settings" {
  answer api-rest "$(cat "$EXAMPLE")"
  run "$HOPPER" train enable O/App
  assert_success
  assert_line --index 0 'enabled O/App (default branch main)'
  assert_line --index 1 --partial 'no local checkout found: clone O/App, or set checkout.O/App='
  assert_equal "$(cat "$STATE/o/app/enabled")" main
  assert_equal "$(cat "$STATE/o/app/block")" 'bin/deploy
kamal deploy'
  grep -qx 'arg=repos/O/App/contents/.hopper/conductor.json?ref=main' "$MOCK_GH_LOG"
}

@test "enable: says so when it couldn't look for the checkout (#95)" {
  answer api-rest "$(cat "$EXAMPLE")"
  write_config "checkout.o/app=$HOME/gone"
  run --separate-stderr "$HOPPER" train enable o/app
  assert_success
  assert_output "enabled o/app (default branch main)
couldn't look for the local checkout: fix what hopper where o/app says, before its first train."
  [[ "$stderr" == *"doesn't exist: $HOME/gone"* ]] || false
}

# Cut short, each of these names is the folder of another repo.
@test "a checkout with a line end in its path is refused, never cut short (#95)" {
  answer api-rest "$(cat "$EXAMPLE")"
  git init -q "$HOME/git/app"
  git -C "$HOME/git/app" remote add origin git@github.com:o/web.git
  git init -q "$HOME/other"
  git -C "$HOME/other" remote add origin git@github.com:o/web.git
  cd "$HOME"
  local odd why="hopper: the checkout of o/app has a line end in its path, which hopper can't use; rename the folder."
  for odd in $'app\n' $'app\n\n' $'prefix\nother'; do
    git init -q "$HOME/git/$odd"
    git -C "$HOME/git/$odd" remote add origin git@github.com:o/app.git
    run --separate-stderr "$HOPPER" train worktree o/app
    assert_failure 1
    assert_output ''
    assert_equal "$stderr" "$why"
    run --separate-stderr "$HOPPER" worktree o/app#1
    assert_failure 1
    assert_output ''
    assert_equal "$stderr" "$why"
    run --separate-stderr "$HOPPER" worktree o/app#1 --dir "$HOME/git/$odd"
    assert_failure 1
    assert_output ''
    assert_equal "$stderr" "$why"
    run --separate-stderr "$HOPPER" train enable o/app
    assert_success
    assert_line --index 1 --partial "couldn't look for the local checkout"
    rm -rf "$HOME/git/$odd"
  done
  assert_equal "$(git -C "$HOME/git/app" worktree list | wc -l | tr -d ' ')" 1
  [ ! -e "$HOME/git/app-train" ]
  [ ! -e "$HOME/other-train" ]
}

@test "enable: prints the checkout and the release folder, and warns about another one (#28)" {
  answer api-rest "$(cat "$EXAMPLE")"
  local d git
  for d in app app-lane1; do
    git init -q "$HOME/git/$d"
    git -C "$HOME/git/$d" remote add origin git@github.com:o/app.git
  done
  git="$(cd -P "$HOME/git" && pwd -P)"
  run "$HOPPER" train enable o/app
  assert_success
  assert_output "enabled o/app (default branch main)
checkout: $git/app
release folder: $git/app-train"
  [ ! -e "$git/app-train" ]
  mkdir -p "$STATE/o/app/runs/20261210-1" "$git/app-lane1-train"
  jq -n --arg w "$git/app-lane1-train" '{status: "shipped", worktree: $w}' >"$STATE/o/app/runs/20261210-1/state.json"
  run "$HOPPER" train enable o/app
  assert_success
  assert_output --partial "was built in $git/app-lane1-train, but this would build in $git/app-train"
}

@test "enable: settings that jq can't read are refused, so the block list is never empty by mistake (#93)" {
  local why deep says
  deep="$(printf '[%.0s' {1..300})$(printf ']%.0s' {1..300})" # more than jq 1.7 reads
  for why in '"\ud83d"' "$deep"; do
    says='the settings are not valid JSON'
    [ "$why" != "$deep" ] || says='the settings are nested too deep; use at most 16 levels'
    answer api-rest "$(jq -c '.why = 777' "$EXAMPLE" | while IFS= read -r line; do printf '%s' "${line/777/$why}"; done)"
    run "$HOPPER" train enable o/app
    assert_failure 1
    assert_output --partial "isn't valid: $says"
    [ ! -e "$STATE/o/app" ]
  done
  # And when the list can't be made all the same, the one that is there stays.
  mkdir -p "$STATE/o/app"
  echo 'bin/deploy' >"$STATE/o/app/block"
  # shellcheck disable=SC2016 # for the inner shell to expand
  run bash -c '. "$1/lib/hopper/common.sh"; . "$1/lib/hopper/cmd_train.sh"; write_block o/app nope' _ "$REPO_ROOT"
  assert_failure 1
  assert_output --partial "can't read the deploy commands in o/app's settings"
  assert_equal "$(cat "$STATE/o/app/block")" 'bin/deploy'
}

@test "enable and check: a NUL byte in the settings is refused, inside them or after them (#93)" {
  write_config owner=o project=1
  with_project '[]'
  answer HopperCars '{"data":{"repository":{"defaultBranchRef":{"name":"main"},"pullRequests":{"nodes":[]}}}}'
  local settings where
  settings="$(jq -c . "$EXAMPLE")"
  for where in inside after; do
    # Without the NUL byte, each of these is valid.
    if [ "$where" = inside ]; then
      printf '{\0%s\n' "${settings#?}" >"$MOCK_GH_DIR/api-rest.raw"
    else
      printf '%s\n\0\0' "$settings" >"$MOCK_GH_DIR/api-rest.raw"
    fi
    rm -rf "$STATE/o/app"
    run "$HOPPER" train validate "$MOCK_GH_DIR/api-rest.raw"
    assert_failure 1
    assert_output 'the settings are not valid JSON'
    run "$HOPPER" train enable o/app
    assert_failure 1
    assert_output "hopper: o/app's .hopper/conductor.json on main isn't valid: the settings are not valid JSON"
    [ ! -e "$STATE/o/app" ]
    mkdir -p "$STATE/o/app"
    echo main >"$STATE/o/app/enabled"
    echo 'old block' >"$STATE/o/app/block"
    run "$HOPPER" train check o/app --json
    assert_failure 1
    assert_equal "$(jq -c '[.ok, .settings_errors, .window.open]' <<<"$output")" '[false,["the settings are not valid JSON"],false]'
    assert_equal "$(cat "$STATE/o/app/block")" 'old block'
  done
  printf '%s\n' "$settings" >"$MOCK_GH_DIR/api-rest.raw"
  run "$HOPPER" train enable o/app
  assert_success
}

@test "enable: what gh says beside the settings isn't taken for a part of them, and no temp file stays (#93)" {
  answer api-rest "$(cat "$EXAMPLE")"
  echo 'a new version of gh is out' >"$MOCK_GH_DIR/api-rest.err"
  mkdir "$BATS_TEST_TMPDIR/tmp"
  TMPDIR="$BATS_TEST_TMPDIR/tmp" run "$HOPPER" train enable o/app
  assert_success
  assert_equal "$(find "$BATS_TEST_TMPDIR/tmp" -name 'hopper-settings.*')" ''
  # Without a place for the files, the shell's gate reads nothing. Enable needs none (#243).
  write_config owner=o project=1
  TMPDIR="$BATS_TEST_TMPDIR/none" run "$HOPPER" train check o/app
  assert_failure 1
  assert_output --partial "hopper: can't make a temporary folder in $BATS_TEST_TMPDIR/none; check its space and permissions."
  TMPDIR="$BATS_TEST_TMPDIR/none" run "$HOPPER" train enable o/web
  assert_success
}

# depart and train worktree have their own, in shell, until #100.
@test "enable and the shell's release_folder_problem agree on where the last train was built (#243)" {
  answer api-rest "$(cat "$EXAMPLE")"
  git init -q "$HOME/git/app"
  git -C "$HOME/git/app" remote add origin git@github.com:o/app.git
  local git shell runs="$STATE/o/app/runs" said=0 ids id
  git="$(cd -P "$HOME/git" && pwd -P)"
  mkdir "$git/a-train" "$git/b-train" "$git/c"
  ln -s "$git/b-train" "$git/link"
  # ID=WORKTREE...; "link" is a symlink, "gone" isn't there.
  while read -r ids; do
    rm -rf "$runs"
    mkdir -p "$runs"
    for id in $ids; do
      mkdir "$runs/${id%%=*}"
      jq -n --arg w "$git/${id#*=}" '{status: "shipped", worktree: $w}' >"$runs/${id%%=*}/state.json"
    done
    [ ! -d "$runs/20261210-3" ] || echo '{"worktree": nope' >"$runs/20261210-3/state.json"
    [ ! -d "$runs/20261210-4" ] || echo '{"status": "open"}' >"$runs/20261210-4/state.json"
    # shellcheck disable=SC2016 # for the inner shell to expand
    shell="$(bash -c 'for f in common cmd_train cmd_depart; do . "$1/lib/hopper/$f.sh"; done
      release_folder_problem o/app "$2"' _ "$REPO_ROOT" "$git/app")"
    run --separate-stderr "$HOPPER" train enable o/app
    assert_success
    assert_equal "$ids: $stderr" "$ids: ${shell:+hopper: $shell}"
    [ -z "$shell" ] || said=$((said + 1))
  done <<'RUNS'
20261210-1=a-train
20261210-2=a-train 20261210-10=b-train
20261210-10=a-train 20261211-1=c
20261210-1=link
20261210-1=a-train 20261210-2=gone
20261210-1=app-train
20261210-1=a-train 20261210-3=x 20261210-4=x
20261210-9=a-train 20261210-x=b-train
RUNS
  assert_equal "$said" 6
}

@test "enable and train settings: the branch name is encoded in the request (#93)" {
  answer api-rest "$(cat "$EXAMPLE")"
  answer HopperDefaultBranch '{"data":{"repository":{"defaultBranchRef":{"name":"fix/a#b+c&d"}}}}'
  run "$HOPPER" train enable o/app
  assert_success
  run "$HOPPER" train settings o/app
  assert_success
  assert_equal "$(grep '^arg=repos/' "$MOCK_GH_LOG" | sort | uniq -c | tr -s ' ')" \
    ' 2 arg=repos/o/app/contents/.hopper/conductor.json?ref=fix%2Fa%23b%2Bc%26d'
}

@test "enable: a time zone with leap seconds is refused (#93)" {
  [ -f /usr/share/zoneinfo/right/UTC ] || skip 'this machine has no such zones'
  answer api-rest "$(jq '.windows.timezone = "right/UTC"' "$EXAMPLE")"
  run "$HOPPER" train enable o/app
  assert_failure 1
  assert_output --partial "isn't valid: windows.timezone must be a time zone without leap seconds, such as UTC: right/UTC"
  [ ! -e "$STATE/o/app" ]
}

@test "enable: missing, unreadable or invalid settings change nothing" {
  answer_exit api-rest 1 'gh: Not Found (HTTP 404)'
  run "$HOPPER" train enable o/app
  assert_failure 1
  assert_output --partial "has no .hopper/conductor.json on main"
  answer_exit api-rest 1 'connection reset'
  run "$HOPPER" train enable o/app
  assert_output --partial "couldn't read"
  rm "$MOCK_GH_DIR/api-rest.exit" "$MOCK_GH_DIR/api-rest.err"
  answer api-rest '{"version": 2}'
  run "$HOPPER" train enable o/app
  assert_failure 1
  assert_output --partial "isn't valid"
  [ ! -e "$STATE/o/app" ]
}

@test "disable removes it; disabling again has nothing to do" {
  mkdir -p "$STATE/o/app"
  printf 'main\n' >"$STATE/o/app/enabled"
  printf 'bin/deploy\n' >"$STATE/o/app/block"
  run "$HOPPER" train disable o/app
  assert_success
  [ ! -e "$STATE/o/app/enabled" ] && [ ! -e "$STATE/o/app/block" ]
  run "$HOPPER" train disable o/app
  assert_failure 3
}

@test "stop and start, per repo and for all; the reason is kept" {
  run "$HOPPER" train stop o/app --reason 'verify failed on train 3'
  assert_success
  assert_output 'stopped o/app: verify failed on train 3'
  assert_equal "$(head -n 1 "$STATE/o/app/stop")" 'verify failed on train 3'
  run "$HOPPER" train stop --all
  assert_success
  [ -f "$STATE/stop-all" ]
  run "$HOPPER" train start o/app
  assert_success
  [ ! -e "$STATE/o/app/stop" ]
  run "$HOPPER" train start o/app
  assert_failure 3
  run "$HOPPER" train start --all
  assert_success
  [ ! -e "$STATE/stop-all" ]
  # One started event each, never pushed; none for the start that had nothing to do (#41).
  assert_equal "$(jq -c 'select(.kind == "started") | [.repo, .ref, .train, .notify, .text]' "$XDG_STATE_HOME/hopper/events.jsonl")" \
    '["o/app",null,null,false,"departures may resume for o/app"]
[null,null,null,false,"departures may resume for all repos"]'
}

@test "train usage errors" {
  run "$HOPPER" train stop
  assert_failure 2
  run "$HOPPER" train stop o/app --all
  assert_failure 2
  run "$HOPPER" train start o/app --reason x
  assert_failure 2
  run "$HOPPER" train enable --all
  assert_failure 2
  run "$HOPPER" train enable not-a-repo
  assert_failure 2
  run "$HOPPER" train launch
  assert_failure 2
}

@test "stop records a stopped event for the desk; start a started one that is never pushed" {
  run "$HOPPER" train stop o/app --reason 'db work'
  assert_success
  run "$HOPPER" train stop --all
  assert_success
  run "$HOPPER" train start o/app
  assert_success
  assert_equal "$(jq -c '[.kind, .repo, .text, .notify, .reason]' "$XDG_STATE_HOME/hopper/events.jsonl" | paste -sd ' ' -)" \
    '["stopped","o/app","departures stopped for o/app: db work",null,"manual"] ["stopped",null,"departures stopped for all repos: stopped",null,"manual"] ["started","o/app","departures may resume for o/app",false,null]'
}
