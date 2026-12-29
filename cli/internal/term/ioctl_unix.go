//go:build linux || darwin

package term

import (
	"os"
	"syscall"
	"unsafe"
)

// settings are a terminal's termios.
type settings = syscall.Termios

// What a terminal is asked, through ioctl. Tests replace these.
var (
	getAttr = func(fd uintptr, s *settings) error { return ioctl(fd, getTermios, unsafe.Pointer(s)) }
	setAttr = func(fd uintptr, s *settings) error { return ioctl(fd, setTermios, unsafe.Pointer(s)) }
	winSize = func(fd uintptr) (int, int, error) {
		var size struct{ Rows, Cols, X, Y uint16 }
		if err := ioctl(fd, syscall.TIOCGWINSZ, unsafe.Pointer(&size)); err != nil {
			return 0, 0, err
		}
		return int(size.Cols), int(size.Rows), nil
	}
)

func ioctl(fd uintptr, request uintptr, arg unsafe.Pointer) error {
	if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, fd, request, uintptr(arg)); errno != 0 {
		return errno
	}
	return nil
}

// makeRaw turns off what a terminal does with the keys itself: lines, echo, signals from Ctrl-C and Ctrl-Z,
// Ctrl-S and Ctrl-Q, and CR to LF. A read waits for one byte. What it does with output is left alone.
func makeRaw(s settings) settings {
	s.Iflag &^= syscall.IXON | syscall.ICRNL | syscall.INLCR | syscall.IGNCR | syscall.ISTRIP
	s.Lflag &^= syscall.ICANON | syscall.ECHO | syscall.ECHONL | syscall.ISIG | syscall.IEXTEN
	s.Cc[syscall.VMIN] = 1
	s.Cc[syscall.VTIME] = 0
	return s
}

// ResizeSignal is the signal that says the terminal changed its size.
var ResizeSignal os.Signal = syscall.SIGWINCH
