# shellcheck shell=bash disable=SC2016 # jq programs are single-quoted on purpose
# Sourced by bin/hopper. What a train's review holds the train for, and what becomes of the rest
# (#171): depart keeps the findings of the reviews it accepted in the train's state, and
# `hopper train followups` (cli/internal/train/followups.go) files each as one issue, at the front of
# the queue, after the train shipped. These go with depart's review in #345. Review text is data: it
# goes only into jq.

# ---- reading the reviews -------------------------------------------------------------------

# The findings of one review (stdin), as a JSON list. A headline is what rex-pair counts as one
# (FINDING_RE in its view.sh).
review_findings() { # KIND-N STATE
  jq -Rsc --arg review "$1" --arg home "$HOME" --slurpfile state <(printf '%s\n' "$2") '
    def swap($old; $new): if ($old | length) < 2 then . else split($old) | join($new) end;
    # No control characters, nor those that change the direction of text.
    def clean: explode | map(select((. >= 32 or . == 9 or . == 10) and (. < 127 or . > 159)
      and (. < 8234 or . > 8238) and (. < 8294 or . > 8297))) | implode;
    def once: reduce .[] as $x ([]; if index([$x]) then . else . + [$x] end);
    def first_match($re): [match($re; "i")][0];

    $state[0] as $st | ($st.worktree // "") as $wt | ($st.cars // []) as $cars
    | ($st.repo | ascii_downcase) as $repo
    | clean
    # Issues may be public: no folders of this machine. The release folder is often under $HOME.
    | (if $wt == "" then . else swap($wt + "/"; "") | swap($wt; ".") end) | swap($home; "~") | swap("file://"; "")
    | split("\n") as $lines

    # The lines inside code fences. One that never closes is none: another opening line of
    # its kind, or the end of the review, gives it up.
    | (reduce range(0; $lines | length) as $i ({open: null, inside: {}};
        ($lines[$i] | first_match("^\\s*(?:[-*>]\\s+)*(`{3,}|~{3,})(.*)$")) as $m
        | if $m == null then .
          else $m.captures[0].string as $f | ($m.captures[1].string | test("\\S")) as $info
            | if .open != null and ($info | not) and $f[:1] == .open.mark[:1] and ($f | length) >= (.open.mark | length)
              then reduce range(.open.at; $i + 1) as $j (.; .inside[$j | tostring] = true) | .open = null
              elif (.open == null or ($info and $f[:1] == .open.mark[:1] and ($f | length) >= (.open.mark | length)))
                and ($f[:1] == "~" or ($m.captures[1].string | contains("`") | not))
              then .open = {at: $i, mark: $f}
              else . end
          end) | .inside) as $fenced

    | def headline: first_match("^(?:#+\\s+)?(?:\\*\\*)?(?:(?:[0-9]+[.)]|[-*])\\s+)?(?:\\*\\*)?(high|medium|low)((?:\\s*(?::|/|\\)|\\]|\\*|,|\\(|—|–)|\\s+-\\s).*)$")
        | if . == null then null else
            {severity: (.captures[0].string | ascii_downcase | (.[:1] | ascii_upcase) + .[1:]),
             title: (.captures[1].string | gsub("\\*\\*"; "") | gsub("\\t"; " ")
                     | sub("^[\\s:/)\\]*,—–-]+"; "") | sub("\\s+$"; ""))} end;
      def placeholder: ascii_downcase | gsub("[\\s.*_`]+"; " ") | sub("^ "; "") | sub(" $"; "")
        | . == "" or . == "none" or . == "none found" or . == "nothing" or . == "no findings" or . == "no issues" or . == "n/a";

    # Each finding with its lines. indented is null until the first line of details.
    (reduce range(0; $lines | length) as $i ({all: [], on: false};
        $lines[$i] as $l | ($fenced[$i | tostring] == true) as $in
        | (if $in then null else $l | headline end) as $h
        | if $h != null then
            if $h.title | placeholder then .on = false
            else .all += [$h + {lines: [$l], indented: null}] | .on = true end
          elif (.on | not) then .
          elif ($in | not) and ($l | test("^VERDICT: (?:SHIP|HOLD)\\s*$")) then .on = false
          elif ($in | not) and .all[-1].indented == true and ($l | test("^\\S")) then .on = false
          else .all[-1].lines += [$l]
            | if .all[-1].indented == null and ($l | test("\\S")) then .all[-1].indented = ($l | test("^\\s")) else . end
          end) | .all)
    | to_entries | map(.key as $k | .value
        | (.lines | join("\n") | sub("\\s+$"; "")) as $full
        | ([$full | match("(?<![A-Za-z0-9_])(?:([A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+)#|#|github\\.com/([A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+)/(?:pull|issues)/)([0-9]+)(?![A-Za-z0-9_])"; "g").captures
            | "\(.[0].string // .[1].string // $repo | ascii_downcase)#\(.[2].string)"]) as $refs
        | def names($path): $full | split($path) as $p
            | any(range(1; ($p | length)); . as $i
                | ($p[$i - 1][-1:] | test("[A-Za-z0-9_./-]") | not) and ($p[$i] | test("^(?:[A-Za-z0-9_/-]|\\.[A-Za-z0-9])") | not));
          {key: "\($review).\($k + 1)", severity,
           title: (.title | if length > 200 then .[:199] + "…" else . end),
           text: ($full | if length > 10000 then .[:10000] + "\n[cut here: the review says more]" else . end),
           where: ([$full | scan("(?<![A-Za-z0-9_.~@+/-])[A-Za-z0-9_.~@+/-]*[A-Za-z0-9_](?::|#L)[0-9]+(?:[–-]L?[0-9]+)?(?:, ?[0-9]+(?:[–-][0-9]+)?)*")
                    | select(test("^[^:#]*[./]") and (startswith("//") | not)) | sub("#L"; ":") | gsub("(?<d>[–-])L"; .d)] | once | .[:10]),
           cars: (if ($cars | length) == 1 then [$cars[0].pr]
             else [$cars[] | select([.pr, .item] | any(. != null and (ascii_downcase as $r | $refs | index([$r])) != null)) | .pr] as $named
               | if ($named | length) > 0 then $named
                 else [$cars[] | select(any(.files[]? | .path, (.previous // empty); names(.))) | .pr] end
             end)})'
}

# Keep the findings of the reviews in run DIR, which depart has just accepted, in the train's
# state. Never fails a departure: what can't be read is a note on stderr.
keep_findings() ( # owner/repo ID DIR
  local st kind f key one all="[]"
  st="$(state_read "$1" "$2")" || return 0
  for kind in round diff; do
    f="$(latest_status "$3" "$kind")"
    f="${f%.status.json}.review.md"
    key="${f##*/}"
    key="${key%.review.md}"
    if [ -f "$f" ] && [ -r "$f" ] && one="$(review_findings "$key" "$st" <"$f" 2>/dev/null)" && [ -n "$one" ]; then
      all="$(printf '%s\n%s\n' "$all" "$one" | jq -cs '
        def same: ascii_downcase | sub("\\s*\\([a-z0-9_./-]*#[0-9]+\\)\\s*$"; "") | gsub("[^a-z0-9]+"; " ") | sub("^ "; "") | sub(" $"; "");
        def id: (.title | same) as $s | if $s == "" then .title else $s end;
        .[1] as $new | ($new | map(id)) as $ids
        | (.[0] | map(select(id as $i | $ids | index([$i]) | not))) + $new')"
    else
      printf "hopper: couldn't read the findings in %s; look there for any to follow up.\n" "$f" >&2
    fi
  done
  # On stdin: bash 3.2 has closed a process substitution by the time the edit's jq runs.
  printf '%s\n' "$all" |
    state_edit "$1" "$2" '.findings = ($new[0] | sort_by({High: 0, Medium: 1, Low: 2}[.severity]))' \
      --slurpfile new /dev/stdin
) || true
