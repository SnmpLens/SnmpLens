package maintenance

import (
	"fmt"
	"strings"
	"time"
	_ "time/tzdata" // Windows, a browser and a small container have none of their own
)

// LocalZone is what this computer's time zone is called everywhere, "" when there is no
// telling. The hours of a window are kept with it, since the computer that supervises may be
// in another one.
func LocalZone() string {
	for _, name := range localNames() {
		if likeHere(name) {
			return name
		}
	}
	// A whole number of hours has a name, which knows of no change of hour. Its sign is the
	// other way round.
	if _, offset := time.Now().Zone(); offset%3600 == 0 {
		if name := fmt.Sprintf("Etc/GMT%+d", -offset/3600); likeHere(name) {
			return name
		}
	}
	return ""
}

// likeHere says that a zone has the hours this computer has, now and in half a year.
func likeHere(name string) bool {
	if name == "" || strings.EqualFold(name, "local") {
		return false
	}
	z, err := time.LoadLocation(name)
	if err != nil {
		return false
	}
	now := time.Now()
	for _, at := range []time.Time{now, now.AddDate(0, 6, 0)} {
		_, here := at.Zone()
		if _, there := at.In(z).Zone(); here != there {
			return false
		}
	}
	return true
}
