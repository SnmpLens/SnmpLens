package native

import (
	"context"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"

	"gioui.org/widget"

	"SnmpLens/internal/app"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/routes"
)

// The Network tab's Routes: the routing tables of the devices chosen, whole, and
// which route of each takes an address (design/routes.md). Read when asked, and
// kept nowhere. This window's alone.

// routesAtOnce is how many devices are read side by side.
const routesAtOnce = 8

type routesPage struct {
	init            bool
	book            *app.TargetBook
	targets         []string
	labels          map[string]string
	pick            targetPick
	run, again, csv widget.Clickable

	// devices are those read or being read, in the targets' order; left is how
	// many are, and cancel gives them up.
	devices []*routesOf
	left    int
	cancel  context.CancelFunc
	// only is the device shown alone, "" for all of them.
	only  string
	chips map[string]*widget.Clickable

	// find is the address looked for, onlyHits leaving the routes that take it
	// alone, and origin the protocol shown among origins.
	find     widget.Editor
	onlyHits widget.Bool
	origin   kit.Select
	origins  []routes.Proto

	table   kit.Table
	changed int
	made    routesMade
	found   routesFound
	version int
}

// routesOf is a device's routes, and where their reading is.
type routesOf struct {
	device  string
	reading bool
	// count is how many are read so far.
	count int
	table *routes.Table
	// failed is why the last reading did not end, stopped that it was given up.
	failed  string
	stopped bool
	at      time.Time
}

// routesMade is what the rows shown were found from.
type routesMade struct {
	changed  int
	only     string
	address  string
	onlyHits bool
	origin   routes.Proto
}

// routesFound is what the page shows: the rows, how many routes the devices
// shown have, and what is to say of the address looked for.
type routesFound struct {
	rows  []routeRow
	total int
	// address is the one looked for, not valid when there is none; owners are the
	// devices it belongs to, and without those that have no route to it.
	address netip.Addr
	owners  []string
	without []string
	// systems and unused say that a route has an autonomous system, or is not in
	// use: each has a column only then.
	systems, unused bool
}

// routeRow is a route of a device: via are the devices its next hop is an
// address of, and hit says that it takes the address looked for.
type routeRow struct {
	device string
	*routes.Route
	via []string
	hit bool
}

func (p *routesPage) ensure() {
	if p.init {
		return
	}
	p.init = true
	p.pick.every = true
	p.onlyHits.Value = true
	p.find.SingleLine = true
	p.chips = map[string]*widget.Clickable{}
}

func (u *ui) routesUpdate(gtx C, book *app.TargetBook) {
	p := &u.network.routes
	p.ensure()
	p.book = book
	p.targets, p.labels = enabledTargets(book)
	p.pick.read(gtx, book, p.targets, p.left > 0)
	if p.run.Clicked(gtx) {
		if p.left > 0 {
			p.cancel()
		} else if chosen := p.pick.list(p.targets); len(chosen) > 0 {
			p.devices, p.only = p.among(chosen), ""
			u.readRoutes(p.devices)
		}
	}
	if p.again.Clicked(gtx) && p.left == 0 {
		u.readRoutes(p.shown())
	}
	for _, d := range p.devices {
		if clickOf(p.chips, d.device).Clicked(gtx) {
			if p.only == d.device {
				p.only = ""
			} else {
				p.only = d.device
			}
		}
	}
	submitted(gtx, &p.find)
	p.onlyHits.Update(gtx)
	p.look()
	if p.csv.Clicked(gtx) {
		u.saveRoutes()
	}
}

// among are the devices to read: what one read before said stays on screen until
// it answers again.
func (p *routesPage) among(chosen []string) []*routesOf {
	out := make([]*routesOf, len(chosen))
	for i, device := range chosen {
		if at := slices.IndexFunc(p.devices, func(d *routesOf) bool { return d.device == device }); at >= 0 {
			out[i] = p.devices[at]
		} else {
			out[i] = &routesOf{device: device}
		}
	}
	return out
}

// shown are the devices whose routes are on screen.
func (p *routesPage) shown() []*routesOf {
	if p.only == "" {
		return p.devices
	}
	var out []*routesOf
	for _, d := range p.devices {
		if d.device == p.only {
			out = append(out, d)
		}
	}
	return out
}

// readRoutes reads the devices given, a few at once. Given up, each keeps what
// it had said.
func (u *ui) readRoutes(devices []*routesOf) {
	p := &u.network.routes
	ctx, cancel := context.WithCancel(context.Background())
	p.cancel, p.left = cancel, len(devices)
	p.changed++
	slots, src := make(chan struct{}, routesAtOnce), u.app
	for _, d := range devices {
		d.reading, d.count, d.failed, d.stopped = true, 0, "", false
		device := d.device
		go func() {
			var t *routes.Table
			var err error
			select {
			case slots <- struct{}{}:
				t, err = src.ReadRoutes(ctx, device, func(read int) {
					u.m.post(func() { d.count = read })
				})
				<-slots
			case <-ctx.Done():
				err = ctx.Err()
			}
			at, stopped := time.Now(), ctx.Err() != nil
			u.m.post(func() {
				d.reading, d.stopped = false, stopped && err != nil
				if err != nil && !d.stopped {
					d.failed = err.Error()
				}
				// What was read before it failed is worth more than nothing, and
				// less than the whole of what was read before.
				if t != nil && (err == nil || len(t.Routes) > 0 && d.table == nil) {
					d.table, d.at = t, at
				}
				p.changed++
				if p.left--; p.left == 0 {
					cancel()
				}
			})
		}()
	}
}

