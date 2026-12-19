package desk

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/holtonma/hopper/cli/internal/jsontext"
	"github.com/holtonma/hopper/cli/internal/proc"
	"github.com/holtonma/hopper/cli/internal/run"
)

// remote is what another machine runs. Its login shell may not be a POSIX one, and a shell that ssh starts
// often has a short PATH.
const remote = `sh -c 'PATH="$HOME/.local/bin:/opt/homebrew/bin:/usr/local/bin:/usr/local/go/bin:$PATH" exec hopper desk machine --json'`

// askHosts asks every host for its state, all at once, and returns at once. The function it returns waits
// for them, and has an entry for each, in their order: its state, or why there is none.
func askHosts(ctx context.Context, hosts []string, limit time.Duration) (wait func() []any) {
	entries := make([]any, len(hosts))
	var asked sync.WaitGroup
	for i, host := range hosts {
		asked.Go(func() { entries[i] = askHost(ctx, host, limit) })
	}
	return func() []any {
		asked.Wait()
		return entries
	}
}

func askHost(ctx context.Context, host string, limit time.Duration) *jsontext.Object {
	var stderr strings.Builder
	out, err := proc.Run(ctx, proc.Cmd{
		Name: "ssh",
		Args: []string{"-o", "BatchMode=yes", "-o", "ConnectTimeout=5", "-o", "ServerAliveInterval=5", "-o", "ServerAliveCountMax=2", "--", host, remote},
		// One that ignores the TERM gets a KILL.
		Stderr: &stderr, Timeout: limit, Stop: time.Second,
	})
	switch {
	case errors.Is(err, proc.ErrTimeout):
		return unknown(host, false, fmt.Sprintf("it didn't answer within %d seconds.", int(limit.Seconds())))
	case err != nil:
		return unknown(host, false, sshError(exitCode(err), stderr.String()))
	}
	return entry(host, false, out)
}

// exitCode is the code of a program that failed, as a shell has it: 127 for one that can't be started, and
// 128 and the signal for one that a signal ended.
func exitCode(err error) int {
	var exit interface {
		ExitCode() int
		Sys() any
	}
	if !errors.As(err, &exit) {
		return 127
	}
	if status, ok := exit.Sys().(syscall.WaitStatus); ok && status.Signaled() {
		return 128 + int(status.Signal())
	}
	return exit.ExitCode()
}

// sshError is why an ssh ended with code, in one sentence.
func sshError(code int, stderr string) string {
	last := ""
	for line := range strings.Lines(stderr) {
		if strings.TrimSpace(line) != "" {
			last = run.OneLine(strings.TrimSuffix(line, "\n"))
		}
	}
	switch code {
	case 255:
		if last == "" {
			last = "no message"
		}
		return "can't be reached with ssh: " + last
	case 126, 127:
		return "hopper is not on PATH there; install it, or link it into ~/.local/bin."
	case 2:
		return "its hopper has no desk command yet; update hopper there."
	}
	if last == "" {
		last = fmt.Sprintf("exit %d", code)
	}
	return "hopper there failed: " + last
}

// unknown is the entry of a machine whose state isn't known.
func unknown(name string, local bool, why string) *jsontext.Object {
	return object("name", name, "local", local, "error", why)
}

// entry is a machine's entry in the brief, from its answer.
func entry(name string, local bool, answer []byte) *jsontext.Object {
	state := readable(answer)
	if state == nil {
		return unknown(name, local, "its answer isn't one this hopper can read; update hopper on both machines.")
	}
	entry := object("name", name, "local", local, "error", nil)
	for _, key := range state.Keys() {
		if key != "v" && key != "name" && key != "local" {
			entry.Set(key, state.Get(key))
		}
	}
	return entry
}

// localEntry is this machine's entry. limit is for each question to rex or rex-pair.
func localEntry(ctx context.Context, env run.Env, limit time.Duration) *jsontext.Object {
	host, err := os.Hostname()
	if err != nil {
		host = "this machine"
	}
	name, _, _ := strings.Cut(host, ".")
	state, err := machine(ctx, env, limit)
	if err != nil {
		if ctx.Err() == nil {
			env.Note(err.Error() + ".")
		}
		return unknown(name, true, "its state can't be read; "+whereToLook(env))
	}
	return entry(name, true, []byte(jsontext.Compact(state)))
}
