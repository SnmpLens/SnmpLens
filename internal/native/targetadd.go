package native

import (
	"context"
	"io"
	"os"
	"slices"
	"strings"
	"time"

	"gioui.org/layout"
	"gioui.org/widget"

	"SnmpLens/internal/app"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/devicesheet"
	"SnmpLens/pkg/mib"
	"SnmpLens/pkg/preset"
)

// The panel that adds targets: addresses pasted or read from a file, one a line
// with a name after it, asked who they are when the person wants to know, and
// given together a group, identifiers, a place and a dashboard. Nothing of them
// is written before Add.

const (
	// targetFileMax bounds the file a list is read from.
	targetFileMax = 1 << 20
	// addShown is how many of the addresses asked are drawn.
	addShown = 200
	// offerAtMost is how many dashboards detecting chooses to bind by itself.
	// Each one polls from the moment it is bound: past this many it is for the
	// person to say so.
	offerAtMost = 20
)

// The dashboard given to what is added: none, the one proposed to each, or one
// preset to all.
const (
	presetOfNone = ""
	presetOfEach = "*"
)

type targetAdd struct {
	text widget.Editor
	// read is the text the three lists come from: what can be added, what the
	// target list holds already, and what is no address.
	read       string
	readBook   *app.TargetBook
	list       []app.NewTarget
	taken, bad []string

	detect, file, close, ok, no widget.Clickable
	// opening says that the system's dialog is open or its file being read.
	opening bool
	// found is what each address said, asked those under way, cancel what
	// stops them, and run which detection is the current one.
	found  map[string]app.FoundTarget
	asked  map[string]bool
	cancel context.CancelFunc
	run    int

	group, access, preset kit.Select
	// board is the dashboard chosen, presetOfNone, presetOfEach or a preset's
	// file; picked says that it was by hand.
	board  string
	picked bool
	place  placeForm
	rows   widget.List
}

// stop ends a detection under way.
func (p *targetAdd) stop() {
	if p.cancel != nil {
		p.cancel()
	}
	p.cancel, p.asked = nil, nil
	p.run++
}

// startAdding opens the panel, on the group and the site the window shows; one
// left by Escape comes back with what was typed in it.
func (u *ui) startAdding() {
	d := &u.targets
	d.showing = true
	if d.adding {
		return
	}
	d.adding, d.overridesFor = true, ""
	p := &d.add
	if p.text.Len() > 0 {
		return
	}
	p.stop()
	*p = targetAdd{run: p.run, opening: p.opening}
	switch d.scope.kind {
	case scopeGroup:
		p.group.Selected = max(0, slices.IndexFunc(d.book.Groups, func(g app.TargetGroup) bool { return g.ID == d.scope.id }))
	case scopeSite:
		p.place.set(app.TargetPlace{Site: d.scope.id})
	}
}

// stopAdding closes the panel.
func (u *ui) stopAdding() {
	d := &u.targets
	d.add.stop()
	d.adding, d.showing = false, false
}

// readList reads the addresses typed, when they changed or the target list
// did.
func (p *targetAdd) readList(b *app.TargetBook) {
	text := p.text.Text()
	if p.read == text && p.readBook == b {
		return
	}
	p.read, p.readBook = text, b
	p.list, p.taken, p.bad = nil, nil, nil
	held := map[string]bool{}
	for _, t := range b.List {
		held[t.Address] = true
	}
	for _, t := range app.ParseNewTargets(text) {
		switch {
		case held[t.Address]:
			p.taken = append(p.taken, t.Address)
		case !app.ValidTargetAddress(t.Address):
			p.bad = append(p.bad, t.Address)
		default:
			p.list = append(p.list, t)
		}
	}
}

// chosenAccess is the profile picked, nil for those each address accepted.
func (p *targetAdd) chosenAccess(b *app.TargetBook) *string {
	id := ""
	switch i := p.access.Selected; {
	case i == 0:
		return nil
	case i >= 2 && i-2 < len(b.Profiles):
		id = b.Profiles[i-2].ID
	}
	return &id
}

// offers are the presets proposed for the addresses to be added, each with how
// many it is the closest of.
func (p *targetAdd) offers() (files []string, count int) {
	for _, t := range p.list {
		if f := p.found[t.Address].Presets; len(f) > 0 {
			count++
			if !slices.Contains(files, f[0]) {
				files = append(files, f[0])
			}
		}
	}
	return files, count
}

