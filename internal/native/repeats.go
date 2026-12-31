package native

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/widget"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/app"
	"SnmpLens/internal/native/kit"
	"SnmpLens/internal/team"
	"SnmpLens/pkg/scanplan"
	"SnmpLens/pkg/snmp"
)

// The discoveries that are done again and again, on the discovery's own page: the form that
// has a scan repeated, what is repeated, and the devices found that wait for somebody.

// repeatSource is what does them: this application, or the server it works on.
type repeatSource interface {
	Repeats(ctx context.Context, seen uint64) (app.Repeats, error)
	SaveRepeat(was, is scanplan.Plan) (scanplan.Plan, error)
	RemoveRepeat(id string) error
	RunRepeat(id string) error
	StopRepeat(id string) error
	IgnoreFound(of []scanplan.Key, ignored bool) error
}

type repeatsPage struct {
	// of is the server they are of, "" for this application.
	of     string
	now    app.Repeats
	known  bool
	failed string
	// earlier says that the server is of a version that repeats nothing.
	earlier bool
	// asking is the question under way, nil when there is none.
	asking *repeatsQuestion
	at     time.Time

	create widget.Clickable
	list   widget.List
	addAll widget.Clickable
	// ignored shows the devices somebody has ignored.
	ignored widget.Bool
	rows    map[string]*repeatRow
	found   map[scanplan.Key]*foundRow

	form *repeatForm
	// asked is the plan somebody wants to take away, and history the one whose runs are
	// shown.
	asked   *repeatAsked
	history *repeatHistory
}

// repeatRow is what is pressed on a plan, and foundRow on a device found.
type repeatRow struct {
	on                      widget.Bool
	run, runs, edit, remove barButton
}

type foundRow struct{ sheet, add, ignore widget.Clickable }

type repeatAsked struct {
	id, name string
	dlg      kit.Dialog
	yes, no  widget.Clickable
}

type repeatHistory struct {
	id    string
	dlg   kit.Dialog
	table kit.Table
	close widget.Clickable
}

// repeatForm is the dialog that has a scan repeated, or changes how one is.
type repeatForm struct {
	was         scanplan.Plan
	dlg         kit.Dialog
	list        widget.List
	name, cidr  widget.Editor
	asks        map[string]*widget.Bool
	timeout     kit.Select
	timeouts    []int
	when        kit.Select
	at          widget.Editor
	add         kit.Choice
	group       kit.Select
	groups      []app.TargetGroup
	once        widget.Bool // scan now as well
	save, close widget.Clickable
	busy        bool
	problem     string
	// size is how many addresses sized is, 0 for what is no network.
	sized string
	size  int
}

// everies are when a scan may be done, as the form lists them: each number of hours, each
// day, then a day of the week.
func everies() []scanplan.When {
	var out []scanplan.When
	for _, h := range scanplan.Hours {
		out = append(out, scanplan.When{Every: h})
	}
	for day := range 8 {
		out = append(out, scanplan.When{Day: day})
	}
	return out
}

// modal says that a dialog of theirs is over the page.
func (p *repeatsPage) modal() bool { return p.form != nil || p.asked != nil || p.history != nil }

func (p *repeatsPage) escape() {
	switch {
	case p.form != nil && !p.form.busy:
		p.form = nil
	case p.asked != nil:
		p.asked = nil
	case p.history != nil:
		p.history = nil
	}
}

// repeatsHere says whether whoever is here may see and change them: they ask addresses that
// are no target, which a server lets its administrators do.
func (u *ui) repeatsHere() bool { return u.may(accounts.Admin) }

