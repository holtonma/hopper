package train

import (
	"bytes"
	"context"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/holtonma/hopper/cli/internal/proc"
	"github.com/holtonma/hopper/cli/internal/run"
)

// What next asks of this machine and this session.

// look is how long a program of the system may take to answer.
const look = 10 * time.Second

// awakeProblem says why this Mac could sleep during a departure whatever hopper does, or nothing. caffeinate -s works
// only on AC power, and nothing keeps a closed lid awake unless a display is connected. An answer that can't be read
// doesn't count. awake_problem in lib/hopper/cmd_depart.sh is the same, for depart until #100.
func awakeProblem(ctx context.Context) string {
	// Not runtime.GOOS: tests have a uname of their own.
	system, err := proc.Run(ctx, proc.Cmd{Name: "uname", Args: []string{"-s"}, Timeout: look})
	if err != nil || strings.TrimSpace(string(system)) != "Darwin" {
		return ""
	}
	power, err := proc.Run(ctx, proc.Cmd{Name: "pmset", Args: []string{"-g", "batt"}, Timeout: look})
	if err == nil && (bytes.Contains(power, []byte("'Battery Power'")) || bytes.Contains(power, []byte("'UPS Power'"))) {
		return "this Mac is on battery power and could sleep while the train is out; plug it in"
	}
	lid, err := proc.Run(ctx, proc.Cmd{Name: "ioreg", Args: []string{"-r", "-k", "AppleClamshellState", "-d", "1"}, Timeout: look})
	if err == nil && bytes.Contains(lid, []byte(`"AppleClamshellState" = Yes`)) && bytes.Contains(lid, []byte(`"AppleClamshellCausesSleep" = Yes`)) {
		return "this Mac's lid is closed and it could sleep while the train is out; open it"
	}
	return ""
}

// notSession are the variables that differ between two commands of one session. HOPPER_HOME is set only for this
// program (cli_exec in lib/hopper/go.sh), and depart, in shell until #100, puts the board in PROJECT, which goes to
// this program when the session had exported a PROJECT of its own.
var notSession = []string{"PWD=", "OLDPWD=", "SHLVL=", "_=", "HOPPER_HOME=", "PROJECT="}

// sessionMark is a mark of a session's environment: the same for each command of one session. It is written down, so
// it says nothing about the values.
func sessionMark(environ []string) string {
	all := strings.Split(strings.Join(environ, "\n"), "\n")
	all = slices.DeleteFunc(all, func(line string) bool {
		return slices.ContainsFunc(notSession, func(name string) bool { return strings.HasPrefix(line, name) })
	})
	slices.Sort(all)
	return strconv.FormatUint(uint64(cksum([]byte(strings.Join(all, "\n")+"\n"))), 10)
}

// cksum is the checksum of POSIX's cksum.
func cksum(text []byte) uint32 {
	var crc uint32
	add := func(b byte) {
		crc ^= uint32(b) << 24
		for range 8 {
			if crc&(1<<31) != 0 {
				crc = crc<<1 ^ 0x04C11DB7
			} else {
				crc <<= 1
			}
		}
	}
	for _, b := range text {
		add(b)
	}
	for n := len(text); n > 0; n >>= 8 {
		add(byte(n))
	}
	return ^crc
}

// RunSessionMark prints the mark of this session, for depart's check that a revert could be pushed, which is shell
// until #100 (session_mark in lib/hopper/cmd_depart.sh). next compares the two.
func RunSessionMark(_ context.Context, args []string, env run.Env) int {
	if len(args) > 0 {
		return env.Fail(run.Usage, "train-session-mark takes no arguments.")
	}
	return say(env, sessionMark(os.Environ()))
}
