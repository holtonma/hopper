#!/usr/bin/env bats
# hopper up, run from outside as a user would: its help, and nothing to do without records. Fakes for rex,
# rex-pair and gh; the Go tests (cli/internal/up) cover what it decides.

load '../helpers'
bats_require_minimum_version 1.5.0

setup() {
  use_temp_home
  export XDG_STATE_HOME="$HOME/state"
  mkdir -p "$HOME/bin"
  for name in rex rex-pair; do
    # shellcheck disable=SC2016 # expanded by the fake, when it runs
    printf '#!/bin/sh\necho "%s $*" >>"$HOME/calls"\n' "$name" >"$HOME/bin/$name"
    chmod +x "$HOME/bin/$name"
  done
  export PATH="$HOME/bin:$PATH"
}

@test "up: its help" {
  run "$HOPPER" up --help
  assert_success
  assert_output --partial "hopper up [--dry-run] [--wait]"
  assert_output --partial "hopper up install [--dry-run] | uninstall"
  assert_output --partial "conductor and lane that Rex didn't resume"
}

@test "up: nothing recorded is exit 3, and changes nothing" {
  use_mock_gh
  run "$HOPPER" up --dry-run
  assert_failure 3
  assert_output --partial "nothing recorded: conductors record themselves with hopper wake register, lanes when they claim an item."
  [ ! -e "$HOME/calls" ] || false
  run "$HOPPER" up --now
  assert_failure 2
  assert_output "hopper: usage: hopper up [--dry-run] [--wait] | hopper up install [--dry-run] | hopper up uninstall"
}

@test "up install prints a systemd service on Linux and a plist on macOS, and installs nothing" {
  use_mock_gh
  printf '#!/bin/sh\necho Linux\n' >"$HOME/bin/uname"
  printf '#!/bin/sh\necho yes\n' >"$HOME/bin/loginctl"
  # shellcheck disable=SC2016 # expanded by the fake, when it runs
  printf '#!/bin/sh\necho "launchctl $*" >>"$HOME/calls"\n' >"$HOME/bin/launchctl"
  chmod +x "$HOME/bin/uname" "$HOME/bin/loginctl" "$HOME/bin/launchctl"
  run --separate-stderr "$HOPPER" up install
  assert_success
  assert_output --partial "ExecStart=\"$REPO_ROOT/bin/hopper\" up --wait"
  assert_output --partial 'WantedBy=default.target'
  [[ "$stderr" == *"hopper up install: ok: lingering is on"* ]] || false
  run --separate-stderr "$HOPPER" up uninstall
  assert_failure 3
  printf '#!/bin/sh\necho Darwin\n' >"$HOME/bin/uname"
  run --separate-stderr "$HOPPER" up install --dry-run
  assert_success
  assert_output --partial '<key>RunAtLoad</key><true/>'
  assert_output --partial "<key>XDG_STATE_HOME</key><string>$XDG_STATE_HOME</string>"
  [ ! -e "$HOME/Library/LaunchAgents/com.github.holtonma.hopper.up.plist" ] || false
  [ ! -e "$HOME/calls" ] || ! grep -q launchctl "$HOME/calls" || false
}
