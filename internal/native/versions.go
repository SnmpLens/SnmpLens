package native

import (
	"slices"
	"strings"

	"gioui.org/layout"
	"gioui.org/widget"

	"SnmpLens/internal/app"
	"SnmpLens/internal/native/kit"
	"SnmpLens/internal/team"
	"SnmpLens/pkg/snmp"
	"SnmpLens/pkg/storage"
)

// The versions of SNMP that are off, in the window (design/snmp-versions.md). Go refuses
// them, whatever is asked and from where; what is here says so before anything is asked:
// a target that is not asked is no target that does not answer.

// versionsRead takes what the header read, before anything of the frame is drawn.
func (u *ui) versionsRead(f frame) {
	u.refuses = f.head.refused
	if u.off == f.head.off {
		return
	}
	u.off = f.head.off
	// What a test said of a version that was off is no answer of the device's.
	for a, c := range u.checks {
		if snmp.DisabledVersion(c.Error) != "" {
			delete(u.checks, a)
		}
	}
	u.targets.stale = true
}

// whyNot is what kept a device from being read, in this window's words when it is the
// version, and otherwise as it was said.
func (u *ui) whyNot(why string) string {
	if v := snmp.DisabledVersion(why); v != "" {
		return u.tr.T("native.versions.refused", "version", "SNMP"+v)
	}
	return u.anon.shownText(why)
}

// unasked says that a device was not asked, its version being off: it is not silent.
func unasked(why string) bool { return snmp.DisabledVersion(why) != "" }

// heldBoard says that nothing of a dashboard is read, the version of its sessions not
// being allowed.
func (u *ui) heldBoard(f frame) bool {
	sessions := make([]*storage.Session, len(f.board.sessions))
	for i := range sessions {
		sessions[i] = &f.board.sessions[i]
	}
	return heldAs(sessions, f.running, u.refuses) != ""
}

// silentWhy says that a device that was asked did not answer.
func silentWhy(why string) bool { return why != "" && !unasked(why) }

// refusedAs is some versions as one name: "SNMPv1/v2c", "" for none.
func refusedAs(v snmp.Versions) string {
	if v == 0 {
		return ""
	}
	return "SNMP" + strings.Join(v.Names(), "/")
}

// barred are the options of a list of versions that cannot be chosen, with why.
func (u *ui) barred(off snmp.Versions, names []string) map[int]string {
	var out map[int]string
	for i, v := range names {
		if off.Has(v) {
			if out == nil {
				out = map[int]string{}
			}
			out[i] = u.tr.T("native.versions.barred")
		}
	}
	return out
}

// versionList is a list of versions to choose from, but for those that are off.
func (u *ui) versionList(s *kit.Select, names []string) kit.SelectStyle {
	return u.th.Select(s, names...).Without(u.barred(u.off, names))
}

// versionChoice is the same side by side, which says why on hover.
func (u *ui) versionChoice(c *kit.Choice, names []string, off snmp.Versions) layout.Widget {
	choice := u.th.Segmented(c, names...).Without(u.barred(off, names))
	said := ""
	for _, v := range names {
		if off.Has(v) {
			said += ", SNMP" + v
		}
	}
	if said == "" {
		return choice.Layout
	}
	return u.notFor(c, u.tr.T("native.versions.barredTip", "versions", said[2:]), choice.Layout)
}

// allowed is a version to begin with: the one wanted, or the first of the names that may
// be used. With none it is the one wanted all the same, which says that it is off.
func allowed(off snmp.Versions, wanted string, names ...string) string {
	if !off.Has(wanted) {
		return wanted
	}
	for _, v := range names {
		if !off.Has(v) {
			return v
		}
	}
	return wanted
}

// versionsOff are those of the section's boxes that are not ticked.
func (s *snmpForm) versionsOff() snmp.Versions {
	var off []string
	for i, v := range snmp.VersionNames {
		if !s.versions[i].Value {
			off = append(off, v)
		}
	}
	return snmp.VersionsOf(off)
}

// heldTargets is how many of the targets in use would no longer be asked, with the
// profiles as the section gives them.
func (s *snmpForm) heldTargets(off snmp.Versions, byDefault string) int {
	n := 0
	for _, t := range s.targets {
		if !t.Enabled {
			continue
		}
		version := byDefault
		if r := s.find(s.assigned[t.Address]); r != nil {
			version = r.p.Version
		} else if a := s.book.Access(t.Address); a.Ref == "" {
			version = a.Version // its own
		}
		if off.Has(version) {
			n++
		}
	}
	return n
}

// versionsBlock is which versions are allowed, and what a choice comes to before it is
// saved.
func (u *ui) versionsBlock(f frame) layout.Widget {
	s := &u.settings.snmp
	th, tr := u.th, u.tr
	return func(gtx C) D {
		boxes := make([]func(C) D, len(snmp.VersionNames))
		for i, v := range snmp.VersionNames {
			box := th.Checkbox(&s.versions[i], "SNMP"+v)
			boxes[i] = box.Layout
			if !s.canLimit {
				boxes[i] = u.notFor(&s.versions[i], u.reason(team.Earlier), box.Off(true).Layout)
			}
		}
		rows := []layout.Widget{func(gtx C) D { return kit.Flow(gtx, 24, boxes...) }}
		off := s.versionsOff()
		if off.All() {
			rows = append(rows, u.problemLine(problem{text: tr.T("native.versions.none"), bad: true}))
		} else if off != 0 {
			if n := s.heldTargets(off, f.head.version); n > 0 {
				rows = append(rows, u.note(tr.T("native.versions.targetsHeld", "count", n), true))
			}
		}
		held := 0
		for i := range f.monitor {
			if m := &f.monitor[i]; f.running[m.ID] && off.Has(m.SnmpVersion) {
				held++
			}
		}
		if held > 0 {
			rows = append(rows, u.note(tr.T("native.versions.sessionsHeld", "count", held), true))
		}
		return u.block(gtx, tr.T("native.versions.title"), tr.T("native.versions.hint"), rows...)
	}
}

// loadVersions puts what is allowed in the section's boxes.
func (s *snmpForm) loadVersions(ids app.SnmpIdentifiers) {
	off := snmp.VersionsOf(ids.VersionsOff)
	for i, v := range snmp.VersionNames {
		s.versions[i] = widget.Bool{Value: !off.Has(v)}
	}
}

// heldVersion is the version a target would be asked in when it is off, "" for one that
// may be asked.
func (u *ui) heldVersion(address string) string { return u.targets.held[address] }

// findHeld works out which targets those are.
func (u *ui) findHeld() {
	d := &u.targets
	d.held = nil
	if u.off == 0 {
		return
	}
	d.held = map[string]string{}
	for _, t := range d.book.List {
		if v := d.book.Access(t.Address).Version; u.off.Has(v) {
			d.held[t.Address] = v
		}
	}
}

// mayAsk leaves of some targets those whose version may be spoken.
func (u *ui) mayAsk(addresses []string) []string {
	if len(u.targets.held) == 0 {
		return addresses
	}
	return slices.DeleteFunc(slices.Clone(addresses), func(a string) bool { return u.heldVersion(a) != "" })
}