// repeatsUpdate reads what was pressed, and asks where they stand.
func (u *ui) repeatsUpdate(gtx C) {
	p := &u.network.repeats
	if of := u.team.now.Address; p.rows == nil || p.of != of || !u.repeatsHere() && (p.known || p.asking != nil) {
		*p = repeatsPage{of: of, rows: map[string]*repeatRow{}, found: map[scanplan.Key]*foundRow{}}
		p.list.Axis = layout.Vertical
	}
	if !u.repeatsHere() {
		return
	}
	if p.create.Clicked(gtx) {
		u.openRepeat(nil)
	}
	u.repeatRows(gtx)
	u.foundRows(gtx)
	u.repeatFormUpdate(gtx)
	if a := p.asked; a != nil {
		switch {
		case a.dlg.Dismissed(gtx) || a.no.Clicked(gtx):
			p.asked = nil
		case a.yes.Clicked(gtx):
			p.asked = nil
			u.repeatDo(func(s repeatSource) error { return s.RemoveRepeat(a.id) })
		}
	}
	if h := p.history; h != nil && (h.dlg.Dismissed(gtx) || h.close.Clicked(gtx)) {
		p.history = nil
	}

	often := 3 * time.Second
	switch {
	case p.earlier:
		often = time.Minute
	case p.now.Going != nil:
		often = time.Second
	}
	switch due := p.at.Add(often); {
	case p.asking != nil || u.away():
	case gtx.Now.Before(due):
		gtx.Execute(op.InvalidateCmd{At: due})
	default:
		u.askRepeats(gtx.Now)
	}
}

// repeatsQuestion is a question where they stand, and the revision that was known.
type repeatsQuestion struct{ seen uint64 }

// askRepeats asks where they stand: all of it when something changed since.
func (u *ui) askRepeats(now time.Time) {
	p := &u.network.repeats
	ask := &repeatsQuestion{seen: p.now.Rev}
	p.asking, p.at = ask, now
	src := repeatSource(u.app)
	go func() {
		is, err := src.Repeats(context.Background(), ask.seen)
		u.m.post(func() {
			if p.asking != ask {
				return // asked at another server, or in the name of somebody who no longer may
			}
			p.asking = nil
			if p.earlier = errors.Is(err, team.Earlier); p.earlier {
				return
			}
			if err != nil {
				p.failed = u.reason(err)
				return
			}
			if p.known && is.Rev == ask.seen {
				is.Plans, is.Found = p.now.Plans, p.now.Found
			}
			p.now, p.known, p.failed = is, true, ""
		})
	}()
}

// repeatDo has something done of them, then asks where they stand.
func (u *ui) repeatDo(do func(repeatSource) error) {
	p := &u.network.repeats
	src := repeatSource(u.app)
	go func() {
		err := do(src)
		u.m.post(func() {
			if err != nil {
				u.failed(err)
			}
			p.at = time.Time{}
		})
	}()
}

func (u *ui) repeatRows(gtx C) {
	p := &u.network.repeats
	for i := range p.now.Plans {
		x := p.now.Plans[i]
		r := p.row(x.ID)
		if r.on.Update(gtx) {
			is := x.Plan
			is.On = r.on.Value
			p.now.Plans[i].On = is.On
			u.repeatDo(func(s repeatSource) error { _, err := s.SaveRepeat(x.Plan, is); return err })
		} else {
			r.on.Value = x.On
		}
		if r.run.click.Clicked(gtx) {
			if p.busy(x.ID) {
				u.repeatDo(func(s repeatSource) error { return s.StopRepeat(x.ID) })
			} else {
				u.repeatDo(func(s repeatSource) error { return s.RunRepeat(x.ID) })
			}
		}
		if r.edit.click.Clicked(gtx) {
			u.openRepeat(&x.Plan)
		}
		if r.runs.click.Clicked(gtx) {
			p.history = &repeatHistory{id: x.ID}
		}
		if r.remove.click.Clicked(gtx) {
			p.asked = &repeatAsked{id: x.ID, name: x.Name}
		}
	}
}

func (p *repeatsPage) row(id string) *repeatRow {
	if p.rows[id] == nil {
		p.rows[id] = &repeatRow{}
	}
	return p.rows[id]
}

func (p *repeatsPage) foundRow(k scanplan.Key) *foundRow {
	if p.found[k] == nil {
		p.found[k] = &foundRow{}
	}
	return p.found[k]
}

func (p *repeatsPage) plan(id string) *app.RepeatPlan {
	if i := slices.IndexFunc(p.now.Plans, func(x app.RepeatPlan) bool { return x.ID == id }); i >= 0 {
		return &p.now.Plans[i]
	}
	return nil
}

