package clock

import (
	"encoding/binary"
	"errors"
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

// ErrLeapSeconds says that a time zone counts leap seconds, as right/UTC does. Go passes over them
// and the date command doesn't, so the two would tell different times.
var ErrLeapSeconds = errors.New("the time zone counts leap seconds")

// Zone returns the time zone of that name, or an error when this machine has none. One that counts
// leap seconds is ErrLeapSeconds.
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
	zone, err := time.LoadLocationFromTZData(name, data)
	if err == nil && leapSeconds(data) {
		return nil, ErrLeapSeconds
	}
	return zone, err
}

// leapSeconds says whether a zone file lists leap seconds (RFC 9636). A file has one or two parts,
// each with a header: 20 bytes, then how many it has of isutcnt, isstdcnt, leapcnt, timecnt, typecnt
// and charcnt. The second part is the one that counts, and the first may be empty.
func leapSeconds(data []byte) bool {
	const header = 44
	for range 2 {
		if len(data) < header || string(data[:4]) != "TZif" {
			return false
		}
		var n [6]int
		for i := range n {
			n[i] = int(binary.BigEndian.Uint32(data[20+4*i:]))
		}
		if n[2] > 0 {
			return true
		}
		// The first part's times have 4 bytes, and it has no leap seconds here.
		size := header + n[0] + n[1] + n[3]*5 + n[4]*6 + n[5]
		if size > len(data) {
			return false
		}
		data = data[size:]
	}
	return false
}
