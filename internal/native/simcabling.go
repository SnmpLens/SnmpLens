package native

import (
	"image"
	"slices"
	"strconv"

	"gioui.org/layout"
	"gioui.org/widget"

	"SnmpLens/internal/app"
	"SnmpLens/internal/native/icon"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/simulator"
)

// CablingPanel.svelte: the cables between the simulated devices, each
// unplugged from its row, and a new one plugged from a port of one device
// to a free port of another.

type cableForm struct {
	devA, devB, portA, portB kit.Select
	connect                  widget.Clickable
	unplug                   map[string]*widget.Clickable
	busy                     bool
	// ports are each device's, by portsKey: read again when its model or
	// its parameters change.
	ports   map[string][]simulator.Port
	loading map[string]bool
}

// portsKey is portsKey: a device's ports depend on its model and its
// parameters.
func portsKey(d app.SimulatedDevice) string {
	keys := make([]string, 0, len(d.Params))
	for k := range d.Params {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	key := d.ID + "|" + d.Model
	for _, k := range keys {
		key += "|" + k + "=" + strconv.Itoa(d.Params[k])
	}
	return key
}

// portOrder is portOrder: names compared with their numbers as numbers,
// Gi1/0/2 before Gi1/0/10.
func portOrder(a, b string) int { return naturalCompare(a, b) }

// naturalCompare compares two strings with the runs of digits in them read
// as numbers, as localeCompare with numeric does.
func naturalCompare(a, b string) int {
	for a != "" && b != "" {
		da, db := digitsAt(a), digitsAt(b)
		if da > 0 && db > 0 {
			na, nb := trimZeros(a[:da]), trimZeros(b[:db])
			if len(na) != len(nb) {
				return len(na) - len(nb)
			}
			if na != nb {
				if na < nb {
					return -1
				}
				return 1
			}
			a, b = a[da:], b[db:]
			continue
		}
		if a[0] != b[0] {
			if a[0] < b[0] {
				return -1
			}
			return 1
		}
		a, b = a[1:], b[1:]
	}
	return len(a) - len(b)
}

func digitsAt(s string) int {
	n := 0
	for n < len(s) && s[n] >= '0' && s[n] <= '9' {
		n++
	}
	return n
}

func trimZeros(s string) string {
	for len(s) > 1 && s[0] == '0' {
		s = s[1:]
	}
	return s
}

type cableEnd struct {
	id, name, port string
	order          int
}

type cableRow struct {
	id   string
	a, b cableEnd
}

// cableRows is cableRows: each cable between two listed devices, the end
// listed first on the left, in the devices' order then the ports'.
func cableRows(links []simulator.Link, devices []app.SimulatedDevice) []cableRow {
	at := map[string]int{}
	for i, d := range devices {
		at[d.ID] = i
	}
	var rows []cableRow
	for _, l := range links {
		ia, okA := at[l.A.Device]
		ib, okB := at[l.B.Device]
		if !okA || !okB {
			continue
		}
		a := cableEnd{id: l.A.Device, name: devices[ia].Name, port: l.A.Port, order: ia}
		b := cableEnd{id: l.B.Device, name: devices[ib].Name, port: l.B.Port, order: ib}
		if b.order < a.order {
			a, b = b, a
		}
		rows = append(rows, cableRow{id: l.ID, a: a, b: b})
	}
	slices.SortStableFunc(rows, func(x, y cableRow) int {
		if x.a.order != y.a.order {
			return x.a.order - y.a.order
		}
		if c := portOrder(x.a.port, y.a.port); c != 0 {
			return c
		}
		return x.b.order - y.b.order
	})
	return rows
}

// freePorts is freePorts: a device's ports no cable is in.
func freePorts(ports []simulator.Port, links []simulator.Link, id string) []simulator.Port {
	used := map[string]bool{}
	for _, l := range links {
		if l.A.Device == id {
			used[l.A.Port] = true
		}
		if l.B.Device == id {
			used[l.B.Port] = true
		}
	}
	var out []simulator.Port
	for _, p := range ports {
		if !used[p.Name] {
			out = append(out, p)
		}
	}
	return out
}

// cableChoice is what the pickers have chosen: a device and a free port of
// it at each end, "" where nothing is.
func (u *ui) cableChoice() (a, b simulator.LinkEnd, aPorts, bPorts []simulator.Port) {
	d := &u.sim
	f := &d.cable
	end := func(dev, port *kit.Select, other string) (simulator.LinkEnd, []simulator.Port) {
		choices := u.cableDevices(other)
		if dev.Selected == 0 || dev.Selected > len(choices) {
			return simulator.LinkEnd{}, nil
		}
		x := choices[dev.Selected-1]
		ports := freePorts(f.ports[portsKey(x)], d.links, x.ID)
		e := simulator.LinkEnd{Device: x.ID}
		if port.Selected > 0 && port.Selected <= len(ports) {
			e.Port = ports[port.Selected-1].Name
		}
		return e, ports
	}
	a, aPorts = end(&f.devA, &f.portA, "")
	b, bPorts = end(&f.devB, &f.portB, a.Device)
	return a, b, aPorts, bPorts
}

// cableDevices are the devices one end may be: any but the other end's.
func (u *ui) cableDevices(other string) []app.SimulatedDevice {
	var out []app.SimulatedDevice
	for _, x := range u.sim.devices {
		if x.ID != other {
			out = append(out, x)
		}
	}
	return out
}

func (u *ui) updateCabling(gtx C) {
	d := &u.sim
	f := &d.cable
	src := u.app
	if f.unplug == nil {
		f.unplug, f.loading = map[string]*widget.Clickable{}, map[string]bool{}
	}
	a, _, _, _ := u.cableChoice()
	if f.devA.Update(gtx, len(d.devices)+1) {
		f.portA.Selected, f.devB.Selected, f.portB.Selected = 0, 0, 0
	}
	if f.devB.Update(gtx, len(u.cableDevices(a.Device))+1) {
		f.portB.Selected = 0
	}
	a, b, aPorts, bPorts := u.cableChoice()
	f.portA.Update(gtx, len(aPorts)+1)
	f.portB.Update(gtx, len(bPorts)+1)
	for _, id := range []string{a.Device, b.Device} {
		dev, ok := d.device(id)
		if !ok {
			continue
		}
		key := portsKey(dev)
		if f.ports[key] != nil || f.loading[key] {
			continue
		}
		f.loading[key] = true
		gen := d.gen
		go func() {
			ports, err := src.SimulatorPorts(id)
			if err != nil {
				u.m.tell(plainError(err), kit.StateBad)
			}
			slices.SortStableFunc(ports, func(x, y simulator.Port) int { return portOrder(x.Name, y.Name) })
			u.m.post(func() {
				if d.gen != gen {
					return
				}
				delete(f.loading, key)
				if err == nil {
					f.ports[key] = ports
				}
			})
		}()
	}
	a, b, _, _ = u.cableChoice()
	ready := a.Device != "" && a.Port != "" && b.Device != "" && b.Port != "" && a.Device != b.Device
	if f.connect.Clicked(gtx) && ready && !f.busy {
		f.busy = true
		link, gen := simulator.Link{A: a, B: b}, d.gen
		nameA, nameB := deviceName(d.devices, a.Device), deviceName(d.devices, b.Device)
		go func() {
			_, err := src.SimulatorConnect(link)
			if err != nil {
				u.m.tell(plainError(err), kit.StateBad)
			} else {
				u.m.tell(message{key: "simulator.cabling.connected",
					args: []any{"a", nameA, "aPort", a.Port, "b", nameB, "bPort", b.Port}}, kit.StateGood)
			}
			u.m.post(func() {
				if d.gen != gen {
					return
				}
				f.busy = false
				if err == nil {
					f.portA.Selected, f.devB.Selected, f.portB.Selected = 0, 0, 0
				}
				u.readSimulator(false)
			})
		}()
	}
	for id, click := range f.unplug {
		if click.Clicked(gtx) && !f.busy {
			f.busy = true
			gen := d.gen
			go func() {
				if err := src.SimulatorDisconnect(id); err != nil {
					u.m.tell(plainError(err), kit.StateBad)
				}
				u.m.post(func() {
					if d.gen == gen {
						f.busy = false
						u.readSimulator(false)
					}
				})
			}()
		}
	}
}

func deviceName(devices []app.SimulatedDevice, id string) string {
	if i := slices.IndexFunc(devices, func(d app.SimulatedDevice) bool { return d.ID == id }); i >= 0 {
		return devices[i].Name
	}
	return id
}

// cablingView is the section under the devices.
func (u *ui) cablingView(gtx C) D {
	d := &u.sim
	f := &d.cable
	th, tr := u.th, u.tr
	c := th.C
	rows := []layout.Widget{
		u.categoryTitle("plug", tr.T("simulator.cabling.title")),
		u.sub(tr.T("simulator.cabling.hint")),
	}
	// The cables of a network are as many as its devices, and its map shows them.
	in := make(map[string]string, len(d.devices))
	for _, x := range d.devices {
		in[x.ID] = x.Network
	}
	links := slices.DeleteFunc(slices.Clone(d.links), func(l simulator.Link) bool {
		return in[l.A.Device] != "" && in[l.A.Device] == in[l.B.Device]
	})
	cables := cableRows(links, d.devices)
	if n := len(d.links) - len(links); n > 0 {
		rows = append(rows, th.Label(12, c.Muted, tr.T("native.simnet.cables", "count", n)).Wrapped(2).Layout)
	} else if len(cables) == 0 {
		rows = append(rows, th.Label(13, c.Muted, tr.T("simulator.cabling.none")).Layout)
	}
	end := func(e cableEnd) layout.Widget {
		return func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(th.Label(13, c.Text, e.name).Medium().Layout),
				layout.Rigid(layout.Spacer{Width: 6}.Layout),
				layout.Rigid(th.Code(12, c.OID, e.port).Layout),
			)
		}
	}
	wire := func(gtx C) D {
		w := gtx.Dp(28)
		kit.Fill(gtx, c.Border, image.Rect(0, gtx.Dp(8), w, gtx.Dp(10)), 0)
		return D{Size: image.Pt(w, gtx.Dp(18))}
	}
	for _, r := range cables {
		click := f.unplug[r.id]
		if click == nil {
			click = new(widget.Clickable)
			f.unplug[r.id] = click
		}
		rows = append(rows, func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(end(r.a)),
				layout.Rigid(layout.Spacer{Width: 8}.Layout),
				layout.Rigid(wire),
				layout.Rigid(layout.Spacer{Width: 8}.Layout),
				layout.Flexed(1, end(r.b)),
				layout.Rigid(u.called("common.remove", th.IconButton(click, "x").Off(f.busy).Layout)),
			)
		})
	}
	a, _, aPorts, bPorts := u.cableChoice()
	devices := func(other string) []string {
		out := []string{tr.T("simulator.cabling.chooseDevice")}
		for _, x := range u.cableDevices(other) {
			out = append(out, x.Name)
		}
		return out
	}
	ports := func(list []simulator.Port) []string {
		out := []string{tr.T("simulator.cabling.choosePort")}
		for _, p := range list {
			label := p.Name
			if p.Descr != "" && p.Descr != p.Name {
				label += " — " + p.Descr
			}
			out = append(out, label)
		}
		return out
	}
	_, b, _, _ := u.cableChoice()
	ready := a.Device != "" && a.Port != "" && b.Device != "" && b.Port != ""
	picker := func(dev, port *kit.Select, other string, list []simulator.Port, chosen bool) func(C) D {
		return func(gtx C) D {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(th.Select(dev, devices(other)...).Wide(200).Off(f.busy).Called(tr.T("native.routes.device")).Layout),
				layout.Rigid(layout.Spacer{Height: 6}.Layout),
				layout.Rigid(th.Select(port, ports(list)...).Wide(200).Off(f.busy || !chosen).Called(tr.T("portmap.col.port")).Layout),
			)
		}
	}
	rows = append(rows, func(gtx C) D {
		return kit.Flow(gtx, 10,
			picker(&f.devA, &f.portA, "", aPorts, a.Device != ""),
			func(gtx C) D { return layout.Inset{Top: 8}.Layout(gtx, wire) },
			picker(&f.devB, &f.portB, a.Device, bPorts, b.Device != ""),
			func(gtx C) D {
				return th.Button(&f.connect, kit.Primary, tr.T("simulator.cabling.connect")).WithIcon("plug").Smaller().
					Off(f.busy || !ready).Layout(gtx)
			},
		)
	})
	return u.rows(gtx, 8, rows...)
}

// categoryTitle is .category-title: an icon and a word in capitals.
func (u *ui) categoryTitle(glyph, s string) layout.Widget {
	c := u.th.C
	return func(gtx C) D {
		return layout.Inset{Top: 6}.Layout(gtx, func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx C) D { return icon.Layout(gtx, glyph, 14, c.Muted) }),
				layout.Rigid(layout.Spacer{Width: 6}.Layout),
				layout.Rigid(u.grpHead(s)),
			)
		})
	}
}
