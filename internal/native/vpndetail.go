package native

import (
	"net/netip"
	"strconv"
	"strings"

	"gioui.org/layout"
	"gioui.org/widget/material"

	"SnmpLens/internal/native/i18n"
	"SnmpLens/internal/native/icon"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/vpn"
)

// vpnFacts are the names of what a MIB has about a row.
var vpnFacts = map[vpn.What]struct{ key string }{
	vpn.LocalIdentity:      {key: "native.vpn.facts.localIdentity"},
	vpn.RemoteIdentity:     {key: "native.vpn.facts.remoteIdentity"},
	vpn.Mode:               {key: "native.vpn.facts.mode"},
	vpn.Authentication:     {key: "native.vpn.facts.authentication"},
	vpn.DHGroup:            {key: "native.vpn.facts.dhGroup"},
	vpn.Encryption:         {key: "native.vpn.facts.encryption"},
	vpn.Hash:               {key: "native.vpn.facts.hash"},
	vpn.Lifetime:           {key: "native.vpn.facts.lifetime"},
	vpn.LifeSize:           {key: "native.vpn.facts.lifeSize"},
	vpn.NextKeys:           {key: "native.vpn.facts.nextKeys"},
	vpn.Timeout:            {key: "native.vpn.facts.timeout"},
	vpn.Refreshes:          {key: "native.vpn.facts.refreshes"},
	vpn.Domain:             {key: "native.vpn.facts.domain"},
	vpn.KeyType:            {key: "native.vpn.facts.keyType"},
	vpn.Encapsulation:      {key: "native.vpn.facts.encapsulation"},
	vpn.CurrentSAs:         {key: "native.vpn.facts.currentSAs"},
	vpn.InDHGroup:          {key: "native.vpn.facts.inDHGroup"},
	vpn.InEncryption:       {key: "native.vpn.facts.inEncryption"},
	vpn.InAH:               {key: "native.vpn.facts.inAH"},
	vpn.InESP:              {key: "native.vpn.facts.inESP"},
	vpn.InCompression:      {key: "native.vpn.facts.inCompression"},
	vpn.OutDHGroup:         {key: "native.vpn.facts.outDHGroup"},
	vpn.OutEncryption:      {key: "native.vpn.facts.outEncryption"},
	vpn.OutAH:              {key: "native.vpn.facts.outAH"},
	vpn.OutESP:             {key: "native.vpn.facts.outESP"},
	vpn.OutCompression:     {key: "native.vpn.facts.outCompression"},
	vpn.InPackets:          {key: "native.vpn.facts.inPackets"},
	vpn.OutPackets:         {key: "native.vpn.facts.outPackets"},
	vpn.InDrops:            {key: "native.vpn.facts.inDrops"},
	vpn.OutDrops:           {key: "native.vpn.facts.outDrops"},
	vpn.InReplays:          {key: "native.vpn.facts.inReplays"},
	vpn.InAuthFailures:     {key: "native.vpn.facts.inAuthFailures"},
	vpn.InDecryptFailures:  {key: "native.vpn.facts.inDecryptFailures"},
	vpn.OutAuthFailures:    {key: "native.vpn.facts.outAuthFailures"},
	vpn.OutEncryptFailures: {key: "native.vpn.facts.outEncryptFailures"},
}

// vpnDetails is all a device says of a row, then of the tunnel and of the IKE SA
// it belongs to, each under its own name: a counter of the tunnel is never read
// as one of its SAs'.
func (u *ui) vpnDetails(gtx C, r vpnRow) D {
	p := &u.network.vpn
	th, tr := u.th, u.tr
	c := th.C
	p.pane.Axis = layout.Vertical
	parts := u.entrySection(r.Entry, r.of)
	for e, below := r.of.Entry(r.Parent), r.Entry; e != nil; e, below = r.of.Entry(e.Parent), e {
		if below.Kind == vpn.SA {
			parts = append(parts, u.note(tr.T("native.vpn.ofTunnel"), false))
		}
		parts = append(parts, u.entrySection(e, r.of)...)
	}
	return th.Card(gtx, 0, func(gtx C) D {
		gtx.Constraints.Min = gtx.Constraints.Max
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				return layout.Inset{Top: 10, Left: 14, Right: 8, Bottom: 6}.Layout(gtx, func(gtx C) D {
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						layout.Flexed(1, th.Label(13, c.TextLight, tr.T("native.vpn.saidBy", "device", u.anon.shownTarget(p.labels, r.device))).Layout),
						layout.Rigid(th.IconButton(&p.close, "x").Layout))
				})
			}),
			layout.Flexed(1, func(gtx C) D {
				list := material.List(th.Material(), &p.pane)
				return list.Layout(gtx, len(parts), func(gtx C, i int) D {
					return layout.Inset{Left: 14, Right: 14, Bottom: 8}.Layout(gtx, parts[i])
				})
			}))
	})
}

