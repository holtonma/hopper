# shellcheck shell=bash
# Sourced by bin/hopper. Programs that launchd keeps running or starts on a schedule: their plist,
# loading and unloading them. hopper map uses it; hopper wake and hopper worktree prune have theirs in
# cli/internal/launchd.

xml_escape() { printf '%s' "$1" | sed -e 's/&/\&amp;/g' -e 's/</\&lt;/g' -e 's/>/\&gt;/g'; }

# PATH for an agent: the folders of these programs (hopper, jq, ...), then /usr/bin:/bin. The PATH
# that launchd, systemd or cron gives a job may have none of them. All absolute: a relative entry
# in the shell's PATH means another folder there.
agent_path() { # PROGRAM...
  local p="" f d
  for f in "$@" /usr/bin/. /bin/.; do
    d="$(CDPATH='' cd -- "$(dirname "$f")" && pwd)" || die "can't open the folder of $f."
    case ":$p:" in *":$d:"*) ;; *) p="$p${p:+:}$d" ;; esac
  done
  printf '%s' "$p"
}

# ENV names the variables, apart with spaces, that the agent gets too when they are set: launchd passes
# on none of the shell's. SCHEDULE is the plist's XML that says when it runs.
agent_plist() { # LABEL PATH LOG ENV SCHEDULE WORD...
  local label="$1" p l when="$5" w args="" env=""
  p="$(xml_escape "$2")"
  l="$(xml_escape "$3")"
  for w in $4; do
    [ -z "${!w:-}" ] || env="$env<key>$w</key><string>$(xml_escape "${!w}")</string>"
  done
  shift 5
  for w in "$@"; do args="$args<string>$(xml_escape "$w")</string>"; done
  cat <<EOF
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key><string>$label</string>
  <key>ProgramArguments</key>
  <array>$args</array>
  $when
  <key>EnvironmentVariables</key>
  <dict><key>PATH</key><string>$p</string>$env</dict>
  <key>StandardOutPath</key><string>$l</string>
  <key>StandardErrorPath</key><string>$l</string>
</dict>
</plist>
EOF
}

agent_file() { printf '%s/Library/LaunchAgents/%s.plist' "$HOME" "$1"; } # LABEL

# The agent's process, or nothing when it has none now.
agent_pid() { # LABEL
  launchctl print "gui/$(id -u)/$1" 2>/dev/null | awk '/^\tpid = [0-9]+$/ { print $3; exit }'
}

# Unload the agent, if it is loaded, and wait until it has gone: launchd doesn't load one whose old
# process is still stopping.
agent_stop() { # LABEL
  local job i
  job="gui/$(id -u)/$1"
  launchctl bootout "$job" >/dev/null 2>&1 || true
  for ((i = 0; i < 300; i++)); do
    launchctl print "$job" >/dev/null 2>&1 || return 0
    sleep 0.1
  done
  die "the agent $1 is still stopping after 30 seconds; run this command again in a minute."
}

# Write the agent's plist (stdin) and load it. Prints its path.
agent_install() { # LABEL LOG
  local f
  f="$(agent_file "$1")"
  mkdir -p "$(dirname "$f")" "$(dirname "$2")" || die "can't create $(dirname "$f")"
  publish "$f" || die "can't write $f"
  agent_stop "$1"
  launchctl bootstrap "gui/$(id -u)" "$f" >&2 || die "launchctl couldn't load $f; see its message above."
  printf '%s' "$f"
}

agent_uninstall() { # LABEL WHAT
  local f
  f="$(agent_file "$1")"
  [ -f "$f" ] || nothing "the $2 agent isn't installed."
  agent_stop "$1"
  rm -f "$f" || die "can't remove $f"
  say "removed $f"
}
