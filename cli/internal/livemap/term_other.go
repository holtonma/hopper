//go:build !linux && !darwin

package livemap

import "io"

// terminal is false where hopper doesn't know the terminal's ioctl: the link isn't shown.
func terminal(io.Writer) bool { return false }