// entrySection is what a device says of one row, and by name what it does not.
func (u *ui) entrySection(e *vpn.Entry, of *vpn.Table) []layout.Widget {
	th, tr := u.th, u.tr
	c := th.C
	head := func(gtx C) D {
		word, col := u.stateWord(e)
		return layout.Inset{Top: 4}.Layout(gtx, func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx C) D { return icon.Layout(gtx, vpnIcon(e), 16, c.Accent) }),
				layout.Rigid(layout.Spacer{Width: 8}.Layout),
				layout.Flexed(1, th.Label(14, c.Text, u.entryKind(e)+" "+u.entryName(e)).Bold().Wrapped(2).Layout),
				layout.Rigid(layout.Spacer{Width: 8}.Layout),
				layout.Rigid(th.Label(13, col, word).Bold().Layout))
		})
	}
	var lines []fact
	var missing []string
	unnamed := false
	say := func(name, value string, given bool) {
		if given {
			lines = append(lines, fact{name, value})
		} else {
			missing = append(missing, name)
		}
	}
	say(tr.T("native.vpn.status"), e.Status.String(), e.Status.Given)
	unnamed = unnamed || e.Status.Given && e.Status.Name == ""
	end := func(a netip.Addr, port int) string {
		if !a.IsValid() {
			return ""
		}
		if port != 0 {
			return u.anon.shownAddr(a.String()) + " : " + strconv.Itoa(port)
		}
		return u.anon.shownAddr(a.String())
	}
	if e.Kind == vpn.SA {
		say(tr.T("native.vpn.protocol"), strings.ToUpper(cmpOr(e.Protocol.Name, e.Protocol.String())), e.Protocol.Given)
	} else {
		if e.Name != "" {
			lines = append(lines, fact{tr.T("native.vpn.number"), e.ID})
		}
		if !e.Dialup {
			say(tr.T("native.vpn.thisEnd"), end(e.Local, e.LocalPort), e.Local.IsValid())
		}
		say(tr.T("native.vpn.otherEnd"), end(e.Remote, e.RemotePort), e.Remote.IsValid())
	}
	if e.Kind == vpn.Tunnel {
		for _, s := range e.Selectors {
			lines = append(lines, fact{tr.T("native.vpn.networks"), selectorText(s, u.shownRange)})
		}
		if len(e.Selectors) == 0 {
			missing = append(missing, tr.T("native.vpn.networks"))
		}
	}
	if e.Kind != vpn.SA {
		say(tr.T("native.vpn.since"), duration(float64(e.Active)*100), e.Active >= 0)
		say(tr.T("native.vpn.in"), carried(e.In), e.In != nil)
		say(tr.T("native.vpn.out"), carried(e.Out), e.Out != nil)
	}
	for _, f := range e.Facts {
		say(tr.T(vpnFacts[f.What].key), u.factValue(f), f.Given)
		unnamed = unnamed || f.Given && f.What.Unit() == vpn.Named && f.What != vpn.Domain && isNumber(f.Text)
	}
	out := []layout.Widget{head, func(gtx C) D { return u.factLines(gtx, lines) }}
	switch silence(e) {
	case nothingIn:
		out = append(out, u.note(tr.T("native.vpn.nothingIn"), true))
	case nothingOut:
		out = append(out, u.note(tr.T("native.vpn.nothingOut"), true))
	case nothingAtAll:
		out = append(out, u.note(tr.T("native.vpn.nothingAtAll"), true))
	}
	if e.Kind == vpn.Tunnel && e.ParentID != "" && e.Parent == "" {
		out = append(out, u.note(tr.T("native.vpn.ikeGone", "id", e.ParentID), false))
	}
	for _, sa := range of.Children(e.Key) {
		if sa.Kind == vpn.SA {
			out = append(out, u.childLine(sa))
		}
	}
	if unnamed {
		out = append(out, u.note(tr.T("native.vpn.unnamed"), false))
	}
	if len(missing) > 0 {
		out = append(out, u.note(tr.T("native.vpn.notGiven", "list", strings.Join(missing, ", ")), false))
	}
	return out
}

// childLine is one of a tunnel's SAs.
func (u *ui) childLine(e *vpn.Entry) layout.Widget {
	th := u.th
	return func(gtx C) D {
		word, col := u.stateWord(e)
		return kit.Flow(gtx, 8,
			func(gtx C) D { return icon.Layout(gtx, vpnIcon(e), 13, th.C.Muted) },
			th.Label(13, th.C.TextLight, u.entryKind(e)).Layout,
			th.Code(13, th.C.Text, spi(e.SPI)).Layout,
			th.Label(13, col, word).Layout)
	}
}

// factValue is a fact as drawn: a limit of zero is a limit that is not set.
func (u *ui) factValue(f vpn.Fact) string {
	switch {
	case (f.What == vpn.Lifetime || f.What == vpn.LifeSize) && f.N == 0:
		return u.tr.T("native.vpn.noLimit")
	case f.What.Unit() == vpn.Seconds:
		return duration(float64(f.N) * 100)
	case f.What.Unit() == vpn.Octets:
		return octetsText(f.N)
	case f.What.Unit() == vpn.Number:
		return i18n.FormatNumber(u.tr.Locale(), float64(f.N))
	case f.What == vpn.LocalIdentity || f.What == vpn.RemoteIdentity:
		if _, err := netip.ParseAddr(f.Text); err == nil {
			return u.anon.shownAddr(f.Text)
		}
		return u.anon.shownHost(f.Text)
	case f.What == vpn.Domain:
		return u.anon.shownHost(f.Text)
	}
	return f.Text
}

// isNumber says that a word is a number its MIB has no name for.
func isNumber(s string) bool {
	_, err := strconv.ParseUint(s, 10, 64)
	return err == nil
}
