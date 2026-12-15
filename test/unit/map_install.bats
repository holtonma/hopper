#!/usr/bin/env bats
# hopper map install: the map as a launchd agent, or a systemd unit to install by hand (#46). uname,
# launchctl and go are fakes, so this runs the same on macOS and Linux and reaches no real launchd.

load '../helpers'
bats_require_minimum_version 1.5.0

setup() {
  use_temp_home
  use_mock_gh
  write_config owner=o project=1
  unset XDG_CONFIG_HOME # the default is the same folder; unset, the agent must not get it
  unset GH_CONFIG_DIR
  export XDG_STATE_HOME="$HOME/state"
  FAKES="$BATS_TEST_TMPDIR/fakes"
  PLIST="$HOME/Library/LaunchAgents/com.github.holtonma.hopper.map.plist"
  MAPLOG="$XDG_STATE_HOME/hopper/map.log"
  JOB="gui/$(id -u)/com.github.holtonma.hopper.map"
  export LOG="$BATS_TEST_TMPDIR/log" JOBS="$BATS_TEST_TMPDIR/jobs"
  mkdir -p "$FAKES" "$JOBS"
  : >"$LOG"
  claim_port
  on Darwin
  # $JOBS/pid: the loaded agent's process, which has the port. $JOBS/slow: how many more times a
  # stopped one still shows. $JOBS/broken: bootstrap fails. $JOBS/mute: the server never answers.
  cat >"$FAKES/launchctl" <<'SH'
#!/bin/bash
printf 'launchctl %s\n' "$*" >>"$LOG"
case "$1" in
  bootout)
    [ -e "$JOBS/pid" ] || exit 3
    pid="$(cat "$JOBS/pid")"
    kill "$pid" 2>/dev/null
    for _ in {1..300}; do # until its port is free for the next one
      kill -0 "$pid" 2>/dev/null || break
      /bin/sleep 0.1
    done
    rm "$JOBS/pid"
    ;;
  print)
    if [ -e "$JOBS/pid" ]; then
      printf '%s = {\n\tstate = running\n\tpid = %s\n\tsub = {\n\t\tpid = 1\n\t}\n}\n' "$2" "$(cat "$JOBS/pid")"
      exit 0
    fi
    n="$(cat "$JOBS/slow" 2>/dev/null)"
    [ "${n:-0}" -gt 0 ] || exit 113
    echo $((n - 1)) >"$JOBS/slow"
    ;;
  bootstrap)
    [ ! -e "$JOBS/broken" ] || { echo 'Bootstrap failed: 5: Input/output error' >&2; exit 5; }
    [ ! -e "$JOBS/mute" ] || exit 0
    port="$(sed -n 's|.*<string>--port</string><string>\([0-9]*\)<.*|\1|p' "$3")"
    perl -MIO::Socket::INET -e 'my $s = IO::Socket::INET->new(Listen => 50, ReuseAddr => 1,
      LocalAddr => "127.0.0.1:$ARGV[0]") or die; alarm 60; sleep 60' "$port" </dev/null >/dev/null 2>&1 3>&- &
    echo $! >"$JOBS/pid"
    ;;
  *) exit 64 ;; # list, too: it looks in the session it is called from, which over ssh is another
esac
SH
  cat >"$FAKES/go" <<'SH'
