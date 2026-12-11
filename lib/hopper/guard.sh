# shellcheck shell=bash disable=SC2016,SC1003 # single-quoted patterns and backslashes on purpose
# Sourced by bin/hopper. The release-train guard: Claude Code's PreToolUse hook. It reads the
# hook's JSON on stdin and exits 0 to allow or 2 (with one sentence on stderr) to block.
#
# In a repo the owner enabled (hopper train enable), nothing may merge, push to the default
# branch or run a deploy command except `hopper train depart`. Anywhere, nothing may restart
# departures, touch the trains folder, or write rex-pair's review records. It stops mistakes
# and casual workarounds, not a session set on getting around it: scripts and interpreters
# can, and GitHub branch protection is the backstop. See docs/conductor.md.
#
# A quick text prefilter decides whether to look closer; most commands never get past it.
# After a hit, anything but a clean "allow" blocks, so the guard fails closed.

GUARD_FAIL="the release-train guard couldn't check this command; ask the owner."

cmd_train_guard() {
  [ $# -eq 0 ] || usage_error "train guard takes no arguments; it reads the hook's JSON on stdin."
  local input msg rc
  input="$(cat)"
  guard_prefilter "$input" || exit 0
  msg="$(guard_main "$input")" && rc=0 || rc=$?
  case "$rc" in
    0) exit 0 ;;
    2)
      printf 'hopper: %s\n' "${msg:-$GUARD_FAIL}" >&2
      exit 2
      ;;
    *)
      printf 'hopper: %s\n' "$GUARD_FAIL" >&2
      exit 2
      ;;
  esac
}

# ---- prefilter (pure bash) ---------------------------------------------------------------

# 0 when the raw hook text might matter. Never needs jq.
guard_prefilter() { # RAW
  local raw="$1" low w f line esc
  low="$(printf '%s' "$raw" | tr '[:upper:]' '[:lower:]')"
  for w in push merge deploy 'hopper train' 'hopper_' 'hopper/trains' 'trains/' stop-all \
    git/refs contents/ updateref createcommitonbranch deleteref xdg_state_home .local \
    '.local/state' rex-pair-reviews update-ref symbolic-ref; do
    case "$low" in *"$w"*) return 0 ;; esac
  done
  if [ -n "${XDG_STATE_HOME:-}" ]; then
    case "$raw" in *"$XDG_STATE_HOME"*) return 0 ;; esac
  fi
  for f in "$(trains_dir)"/*/*/block; do
    [ -f "$f" ] || continue
    while IFS= read -r line || [ -n "$line" ]; do
      [ -n "$line" ] || continue
      esc="${line//\\/\\\\}"
      esc="${esc//\"/\\\"}"
      case "$raw" in *"$line"* | *"$esc"*) return 0 ;; esac
    done <"$f"
  done
  return 1
}

# ---- the real check (runs in $(...), so a failure can't leak out) ------------------------

GHREPO_SET="" # a GH_REPO=x seen in the current simple command
ENABLED=""    # lines: owner/repo default-branch
BLOCKS=""     # lines: block strings of enabled repos
GUARD_DEPTH=0

load_registry() {
  local f repo
  ENABLED=""
  BLOCKS=""
  for f in "$(trains_dir)"/*/*/enabled; do
    [ -f "$f" ] || continue
    repo="${f%/enabled}"
    repo="${repo#"$(trains_dir)"/}"
    ENABLED="$ENABLED$repo $(head -n 1 "$f")"$'\n'
    if [ -f "${f%/enabled}/block" ]; then
      BLOCKS="$BLOCKS$(cat "${f%/enabled}/block")"$'\n'
    fi
  done
}

any_enabled() { [ -n "$ENABLED" ]; }

# The default branch of an enabled repo, or exit 1.
enabled_default() { # owner/repo
  local r b want
  want="$(lower "$1")"
  while read -r r b; do
    [ -n "$r" ] || continue
    if [ "$r" = "$want" ]; then
      printf '%s' "$b"
      return 0
    fi
  done <<<"$ENABLED"
  return 1
}

guard_main() { # RAW
  set -u
  command -v jq >/dev/null 2>&1 || return 1
  local raw="$1" tool cwd cmd path
  tool="$(jq -r '.tool_name // ""' <<<"$raw")" || return 1
  cwd="$(jq -r '.cwd // ""' <<<"$raw")" || return 1
  load_registry
  case "$tool" in
    Write | Edit | MultiEdit | NotebookEdit)
      path="$(jq -r '.tool_input.file_path // .tool_input.notebook_path // ""' <<<"$raw")" || return 1
      [ -n "$path" ] || return 0
      case "$path" in /*) ;; *) path="$cwd/$path" ;; esac
      if under_trains "$path"; then
        printf "hopper's trains folder is the owner's; stop departures with hopper train stop instead."
        return 2
      fi
      case "/$(normalize_path "$path")/" in
        */rex-pair-reviews/*)
          printf "rex-pair's review records are written only by rex-pair."
          return 2
          ;;
      esac
      return 0
      ;;
    Bash)
      cmd="$(jq -r '.tool_input.command // ""' <<<"$raw")" || return 1
      [ -n "$cwd" ] || cwd="$PWD"
      check_command "$cmd" "$cwd" 0
      return
      ;;
  esac
  return 0
}

# ---- paths -------------------------------------------------------------------------------

# Lexically clean an absolute path: no //, no ., no .. (never above /).
normalize_path() { # PATH
  local IFS=/ part parts=()
  # shellcheck disable=SC2086 # split on / on purpose
  set -f
  for part in $1; do
    case "$part" in
      '' | .) ;;
      ..) [ ${#parts[@]} -eq 0 ] || unset "parts[$((${#parts[@]} - 1))]" ;;
      *) parts+=("$part") ;;
    esac
  done
  set +f
  printf '/%s' "${parts[*]-}"
}

# The path with its longest existing folder resolved through links.
resolve_path() { # ABS-PATH
  local p rest="" d
  p="$(normalize_path "$1")"
  while [ "$p" != / ] && [ ! -d "$p" ]; do
    rest="/${p##*/}$rest"
    p="${p%/*}"
    [ -n "$p" ] || p=/
  done
  d="$(cd -P "$p" 2>/dev/null && pwd -P)" || d="$p"
  printf '%s%s' "${d%/}" "$rest"
}

