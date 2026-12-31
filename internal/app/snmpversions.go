package app

import (
	"encoding/json"
	"slices"
	"sync"

	"SnmpLens/internal/team"
	"SnmpLens/pkg/logs"
	"SnmpLens/pkg/snmp"
)

// Which versions of SNMP are off (design/snmp-versions.md). It is a field of the settings,
// shared by a team as they are, and it is asked again before anything is sent: what a
// target or a profile says does not matter, nor which window, tool or agent asks.

// versionsField are they in the document. Absent is every version allowed, and an empty
// list too: it says that somebody chose so (followVersions).
const versionsField = "snmpVersionsOff"

// sharesVersions is a server that has them followed.
const sharesVersions = settingsKey + "/" + versionsField

func versionsOffOf(d settingsDoc) snmp.Versions {
	var names []string
	field(d, &names, versionsField)
	return snmp.VersionsOf(names)
}

// versionRule is what an App knows of them.
type versionRule struct {
	mu sync.Mutex
	// off is what text, the settings read last, says.
	text string
	read bool
	off  snmp.Versions

	// telling has the supervision told one time after another, and told is what it was
	// told last.
	telling sync.Mutex
	told    snmp.Versions
}

// versionsOff are the versions that are off now. The settings are read again only when
// they changed. When they cannot be read, what they said last stands.
func (a *App) versionsOff() snmp.Versions {
	text, _, err := a.documents().get(settingsKey)
	r := &a.versions
	r.mu.Lock()
	defer r.mu.Unlock()
	if err != nil || r.read && text == r.text {
		return r.off
	}
	if d, err := settingsText(text); err == nil {
		r.off = versionsOffOf(d)
	}
	r.text, r.read = text, true
	return r.off
}

// followVersions has what is under way in a version that is off ended, and the supervision
// this window drives told: anew when it is not the one it was. It keeps them, for when
// there is no window. A service may have been told by another account of this computer:
// one whose settings say nothing of it allows nothing by merely opening.
func (a *App) followVersions(anew bool) error {
	if c, ok := a.snmpClient.(interface{ Enforce() }); ok {
		c.Enforce()
	}
	if a.host == nil || a.team != nil {
		return nil // a server follows its own settings
	}
	r := &a.versions
	r.telling.Lock()
	defer r.telling.Unlock()
	d, err := a.readSettings()
	if err != nil {
		return err
	}
	off := versionsOffOf(d)
	if !anew && r.told == off {
		return nil
	}
	if _, said := d[versionsField]; said || !a.drivingService() {
		if err := a.host.SetDisabledVersions(off.Names()); err != nil {
			logs.Errorf("the supervision could not be told which versions of SNMP are off: %v", err)
			return err
		}
	}
	r.told = off
	return nil
}

// neverLooser is the settings somebody writes whole, a backup's or the classic window's,
// which knows nothing of the versions: one that is off stays off. They are allowed again
// where that is chosen, and nowhere else.
func neverLooser(was, is string) string {
	before, err := settingsText(was)
	if err != nil {
		return is
	}
	d, err := settingsText(is)
	if err != nil {
		return is
	}
	stays := versionsOffOf(before) | versionsOffOf(d)
	if stays == versionsOffOf(d) {
		return is
	}
	if d.set(stays.Names(), versionsField) != nil {
		return is
	}
	out, err := json.Marshal(d)
	if err != nil {
		return is
	}
	return string(out)
}

// allowedOf leaves of some identifiers those that may be used, and says why none is left.
func (a *App) allowedOf(creds []snmp.DiscoveryCredential) ([]snmp.DiscoveryCredential, error) {
	off := a.versionsOff()
	out := slices.DeleteFunc(slices.Clone(creds), func(c snmp.DiscoveryCredential) bool { return off.Has(c.Version) })
	if len(out) == 0 && len(creds) > 0 {
		return nil, snmp.VersionDisabled{Version: creds[0].Version}
	}
	return out, nil
}

// SnmpVersionsOff are the versions of SNMP that are off, in their order.
func (l *Lifecycle) SnmpVersionsOff() []string { return l.a.versionsOff().Names() }

// SnmpVersionsRefused are those the supervision neither speaks nor hears: a service another
// account of this computer set up may have others than these settings.
func (l *Lifecycle) SnmpVersionsRefused() []string {
	off := l.a.versionsOff()
	if l.a.drivingService() {
		if its, err := l.a.host.DisabledVersions(); err == nil {
			off |= snmp.VersionsOf(its)
		}
	}
	return off.Names()
}

// CanLimitVersions says that they can be chosen where this window works: an earlier server
// would keep the choice and not follow it.
func (l *Lifecycle) CanLimitVersions() bool { return l.a.team == nil || l.a.team.keeps(sharesVersions) }

// checkVersions refuses to have a server keep what it would not follow.
func (a *App) checkVersions(was, is SnmpIdentifiers) error {
	if a.team != nil && !slices.Equal(was.VersionsOff, is.VersionsOff) && !a.team.keeps(sharesVersions) {
		return team.Earlier
	}
	return nil
}
