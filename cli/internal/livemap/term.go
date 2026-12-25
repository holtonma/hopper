//go:build linux || darwin

package livemap

import (
	"io"
	"os"
	"syscall"
	"unsafe"
)

// terminal says whether w is a terminal, as the shell's [ -t 1 ]: only when the terminal's own ioctl
// answers. Anything else, /dev/null too, is not one.
func terminal(w io.Writer) bool {
	f, ok := w.(*os.File)
	if !ok {
		return false
	}
	var settings syscall.Termios
	_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, f.Fd(), uintptr(getTermios), uintptr(unsafe.Pointer(&settings)))
	return errno == 0
}