under_trains() { # ABS-PATH
  local t p
  t="$(trains_dir)"
  p="$(normalize_path "$1")"
  case "$p/" in "$(normalize_path "$t")"/*) return 0 ;; esac
  p="$(resolve_path "$1")"
  case "$p/" in "$(resolve_path "$t")"/*) return 0 ;; esac
  return 1
}

# A word as an absolute path, or nothing when it doesn't look like one.
word_path() { # WORD LOCAL-DIR|""
  local w="$1" state="${XDG_STATE_HOME:-$HOME/.local/state}"
  # shellcheck disable=SC2088 # matching a literal ~, not expanding it
  case "$w" in
    '~') w="$HOME" ;;
    '~/'*) w="$HOME/${w:2}" ;;
  esac
  w="${w//\$\{HOME\}/$HOME}"
  w="${w//\$HOME/$HOME}"
  w="${w//\$\{XDG_STATE_HOME\}/$state}"
  w="${w//\$XDG_STATE_HOME/$state}"
  case "$w" in
    /*) printf '%s' "$w" ;;
    */*) [ -z "$2" ] || printf '%s/%s' "$2" "$w" ;;
  esac
}

# ---- splitting a command into words ------------------------------------------------------
# TOKS: words with quotes removed, and operators (; & | ( ) < > newline, && || >> |&) as
# their own tokens. SUBS: the text of each $(...) and `...`, checked on their own. Heredoc
# bodies are dropped first. Returns 1 when quotes or parentheses don't balance.

TOKS=()
SUBS=()

strip_heredocs() { # TEXT
  local line delim="" dash="" t out="" re='(^|[^<])<<(-?)[[:space:]]*['"'"'"]?([A-Za-z_][A-Za-z0-9_]*)'
  while IFS= read -r line || [ -n "$line" ]; do
    if [ -n "$delim" ]; then
      t="$line"
      [ -z "$dash" ] || t="${t#"${t%%[!$'\t']*}"}"
      [ "$t" != "$delim" ] || delim=""
      continue
    fi
    out="$out$line"$'\n'
    if [[ "$line" =~ $re ]]; then
      dash="${BASH_REMATCH[2]}"
      delim="${BASH_REMATCH[3]}"
    fi
  done <<<"$1"
  printf '%s' "$out"
}

# The index of the ) that closes a $( whose text starts at START, or exit 1.
close_paren() { # TEXT START
  local s="$1" i="$2" n=${#1} depth=1 q="" c
  while [ "$i" -lt "$n" ]; do
    c="${s:i:1}"
    if [ "$q" = "'" ]; then
      [ "$c" != "'" ] || q=""
    elif [ "$c" = '\' ]; then
      i=$((i + 1))
    elif [ "$q" = '"' ]; then
      [ "$c" != '"' ] || q=""
    else
      case "$c" in
        "'" | '"') q="$c" ;;
        '(') depth=$((depth + 1)) ;;
        ')')
          depth=$((depth - 1))
          if [ "$depth" -eq 0 ]; then
            printf '%s' "$i"
            return 0
          fi
          ;;
      esac
    fi
    i=$((i + 1))
  done
  return 1
}

