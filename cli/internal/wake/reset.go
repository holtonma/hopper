package wake

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/holtonma/hopper/cli/internal/clock"
	"github.com/holtonma/hopper/cli/internal/run"
)

const day = 86400 // seconds

var (
	resetText   = longest(`(?i)` + resetWords)
	resetParts  = regexp.MustCompile(`(?i)^` + resetWords + `$`)
	resetOnDate = regexp.MustCompile(`(?i)resets?( at)? (` + months + `)`)
)

func longest(pattern string) *regexp.Regexp {
	r := regexp.MustCompile(pattern)
	r.Longest()
	return r
}

// dated says whether a banner names the date of its reset.
func dated(line string) bool { return resetOnDate.MatchString(line) }

// resetTime returns when the limit resets that a text names ("resets 3pm", "resets at 3:30pm
// (America/New_York)", "resets 15:00"): the first such time not before seen minus a minute. With a date
// ("resets Nov 20 at 11pm") it is that date in the year nearest seen, also when it has passed. It is not
// ok when the text has no reset time that can be read. Times are Unix seconds.
func resetTime(text string, seen int64, local *time.Location) (reset int64, ok bool) {
	all := resetText.FindAllString(text, -1)
	if len(all) == 0 {
		return 0, false
	}
	part := resetParts.FindStringSubmatch(all[len(all)-1])
	if part == nil {
		return 0, false
	}
	number := func(s string) int {
		n, _ := strconv.Atoi(s) // two digits at most, or nothing
		return n
	}
	hour, minute := number(part[3]), number(part[4])
	switch half := strings.ToLower(part[5]); {
	case half == "pm" && hour < 12:
		hour += 12
	case half == "am" && hour == 12:
		hour = 0
	}
	if hour > 23 || minute > 59 {
		return 0, false
	}
	zone := local
	if part[6] != "" {
		zone = zoneNamed(part[6])
	}
	if part[1] != "" {
		month := time.Month(strings.Index(months, strings.ToLower(part[1]))/4 + 1)
		year := time.Unix(seen, 0).In(zone).Year()
		for _, y := range []int{year, year + 1, year - 1} {
			t, ok := moment(y, month, number(part[2]), hour, minute, zone)
			if ok && t >= seen-180*day && t <= seen+186*day {
				return t, true
			}
		}
		return 0, false
	}
	for _, from := range []int64{seen, seen + day} {
		y, m, d := time.Unix(from, 0).In(zone).Date()
		t, ok := moment(y, m, d, hour, minute, zone)
		if !ok {
			return 0, false
		}
		if t >= seen-60 {
			return t, true
		}
	}
	return 0, false
}

// moment returns a time on the clock of a zone. It is not ok for one that doesn't exist, such as 30
// February, or 2:30 when the clocks go from 2:00 to 3:00: time.Date would make it another time.
func moment(y int, m time.Month, d, hour, minute int, zone *time.Location) (int64, bool) {
	t := time.Date(y, m, d, hour, minute, 0, 0, zone)
	return t.Unix(), t.Month() == m && t.Day() == d && t.Hour() == hour && t.Minute() == minute
}

// localtime is the link to this machine's time zone. Tests use another.
var localtime = "/etc/localtime"

// localZone is the machine's time zone: TZ, or else what /etc/localtime links to, or else UTC.
func localZone(env run.Env) *time.Location {
	if name := env.Getenv("TZ"); name != "" {
		return zoneNamed(name)
	}
	link, err := os.Readlink(localtime)
	if err != nil {
		return time.UTC
	}
	i := strings.LastIndex(link, "/zoneinfo/")
	if i < 0 {
		return time.UTC
	}
	return zoneNamed(link[i+len("/zoneinfo/"):])
}

// zoneNamed returns the time zone of a name, or of a file as in TZ=:/etc/localtime. One that this machine
// doesn't know is UTC, as it is for the date command.
func zoneNamed(name string) *time.Location {
	name = strings.TrimPrefix(name, ":")
	if filepath.IsAbs(name) {
		if data, err := os.ReadFile(name); err == nil {
			if zone, err := time.LoadLocationFromTZData(name, data); err == nil {
				return zone
			}
		}
		return time.UTC
	}
	if zone, err := clock.Zone(name); err == nil {
		return zone
	}
	if zone, err := time.LoadLocation(name); err == nil { // such as EST5EDT
		return zone
	}
	return time.UTC
}
