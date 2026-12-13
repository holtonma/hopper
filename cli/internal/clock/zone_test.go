package clock

import (
	"os"
	"path/filepath"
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
