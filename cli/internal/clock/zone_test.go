package clock

import (
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func TestZone(t *testing.T) {
	zone, err := Zone("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	for at, want := range map[int64]string{1799247600: "2027-01-06T10:00 EST", 1807279200: "2027-04-09T10:00 EDT"} {
		if got := time.Unix(at, 0).In(zone).Format("2006-01-02T15:04 MST"); got != want {
			t.Errorf("%d is %s, want %s", at, got, want)
		}
	}
	for _, name := range []string{"", "Mars/Olympus", "America", "../../etc/passwd", "/etc/passwd", "UTC\n", "zone.tab"} {
		if _, err := Zone(name); err == nil {
			t.Errorf("%q is not a zone", name)
		}
	}
}

func TestZoneFiles(t *testing.T) {
	data, err := os.ReadFile(filepath.Join(zones, "America/New_York"))
	if err != nil {
		t.Fatal(err)
	}
	old := zones
	zones = t.TempDir()
	t.Cleanup(func() { zones = old })
	for name, data := range map[string][]byte{"Real": data, "Text": []byte("# leap seconds"), "Closed": data} {
		if err := os.WriteFile(filepath.Join(zones, name), data, 0o666); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("Real", filepath.Join(zones, "Link")); err != nil {
		t.Fatal(err)
	}
	if zone, err := Zone("Link"); err != nil || zone.String() != "Link" {
		t.Errorf("a linked zone: %v, %v", zone, err)
	}
	if _, err := Zone("Text"); err == nil {
		t.Error("a file that isn't a zone must be an error")
	}
	if os.Getuid() != 0 {
		if err := os.Chmod(filepath.Join(zones, "Closed"), 0); err != nil {
			t.Fatal(err)
		}
		if _, err := Zone("Closed"); err == nil {
			t.Error("a zone that can't be read must be an error")
		}
	}
}

// part is one part of a zone file: UTC, with a number of leap seconds. wide is the size of a time.
func part(version byte, leaps, wide int) []byte {
	data := append([]byte("TZif"), version)
	data = append(data, make([]byte, 15)...)
	for _, n := range []int{0, 0, leaps, 0, 1, 4} {
		data = binary.BigEndian.AppendUint32(data, uint32(n))
	}
	data = append(data, make([]byte, 6)...)
	data = append(data, "UTC\x00"...)
	return append(data, make([]byte, leaps*(wide+4))...)
}

// Go passes over leap seconds and the date command counts them, so such a zone is refused.
func TestLeapSeconds(t *testing.T) {
	old := zones
	zones = t.TempDir()
	t.Cleanup(func() { zones = old })
	for _, tt := range []struct {
		name  string
		data  []byte
		leaps bool
	}{
		{"first version", part(0, 1, 4), true},
		{"first version without", part(0, 0, 4), false},
		{"both parts", slices.Concat(part('2', 2, 4), part('2', 2, 8), []byte("\nUTC0\n")), true},
		{"only the second part", slices.Concat(part('2', 0, 4), part('2', 2, 8), []byte("\nUTC0\n")), true},
		{"neither part", slices.Concat(part('2', 0, 4), part('2', 0, 8), []byte("\nUTC0\n")), false},
	} {
		if err := os.WriteFile(filepath.Join(zones, "Test"), tt.data, 0o666); err != nil {
			t.Fatal(err)
		}
		zone, err := Zone("Test")
		if errors.Is(err, ErrLeapSeconds) != tt.leaps || (zone == nil) != tt.leaps || (err == nil) == tt.leaps {
			t.Errorf("%s: %v, %v", tt.name, zone, err)
		}
	}
	if leapSeconds(part(0, 0, 4)[:49]) { // cut short
		t.Error("a file that is cut short has no leap seconds")
	}
	zones = old
	if _, err := os.Stat(filepath.Join(zones, "right/UTC")); err != nil {
		return // macOS has no such zones
	}
	for _, name := range []string{"right/UTC", "right/America/New_York"} {
		if _, err := Zone(name); !errors.Is(err, ErrLeapSeconds) {
			t.Errorf("%s: %v", name, err)
		}
	}
}