shell_split() { # TEXT
  local s n i=0 c nx w="" inw=0 q="" j op
  s="$(strip_heredocs "$1")"
  n=${#s}
  TOKS=()
  SUBS=()
  while [ "$i" -lt "$n" ]; do
    c="${s:i:1}"
    if [ "$q" = "'" ]; then
      if [ "$c" = "'" ]; then q=""; else w="$w$c"; fi
      i=$((i + 1))
      continue
    fi
    if [ "$c" = '\' ]; then
      nx="${s:i+1:1}"
      if [ "$q" = '"' ]; then
        case "$nx" in '"' | '\' | '$' | '`') w="$w$nx" ;; *) w="$w\\$nx" ;; esac
      elif [ "$nx" != $'\n' ]; then
        w="$w$nx"
      fi
      inw=1
      i=$((i + 2))
      continue
    fi
    if [ "$c" = '$' ] && [ "${s:i+1:1}" = '(' ]; then
      j="$(close_paren "$s" $((i + 2)))" || return 1
      SUBS+=("${s:i+2:j-i-2}")
      w="$w\$(${s:i+2:j-i-2})"
      inw=1
      i=$((j + 1))
      continue
    fi
    if [ "$c" = '`' ]; then
      j=$((i + 1))
      while [ "$j" -lt "$n" ] && [ "${s:j:1}" != '`' ]; do
        [ "${s:j:1}" != '\' ] || j=$((j + 1))
        j=$((j + 1))
      done
      [ "$j" -lt "$n" ] || return 1
      SUBS+=("${s:i+1:j-i-1}")
      w="$w\`${s:i+1:j-i-1}\`"
      inw=1
      i=$((j + 1))
      continue
    fi
    if [ "$q" = '"' ]; then
      if [ "$c" = '"' ]; then q=""; else w="$w$c"; fi
      i=$((i + 1))
      continue
    fi
    case "$c" in
      "'" | '"')
        q="$c"
        inw=1
        ;;
      ' ' | $'\t')
        if [ "$inw" = 1 ]; then TOKS+=("$w"); fi
        w=""
        inw=0
        ;;
      $'\n' | ';' | '&' | '|' | '(' | ')' | '<' | '>')
        if [ "$inw" = 1 ]; then TOKS+=("$w"); fi
        w=""
        inw=0
        op="$c"
        nx="${s:i+1:1}"
        case "$c$nx" in
          '&&' | '||' | '>>' | '|&' | ';;')
            op="$c$nx"
            i=$((i + 1))
            ;;
        esac
        [ "$op" != $'\n' ] || op=';'
        TOKS+=("$op")
        ;;
      *)
        w="$w$c"
        inw=1
        ;;
    esac
    i=$((i + 1))
  done
  [ -z "$q" ] || return 1
  if [ "$inw" = 1 ]; then TOKS+=("$w"); fi
  return 0
}

is_op() {
  case "$1" in ';' | '&' | '|' | '(' | ')' | '&&' | '||' | '|&' | ';;' | '<' | '>' | '>>') return 0 ;; esac; return 1
}

# SEGS: one entry per simple command, its words joined by US (redirections dropped).
# SEGOP: the operator before each. RWORDS: every word, redirection targets included.
US=$'\037'
SEGS=()
SEGOP=()
RWORDS=()
make_segments() {
  local t cur="" before="" skip=0 have=0
  SEGS=()
  SEGOP=()
  RWORDS=()
  for t in ${TOKS[@]+"${TOKS[@]}"}; do
    if [ "$skip" = 1 ]; then
      RWORDS+=("$t")
      skip=0
      is_op "$t" || continue
    fi
    case "$t" in
      '<' | '>' | '>>')
        skip=1
        continue
        ;;
    esac
    if is_op "$t"; then
      if [ "$have" = 1 ]; then
        SEGS+=("$cur")
        SEGOP+=("$before")
      fi
      cur=""
      have=0
      before="$t"
      continue
    fi
    RWORDS+=("$t")
    if [ "$have" = 1 ]; then cur="$cur$US$t"; else cur="$t"; fi
    have=1
  done
  if [ "$have" = 1 ]; then
    SEGS+=("$cur")
    SEGOP+=("$before")
  fi
}

# W: the words of segment I, with leading VAR=x, env, command, exec, nohup, time and sudo
# dropped. GHREPO_SET: a GH_REPO=x seen there.
W=()
seg_words() { # I
  local words i=0
  IFS="$US" read -r -d '' -a words < <(printf '%s' "${SEGS[$1]}") || true
  W=()
  while [ "$i" -lt "${#words[@]}" ]; do
    case "${words[$i]}" in
      GH_REPO=*) GHREPO_SET="${words[$i]#GH_REPO=}" ;;
      [A-Za-z_]*=*) ;;
      env | command | exec | nohup | time | sudo | builtin) ;;
      -*) [ "${#W[@]}" -eq 0 ] && [ "$i" -gt 0 ] || break ;; # env/sudo options
      *) break ;;
    esac
    i=$((i + 1))
  done
  while [ "$i" -lt "${#words[@]}" ]; do
    W+=("${words[$i]}")
    i=$((i + 1))
  done
}

base() { printf '%s' "${1##*/}"; }

# ---- the rules ---------------------------------------------------------------------------

DEPART_RE='^[[:space:]]*([A-Za-z0-9._/~-]*/)?hopper[[:space:]]+train[[:space:]]+depart([[:space:]]+[A-Za-z0-9._/#:=,-]+)*[[:space:]]*$'
TRAINS_OK_RE='^[[:space:]]*([A-Za-z0-9._/~-]*/)?hopper[[:space:]]+train[[:space:]]+(stop|check|validate)([[:space:]]+([A-Za-z0-9._/#:=,-]+|'"'"'[^'"'"']*'"'"'|"[^"$`\\]*"))*[[:space:]]*$'

