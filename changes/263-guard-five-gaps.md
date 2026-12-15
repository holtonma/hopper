### Fixed

- The train guard closes five ways past it (#263):
  - After a `;` or in a block, links to protected files and git settings that rewrite a push address count.
  - `..` after a link is followed the way the system does it.
  - `gh pr merge "$PR"` is checked against the text that the command gives the variable. **When that can't be
    told, it is now blocked in every repo** while one has release trains, since it may be an address in another
    repo: write the number, or `"#$PR"`.
  - `gh run rerun` of a workflow that deploys is blocked, in a repo whose deploy command is `gh workflow run
    FILE`. The guard asks GitHub which workflow the run belongs to, so failed CI can still be run again.
- The plugin gives the guard's hook 120 seconds, so that a slow build can't make Claude Code go ahead without
  its answer (#263). Add `"timeout": 120` to a hook that you added to `settings.json` by hand.
