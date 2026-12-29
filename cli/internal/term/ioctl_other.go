//go:build !linux && !darwin

package term

import (
	"errors"
	"os"
)

type settings struct{}

var errNotHere = errors.New("hopper board needs Linux or macOS")

var (
	getAttr = func(uintptr, *settings) error { return errNotHere }
	setAttr = func(uintptr, *settings) error { return errNotHere }
	winSize = func(uintptr) (int, int, error) { return 0, 0, errNotHere }
)

func makeRaw(s settings) settings { return s }

// ResizeSignal is the signal that says the terminal changed its size; there is none here.
var ResizeSignal os.Signal = os.Interrupt