// boards are the choices of dashboard, by what each stands for.
func (u *ui) boards() (values, names []string) {
	d := &u.targets
	tr := u.tr
	values, names = []string{presetOfNone}, []string{tr.T("native.models.pickNone")}
	named := func(file string) string {
		i := slices.IndexFunc(d.presets, func(p preset.Info) bool { return p.File == file })
		if i < 0 {
			return file
		}
		return presetLabel(d.presets[i])
	}
	if files, n := d.add.offers(); n > 0 {
		name := tr.T("native.targets.offeredEach", "count", n)
		if len(files) == 1 {
			name = tr.T("native.targets.offered", "name", named(files[0]), "count", n)
		}
		values, names = append(values, presetOfEach), append(names, name)
	}
	for _, p := range d.presets {
		values, names = append(values, p.File), append(names, presetLabel(p))
	}
	return values, names
}

// updateAdding reads the panel.
func (u *ui) updateAdding(gtx C, f frame) {
	d := &u.targets
	p := &d.add
	if p.close.Clicked(gtx) || p.no.Clicked(gtx) {
		p.text.SetText("")
		u.stopAdding()
		return
	}
	p.readList(d.book)
	p.place.update(gtx)
	p.group.Update(gtx, len(d.book.Groups))
	p.access.Update(gtx, len(d.book.Profiles)+2)
	values, _ := u.boards()
	if p.preset.Update(gtx, len(values)) && p.preset.Selected < len(values) {
		p.board, p.picked = values[p.preset.Selected], true
	}
	if p.file.Clicked(gtx) {
		u.openTargetList()
	}
	if p.detect.Clicked(gtx) && f.started {
		if p.cancel != nil {
			p.stop()
		} else {
			u.detectTargets()
		}
	}
	if p.ok.Clicked(gtx) {
		u.addTargets()
	}
}

// openTargetList asks for a file of addresses and puts what it holds under what
// is typed already.
func (u *ui) openTargetList() {
	p := &u.targets.add
	if p.opening {
		return
	}
	p.opening = true
	ask := app.FileDialog{Title: u.tr.T("native.targets.chooseFile"),
		Filters: []app.FileFilter{{DisplayName: u.tr.T("native.targets.fileKinds"), Pattern: "*.txt;*.csv;*.tsv;*.list"}, {DisplayName: "*", Pattern: "*"}}}
	files := u.files
	go func() {
		path, err := files.OpenFile(ask)
		text := ""
		if err == nil && path != "" {
			text, err = readTargetFile(path)
		}
		if err != nil {
			u.failed(err)
		}
		u.m.post(func() {
			p.opening = false
			if text == "" || !u.targets.adding {
				return
			}
			if was := strings.TrimRight(p.text.Text(), "\n"); was != "" {
				text = was + "\n" + text
			}
			p.text.SetText(text)
		})
	}()
}

// readTargetFile reads a list of addresses, in whichever encoding it was
// written.
func readTargetFile(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, targetFileMax))
	if err != nil {
		return "", err
	}
	text, _, _ := mib.DecodeSource(raw)
	return text, nil
}

