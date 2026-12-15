# shellcheck shell=bash
# hopper shipped, for scripts/same-output.
# shellcheck disable=SC2034 # read by scripts/same-output
COMMAND="shipped"
# shellcheck source=changes.bash
. "${BASH_SOURCE[0]%/*}/changes.bash"

SHA=ABCDEF1234

case_shipped() {
  board
  record 1 '"lane-1"'
  hopper_run shipped 1
  hopper_run shipped 2 --commit "$SHA"
  hopper_run shipped 2 --commit "$SHA" --merged --comment "$(printf 'More\n\n ')"
  hopper_run shipped 5 --comment 'a -- b'
  hopper_run shipped 4
  hopper_run shipped 6 --commit "$SHA"
}

case_already() {
  local first
  board
  for first in 'Shipped.' ' shipped. \r\nmore' 'Merged in abcdef1.' 'Shipped in abcdef1234.' 'merged in abcdef1234.' 'Shipped it.' 'x\nShipped.'; do
    answer issue-view "{\"state\": \"CLOSED\", \"comments\": [{\"body\": null}, {\"body\": \"$first\"}]}"
    hopper_run shipped 4
    hopper_run shipped 4 --commit "$SHA"
  done
  board '[{"id": "P5", "ref": "o/app#5", "kind": "pr", "status": "done", "state": "MERGED"}]'
  answer pr-view '{"state": "MERGED", "comments": [{"body": "Shipped."}]}'
  hopper_run shipped 5
}

# o/app#7 waited for 1 and 4, and o/app#3 waits for o/web#9 too.
case_others_waited() {
  board
  answer HopperLaneItems '{"data":{"nodes":[{"__typename": "Issue", "id": "C_o/app#7", "comments": {"nodes": [{"body": "x"}]}}]}}'
  hopper_run shipped 1
  failing 'issue-comment.2 HopperLaneItems HopperProject.2' shipped 1
  answer HopperLaneItems '{"data":{"nodes":[{"__typename": "Issue", "id": "C_o/app#7", "comments": {"nodes": [null, {"body": "No longer waiting: o/app#1 and o/app#4 shipped.\r\nx"}]}}]}}'
  hopper_run shipped 1
  hopper_run shipped o/web#9
}

case_usage() {
  board
  hopper_run shipped
  hopper_run shipped 1 2
  hopper_run shipped 1 --commit
  hopper_run shipped 1 --comment
  hopper_run shipped 1 --commit xyz
  hopper_run shipped 1 --commit abcdef
  hopper_run shipped 1 --merged
  hopper_run shipped 1 --nope
  hopper_run shipped x
  hopper_run shipped 99
}

case_failures() {
  board
  failing 'HopperProject issue-view HopperSetOption HopperClear HopperSetNumber issue-comment issue-close' shipped 2
  failing 'pr-view pr-comment' shipped 5
  answer issue-view '{}'
  hopper_run shipped 1
  answer issue-view 'x'
  hopper_run shipped 1
  no_fields
  hopper_run shipped 1
  bare_board
  hopper_run shipped 1
  board
  locked lane-locks/o/app.lock shipped 1
  no_state /lane-locks/o shipped 1
}
