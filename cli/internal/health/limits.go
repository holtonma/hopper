package health

import (
	"fmt"
	"math"
	"strconv"

	"github.com/holtonma/hopper/cli/internal/config"
)

// Limits are when a measure is a problem, from the machine's own config, or the owner's defaults (#349).
type Limits struct {
	Load        float64 // times the thread count
	LoadMinutes int
	IO          float64 // percent of the time waiting on the disk
	IOMinutes   int
	DiskWarn    float64 // percent free
	DiskUrgent  float64
	LongMinutes int
	Disks       []string // more paths whose filesystems are watched
	Agents      []string // more names of agent sessions
}

// Defaults are the owner's.
var Defaults = Limits{Load: 2, LoadMinutes: 10, IO: 40, IOMinutes: 5, DiskWarn: 15, DiskUrgent: 5, LongMinutes: 120}

// readLimits reads the limits from the config. An error is the sentence for the user.
func readLimits(c *config.Config) (Limits, error) {
	l := Defaults
	number := func(key, what string, low, high float64, lowOpen bool, to *float64) error {
		text, found := c.Get(key)
		if !found || text == "" {
			return nil
		}
		v, err := strconv.ParseFloat(text, 64)
		if err != nil || math.IsNaN(v) || v > high || v < low || (lowOpen && v == low) {
			return fmt.Errorf("%s=%s in %s must be %s; fix it there", key, text, c.File, what)
		}
		*to = v
		return nil
	}
	whole := func(key string, high int, to *int) error {
		text, found := c.Get(key)
		if !found || text == "" {
			return nil
		}
		v, err := strconv.Atoi(text)
		if err != nil || v < 1 || v > high {
			return fmt.Errorf("%s=%s in %s must be a whole number of minutes from 1 to %d; fix it there", key, text, c.File, high)
		}
		*to = v
		return nil
	}
	for _, err := range []error{
		number("health.load", "a number above 0 (it is times the thread count)", 0, math.MaxFloat64, true, &l.Load),
		number("health.io", "a percentage above 0 and at most 100", 0, 100, true, &l.IO),
		number("health.disk_warn", "a percentage from 0 to 100", 0, 100, false, &l.DiskWarn),
		number("health.disk_urgent", "a percentage from 0 to 100", 0, 100, false, &l.DiskUrgent),
		whole("health.load_minutes", 60, &l.LoadMinutes),
		whole("health.io_minutes", 60, &l.IOMinutes),
		whole("health.long_minutes", 10080, &l.LongMinutes),
	} {
		if err != nil {
			return Limits{}, err
		}
	}
	if l.DiskUrgent >= l.DiskWarn {
		return Limits{}, fmt.Errorf("health.disk_urgent (%s) in %s must be below health.disk_warn (%s); fix it there",
			number2(l.DiskUrgent), c.File, number2(l.DiskWarn))
	}
	for _, dir := range c.All("health.disk") {
		l.Disks = append(l.Disks, c.ExpandTilde(dir))
	}
	l.Agents = c.All("health.agent")
	return l, nil
}

// number2 is a number as a person writes it: 40, 2.5.
func number2(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }
