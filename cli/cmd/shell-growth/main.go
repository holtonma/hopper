// Command shell-growth fails when hopper's shell code has grown (#288). make lint runs it.
package main

import (
	"context"
	"os"

	"github.com/holtonma/hopper/cli/internal/clock"
	"github.com/holtonma/hopper/cli/internal/growth"
	"github.com/holtonma/hopper/cli/internal/run"
)

func main() {
	os.Exit(growth.Run(context.Background(), ".", run.Env{
		Getenv: os.Getenv, Stdin: os.Stdin, Stdout: os.Stdout, Stderr: os.Stderr, Clock: clock.Real(),
	}))
}