// detectTargets asks each address to be added who it is, with the identifiers
// chosen for them all or with every one the person keeps.
func (u *ui) detectTargets() {
	d := &u.targets
	p := &d.add
	if len(p.list) == 0 {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	p.stop()
	p.cancel, p.found, p.asked = cancel, map[string]app.FoundTarget{}, map[string]bool{}
	at := make([]string, len(p.list))
	for i, t := range p.list {
		at[i] = t.Address
		p.asked[t.Address] = true
	}
	run, profile, src := p.run, p.chosenAccess(d.book), u.app
	go func() {
		defer cancel()
		err := src.DetectTargets(ctx, at, profile, func(got app.FoundTarget) {
			u.m.post(func() {
				if p.run == run {
					p.found[got.IP] = got
					delete(p.asked, got.IP)
				}
			})
		})
		if err != nil {
			u.failed(err)
		}
		u.m.post(func() {
			if p.run != run {
				return
			}
			p.cancel, p.asked = nil, nil
			if _, n := p.offers(); !p.picked && n > 0 && n <= offerAtMost {
				p.board = presetOfEach
			}
		})
	}()
}

// addTargets writes the addresses typed, in the group and with the place
// chosen, each with the identifiers it accepted or those chosen for all, and
// binds the dashboards chosen. What detecting found out is their first test.
func (u *ui) addTargets() {
	d := &u.targets
	p := &d.add
	p.readList(d.book)
	if len(p.list) == 0 || d.binding {
		return
	}
	group := "default"
	if i := p.group.Selected; i < len(d.book.Groups) {
		group = d.book.Groups[i].ID
	}
	list, access, place := slices.Clone(p.list), p.chosenAccess(d.book), p.place.place()
	for i := range list {
		got, asked := p.found[list[i].Address]
		if list[i].Label == "" && asked {
			list[i].Label = got.SysName
		}
		if access != nil {
			list[i].Profile = *access
		} else if asked && got.Reachable {
			list[i].Profile = got.Credential
		}
	}
	var added []string
	if u.changeTargets(func(b *app.TargetBook) error {
		added = b.AddAll(list, group, place)
		return nil
	}) != nil || len(added) == 0 {
		return
	}
	if u.checks == nil {
		u.checks = map[string]*targetCheck{}
	}
	var binds []presetBinding
	var answered []string
	for _, a := range added {
		got, asked := p.found[a]
		if asked && got.Reachable {
			answered = append(answered, a)
		}
		// Asked with other identifiers than those it was given, it is not
		// tested yet.
		if asked && (access == nil || *access == got.Credential) {
			u.checks[a] = &targetCheck{TargetCheck: checkOfFound(got)}
		}
		switch {
		case p.board == presetOfNone:
		case p.board != presetOfEach:
			binds = append(binds, presetBinding{p.board, a})
		case len(got.Presets) > 0:
			binds = append(binds, presetBinding{got.Presets[0], a})
		}
	}
	u.m.tell(message{key: "native.targets.added", args: []any{"count", len(added)}}, kit.StateGood)
	u.stopAdding()
	d.add.text.SetText("")
	d.table.Release()
	d.table.Search.SetText("")
	if d.scope != (targetScope{}) && d.scope != (targetScope{scopeGroup, group}) {
		d.scope = targetScope{}
	}
	d.at, d.showing = added[0], false
	d.table.Select(added[0])
	d.seen = added[0]
	u.bindPresets(binds...)
	u.learnTargets(answered...)
}

// checkOfFound is what detecting an address says as a test of it.
func checkOfFound(got app.FoundTarget) app.TargetCheck {
	out := app.TargetCheck{At: time.Now(), Took: time.Duration(got.ResponseTime) * time.Millisecond, Who: devicesheet.Who{Name: got.SysName, ObjectID: got.SysObjectID, Vendor: got.Vendor}}
	if !got.Reachable {
		out.Error = cmpOr(got.Error, "no response")
	}
	return out
}

// addingView is the panel.
func (u *ui) addingView(gtx C, f frame) D {
	d := &u.targets
	p := &d.add
	th, tr := u.th, u.tr
	c := th.C
	p.readList(d.book)
	n := len(p.list)
	detect, glyph := tr.T("targets.presetDetect"), "search"
	if p.cancel != nil {
		detect, glyph = tr.T("common.stop"), "x"
	}
	u.anon.anonMask(&p.text)
	rows := []layout.Widget{
		u.paneTitle(tr.T("native.targets.adding"), th.IconButton(&p.close, "x").Layout),
		spaced(10, th.Label(12, c.Dimmed, tr.T("native.targets.addHint")).Wrapped(3).Layout),
		spaced(6, func(gtx C) D {
			gtx.Constraints.Max.Y = gtx.Dp(200)
			return th.Field(&p.text, "10.0.0.1  core-01\n10.0.0.2").Code().Rows(4).Layout(gtx)
		}),
		spaced(8, func(gtx C) D {
			return kit.Flow(gtx, 8,
				th.Button(&p.detect, kit.Secondary, detect).WithIcon(glyph).Smaller().Off(!f.started || n == 0 && p.cancel == nil).Layout,
				th.Button(&p.file, kit.Secondary, tr.T("native.targets.openFile")).WithIcon("folder-open").Smaller().Off(p.opening).Layout,
			)
		}),
	}
	first := func(list []string) string {
		return strings.Join(mapStrings(list[:min(3, len(list))], u.anon.shownText), ", ")
	}
	aside := func(text string, of []string) {
		if len(of) > 0 {
			rows = append(rows, spaced(8, th.Label(12, c.Warn, text).Wrapped(3).Layout))
		}
	}
	aside(tr.T("native.targets.taken", "count", len(p.taken), "first", first(p.taken)), p.taken)
	aside(tr.T("native.targets.unreadable", "count", len(p.bad), "first", first(p.bad)), p.bad)
	if p.found != nil {
		rows = append(rows, u.paneSection("circle-check", tr.T("native.targets.found"), nil))
		for i, t := range p.list {
			if i == addShown {
				rows = append(rows, th.Label(12, c.Muted, tr.T("native.targets.more", "count", n-addShown)).Layout)
				break
			}
			rows = append(rows, func(gtx C) D {
				return layout.Inset{Bottom: 8}.Layout(gtx, func(gtx C) D { return u.foundCard(gtx, t) })
			})
		}
	}
	groups := make([]string, len(d.book.Groups))
	for i, g := range d.book.Groups {
		groups[i] = g.Name
	}
	access := append([]string{tr.T("native.targets.accepted")}, u.identityNames(tr.T("profiles.useDefault"))...)
	values, names := u.boards()
	if !p.preset.Open() {
		p.preset.Selected = max(0, slices.Index(values, p.board))
	}
	optional := tr.T("native.targets.optional")
	rows = append(rows,
		u.paneSection("sliders-horizontal", tr.T("native.targets.forThese", "count", max(1, n)), nil),
		abreast(10,
			u.named(tr.T("native.targets.group"), th.Select(&p.group, groups...).Layout),
			u.named(tr.T("profiles.identifiers"), th.Select(&p.access, access...).Layout),
		),
		spaced(10, u.placeView(&p.place, optional, placeSite, placeBuilding, placeFloor, placeRoom, placeRack)),
		u.named(tr.T("native.targets.board"), th.Select(&p.preset, names...).Layout),
	)
	return u.paneLayout(gtx, &p.rows, rows, func(gtx C) D {
		return kit.Flow(gtx, 8,
			th.Button(&p.ok, kit.Primary, tr.T("native.targets.addCount", "count", n)).WithIcon("plus").Smaller().Off(n == 0 || d.binding).Layout,
			th.Button(&p.no, kit.Secondary, tr.T("common.cancel")).Smaller().Layout,
		)
	})
}

// foundCard is an address to be added and what it said.
func (u *ui) foundCard(gtx C, t app.NewTarget) D {
	p := &u.targets.add
	th := u.th
	c := th.C
	got, answered := p.found[t.Address]
	state := targetUntested
	switch {
	case p.asked[t.Address]:
		state = targetAsked
	case answered && got.Reachable:
		state = targetAnswers
	case answered:
		state = targetSilent
	}
	lines := u.foundLines(t, got, state)
	return boxed(gtx, c.Bg, c.Border, 4, func(gtx C) D {
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		return layout.Inset{Left: 10, Right: 10, Top: 8, Bottom: 8}.Layout(gtx, func(gtx C) D {
			return layout.Flex{}.Layout(gtx,
				layout.Rigid(spaced(3, func(gtx C) D { return u.targetMark(gtx, state) })),
				layout.Rigid(layout.Spacer{Width: 8}.Layout),
				layout.Flexed(1, func(gtx C) D {
					rows := []layout.FlexChild{layout.Rigid(func(gtx C) D {
						return layout.Flex{Alignment: layout.Baseline}.Layout(gtx,
							layout.Rigid(th.Code(13, c.Text, u.anon.shownAddr(t.Address)).Layout),
							layout.Rigid(layout.Spacer{Width: 10}.Layout),
							layout.Flexed(1, th.Label(13, c.Text, u.anon.shownHost(cmpOr(t.Label, got.SysName))).Bold().Layout),
						)
					})}
					for _, l := range lines {
						rows = append(rows, layout.Rigid(spaced(2, th.Label(12, c.Dimmed, l).Wrapped(2).Layout)))
					}
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx, rows...)
				}),
			)
		})
	})
}

// foundLines are what an address said: what it is, and which identifiers it
// answered to; or why nothing is known of it.
func (u *ui) foundLines(t app.NewTarget, got app.FoundTarget, state targetState) []string {
	tr := u.tr
	switch state {
	case targetUntested:
		return []string{tr.T("native.targets.notAsked")}
	case targetAsked:
		return []string{tr.T("native.targets.lineAsked")}
	case targetSilent:
		if got.AnswersV3 {
			return []string{tr.T("native.targets.refused")}
		}
		return []string{tr.T("native.targets.noAnswer")}
	}
	var out []string
	if u.anon.on {
		out = append(out, tr.T("targets.presetDeviceMasked"))
	} else if s := strings.Join(strings.Fields(got.SysDescr), " "); s != "" || got.Vendor != "" {
		out = append(out, cmpOr(s, got.Vendor))
	}
	name := tr.T("profiles.useDefault")
	for _, p := range u.targets.book.Profiles {
		if p.ID == got.Credential {
			name = p.Name + " · " + p.Version
		}
	}
	if t.Label == "" && got.SysName != "" {
		name += ", " + tr.T("native.targets.itsName")
	}
	return append(out, name)
}