#!/bin/bash
printf 'go %s\n' "$1" >>"$LOG"
[ ! -e "$LOG.broken" ] || exit 1
while [ "$1" != -o ]; do shift; done
printf '#!/bin/bash\nprintf "server %%s\\n" "$*" >>"$LOG"\n' >"$2"
chmod +x "$2"
SH
  chmod +x "$FAKES"/*
  export PATH="$FAKES:$PATH"
}
teardown() { if [ -e "$JOBS/pid" ]; then kill "$(cat "$JOBS/pid")" 2>/dev/null || true; fi; }

on() { # OS
  # shellcheck disable=SC2016 # for the fake to expand
  printf '#!/bin/bash\nif [ "$1" = -n ]; then echo den; else echo %s; fi\n' "$1" >"$FAKES/uname"
  chmod +x "$FAKES/uname"
}
no_waiting() {
  printf '#!/bin/sh\n' >"$FAKES/sleep"
  chmod +x "$FAKES/sleep"
}
hop() { run --separate-stderr "$HOPPER" map "$@"; }
# Run COMMAND as if this machine had no TOOL, wherever it is on PATH.
without() { # TOOL COMMAND...
  # shellcheck disable=SC2016 # for the inner shell to expand
  MISSING="$1" run --separate-stderr bash -c 'export MISSING
    command() { if [ "${2:-}" = "$MISSING" ]; then return 1; fi; builtin command "$@"; }
    export -f command; exec "$@"' _ "${@:2}"
}
# Something that isn't the agent listens on PORT.
take_port() {
  perl -MIO::Socket::INET -e 'my $s = IO::Socket::INET->new(Listen => 50, ReuseAddr => 1,
    LocalAddr => "127.0.0.1:$ARGV[0]") or die; open my $f, ">", $ARGV[1]; alarm 60; sleep 60' "$PORT" "$LOG.up" 3>&- &
  OTHER=$!
  wait_for_file "$LOG.up"
}
assert_nothing_written() {
  [ ! -e "$HOME/Library" ] && [ ! -e "$XDG_STATE_HOME" ] && [ ! -s "$LOG" ] || {
    find "$HOME"
    cat "$LOG"
    return 1
  }
}
folder_of() { (cd "$(dirname "$(command -v "$1")")" && pwd); }

@test "install --dry-run: the launchd agent, and nothing written (#46)" {
  hop install --dry-run
  assert_success
  assert_equal "$stderr" ''
  assert_output --partial '<string>com.github.holtonma.hopper.map</string>'
  assert_output --partial "<array><string>$REPO_ROOT/bin/hopper</string><string>map</string><string>--no-open</string></array>"
  assert_output --partial '<key>RunAtLoad</key><true/>'
  assert_output --partial '<key>KeepAlive</key><true/>'
  assert_output --partial "<key>StandardOutPath</key><string>$MAPLOG</string>"
  assert_output --partial "<key>StandardErrorPath</key><string>$MAPLOG</string>"
  assert_output --partial "<key>XDG_STATE_HOME</key><string>$XDG_STATE_HOME</string>"
  refute_output --partial XDG_CONFIG_HOME
  refute_output --partial HOPPER_OWNER
  refute_output --partial GH_CONFIG_DIR
  local path t
  path="$(sed -n 's|.*<key>PATH</key><string>\([^<]*\)</string>.*|\1|p' <<<"$output")"
  for t in jq gh go; do
    [[ ":$path:" == *":$(folder_of "$t"):"* ]] || {
      echo "no folder of $t in $path"
      return 1
    }
  done
  [[ "$path" == "$REPO_ROOT/bin:"* && ":$path:" == *:/usr/bin:* && ":$path:" == *:/bin:* ]] || false
  if command -v plutil >/dev/null; then plutil -lint - <<<"$output"; fi
  HOPPER_OWNER=me HOPPER_PROJECT=2 hop install --lan --port 7900 --dry-run
  assert_success
  assert_output --partial '<string>--no-open</string><string>--lan</string><string>--port</string><string>7900</string></array>'
  assert_output --partial '<key>HOPPER_OWNER</key><string>me</string><key>HOPPER_PROJECT</key><string>2</string>'
  GH_CONFIG_DIR="$HOME/gh a&b" hop install --dry-run # or its gh uses another login (#264)
  assert_success
  assert_output --partial "<key>GH_CONFIG_DIR</key><string>$HOME/gh a&amp;b</string>"
  assert_nothing_written
}

@test "install: special characters in a path are escaped, in the plist and in the unit (#46)" {
  local base
  base="$(cd "$BATS_TEST_TMPDIR" && pwd -P)"
  mkdir -p "$base/a&b<c 50%\"d"
  cp -R "$REPO_ROOT/bin" "$REPO_ROOT/lib" "$base/a&b<c 50%\"d/"
  run "$base/a&b<c 50%\"d/bin/hopper" map install --dry-run
  assert_success
  assert_output --partial "<string>$base/a&amp;b&lt;c 50%\"d/bin/hopper</string>"
  assert_output --partial "<key>PATH</key><string>$base/a&amp;b&lt;c 50%\"d/bin:"
  on Linux
  run "$base/a&b<c 50%\"d/bin/hopper" map install
  assert_success
  assert_output --partial "ExecStart=\"$base/a&b<c 50%%\\\"d/bin/hopper\" map --no-open"
  assert_output --partial "Environment=\"PATH=$base/a&b<c 50%%\\\"d/bin:"
}

@test "install: builds, writes the plist the dry run shows, and loads it (#46)" {
  local shown
  hop install --port "$PORT" --dry-run
  shown="$output"
  hop install --port "$PORT"
  assert_success
  assert_output "installed $PLIST: the map starts when you log in, and again when it stops (log: $MAPLOG).
It is at http://127.0.0.1:$PORT/"
  assert_equal "$(cat "$PLIST")" "$shown"
  assert_equal "$(cat "$LOG")" "go build
launchctl bootout $JOB
launchctl print $JOB
launchctl bootstrap gui/$(id -u) $PLIST"
}

@test "install --lan: makes the private link, says how to print it, and shows it nowhere (#46)" {
  local token
  hop install --lan --port "$PORT"
  assert_success
  assert_line --index 1 --partial "hopper map --link --port $PORT"
  token="$(cat "$XDG_STATE_HOME/hopper/map/token")"
  assert_equal "${#token}" 43
  [[ "$output$stderr$(cat "$PLIST" "$LOG")" != *"$token"* ]] || false
  hop install --lan --port "$PORT"
  assert_success
  assert_equal "$(cat "$XDG_STATE_HOME/hopper/map/token")" "$token"
}

@test "install again: the agent's own port is no conflict, and it loads only once the old one has gone (#46)" {
  hop install --port "$PORT"
  assert_success
  : >"$LOG"
  echo 3 >"$JOBS/slow"
  hop install --port "$PORT"
  assert_success
  # The first print asks whose the port is; then 3 that still show the old one, and 1 that doesn't.
  assert_equal "$(cut -d ' ' -f 2 "$LOG" | paste -sd, -)" print,bootout,print,print,print,print,bootstrap
}

@test "install refuses before it writes or stops anything (#46)" {
  local args
  for args in --no-open --json x '--port' '--port 0' '--port 70000' '--port x'; do
    # shellcheck disable=SC2086 # words on purpose
    hop install $args
    assert_failure 2
  done
  take_port
  hop install --port "$PORT"
  kill "$OTHER"
  assert_failure 1
  assert_equal "$stderr" "hopper: port $PORT is in use. If that is a map you started, stop it first; if not, pick another with hopper map install --port N."
  without go "$HOPPER" map install
  assert_failure 1
  assert_equal "$stderr" "hopper: go isn't on PATH; the always-on map needs it, so install it first."
  without gh "$HOPPER" map install
  assert_failure 1
  assert_equal "$stderr" 'hopper: gh is needed (https://cli.github.com).'
  rm "$HOME/.config/hopper/config"
  hop install --port "$PORT"
  assert_failure 1
  [[ "$stderr" == *'Run: hopper init' ]] || false
  assert_nothing_written
}

@test "install: a failed build installs nothing (#46)" {
  touch "$LOG.broken"
  hop install --port "$PORT"
  assert_failure 1
  [ ! -e "$PLIST" ] || false
  assert_equal "$(cat "$LOG")" 'go build'
}

@test "install: launchd refusing it, or a map that never answers, is said (#46)" {
  touch "$JOBS/broken"
  hop install --port "$PORT"
  assert_failure 1
  assert_output ''
  [[ "$stderr" == *'Bootstrap failed'*"hopper: launchctl couldn't load $PLIST; see its message above." ]] || false
  rm "$JOBS/broken"
  touch "$JOBS/mute"
  no_waiting
  hop install --port "$PORT"
  assert_failure 1
  [[ "$stderr" == "hopper: the map doesn't answer on port $PORT yet; the end of $MAPLOG may say why."* ]] || false
}

@test "uninstall: an agent that doesn't stop is said, and stays installed (#46)" {
  hop install --port "$PORT"
  assert_success
  no_waiting
  echo 1000 >"$JOBS/slow"
  hop uninstall
  assert_failure 1
  [[ "$stderr" == *'still stopping after 30 seconds; run this command again'* ]] || false
  [ -f "$PLIST" ]
}

@test "uninstall: stops and removes the agent (#46)" {
  hop uninstall
  assert_failure 3
  assert_equal "$stderr" "hopper: the map agent isn't installed."
  hop install --port "$PORT"
  assert_success
  hop uninstall x
  assert_failure 2
  [ -f "$PLIST" ] || false
  hop uninstall
  assert_success
  assert_output "removed $PLIST"
  [ ! -e "$PLIST" ] && [ ! -e "$JOBS/pid" ] || false
  hop uninstall
  assert_failure 3
}

@test "install on Linux: prints a whole systemd unit and writes nothing (#46)" {
  local whole
  on Linux
  hop install --lan --port 7900
  assert_success
  whole="$output"
  assert_equal "$(grep -v '^#' <<<"$output" | grep -v '^Environment="PATH=')" "[Unit]
Description=hopper map: the live map of hopper's repos and release trains

[Service]
ExecStart=\"$REPO_ROOT/bin/hopper\" map --no-open --lan --port 7900
Restart=on-failure
RestartSec=30
Environment=\"XDG_STATE_HOME=$XDG_STATE_HOME\"

[Install]
WantedBy=default.target"
  assert_line --partial "Environment=\"PATH=$REPO_ROOT/bin:"
  assert_line '#   systemctl --user enable --now hopper-map.service'
  hop install --lan --port 7900 --dry-run
  assert_output "$whole"
  GH_CONFIG_DIR="$HOME/gh 50%" hop install # (#264)
  assert_success
  assert_line "Environment=\"GH_CONFIG_DIR=$HOME/gh 50%%\""
  hop uninstall
  assert_failure 3
  [[ "$stderr" == *'systemctl --user disable --now hopper-map.service'* ]] || false
  assert_nothing_written
}

@test "hopper map on the agent's port names the agent; on another's it doesn't (#46)" {
  hop install --port "$PORT"
  assert_success
  hop --port "$PORT"
  assert_failure 1
  assert_equal "$stderr" "hopper: the map that hopper map install set up is already running on port $PORT: open http://127.0.0.1:$PORT/. To change its options, run hopper map install again; to stop it, hopper map uninstall."
  hop install --lan --port "$PORT"
  assert_success
  hop --lan --port "$PORT"
  assert_failure 1
  [[ "$stderr" == *"open the link that hopper map --link --port $PORT prints."* ]] || false
  # Installed, but without a process: something else has the port.
  kill "$(cat "$JOBS/pid")"
  rm "$JOBS/pid"
  for _ in {1..100}; do
    (exec 3<>"/dev/tcp/127.0.0.1/$PORT") 2>/dev/null || break
    sleep 0.1
  done
  take_port
  hop --port "$PORT"
  assert_failure 1
  [[ "$stderr" == "hopper: port $PORT is in use. If that is the map,"* ]] || false
  # The agent's own start, when something else has its port: $$ stays the same through exec.
  # shellcheck disable=SC2016 # for the inner shell to expand
  run --separate-stderr bash -c 'echo $$ >"$JOBS/pid"; exec "$@"' _ "$HOPPER" map --no-open --port "$PORT"
  rm "$JOBS/pid"
  kill "$OTHER"
  assert_failure 1
  [[ "$stderr" == "hopper: port $PORT is in use. If that is the map,"* ]] || false
}

@test "hopper map keeps one old copy of a log over 1 MB, also when it then can't start (#46)" {
  mkdir -p "${MAPLOG%/*}"
  echo small >"$MAPLOG"
  hop --no-open --port "$PORT"
  assert_success
  assert_equal "$(cat "$MAPLOG")" small
  [ ! -e "$MAPLOG.1" ] || false
  head -c 1048577 /dev/zero | tr '\0' x >"$MAPLOG"
  rm "$HOME/.config/hopper/config"
  # As launchd does: the log is open, for appending, before hopper starts.
  # shellcheck disable=SC2016 # for the inner shell to expand
  run bash -c '"$@" >>"$0" 2>&1' "$MAPLOG" "$HOPPER" map --no-open --port "$PORT"
  assert_failure 1
  assert_equal "$(wc -c <"$MAPLOG.1" | tr -d ' ')" 1048577
  assert_equal "$(cat "$MAPLOG")" 'hopper: no Hopper project is set up yet. Run: hopper init'
}
