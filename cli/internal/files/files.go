// Package files writes files that others read at the same time.
package files

import (
	"errors"
	"os"
	"strconv"
)

// Publish writes a file all at once: a reader sees the old one or the new one, never half. It is
// publish in lib/hopper/common.sh.
func Publish(path, text string) error {
	temp := path + ".tmp." + strconv.Itoa(os.Getpid())
	err := os.WriteFile(temp, []byte(text), 0o666)
	if err == nil {
		err = os.Rename(temp, path)
	}
	if err != nil {
		if gone := os.Remove(temp); gone != nil && !errors.Is(gone, os.ErrNotExist) {
			err = errors.Join(err, gone)
		}
	}
	return err
}
