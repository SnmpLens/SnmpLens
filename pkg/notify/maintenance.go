package notify

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"SnmpLens/pkg/events"
	"SnmpLens/pkg/maintenance"
)

// KindMaintenance is the kind of the message that says what a maintenance left behind. It is
// in no journal, as a gathered message is in none: it stands for the alerts it lists.
const KindMaintenance = "maintenance.over"

// MaintenanceOver is what is said at the end of a maintenance to those who would have been
// sent some alerts that are not over: which, on what, and of which work. list are theirs, by
// the address each device is a target by, and masked says that they are sent no address.
func MaintenanceOver(r maintenance.Run, list map[string][]events.Event, masked, syslog bool) events.Event {
	name := func(d maintenance.Device) string {
		address := d.Address
		if masked {
			address = redactAddress(address)
		}
		if d.Name == "" || d.Name == d.Address || masked {
			return address
		}
		return d.Name + " (" + address + ")"
	}
	e := events.Event{ID: fmt.Sprintf("maintenance-%d-%d", r.Window, r.Start.Unix()), Ts: r.End.UTC().Format(time.RFC3339),
		Category: events.CategorySystem, Kind: KindMaintenance, State: events.StateOneshot}
	var b strings.Builder
	limit := digestLines
	if syslog {
		limit = digestLinesSyslog
	}
	fmt.Fprintf(&b, "%s\nFrom %s to %s\n", r.Reason, r.Start.Local().Format("2 Jan 15:04"), r.End.Local().Format("2 Jan 15:04"))
	b.WriteString("\nNot over:\n")
	var first string
	count, on, worst, shown := 0, 0, events.Severity(0), 0
	var well []string
	for _, d := range r.Devices {
		theirs := list[d.Address]
		if len(theirs) == 0 {
			if !slices.ContainsFunc(r.Left, func(e events.Event) bool { return d.Sends(e) }) {
				well = append(well, name(d))
			}
			continue
		}
		on++
		b.WriteString(name(d) + "\n")
		for _, one := range theirs {
			if masked {
				one = RedactEvent(one)
			}
			if count++; count == 1 {
				first = "Maintenance over, still in alert: " + name(d) + ": " + digestText(one)
				if one.Kind == events.KindReachabilityDown {
					first = "Maintenance over: " + name(d) + " still does not answer"
				}
			}
			if worst = max(worst, events.ParseSeverity(one.Severity)); shown < limit {
				shown++
				at, _ := time.Parse(time.RFC3339, one.Ts)
				fmt.Fprintf(&b, "  %s  %s  %s\n", at.Local().Format("15:04:05"), strings.ToUpper(one.Severity), digestText(one))
			}
		}
	}
	if count > shown {
		fmt.Fprintf(&b, "and %d more, in SnmpLens's journal\n", count-shown)
	}
	if n := len(well); n > 0 {
		if n > 20 {
			well = append(well[:20], fmt.Sprintf("and %d others", n-20))
		}
		fmt.Fprintf(&b, "\nNothing to say of: %s\n", strings.Join(well, ", "))
	}
	if r.Held == 1 {
		b.WriteString("\n1 alert was not sent meanwhile: it is in SnmpLens's journal")
	} else {
		fmt.Fprintf(&b, "\n%d alerts were not sent meanwhile: they are in SnmpLens's journal", r.Held)
	}
	e.Severity = worst.String()
	if e.Summary = first; count > 1 {
		e.Summary = fmt.Sprintf("Maintenance over: %d alerts are still open, on %d devices", count, on)
		if on == 1 {
			e.Summary = fmt.Sprintf("Maintenance over: %d alerts are still open, on one device", count)
		}
	}
	e.Params = map[string]any{"count": count, "digest": b.String(), "reason": r.Reason,
		"startedAt": r.Start.UTC().Format(time.RFC3339), "endedAt": e.Ts}
	if len(list) == 1 && count > 0 {
		for address := range list {
			e.Source = address
			if masked {
				e.Source = redactAddress(address)
			}
		}
	}
	return e
}
