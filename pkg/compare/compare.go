// Package compare is what two devices differing means, for the window that lays their
// answers side by side and for the agent that is told what differs: a rule of each would
// have one of them report what the other does not.
package compare

import "regexp"

// address is that of a card, as it is shown.
var address = regexp.MustCompile(`^[0-9A-Fa-f]{2}(:[0-9A-Fa-f]{2}){5}$`)

// Own says that a value is a device's own, however it is configured: what it has counted,
// how long ago something was, the address of a card. That two devices do not have the same
// says nothing of either.
func Own(typ, value string) bool {
	switch typ {
	case "Counter32", "Counter64", "TimeTicks":
		return true
	}
	return address.MatchString(value)
}

// Differ says that two values of one object, of a type each, are a difference.
func Differ(typA, a, typB, b string) bool {
	return a != b && !Own(typA, a) && !Own(typB, b)
}

// ByName says whether the rows of several devices are the same ones when they are called
// the same: every device has to tell its own apart by their names, and some to be called
// alike. Where a maker says "GigabitEthernet0/1" and another "1", they are put together by
// their index.
func ByName(devices [][]string) bool {
	called, shared := map[string]bool{}, false
	for _, names := range devices {
		seen := make(map[string]bool, len(names))
		for _, n := range names {
			if n == "" || seen[n] {
				return false
			}
			seen[n] = true
		}
		for n := range seen {
			shared = shared || called[n]
			called[n] = true
		}
	}
	return shared
}
