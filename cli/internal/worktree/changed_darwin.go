package worktree

import (
	"io/fs"
	"math"
	"syscall"
)

// changed returns the second of a file's last change, also of its name or mode, and its device. One that the
// system says nothing about changed just now.
func changed(info fs.FileInfo) (second int64, device uint64) {
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return math.MaxInt64, 0
	}
	return stat.Ctimespec.Sec, uint64(stat.Dev)
}