// busy says that a plan is being done, or is about to be.
func (p *repeatsPage) busy(id string) bool {
	return p.now.Going != nil && p.now.Going.Plan == id || slices.Contains(p.now.Queued, id)
}

// waiting are the devices that wait for somebody, and ignored those they ignored.
func (p *repeatsPage) waiting(ignored bool) (out []scanplan.Found) {
	for _, f := range p.now.Found {
		if f.Ignored == ignored {
			out = append(out, f)
		}
	}
	return out
}

func (u *ui) foundRows(gtx C) {
	p := &u.network.repeats
	p.ignored.Update(gtx)
	for _, f := range p.now.Found {
		r := p.found[f.Key()]
		if r == nil {
			continue // never drawn
		}
		if r.sheet.Clicked(gtx) {
			u.openSheet(f.Address, f.Credential)
		}
		if r.add.Clicked(gtx) {
			u.addFoundAgain([]scanplan.Found{f})
		}
		if r.ignore.Clicked(gtx) {
			for i := range p.now.Found {
				if p.now.Found[i].Key() == f.Key() {
					p.now.Found[i].Ignored = !f.Ignored
				}
			}
			u.repeatDo(func(s repeatSource) error { return s.IgnoreFound([]scanplan.Key{f.Key()}, !f.Ignored) })
		}
	}
	if p.addAll.Clicked(gtx) {
		u.addFoundAgain(slices.DeleteFunc(p.waiting(false), func(f scanplan.Found) bool { return u.credentialGone(f) || f.Same != "" }))
	}
}

// credentialGone says that a device answered to a profile there is no more: it would be
// asked with the default identifiers in its place.
func (u *ui) credentialGone(f scanplan.Found) bool {
	return f.Credential != "" && !slices.ContainsFunc(u.network.profiles, func(p app.ProfileRef) bool { return p.ID == f.Credential })
}

// addFoundAgain adds devices found to the targets, each to the group of the plan that
// found it, with the identifiers it answered to.
func (u *ui) addFoundAgain(list []scanplan.Found) {
	p := &u.network.repeats
	if len(list) == 0 {
		return
	}
	added := 0
	err := u.app.ChangeTargets(func(b *app.TargetBook) error {
		b.From, added = app.FromDiscovery, 0
		for _, f := range list {
			group := ""
			if x := p.plan(f.Plan); x != nil && slices.ContainsFunc(b.Groups, func(g app.TargetGroup) bool { return g.ID == x.Group }) {
				group = x.Group
			}
			switch err := b.Add(f.Address, f.Name, group, f.Credential); {
			case err == nil:
				added++
			case !errors.Is(err, app.ErrDuplicateTarget):
				return err
			}
		}
		return nil
	})
	u.network.bookAt, p.at = time.Time{}, time.Time{}
	switch {
	case err != nil:
		u.failed(err)
	case len(list) == 1:
		u.m.tell(message{key: "discovery.addedToTargets", args: []any{"ip", u.anon.shownAddr(list[0].Address)}}, kit.StateGood)
	default:
		u.m.tell(message{key: "discovery.addedMultiple", args: []any{"count", added}}, kit.StateGood)
	}
	if err == nil {
		gone := map[string]bool{}
		for _, f := range list {
			gone[f.Address] = true
		}
		p.now.Found = slices.DeleteFunc(slices.Clone(p.now.Found), func(f scanplan.Found) bool { return gone[f.Address] })
	}
}

