// Command ci decides how much of the test suite a CI run needs on a Mac (#362). .github/workflows/ci.yml runs it.
package main

import (
	"context"
	"os"

	"github.com/holtonma/hopper/cli/internal/ci"
	"github.com/holtonma/hopper/cli/internal/clock"
	"github.com/holtonma/hopper/cli/internal/run"
)

func main() {
	os.Exit(ci.Run(context.Background(), ".", os.Args[1:], run.Env{
		Getenv: os.Getenv, Stdin: os.Stdin, Stdout: os.Stdout, Stderr: os.Stderr, Clock: clock.Real(),
	}))
}
