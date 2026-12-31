package engine

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"SnmpLens/pkg/events"
	"SnmpLens/pkg/logs"
	"SnmpLens/pkg/snmp"
)

// versions are those of SNMP the supervision may not speak nor hear
// (design/snmp-versions.md). The settings say which, and the engine keeps them: it goes on
// with no window, in a service that has no settings, and it is to begin with them.
type versions struct {
	set atomic.Uint32
	// keeping has them written one time after another, the latest last.
	keeping sync.Mutex
}

// versionsValue is the list among the values of the database.
const versionsValue = "snmp versions off"

func (v *versions) off() snmp.Versions { return snmp.Versions(v.set.Load()) }

// loadVersions takes those the last run was told.
func (eng *Engine) loadVersions() error {
	values, err := eng.db.Values()
	if err != nil {
		return err
	}
	kept, err := values.Get(versionsValue)
	if err != nil || kept == "" {
		return err
	}
	var names []string
	if err := json.Unmarshal([]byte(kept), &names); err != nil {
		return err
	}
	eng.versions.set.Store(uint32(snmp.VersionsOf(names)))
	return nil
}

// SetDisabledVersions says which versions of SNMP the supervision neither speaks nor
// hears from now on. What is under way in one of them is ended.
func (eng *Engine) SetDisabledVersions(names []string) error {
	for _, name := range names {
		if !slices.Contains(snmp.VersionNames, name) {
			return fmt.Errorf("%q is not a version of SNMP", name)
		}
	}
	v := &eng.versions
	v.keeping.Lock()
	defer v.keeping.Unlock()
	was, is := v.off(), snmp.VersionsOf(names)
	if was == is {
		return nil
	}
	// What is no longer allowed ends before it is written, and what is again waits until
	// it was: whatever fails between the two, no more is spoken than should be.
	v.set.Store(uint32(was | is))
	eng.snmpClient.Enforce()
	if eng.db != nil {
		kept := ""
		if is != 0 {
			b, err := json.Marshal(is.Names())
			if err != nil {
				return err
			}
			kept = string(b)
		}
		if err := eng.db.ItsValues().Set(versionsValue, kept); err != nil {
			return fmt.Errorf("which versions of SNMP are allowed could not be kept: %w", err)
		}
	}
	v.set.Store(uint32(is))
	eng.journalVersions(is)
	return nil
}

// DisabledVersions are they.
func (eng *Engine) DisabledVersions() ([]string, error) { return eng.versions.off().Names(), nil }

// journalVersions writes down what is allowed from now on: it is why devices stop being
// read, and no alert says so.
func (eng *Engine) journalVersions(off snmp.Versions) {
	params := map[string]any{"off": spelt(off.Names())}
	e := events.Event{Category: events.CategorySystem, Kind: events.KindSystemVersions, Severity: events.SevInfo.String(),
		TitleKey: "events.kind." + events.KindSystemVersions, Params: params, DedupKey: "versions"}
	switch {
	case off == 0:
		e.TitleKey += "All"
		e.Summary = "Every version of SNMP is allowed"
	case off.All():
		e.TitleKey += "None"
		e.Severity = events.SevWarning.String()
		e.Summary = "Every version of SNMP is switched off: nothing is read, and no notification is heard"
	default:
		e.Summary = params["off"].(string) + " switched off in the settings: neither spoken nor heard"
	}
	if err := eng.recordEvent(e, ""); err != nil {
		logs.Warnf("%s; and that could not be journalled: %v", e.Summary, err)
	}
}

// spelt is versions as they are called: "SNMPv1, SNMPv2c".
func spelt(names []string) string {
	if len(names) == 0 {
		return ""
	}
	return "SNMP" + strings.Join(names, ", SNMP")
}
