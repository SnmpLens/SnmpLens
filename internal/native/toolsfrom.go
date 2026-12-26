package native

import (
	"context"
	"errors"

	"gioui.org/layout"
	"gioui.org/widget"

	"SnmpLens/internal/app"
	"SnmpLens/internal/native/kit"
	"SnmpLens/internal/team"
)

// In a team's window the network tools leave from the server, which is where the devices
// are reached from, or from this computer when the person says so: what one of the two
// reaches and the other does not is often the answer. A window alone has nothing to choose.

// The computers they may leave from, in the order they are offered.
const (
	fromServer = iota
	fromHere
)

// toolsFrom is the choice, one for all of them.
type toolsFrom struct {
	pick kit.Select
	// known is what each of the two said of itself, and asked that it was.
	known [2]*app.ToolsComputer
	asked [2]bool
	// reached is whether a target is at the address last asked about, which a page asks at
	// every frame.
	reached struct {
		book    *app.TargetBook
		address string
		yes     bool
	}
}

// leaves is the computer they leave from now.
func (u *ui) leaves() int {
	if !u.team.now.Joined {
		return fromHere
	}
	return u.network.from.pick.Selected
}

func (u *ui) netTools() app.NetTools { return u.app.NetTools(u.leaves() == fromHere) }

// withFrom puts the choice after the first of a form's fields.
func (u *ui) withFrom(fields ...func(C) D) []func(C) D {
	if !u.team.now.Joined {
		return fields
	}
	tr := u.tr
	pick := u.toolSelect(tr.T("native.tools.from"), &u.network.from.pick, 150, tr.T("native.tools.server"), tr.T("native.tools.here"))
	return append([]func(C) D{fields[0], pick}, fields[1:]...)
}

// saysFrom adds, to what a tool found, where it left from. A window alone does not say.
func (u *ui) saysFrom(at int, facts ...func(C) D) []func(C) D {
	if !u.team.now.Joined {
		return facts
	}
	text := u.tr.T("native.tools.leftHere")
	if at == fromServer {
		text = u.tr.T("native.tools.leftServer")
	}
	return append(facts, u.th.Label(12, u.th.C.Muted, text).Layout)
}

// toolsComputer is what is known of the computer they leave from, which is asked once.
func (u *ui) toolsComputer() (c app.ToolsComputer, known bool) {
	f, at := &u.network.from, u.leaves()
	if c := f.known[at]; c != nil {
		return *c, true
	}
	if f.asked[at] || at == fromServer && u.away() {
		return c, false
	}
	f.asked[at] = true
	tools := u.netTools()
	go func() {
		c, err := tools.From(context.Background())
		u.m.post(func() {
			if errors.Is(err, team.Away) {
				f.asked[at] = false
				return
			}
			f.known[at] = &c
		})
	}()
	return c, false
}

// notFromServer says why this account may have nothing leave from the server for an address
// that is no target: "" when it may, or when it would leave from here.
func (u *ui) notFromServer() string {
	if u.leaves() == fromHere || u.operatesAll() {
		return ""
	}
	return u.tr.T("native.tools.notFromServer")
}

// notTo is the same of one address: whoever is here pings the devices they see. traced is
// for the way to it, on which are other people's devices.
func (u *ui) notTo(address string, traced bool) string {
	why := u.notFromServer()
	if why == "" || address == "" || traced && u.team.now.Scoped() {
		return why
	}
	r := &u.network.from.reached
	if book := u.network.book; r.book != book || r.address != address {
		r.book, r.address, r.yes = book, address, book.Reaches(address)
	}
	if r.yes {
		return ""
	}
	return u.tr.T("native.tools.targetsOnly")
}

// toolButton is what has a tool leave: off, with the reason, when it may not.
func (u *ui) toolButton(click *widget.Clickable, why string, b kit.ButtonStyle) layout.Widget {
	if why == "" {
		return b.Layout
	}
	return u.notFor(click, why, b.Off(true).Layout)
}