# Check one command line. FOLDER is the session's folder, or "" when unknown (text sent to
# another pane). SENT is 1 for text sent with rex or tmux. Exit 2 with a reason to block.
check_command() { # CMD FOLDER SENT
  local cmd="$1" cwd="$2" sent="$3" low i sub why
  GUARD_DEPTH=$((GUARD_DEPTH + 1))
  [ "$GUARD_DEPTH" -le 4 ] || {
    printf 'that command nests too deeply for the release-train guard; ask the owner.'
    return 2
  }
  if [[ "$cmd" =~ $DEPART_RE ]]; then return 0; fi
  low="$(lower "$cmd")"
  # Deploy commands of enabled repos, anywhere in the text.
  local b esc
  while IFS= read -r b; do
    [ -n "$b" ] || continue
    case "$cmd" in *"$b"*)
      printf 'deploys of release-train repos go only through hopper train depart (%s).' "$b"
      return 2
      ;;
    esac
  done <<<"$BLOCKS"

  if ! shell_split "$cmd"; then
    printf "the release-train guard couldn't read this command's quoting; ask the owner."
    return 2
  fi
  local subs=(${SUBS[@]+"${SUBS[@]}"})
  make_segments
  [ "${#SEGS[@]}" -gt 0 ] || [ "${#subs[@]}" -gt 0 ] || return 0

  # hopper train start/enable/disable are the owner's; depart runs only on its own.
  for ((i = 0; i < ${#SEGS[@]}; i++)); do
    seg_words "$i"
    if [ "$(base "${W[0]:-}")" = hopper ] && [ "${W[1]:-}" = train ]; then
      case "${W[2]:-}" in
        start | enable | disable)
          printf 'only the owner restarts, enables or disables release trains; ask them to run it.'
          return 2
          ;;
        depart)
          printf 'hopper train depart must run on its own, exactly as hopper train depart [flags].'
          return 2
          ;;
      esac
    fi
  done

  # The command's folder: a single leading cd DIR &&, else the session's. Any other change
  # of folder makes it unknown.
  local local_dir="$cwd" start=0 changed=0 known=1
  W=()
  [ "${#SEGS[@]}" -eq 0 ] || seg_words 0
  if [ "${#SEGS[@]}" -gt 1 ] && [ "${W[0]:-}" = cd ] && [ "${SEGOP[1]}" = '&&' ]; then
    local d="${W[1]:-$HOME}"
    d="$(word_path "$d" "$cwd")"
    [ -n "$d" ] || d="$cwd/${W[1]:-}"
    if d="$(cd "$d" 2>/dev/null && pwd -P)"; then local_dir="$d"; else known=0; fi
    start=1
  fi
  for ((i = start; i < ${#SEGS[@]}; i++)); do
    seg_words "$i"
    case "${W[0]:-}" in cd | pushd | popd) changed=1 ;; esac
    case "${SEGOP[$i]}" in ';' | '(' | ')') changed=1 ;; esac
  done
  [ "$changed" = 0 ] || known=0
  [ -n "$cwd" ] || known=0
  [ "$known" = 1 ] || local_dir=""

  # The trains folder.
  if ! [[ "$cmd" =~ $TRAINS_OK_RE ]]; then
    local w p
    for w in ${RWORDS[@]+"${RWORDS[@]}"}; do
      p="$(word_path "$w" "$local_dir")"
      [ -n "$p" ] || continue
      if under_trains "$p"; then
        printf "hopper's trains folder is the owner's; stop departures with hopper train stop instead."
        return 2
      fi
    done
    if [ -z "$local_dir" ]; then
      case "$low" in *hopper/trains* | *.local/state/hopper* | *stop-all*)
        printf "hopper's trains folder is the owner's; stop departures with hopper train stop instead."
        return 2
        ;;
      esac
    fi
  fi

  # rex-pair's review records: read, never written (rex-pair itself may).
  case "$low" in
    *rex-pair-reviews*)
      if records_write; then
        printf "rex-pair's review records are written only by rex-pair."
        return 2
      fi
      ;;
  esac

  # Local refs that would change what origin/<branch> means.
  for w in ${RWORDS[@]+"${RWORDS[@]}"}; do
    case "$w" in update-ref | symbolic-ref)
      case "$low" in *refs/remotes/*)
        printf 'remote-tracking refs are left to git fetch.'
        return 2
        ;;
      esac
      ;;
    esac
  done

  # Each simple command.
  local inner k p
  for ((i = 0; i < ${#SEGS[@]}; i++)); do
    GHREPO_SET=""
    seg_words "$i"
    [ "${#W[@]}" -gt 0 ] || continue
    # Moving or removing a folder that holds the trains folder.
    case "$(base "${W[0]}")" in
      rm | rmdir | mv | cp | ln | rsync | find | chmod | chown | unlink | trash)
        for ((k = 1; k < ${#W[@]}; k++)); do
          case "${W[$k]}" in -*) continue ;; esac
          p="$(word_path "${W[$k]}" "$local_dir")"
          if [ -z "$p" ]; then
            if [ -n "$local_dir" ]; then p="$local_dir/${W[$k]}"; else continue; fi
          fi
          if holds_trains "$p"; then
            printf "hopper's trains folder is the owner's; stop departures with hopper train stop instead."
            return 2
          fi
        done
        ;;
    esac
    # A shell or eval running more command text.
    if inner="$(inner_command)"; then
      why="$(check_command "$inner" "$local_dir" "$sent")" || {
        printf '%s' "$why"
        return 2
      }
    fi
    why="$(check_segment "$local_dir")" || {
      printf '%s' "$why"
      return 2
    }
  done

  # Text sent to other panes, and command substitutions, on their own.
  for ((i = 0; i < ${#SEGS[@]}; i++)); do
    seg_words "$i"
    if is_send_seg "$i"; then
      # Each word sent, and all of them joined (tmux types them one after another).
      local payload one
      payload="$(send_payload)" || {
        printf "the release-train guard couldn't read the text sent to the other pane; ask the owner."
        return 2
      }
      while IFS= read -r -d '' one; do
        [ -n "$one" ] || continue
        why="$(check_command "$one" "" 1)" || {
          printf '%s' "$why"
          return 2
        }
      done < <(
        send_words
        printf '%s\0' "$payload"
      )
    fi
  done
  for sub in ${subs[@]+"${subs[@]}"}; do
    why="$(check_command "$sub" "$local_dir" "$sent")" || {
      printf '%s' "$why"
      return 2
    }
  done
  return 0
}

# 0 when some simple command in TOKS writes (a writing tool or a redirection) and isn't
# rex-pair itself or a send to another pane (whose text is checked on its own).
records_write() {
  local t first="" second="" n=0 writes=0 sed=0 prog
  for t in ${TOKS[@]+"${TOKS[@]}"} ';'; do
    case "$t" in
      '>' | '>>')
        writes=1
        continue
        ;;
    esac
    if is_op "$t" && [ "$t" != '<' ]; then
      prog="$(base "$first")"
      if [ "$writes" = 1 ] && [ "$prog" != rex-pair ]; then
        case "$prog:$second" in
          rex:send* | tmux:send*) ;;
          *) return 0 ;;
        esac
      fi
      first=""
      second=""
      n=0
      writes=0
      sed=0
      continue
    fi
    if [ "$n" = 0 ]; then
      case "$t" in
        [A-Za-z_]*=* | env | command | exec | nohup | time | sudo | builtin) continue ;;
      esac
    fi
    n=$((n + 1))
    [ "$n" != 1 ] || first="$t"
    [ "$n" != 2 ] || second="$t"
    case "$(base "$t")" in
      tee | mv | cp | rm | ln | touch | chmod | truncate | dd | install | rsync | python | python3 | perl | ruby | node | osascript | bash | sh | zsh) writes=1 ;;
      sed) sed=1 ;;
      -i* | --in-place*) [ "$sed" = 0 ] || writes=1 ;;
      -delete) writes=1 ;;
    esac
  done
  return 1
}

# The command text a shell or eval segment (in W) runs: bash -c TEXT, sh -lc TEXT,
# eval WORDS. Exit 1 when W runs none.
inner_command() {
  local i=1 out=""
  case "$(base "${W[0]:-}")" in
    eval)
      while [ "$i" -lt "${#W[@]}" ]; do
        out="${out:+$out }${W[$i]}"
        i=$((i + 1))
      done
      printf '%s' "$out"
      return 0
      ;;
    bash | sh | zsh | dash | ksh)
      while [ "$i" -lt "${#W[@]}" ]; do
        case "${W[$i]}" in
          --*) ;;
          -o | +o | -O | +O) i=$((i + 1)) ;;
          -*c*)
            printf '%s' "${W[$((i + 1))]:-}"
            return 0
            ;;
          -* | +*) ;;
          *) return 1 ;;
        esac
        i=$((i + 1))
      done
      ;;
  esac
  return 1
}

# 0 when the trains folder is at or under PATH (removing or moving PATH takes it along).
holds_trains() { # ABS-PATH
  local t p
  t="$(normalize_path "$(trains_dir)")/"
  p="$(normalize_path "$1")"
  case "$t" in "${p%/}"/*) return 0 ;; esac
  t="$(resolve_path "$(trains_dir)")/"
  p="$(resolve_path "$1")"
  case "$t" in "${p%/}"/*) return 0 ;; esac
  return 1
}

# 0 when W (the current segment) sends text to another pane: rex send or send-key, tmux
# send-keys.
is_send_seg() { # I (W must be that segment's words)
  case "$(base "${W[0]:-}"):${W[1]:-}" in
    rex:send | rex:send-key | rex:send-keys | tmux:send-keys | tmux:send) return 0 ;;
  esac
  return 1
}

# The text a send segment (in W) sends: its positional words, joined by spaces.
send_payload() {
  local i=2 out="" w
  while [ "$i" -lt "${#W[@]}" ]; do
    w="${W[$i]}"
    case "$w" in
      -s | -b | -t | -S | -N | --session | --block | --target | --host | -c) i=$((i + 2)) ;;
      -*) i=$((i + 1)) ;;
      *)
        out="${out:+$out }$w"
        i=$((i + 1))
        ;;
    esac
  done
  printf '%s' "$out"
}

# Each positional word a send segment (in W) sends, NUL-terminated.
send_words() {
  local i=2 w
  while [ "$i" -lt "${#W[@]}" ]; do
    w="${W[$i]}"
    case "$w" in
      -s | -b | -t | -S | -N | --session | --block | --target | --host | -c) i=$((i + 2)) ;;
      -*) i=$((i + 1)) ;;
      *)
        printf '%s\0' "$w"
        i=$((i + 1))
        ;;
    esac
  done
}

# 0 when the split command writes something: a redirection, or a writing tool.
writes_something() {
  local t sed=0
  for t in ${TOKS[@]+"${TOKS[@]}"}; do
    case "$t" in
      '>' | '>>') return 0 ;;
    esac
    case "$(base "$t")" in
      tee | mv | cp | rm | ln | touch | chmod | truncate | dd | install | python | python3 | perl | ruby | node | osascript | bash | sh | zsh) return 0 ;;
      sed) sed=1 ;;
      -i* | --in-place*) [ "$sed" = 0 ] || return 0 ;;
    esac
  done
  return 1
}

# Check the simple command in W, run in LOCAL-DIR ("" when unknown). Prints a reason and
# exits 1 to block.
check_segment() { # LOCAL-DIR
  local dir="$1" prog
  any_enabled || return 0
  prog="$(base "${W[0]}")"
  case "$prog" in
    gh) check_gh "$dir" ;;
    git) check_git "$dir" ;;
    *) return 0 ;;
  esac
}

# ---- gh ----------------------------------------------------------------------------------

# The repo a bare gh uses in DIR: GH_REPO, then gh repo set-default, then the only GitHub
# remote. "?" when it can't be told (or several remotes include an enabled repo).
gh_target() { # DIR
  local dir="$1" line name url r repos="" n=0 hit=0
  if [ -n "$GHREPO_SET" ]; then printf '%s' "$GHREPO_SET" && return 0; fi
  [ -n "$dir" ] || { printf '?' && return 0; }
  line="$(git -C "$dir" config --get-regexp '^remote\..*\.gh-resolved$' 2>/dev/null | head -n 1)" || line=""
  if [ -n "$line" ]; then
    name="${line#remote.}"
    name="${name%%.gh-resolved *}"
    url="$(git -C "$dir" config --get "remote.$name.url" 2>/dev/null)" || url=""
    if r="$(origin_repo "$url")"; then printf '%s' "$r" && return 0; fi
    printf '?' && return 0
  fi
  while IFS= read -r line; do
    url="${line#* }"
    r="$(origin_repo "$url")" || continue
    repos="$r"
    n=$((n + 1))
    if enabled_default "$r" >/dev/null; then hit=1; fi
  done < <(git -C "$dir" config --get-regexp '^remote\..*\.url$' 2>/dev/null)
  if [ "$n" -eq 1 ]; then
    printf '%s' "$repos"
  elif [ "$n" -gt 1 ] && [ "$hit" = 0 ]; then
    printf '%s' "$repos"
  else
    printf '?'
  fi
}

blocked_target() { # REPO|"?" -> 0 when it is enabled or unknown
  [ "$1" = '?' ] && return 0
  enabled_default "$1" >/dev/null
}

check_gh() { # DIR
  local dir="$1" i=1 w target="" sub="" sub2="" text method="" fields=0 path=""
  # Global flags before the subcommand: -R/--repo.
  while [ "$i" -lt "${#W[@]}" ]; do
    w="${W[$i]}"
    case "$w" in
      -R | --repo)
        target="${W[$((i + 1))]:-?}"
        i=$((i + 2))
        ;;
      --repo=*)
        target="${w#--repo=}"
        i=$((i + 1))
        ;;
      -*) i=$((i + 1)) ;;
      *) break ;;
    esac
  done
  sub="${W[$i]:-}"
  sub2="${W[$((i + 1))]:-}"
  text="$(lower "${W[*]}")"
  case "$sub" in
    alias)
      case "$sub2" in set | import)
        if alias_dangerous "$text"; then
          printf "aliases for merging or pushing aren't allowed while release trains are on; ask the owner."
          return 1
        fi
        ;;
      esac
      return 0
      ;;
    pr)
      local j=$((i + 1))
      while [ "$j" -lt "${#W[@]}" ]; do # flags between pr and its subcommand
        case "${W[$j]}" in
          -R | --repo)
            target="${W[$((j + 1))]:-?}"
            j=$((j + 2))
            ;;
          --repo=*)
            target="${W[$j]#--repo=}"
            j=$((j + 1))
            ;;
          -*) j=$((j + 1)) ;;
          *) break ;;
        esac
      done
      [ "${W[$j]:-}" = merge ] || return 0
      j=$((j + 1))
      while [ "$j" -lt "${#W[@]}" ]; do
        w="${W[$j]}"
        case "$w" in
          -R | --repo)
            target="${W[$((j + 1))]:-?}"
            j=$((j + 1))
            ;;
          --repo=*) target="${w#--repo=}" ;;
          https://github.com/*/pull/*)
            target="${w#https://github.com/}"
            target="${target%%/pull/*}"
            ;;
        esac
        j=$((j + 1))
      done
      [ -n "$target" ] || target="$(gh_target "$dir")"
      if blocked_target "$target"; then
        printf 'merging into a release-train repo goes only through hopper train depart (%s).' "${target/\?/unknown repo}"
        return 1
      fi
      return 0
      ;;
    api)
      local j=$((i + 1)) fv=() ref="" b defaults
      while [ "$j" -lt "${#W[@]}" ]; do
        w="${W[$j]}"
        case "$w" in
          -X | --method)
            method="$(lower "${W[$((j + 1))]:-}")"
            j=$((j + 1))
            ;;
          --method=*) method="$(lower "${w#--method=}")" ;;
          -X*) method="$(lower "${w#-X}")" ;;
          -f | -F | --field | --raw-field)
            fields=1
            fv+=("${W[$((j + 1))]:-}")
            j=$((j + 1))
            ;;
          --input)
            fields=1
            j=$((j + 1))
            ;;
          --field=* | --raw-field=*)
            fields=1
            fv+=("${w#*=}")
            ;;
          -f?* | -F?*)
            fields=1
            fv+=("${w:2}")
            ;;
          -H | --header | -q | --jq | -t | --template | --hostname | --cache | -p | --preview)
            j=$((j + 1))
            ;;
          -*) ;;
          *) [ -n "$path" ] || path="$w" ;;
        esac
        j=$((j + 1))
      done
      if [ "$path" = graphql ]; then
        case "$text" in *mutation*merge* | *mutation*updateref* | *mutation*createcommitonbranch* | *mutation*deleteref*)
          printf 'merging through the GitHub API is blocked while release trains are on; use hopper train depart.'
          return 1
          ;;
        esac
        return 0
      fi
      if [ -z "$method" ]; then
        if [ "$fields" = 1 ]; then method="post"; else method="get"; fi
      fi
      case "$method" in get | head) return 0 ;; esac
      case "$path" in
        *'{owner}'* | *'{repo}'* | *':owner'* | *':repo'*) target='?' ;;
        repos/*/*/* | /repos/*/*/*)
          target="${path#/}"
          target="${target#repos/}"
          target="${target%%/*}/$(printf '%s' "${target#*/}" | cut -d/ -f1)"
          ;;
        *) target="$(gh_target "$dir")" ;;
      esac
      blocked_target "$target" || return 0
      if [ "$target" = '?' ]; then
        defaults="$(printf '%s' "$ENABLED" | awk '{print $2}')"
      else
        defaults="$(enabled_default "$target")"
      fi
      local lp
      lp="$(lower "${path%%\?*}")"
      case "$lp" in
        */merge | */merges | */merge/* | */auto-merge*)
          printf 'merging into a release-train repo goes only through hopper train depart (%s).' "${target/\?/unknown repo}"
          return 1
          ;;
        */git/refs/heads/*)
          ref="${path%%\?*}"
          ref="${ref#*/git/refs/heads/}"
          ;;
        */git/refs)
          for w in ${fv[@]+"${fv[@]}"}; do
            case "$w" in ref=refs/heads/*) ref="${w#ref=refs/heads/}" ;; esac
          done
          [ -n "$ref" ] || ref='*'
          ;;
        */contents/*)
          ref='*'
          for w in ${fv[@]+"${fv[@]}"}; do
            case "$w" in branch=*) ref="${w#branch=}" ;; esac
          done
          ;;
        *) return 0 ;;
      esac
      while IFS= read -r b; do
        [ -n "$b" ] || continue
        if [ "$ref" = '*' ] || [ "$ref" = "$b" ]; then
          printf "changes to a release-train repo's default branch go only through hopper train depart (%s)." "${target/\?/unknown repo}"
          return 1
        fi
      done <<<"$defaults"
      return 0
      ;;
  esac
  return 0
}

alias_dangerous() { # TEXT (lower case)
  local b
  case "$1" in *merge* | *push*) return 0 ;; esac
  while IFS= read -r b; do
    [ -n "$b" ] || continue
    case "$1" in *"$(lower "$b")"*) return 0 ;; esac
  done <<<"$BLOCKS"
  return 1
}

# ---- git ---------------------------------------------------------------------------------

check_git() { # DIR
  local dir="$1" i=1 w d pushdefault="" sub
  while [ "$i" -lt "${#W[@]}" ]; do
    w="${W[$i]}"
    case "$w" in
      -C)
        d="${W[$((i + 1))]:-}"
        if [ -n "$dir" ]; then
          d="$(word_path "$d" "$dir")" || d=""
          [ -n "$d" ] || d="$dir/${W[$((i + 1))]:-}"
          dir="$(cd "$d" 2>/dev/null && pwd -P)" || dir=""
        else
          d="$(word_path "$d" "")"
          if [ -n "$d" ]; then dir="$(cd "$d" 2>/dev/null && pwd -P)" || dir=""; fi
        fi
        i=$((i + 2))
        ;;
      -c)
        case "$(lower "${W[$((i + 1))]:-}")" in
          push.default=*) pushdefault="$(lower "${W[$((i + 1))]#*=}")" ;;
          alias.*)
            if alias_dangerous "$(lower "${W[$((i + 1))]}")"; then
              printf "aliases for merging or pushing aren't allowed while release trains are on; ask the owner."
              return 1
            fi
            ;;
        esac
        i=$((i + 2))
        ;;
      --git-dir | --work-tree | --namespace)
        dir=""
        i=$((i + 2))
        ;;
      --git-dir=* | --work-tree=* | --namespace=*)
        dir=""
        i=$((i + 1))
        ;;
      -*) i=$((i + 1)) ;;
      *) break ;;
    esac
  done
  sub="${W[$i]:-}"
  case "$sub" in
    config)
      local text
      text="$(lower "${W[*]}")"
      case "$text" in *alias.*)
        if alias_dangerous "$text"; then
          printf "aliases for merging or pushing aren't allowed while release trains are on; ask the owner."
          return 1
        fi
        ;;
      esac
      return 0
      ;;
    push) check_push "$dir" $((i + 1)) "$pushdefault" ;;
    *) return 0 ;;
  esac
}

# The repo a push remote (name or URL) points at, "?" when unknown, "-" when not GitHub.
push_dest() { # DIR REMOTE
  local dir="$1" r="$2" url
  case "$r" in
    *://* | *@*:* | *.git)
      if url="$(origin_repo "$r")"; then printf '%s' "$url"; else
        case "$r" in *github.com*) printf '?' ;; *) printf -- '-' ;; esac
      fi
      return 0
      ;;
  esac
  [ -n "$dir" ] || { printf '?' && return 0; }
  url="$(git -C "$dir" config --get "remote.$r.pushurl" 2>/dev/null || git -C "$dir" config --get "remote.$r.url" 2>/dev/null)" ||
    { printf '?' && return 0; }
  if r="$(origin_repo "$url")"; then printf '%s' "$r"; else
    case "$url" in *github.com*) printf '?' ;; *) printf -- '-' ;; esac
  fi
}

check_push() { # DIR FIRST-ARG-INDEX PUSH-DEFAULT-OVERRIDE
  local dir="$1" i="$2" pd="$3" w remote="" refs=() del=0 all=0 cur="" dest defaults d r dst
  while [ "$i" -lt "${#W[@]}" ]; do
    w="${W[$i]}"
    case "$w" in
      --) ;;
      --all | --mirror | --branches) all=1 ;;
      -d | --delete) del=1 ;;
      --repo=*) remote="${w#--repo=}" ;;
      -o | --push-option | --receive-pack | --exec) i=$((i + 1)) ;;
      -*) ;;
      *)
        if [ -z "$remote" ]; then remote="$w"; else refs+=("$w"); fi
        ;;
    esac
    i=$((i + 1))
  done
  if [ -n "$dir" ]; then cur="$(git -C "$dir" symbolic-ref -q --short HEAD 2>/dev/null)" || cur=""; fi
  if [ -z "$remote" ]; then
    if [ -n "$dir" ]; then
      remote="$({ [ -n "$cur" ] && git -C "$dir" config --get "branch.$cur.pushRemote"; } ||
        git -C "$dir" config --get remote.pushDefault ||
        { [ -n "$cur" ] && git -C "$dir" config --get "branch.$cur.remote"; } ||
        printf origin)" || remote=origin
    fi
  fi
  if [ -z "$dir" ]; then
    case "$remote" in *://* | *@*:* | *.git) dest="$(push_dest "" "$remote")" ;; *) dest='?' ;; esac
  else
    dest="$(push_dest "$dir" "${remote:-origin}")"
  fi
  [ "$dest" != - ] || return 0
  if [ "$dest" = '?' ]; then
    any_enabled || return 0
    defaults="$(printf '%s' "$ENABLED" | awk '{print $2}')"
  else
    defaults="$(enabled_default "$dest")" || return 0
  fi
  local why="pushes to a release-train repo's default branch go only through hopper train depart (${dest/\?/unknown repo})."
  if [ "$all" = 1 ]; then
    printf '%s' "$why"
    return 1
  fi
  if [ "${#refs[@]}" -eq 0 ]; then
    [ -n "$dir" ] || { printf '%s' "$why" && return 1; }
    [ -n "$pd" ] || pd="$(lower "$(git -C "$dir" config --get push.default 2>/dev/null || true)")"
    if [ "$pd" = matching ]; then
      printf '%s' "$why"
      return 1
    fi
    if git -C "$dir" config --get-all "remote.$remote.push" 2>/dev/null | grep -q '[*:]'; then
      printf '%s' "$why"
      return 1
    fi
    dst="$(git -C "$dir" rev-parse --abbrev-ref --symbolic-full-name '@{push}' 2>/dev/null)" || dst=""
    if [ -n "$dst" ]; then
      dst="${dst#*/}"
    else
      # No remote-tracking ref yet: work it out the way git would.
      case "$pd" in
        upstream | tracking)
          dst="$(git -C "$dir" config --get "branch.$cur.merge" 2>/dev/null)" || dst=""
          ;;
        *) dst="$cur" ;;
      esac
    fi
    [ -n "$dst" ] || { printf '%s' "$why" && return 1; }
    refs=("$dst")
  fi
  for r in "${refs[@]}"; do
    r="${r#+}"
    if [ "$del" = 1 ]; then
      dst="$r"
    elif [ "$r" = : ]; then
      printf '%s' "$why"
      return 1
    else
      case "$r" in
        *:*) dst="${r#*:}" ;;
        *) dst="$r" ;;
      esac
    fi
    case "$dst" in
      HEAD | @)
        [ -n "$cur" ] || { printf '%s' "$why" && return 1; }
        dst="$cur"
        ;;
    esac
    dst="${dst#refs/heads/}"
    case "$dst" in *'*'*)
      printf '%s' "$why"
      return 1
      ;;
    esac
    while IFS= read -r d; do
      [ -n "$d" ] || continue
      if [ "$dst" = "$d" ]; then
        printf '%s' "$why"
        return 1
      fi
    done <<<"$defaults"
  done
  return 0
}