// openRepeat opens the form, on a plan or on the scan the page is about to do.
func (u *ui) openRepeat(plan *scanplan.Plan) {
	n := &u.network
	f := &repeatForm{asks: map[string]*widget.Bool{}, groups: n.book.Groups}
	f.list.Axis = layout.Vertical
	is := scanplan.Plan{CIDR: strings.TrimSpace(n.cidr.Text()), Timeout: scanTimeouts[n.timeout.Selected], On: true, When: scanplan.When{Every: 6}}
	is.Profiles, _ = n.scanProfiles()
	is.Name = is.CIDR
	if plan != nil {
		f.was, is = *plan, *plan
	}
	single(&f.name, is.Name)
	single(&f.cidr, is.CIDR)
	for _, pr := range append([]app.ProfileRef{{}}, n.profiles...) {
		f.asks[pr.ID] = &widget.Bool{Value: slices.Contains(is.Profiles, pr.ID)}
	}
	f.timeouts = slices.Clone(scanTimeouts)
	if !slices.Contains(f.timeouts, is.Timeout) {
		f.timeouts = append(f.timeouts, is.Timeout)
		slices.Sort(f.timeouts)
	}
	f.timeout.Selected = slices.Index(f.timeouts, is.Timeout)
	f.when.Selected = max(0, slices.Index(everies(), scanplan.When{Every: is.When.Every, Day: is.When.Day}))
	at := is.When.At
	if is.When.Every > 0 {
		at = 2 * 60
	}
	single(&f.at, dayTime(at))
	if is.Add {
		f.add.Selected = 1
	}
	f.group.Selected = max(0, slices.IndexFunc(f.groups, func(g app.TargetGroup) bool { return g.ID == is.Group }))
	f.once.Value = plan == nil
	n.repeats.form = f
}

func dayTime(minutes int) string { return fmt.Sprintf("%02d:%02d", minutes/60, minutes%60) }

// dayTimeOf reads a time of the day: 2:00, 02:00.
func dayTimeOf(s string) (minutes int, ok bool) {
	h, m, cut := strings.Cut(strings.TrimSpace(s), ":")
	hour, errH := strconv.Atoi(h)
	minute, errM := strconv.Atoi(m)
	if !cut || errH != nil || errM != nil || len(m) != 2 || hour < 0 || hour > 23 || minute < 0 || minute > 59 {
		return 0, false
	}
	return hour*60 + minute, true
}

// plan is what the form says, and whether it can be kept.
func (f *repeatForm) plan(profiles []app.ProfileRef) (is scanplan.Plan, ok bool) {
	is = f.was
	if f.was.ID == "" {
		is.On = true
	}
	is.Name, is.CIDR = strings.TrimSpace(f.name.Text()), strings.TrimSpace(f.cidr.Text())
	is.Profiles = nil
	for _, pr := range append([]app.ProfileRef{{}}, profiles...) {
		if b := f.asks[pr.ID]; b != nil && b.Value {
			is.Profiles = append(is.Profiles, pr.ID)
		}
	}
	is.Timeout = f.timeouts[f.timeout.Selected]
	is.When = everies()[f.when.Selected]
	ok = true
	if is.When.Every == 0 {
		is.When.At, ok = dayTimeOf(f.at.Text())
	}
	if f.group.Selected < len(f.groups) {
		is.Group = f.groups[f.group.Selected].ID
	}
	is.Add = f.add.Selected == 1
	if f.sized != is.CIDR {
		f.sized = is.CIDR
		f.size, _ = snmp.ScanSize(is.CIDR)
	}
	return is, ok && is.Name != "" && len(is.Profiles) > 0 && f.size > 0
}

func (u *ui) repeatFormUpdate(gtx C) {
	p := &u.network.repeats
	f := p.form
	if f == nil {
		return
	}
	entered := submitted(gtx, &f.name, &f.cidr, &f.at)
	f.timeout.Update(gtx, len(f.timeouts))
	f.when.Update(gtx, len(everies()))
	f.group.Update(gtx, len(f.groups))
	f.add.Update(gtx)
	if f.busy {
		return
	}
	if f.dlg.Dismissed(gtx) || f.close.Clicked(gtx) {
		p.form = nil
		return
	}
	is, ok := f.plan(u.network.profiles)
	if !(f.save.Clicked(gtx) || entered) || !ok {
		return
	}
	f.busy, f.problem = true, ""
	src, once := repeatSource(u.app), f.once.Value
	go func() {
		kept, err := src.SaveRepeat(f.was, is)
		if err == nil && once {
			err = src.RunRepeat(kept.ID)
		}
		u.m.post(func() {
			f.busy = false
			if err != nil {
				f.problem = u.reason(err)
				return
			}
			p.at = time.Time{}
			if p.form == f {
				p.form = nil
			}
			// What was found by hand made room for the lists.
			u.network.results, u.network.scanned = nil, false
		})
	}()
}
