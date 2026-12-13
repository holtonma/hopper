package clock

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"time"
)

// zones is the folder where macOS and Linux keep their time zones. Tests use another.
var zones = "/usr/share/zoneinfo"

// A plain zone name, so that a path like ../../etc/passwd never reaches a file.
var zoneName = regexp.MustCompile(`^[A-Za-z_]+(/[A-Za-z0-9_+-]+)*$`)

// Zone returns the time zone of that name, or an error when this machine has none.
func Zone(name string) (*time.Location, error) {
	if !zoneName.MatchString(name) {
		return nil, fmt.Errorf("%q is not the name of a time zone", name)
	}
	file := filepath.Join(zones, name)
	// Many zones are links to another, so follow them.
	if info, err := os.Stat(file); err != nil {
		return nil, err
	} else if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a file", file)
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	return time.LoadLocationFromTZData(name, data)
}
