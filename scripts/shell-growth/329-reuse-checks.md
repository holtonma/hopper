+29

Assemble and depart are still shell (#100). These lines only hand over to Go, which decides what a one-car train may
skip (`cli/internal/train/reuse.go`), and put its answer where the rest of a train is kept in shell: the state, the
event, the review plan and the report.
