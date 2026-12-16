# Reasons for new shell

Hopper gets no new shell: new behaviour is written in Go, and `make lint` fails when `lib/` and `bin/`
together have more lines than on the base branch (`cli/internal/growth`). Shell may grow only to fix a bug
in a command that hasn't moved to Go yet, or to hand a command over to Go. Then add a file here, named
`<issue or PR number>-<slug>.md`, such as `288-lock-fix.md`:

```markdown
+12

Why these lines can't be Go, in a sentence or two.
```

- The first line is how many lines the pull request may add, all of `lib/` and `bin/` taken together.
- A file counts only in the pull request that adds it. Add a new one each time, and leave the old ones.