// originChosen is the protocol shown, 0 for all.
func (p *routesPage) originChosen() routes.Proto {
	if i := p.origin.Selected - 1; i >= 0 && i < len(p.origins) {
		return p.origins[i]
	}
	return 0
}

// look finds the rows to show, when what they come from changed.
func (p *routesPage) look() {
	chosen := p.originChosen()
	now := routesMade{changed: p.changed, only: p.only, address: strings.TrimSpace(p.find.Text()), onlyHits: p.onlyHits.Value, origin: chosen}
	if now == p.made {
		return
	}
	if now.changed != p.made.changed {
		p.origins = p.origins[:0]
		for _, d := range p.devices {
			if d.table == nil {
				continue
			}
			for _, r := range d.table.Routes {
				if !slices.Contains(p.origins, r.Proto) {
					p.origins = append(p.origins, r.Proto)
				}
			}
		}
		slices.Sort(p.origins)
		// The one chosen may have another place, or none any more.
		p.origin.Selected = slices.Index(p.origins, chosen) + 1
		now.origin = p.originChosen()
	}
	p.made = now
	p.found = findRoutes(p.devices, p.shown(), now)
	p.version++
}

// findRoutes are the rows of the devices shown. all of them say whose address a
// next hop is.
func findRoutes(all, shown []*routesOf, by routesMade) routesFound {
	owners := routes.Owners{}
	for _, d := range all {
		if d.table != nil {
			owners.Know(d.device, d.table.Addresses...)
		} else {
			owners.Know(d.device)
		}
	}
	var out routesFound
	if a, err := netip.ParseAddr(by.address); err == nil {
		out.address = a.Unmap().WithZone("")
		out.owners = owners.Of(out.address)
	}
	for _, d := range shown {
		if d.table == nil {
			continue
		}
		var takes []int
		if out.address.IsValid() {
			if takes = d.table.Lookup(out.address); len(takes) == 0 && len(d.table.Routes) > 0 && !d.table.Owns(out.address) {
				out.without = append(out.without, d.device)
			}
		}
		out.total += len(d.table.Routes)
		for i := range d.table.Routes {
			r := &d.table.Routes[i]
			hit := slices.Contains(takes, i)
			if out.address.IsValid() && by.onlyHits && !hit || by.origin != 0 && r.Proto != by.origin {
				continue
			}
			out.systems, out.unused = out.systems || r.AS != 0, out.unused || !r.Active
			out.rows = append(out.rows, routeRow{device: d.device, Route: r, via: owners.Of(r.NextHop), hit: hit})
		}
	}
	return out
}

// originName is how a route came to be there.
func (u *ui) originName(p routes.Proto) string {
	switch p {
	case routes.ProtoOther:
		return u.tr.T("native.routes.originOther")
	case routes.ProtoLocal:
		return u.tr.T("native.routes.originLocal")
	case routes.ProtoStatic:
		return u.tr.T("native.routes.originStatic")
	case 0:
		return "—"
	}
	if name := p.String(); name != "" {
		return name
	}
	return strconv.Itoa(int(p))
}

// The kinds of a route, as a file names them.
var routeKinds = map[routes.Kind]string{routes.Via: "via", routes.Direct: "direct", routes.Reject: "reject", routes.Blackhole: "blackhole"}

// saveRoutes writes the rows shown as CSV, in the order they are shown.
func (u *ui) saveRoutes() {
	p := &u.network.routes
	hop := func(a netip.Addr) string {
		if !a.IsValid() {
			return ""
		}
		return a.String()
	}
	known := func(n int64) string {
		if n < 0 {
			return ""
		}
		return strconv.FormatInt(n, 10)
	}
	lines := []string{"device,label,destination,type,nextHop,nextHopDevice,interface,ifIndex,origin,metric,age(s),as,active"}
	for _, i := range p.table.Rows() {
		if i >= len(p.found.rows) {
			continue
		}
		r := p.found.rows[i]
		via := make([]string, len(r.via))
		for j, d := range r.via {
			via[j] = cmpOr(p.labels[d], d)
		}
		as := ""
		if r.AS != 0 {
			as = strconv.FormatUint(uint64(r.AS), 10)
		}
		lines = append(lines, csvRow(r.device, p.labels[r.device], r.Dest.String(), routeKinds[r.Kind], hop(r.NextHop), strings.Join(via, " "),
			r.Port, strconv.Itoa(r.IfIndex), u.originName(r.Proto), known(int64(r.Metric)), known(r.Age), as, strconv.FormatBool(r.Active)))
	}
	u.saveExport(export{name: "routes-" + fileStamp(time.Now()) + ".csv", filter: csvFilter, data: []byte(strings.Join(lines, "\n"))})
}
