package native

import (
	"image/color"
	"slices"
	"strconv"
	"strings"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/widget"

	"SnmpLens/internal/native/icon"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/storage"
	"SnmpLens/pkg/topology"
)

// devicePick is the devices something is to be done for, chosen by the site, by the group
// or one at a time: a chip each, which leaves as it came.
type devicePick struct {
	chosen []deviceSet
	open   bool
	more   widget.Clickable
	find   widget.Editor
	clicks map[string]*widget.Clickable
}

// allDevices, freshDevices and mapDevices are the sets that are no group: every target,
// those not watched yet, and those of a map.
const allDevices, freshDevices, mapDevices = "all", "fresh", "map"

// deviceSet is what a chip stands for.
type deviceSet struct {
	key, name string
	devices   []string
	alone     bool // a device, which is not counted
}

// devices are all those chosen, each once.
func (p *devicePick) devices() []string {
	var out []string
	seen := map[string]bool{}
	for _, s := range p.chosen {
		for _, d := range s.devices {
			if !seen[d] {
				seen[d], out = true, append(out, d)
			}
		}
	}
	return out
}

// oneDevice is the chip of a device.
func (u *ui) oneDevice(address string) deviceSet {
	return deviceSet{key: "device " + address, name: u.deviceName(address), devices: []string{address}, alone: true}
}

// watchedNow says which devices something is read of.
func watchedNow(sessions []storage.Session) map[string]bool {
	out := map[string]bool{}
	for _, s := range sessions {
		for _, t := range s.Targets {
			out[t] = true
		}
	}
	return out
}

// groupSet begins the key of the set a group of targets is, its name after it.
const groupSet = "group "

// deviceSets are the chips there are to choose from: without a search what is not watched
// yet, everything, the sites, the groups and the kinds, with one what it finds.
func (u *ui) deviceSets(search string, watched map[string]bool) (sets []deviceSet, missing int) {
	book, tr := u.known.book, u.tr
	if book == nil {
		return nil, 0
	}
	targets, _ := enabledTargets(book)
	search = strings.ToLower(strings.TrimSpace(search))
	by := map[string]*deviceSet{}
	var sites, kinds, groups []*deviceSet
	add := func(to *[]*deviceSet, key, name, device string) {
		if by[key] == nil {
			by[key] = &deviceSet{key: key, name: name}
			*to = append(*to, by[key])
		}
		by[key].devices = append(by[key].devices, device)
	}
	var fresh, alone []string
	for _, t := range targets {
		where := u.watching.where[t]
		if where.site != "" {
			add(&sites, "site "+topology.SiteKey(where.site), tr.T("native.watch.set.site", "name", u.anon.shownText(where.site)), t)
		}
		if where.kind != "" {
			add(&kinds, "kind "+where.kind, tr.T(topoKindKey(where.kind)), t)
		}
		if where.group != "" {
			add(&groups, groupSet+where.group, tr.T("native.watch.set.group", "name", u.anon.shownText(where.group)), t)
		}
		if !watched[t] {
			fresh = append(fresh, t)
		}
		if search != "" && strings.Contains(strings.ToLower(u.deviceName(t)+"\n"+u.anon.shownAddr(t)), search) || search == "" && len(targets) <= watchFewDevices {
			alone = append(alone, t)
		}
	}
	named := func(a, b *deviceSet) int { return kit.NaturalCompare(a.name, b.name) }
	for _, list := range [][]*deviceSet{sites, groups, kinds} {
		slices.SortFunc(list, named)
		for _, s := range list {
			if len(s.devices) < len(targets) && strings.Contains(strings.ToLower(s.name), search) {
				sets = append(sets, *s)
			}
		}
	}
	if search == "" {
		first := []deviceSet{{key: allDevices, name: tr.T("native.watch.set.all"), devices: targets}}
		if len(fresh) > 0 && len(fresh) < len(targets) {
			first = append([]deviceSet{{key: freshDevices, name: tr.T("native.watch.set.fresh"), devices: fresh}}, first...)
		}
		sets = append(first, sets...)
	}
	slices.SortStableFunc(alone, func(a, b string) int { return kit.NaturalCompare(u.deviceName(a), u.deviceName(b)) })
	for i, t := range alone {
		if i == pickShown {
			missing = len(alone) - i
			break
		}
		sets = append(sets, u.oneDevice(t))
	}
	return slices.DeleteFunc(sets, func(s deviceSet) bool { return len(s.devices) == 0 }), missing
}

func (u *ui) devicePickView(gtx C, p *devicePick, watched map[string]bool) D {
	th, tr := u.th, u.tr
	if p.clicks == nil {
		p.clicks, p.find.SingleLine = map[string]*widget.Clickable{}, true
	}
	if p.more.Clicked(gtx) {
		p.open = !p.open
	}
	p.chosen = slices.DeleteFunc(p.chosen, func(s deviceSet) bool { return clickFor(p.clicks, "- "+s.key).Clicked(gtx) })
	label := func(s deviceSet) string {
		if s.alone {
			return s.name
		}
		return s.name + " · " + strconv.Itoa(len(s.devices))
	}
	var chips []func(C) D
	for _, s := range p.chosen {
		chips = append(chips, func(gtx C) D {
			return u.chip(gtx, clickFor(p.clicks, "- "+s.key), label(s), true, color.NRGBA{}, false, func(gtx C) D { return icon.Layout(gtx, "x", 12, th.C.Accent) })
		})
	}
	open := p.open || len(p.chosen) == 0
	if len(p.chosen) > 0 {
		chips = append(chips, th.Button(&p.more, kit.Ghost, tr.T("native.watch.set.more")).WithIcon("plus").Smaller().On(p.open).Layout)
	}
	rows := []layout.Widget{}
	if len(chips) > 0 {
		rows = append(rows, func(gtx C) D { return kit.Flow(gtx, 6, chips...) })
	}
	if open {
		rows = append(rows, func(gtx C) D {
			return th.Card(gtx, 10, func(gtx C) D {
				gtx.Constraints.Min.X = gtx.Constraints.Max.X
				sets, missing := u.deviceSets(p.find.Text(), watched)
				var offers []func(C) D
				for _, s := range sets {
					if slices.ContainsFunc(p.chosen, func(c deviceSet) bool { return c.key == s.key }) {
						continue
					}
					click := clickFor(p.clicks, "+ "+s.key)
					if click.Clicked(gtx) {
						p.chosen, p.open = append(p.chosen, s), p.open || len(p.chosen) == 0
						gtx.Execute(op.InvalidateCmd{})
					}
					offers = append(offers, func(gtx C) D { return u.chip(gtx, click, label(s), false, color.NRGBA{}, false, nil) })
				}
				if missing > 0 {
					offers = append(offers, th.Label(12, th.C.Muted, tr.T("native.pick.more", "count", missing)).Layout)
				}
				if len(offers) == 0 {
					offers = append(offers, th.Label(12, th.C.Muted, tr.T("common.noResults")).Layout)
				}
				return u.rows(gtx, 8, th.Field(&p.find, tr.T("native.watch.set.search")).WithIcon("search").Layout, func(gtx C) D { return kit.Flow(gtx, 6, offers...) })
			})
		})
	}
	return u.rows(gtx, 8, rows...)
}
