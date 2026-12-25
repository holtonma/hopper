// Package files writes files that others read at the same time.
package files

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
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

// Parent is the folder that path is in, as dirname gives it: the path as it is written, up to its last
// slash. Not filepath.Dir, which takes a .. after a link for the wrong folder.
func Parent(path string) string {
	trimmed := strings.TrimRight(path, "/")
	i := strings.LastIndex(trimmed, "/")
	switch {
	case trimmed == "" && path != "":
		return "/"
	case i < 0:
		return "."
	case i == 0:
		return "/"
	}
	return path[:i]
}

// PublishPrivate is Publish for a file that only its owner may read: it is made with mode 0600, under a
// name that nobody can guess beforehand, so a file someone put there first can't take its place.
func PublishPrivate(path, text string) error {
	temp, err := os.CreateTemp(Parent(path), filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	name := temp.Name()
	_, err = temp.WriteString(text)
	if closed := temp.Close(); err == nil {
		err = closed
	}
	if err == nil {
		err = rename(name, path)
	}
	if err != nil {
		if gone := os.Remove(name); gone != nil && !errors.Is(gone, os.ErrNotExist) {
			err = errors.Join(err, gone)
		}
	}
	return err
}

// rename is os.Rename; the tests make it fail.
var rename = os.Rename
