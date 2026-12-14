// Command cli is the part of hopper that has moved from shell to Go. bin/hopper builds it and
// hands a command over to it.
package main

import (
	"context"
	"os"

	"github.com/holtonma/hopper/cli/internal/clock"
	"github.com/holtonma/hopper/cli/internal/command"
)

// No signal is caught: Ctrl-C and TERM end a waiting command as they would end the shell's.
func main() {
	os.Exit(command.Run(context.Background(), os.Args[1:], command.Env{
		Getenv: os.Getenv, Stdin: os.Stdin, Stdout: os.Stdout, Stderr: os.Stderr, Clock: clock.Real(),
	}))
}
