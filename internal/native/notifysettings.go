package native

import (
	"image/color"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"gioui.org/layout"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"SnmpLens/internal/engine"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/notify"
	"SnmpLens/pkg/snmp"
	"SnmpLens/pkg/storage"
)

// The Notifications section of the settings is NotifySettings.svelte: where
// an alert may go (the destinations, each tested from its row), which events
// go where (the rules), and what became of each delivery, a dead letter
// retried from its row. Every change is written at once.

// notifySettingsSource is what the section asks of the application.
type notifySettingsSource interface {
	NotifyListSinks() ([]notify.SinkConfig, error)
	SaveSink(was, is notify.SinkConfig) (notify.SinkConfig, error)
	NotifyDeleteSink(id string) error
	NotifyTestSink(notify.SinkConfig) error
	ProgramRules() engine.ProgramRules
	TestProgram(notify.SinkConfig) (engine.ProgramRun, error)
	NotifyClearSinkSecret(id string) error
	NotifyListRoutes() ([]notify.Route, error)
	SaveRoute(was, is notify.Route) (notify.Route, error)
	NotifyDeleteRoute(id string) error
	NotifyListDeliveries(state string, limit int) ([]storage.Delivery, error)
	NotifyRetryDelivery(id int64) error
	NotifyTemplateVariables() []notify.VariableDoc
	NotifyPreviewTemplate(notify.SinkConfig, string) engine.TemplatePreview
	NotifyDefaultBody(format string) string
	SecretsBackend() string
	TrapListenerEngineID() string
}

type notifyForm struct {
	gen        int
	read       bool
	sinks      []notify.SinkConfig
	routes     []notify.Route
	deliveries []storage.Delivery
	filter     string
	backend    string
	// programs is where a program may be, and whether one may be run at all.
	programs engine.ProgramRules
	// testing is the destination being tested, "new" for the editor's.
	testing string

	addSyslog, addWebhook, addEmail, addTrap widget.Clickable
	addProgram, addRoute, refresh            widget.Clickable
	try                                      widget.Clickable
	filters                                  [6]widget.Clickable
	rows                                     map[string]*notifyRowClicks
	retry                                    map[int64]*widget.Clickable

	sink  *sinkEditor
	route *routeEditor
}

type notifyRowClicks struct{ test, edit, remove widget.Clickable }

// deliveryStates are DELIVERY_STATES: the filters, and each row's word.
var deliveryStates = []struct{ state, key string }{
	{state: "", key: "notify.deliveryStateAll"},
	{state: "pending", key: "notify.deliveryStatePending"},
	{state: "held", key: "notify.deliveryStateHeld"},
	{state: "sent", key: "notify.deliveryStateSent"},
	{state: "dropped", key: "notify.deliveryStateDropped"},
	{state: "dead", key: "notify.deliveryStateDead"},
}

// routeSeverities are SEVERITIES, in the order the rule's select offers.
var routeSeverities = []string{"info", "warning", "minor", "major", "critical"}

// describeSink is describeSink: where a destination sends.
func describeSink(s notify.SinkConfig) string {
	switch s.Kind {
	case "syslog":
		return cmpOr(s.Syslog.Protocol, "udp") + "://" + cmpOr(s.Syslog.Address, "—")
	case "webhook":
		return cmpOr(s.Webhook.URL, "—")
	case "email":
		return cmpOr(s.Email.Host, "—") + " → " + cmpOr(strings.Join(s.Email.To, ", "), "—")
	case notify.SinkTrap:
		return s.Trap.Version + " → " + s.Trap.Address()
	case notify.SinkProgram:
		return cmpOr(s.Program.Path, "—")
	}
	return ""
}

// sinkName is sinkName: a destination's name, or its ID when it is gone.
func sinkName(id string, all []notify.SinkConfig) string {
	for _, s := range all {
		if s.ID == id {
			return s.Name
		}
	}
	return id
}

// newSink is newSink: a destination of a kind, with the webview's defaults.
func newSink(kind string) notify.SinkConfig {
	return notify.SinkConfig{Kind: kind, Enabled: true,
		Syslog:  notify.SyslogConfig{Protocol: "udp", Facility: 16, AppName: "SnmpLens", Timeout: 5},
		Webhook: notify.WebhookConfig{Method: "POST", Headers: map[string]string{}, Timeout: 10, PayloadMode: "envelope", BodyFormat: "json"},
		Email:   notify.EmailConfig{Port: 587, Format: "text", Encryption: "starttls", AuthMethod: "plain", Timeout: 20},
		Trap:    notify.TrapConfig{Port: snmp.DefaultTrapPort, Version: "v2c"},
	}
}

// readNotify reads the destinations, the rules and the deliveries the filter
// asks for.
func (u *ui) readNotify() {
	f := &u.settings.notify
	gen, src, filter := f.gen, u.app, f.filter
	go func() {
		sinks, err := src.NotifyListSinks()
		routes, rerr := src.NotifyListRoutes()
		deliveries, derr := src.NotifyListDeliveries(filter, 100)
		programs := src.ProgramRules()
		if err = cmpErr(err, rerr, derr); err != nil {
			u.failed(err)
		}
		u.m.post(func() {
			if f.gen != gen {
				return
			}
			f.sinks, f.routes, f.programs = sinks, routes, programs
			// Another filter was chosen meanwhile: what it asked for may have come first.
			if f.filter == filter {
				f.deliveries = deliveries
			}
		})
	}()
}

// readDeliveries is loadDeliveries: the log, filtered by state, shown if
// that is still the filter when it comes. Like every read of a section, it
// is called on the window's goroutine.
func (u *ui) readDeliveries(state string) {
	f := &u.settings.notify
	gen, src := f.gen, u.app
	go func() {
		list, err := src.NotifyListDeliveries(state, 100)
		if err != nil {
			u.failed(err)
			return
		}
		u.m.post(func() {
			if f.gen == gen && f.filter == state {
				f.deliveries = list
			}
		})
	}()
}

// testSink is testSink: a destination sent a test, the verbatim error being
// the whole point of the button.
func (u *ui) testSink(cfg notify.SinkConfig, which string) {
	if cfg.Kind == notify.SinkProgram {
		u.testProgram(cfg, which)
		return
	}
	f := &u.settings.notify
	f.testing = which
	src, gen := u.app, f.gen
	go func() {
		err := src.NotifyTestSink(cfg)
		if err != nil {
			u.m.tell(message{key: "notify.testFailed", args: []any{"error", u.reason(err)}}, kit.StateBad)
		} else {
			u.m.tell(message{key: "notify.testSent"}, kit.StateGood)
		}
		u.m.post(func() {
			if f.gen == gen {
				f.testing = ""
			}
		})
	}()
}

func (u *ui) updateNotify(gtx C) {
	f := &u.settings.notify
	src := u.app
	if !f.read {
		f.read = true
		f.rows, f.retry = map[string]*notifyRowClicks{}, map[int64]*widget.Clickable{}
		u.readNotify()
		gen := f.gen
		go func() {
			b := src.SecretsBackend()
			u.m.post(func() {
				if f.gen == gen {
					f.backend = b
				}
			})
		}()
	}
	row := func(id string) *notifyRowClicks {
		c := f.rows[id]
		if c == nil {
			c = new(notifyRowClicks)
			f.rows[id] = c
		}
		return c
	}
	changed := func(do func() error) {
		go func() {
			if err := do(); err != nil {
				u.failed(err)
			}
			u.m.post(u.readNotify)
		}()
	}
	for kind, click := range map[string]*widget.Clickable{"syslog": &f.addSyslog, "webhook": &f.addWebhook, "email": &f.addEmail,
		notify.SinkTrap: &f.addTrap, notify.SinkProgram: &f.addProgram} {
		if click.Clicked(gtx) {
			u.openSinkEditor(newSink(kind))
		}
	}
	for _, s := range f.sinks {
		c, s := row("sink:"+s.ID), s
		if c.test.Clicked(gtx) && f.testing != s.ID {
			u.testSink(s, s.ID)
		}
		if c.edit.Clicked(gtx) {
			u.openSinkEditor(s)
		}
		if c.remove.Clicked(gtx) {
			changed(func() error { return src.NotifyDeleteSink(s.ID) })
		}
	}
	if f.addRoute.Clicked(gtx) && len(f.sinks) > 0 {
		u.openRouteEditor(notify.Route{Enabled: true, Priority: 100, Pace: notify.Pace{Ends: true}})
	}
	if f.try.Clicked(gtx) && len(f.routes) > 0 {
		u.openRuleTester(nil, nil)
	}
	for _, r := range f.routes {
		c, r := row("route:"+r.ID), r
		if c.edit.Clicked(gtx) {
			u.openRouteEditor(r)
		}
		if c.remove.Clicked(gtx) {
			changed(func() error { return src.NotifyDeleteRoute(r.ID) })
		}
	}
	if f.refresh.Clicked(gtx) {
		u.readDeliveries(f.filter)
	}
	for i := range f.filters {
		if f.filters[i].Clicked(gtx) {
			f.filter = deliveryStates[i].state
			u.readDeliveries(f.filter)
		}
	}
	for _, d := range f.deliveries {
		click := f.retry[d.ID]
		if click == nil {
			click = new(widget.Clickable)
			f.retry[d.ID] = click
		}
		if id := d.ID; click.Clicked(gtx) {
			filter := f.filter
			go func() {
				if err := src.NotifyRetryDelivery(id); err != nil {
					u.failed(err)
					return
				}
				u.m.tell(message{key: "notify.deliveryRetried"}, kit.StateGood)
				u.m.post(func() { u.readDeliveries(filter) })
			}()
		}
	}
	if f.sink != nil {
		u.updateSinkEditor(gtx)
	}
	if f.route != nil {
		u.updateRouteEditor(gtx)
	}
}

// notifySection draws the section: the destinations, the rules, the log.
func (u *ui) notifySection(gtx C) D {
	f := &u.settings.notify
	th, tr := u.th, u.tr
	c := th.C
	head := func(title layout.Widget, buttons ...layout.Widget) layout.Widget {
		return func(gtx C) D {
			children := []layout.FlexChild{layout.Flexed(1, title)}
			for _, b := range buttons {
				children = append(children, layout.Rigid(layout.Spacer{Width: 6}.Layout), layout.Rigid(b))
			}
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx, children...)
		}
	}
	h4 := func(s string) layout.Widget { return th.Label(15, c.Text, s).Bold().Layout }
	small := func(click *widget.Clickable, label string, off bool) layout.Widget {
		return th.Button(click, kit.Secondary, label).Smaller().Off(off).Layout
	}
	empty := func(s string) layout.Widget {
		return th.Label(13, c.Muted, s).Wrapped(3).Layout
	}

	kinds := []layout.Widget{small(&f.addSyslog, "+ Syslog", false), small(&f.addWebhook, "+ Webhook", false),
		small(&f.addEmail, "+ Email", false), small(&f.addTrap, "+ "+tr.T("notify.addTrap"), false)}
	if f.programs.Supported {
		kinds = append(kinds, small(&f.addProgram, "+ "+tr.T("notify.program.path"), false))
	}
	sinks := []layout.Widget{
		head(h4(tr.T("notify.sinksTitle")), kinds...),
		u.sub(tr.T("notify.sinksHint")),
	}
	if len(f.sinks) == 0 {
		sinks = append(sinks, empty(tr.T("notify.noSinks")))
	} else {
		sinks = append(sinks, u.notifyList(len(f.sinks), func(i int) layout.Widget { return u.sinkRow(f.sinks[i]) }))
	}

	routes := []layout.Widget{
		head(h4(tr.T("notify.routesTitle")),
			th.Button(&f.try, kit.Secondary, tr.T("native.trial.open")).WithIcon("zap").Smaller().Off(len(f.routes) == 0).Layout,
			small(&f.addRoute, "+ "+tr.T("notify.addRoute"), len(f.sinks) == 0)),
		u.sub(tr.T("notify.routesHint")),
	}
	switch {
	case len(f.routes) == 0 && len(f.sinks) == 0:
		routes = append(routes, empty(tr.T("notify.sinkFirst")))
	case len(f.routes) == 0:
		routes = append(routes, empty(tr.T("notify.noRoutes")))
	default:
		routes = append(routes, u.notifyList(len(f.routes), func(i int) layout.Widget { return u.routeRow(f.routes[i]) }))
	}

	dead := 0
	for _, d := range f.deliveries {
		if d.State == "dead" {
			dead++
		}
	}
	title := func(gtx C) D {
		parts := []func(C) D{th.Label(15, c.Text, tr.T("notify.deliveriesTitle")).Bold().Layout}
		if dead > 0 {
			parts = append(parts, th.Badge(tr.T("notify.deadLetterCount", "count", dead)).WithState(kit.StateBad).Layout)
		}
		return kit.Flow(gtx, 8, parts...)
	}
	filters := make([]func(C) D, len(deliveryStates))
	for i, st := range deliveryStates {
		filters[i] = func(gtx C) D {
			return u.chip(gtx, &f.filters[i], tr.T(st.key), f.filter == st.state, c.Accent, false, nil)
		}
	}
	log := []layout.Widget{
		head(title, small(&f.refresh, tr.T("notify.deliveryRefresh"), false)),
		u.sub(tr.T("notify.deliveriesHint")),
		func(gtx C) D { return kit.Flow(gtx, 6, filters...) },
	}
	if len(f.deliveries) == 0 {
		log = append(log, empty(tr.T("notify.noDeliveries")))
	} else {
		log = append(log, u.notifyList(len(f.deliveries), func(i int) layout.Widget { return u.deliveryRow(f.deliveries[i]) }))
	}
	gap := layout.Rigid(layout.Spacer{Height: 22}.Layout)
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D { return u.rows(gtx, 8, sinks...) }),
		gap,
		layout.Rigid(func(gtx C) D { return u.rows(gtx, 8, routes...) }),
		gap,
		layout.Rigid(func(gtx C) D { return u.rows(gtx, 8, log...) }),
	)
}

// notifyList is .list: rows in a bordered box, a rule between two.
func (u *ui) notifyList(n int, row func(int) layout.Widget) layout.Widget {
	th := u.th
	return func(gtx C) D {
		children := make([]layout.FlexChild, 0, 2*n)
		for i := range n {
			if i > 0 {
				children = append(children, layout.Rigid(th.Rule))
			}
			children = append(children, layout.Rigid(func(gtx C) D {
				gtx.Constraints.Min.X = gtx.Constraints.Max.X
				return layout.Inset{Top: 6, Bottom: 6, Left: 10, Right: 10}.Layout(gtx, row(i))
			}))
		}
		return boxed(gtx, color.NRGBA{}, th.C.Border, 5, func(gtx C) D {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
		})
	}
}

// rowButtons are a row's small buttons, icons alone.
func (u *ui) rowButtons(buttons ...layout.Widget) []layout.FlexChild {
	var out []layout.FlexChild
	for _, b := range buttons {
		out = append(out, layout.Rigid(layout.Spacer{Width: 4}.Layout), layout.Rigid(b))
	}
	return out
}

// strikeName is .name, and .name.off for one switched off: faded.
func (u *ui) strikeName(name string, on bool) layout.Widget {
	th := u.th
	col := th.C.Text
	if !on {
		col = kit.Mix(th.C.Text, th.C.Card, 0.5)
	}
	return th.Label(13, col, name).Bold().Layout
}

func (u *ui) sinkRow(s notify.SinkConfig) layout.Widget {
	f := &u.settings.notify
	th, tr := u.th, u.tr
	c := th.C
	return func(gtx C) D {
		cl := f.rows["sink:"+s.ID]
		if cl == nil {
			return D{}
		}
		glyph := "zap"
		if f.testing == s.ID {
			glyph = "loader-circle"
		}
		children := []layout.FlexChild{
			layout.Rigid(th.Badge(s.Kind).WithState(kit.StateUnknown).Layout),
			layout.Rigid(layout.Spacer{Width: 8}.Layout),
			layout.Rigid(func(gtx C) D {
				gtx.Constraints.Min.X = gtx.Dp(90)
				return u.strikeName(s.Name, s.Enabled)(gtx)
			}),
			layout.Rigid(layout.Spacer{Width: 8}.Layout),
			layout.Flexed(1, th.Label(12, c.Muted, describeSink(s)).Layout),
		}
		if s.HasSecret {
			children = append(children, layout.Rigid(th.Badge(tr.T("notify.secretSet")).WithState(kit.StateGood).Layout))
		}
		if s.Redact {
			children = append(children, layout.Rigid(layout.Spacer{Width: 4}.Layout),
				layout.Rigid(th.Badge(tr.T("notify.redacted")).WithState(kit.StateUnknown).Layout))
		}
		children = append(children, u.rowButtons(
			u.called("common.test", th.IconButton(&cl.test, glyph).Off(f.testing == s.ID).Layout),
			th.IconButton(&cl.edit, "pencil").Layout,
			th.IconButton(&cl.remove, "trash-2").Layout)...)
		line := func(gtx C) D { return layout.Flex{Alignment: layout.Middle}.Layout(gtx, children...) }
		if s.Refused == "" {
			return line(gtx)
		}
		return u.rows(gtx, 4, line, th.Label(12, c.Bad, s.Refused).Wrapped(4).Layout)
	}
}

func (u *ui) routeRow(r notify.Route) layout.Widget {
	f := &u.settings.notify
	th, tr := u.th, u.tr
	c := th.C
	return func(gtx C) D {
		cl := f.rows["route:"+r.ID]
		if cl == nil {
			return D{}
		}
		detail := cmpOr(strings.Join(r.Match.Categories, ", "), tr.T("notify.allCategories"))
		if r.Match.MinSeverity != "" {
			detail += " · ≥ " + u.vocabulary(severityKeys, r.Match.MinSeverity)
		}
		if len(r.Match.Sources) > 0 {
			detail += " · " + strings.Join(r.Match.Sources, " ")
		}
		if s := u.paceSummary(r.Pace); s != "" {
			detail += " · " + s
		}
		if r.Always {
			detail += " · " + tr.T("native.maint.alwaysShort")
		}
		var to []string
		for _, id := range r.SinkIDs {
			to = append(to, sinkName(id, f.sinks))
		}
		detail += " → " + cmpOr(strings.Join(to, ", "), "—")
		children := []layout.FlexChild{
			layout.Rigid(func(gtx C) D {
				gtx.Constraints.Min.X = gtx.Dp(26)
				return th.Label(12, c.Muted, strconv.Itoa(r.Priority)).Layout(gtx)
			}),
			layout.Rigid(layout.Spacer{Width: 8}.Layout),
			layout.Rigid(func(gtx C) D {
				gtx.Constraints.Min.X = gtx.Dp(90)
				return u.strikeName(r.Name, r.Enabled)(gtx)
			}),
			layout.Rigid(layout.Spacer{Width: 8}.Layout),
			layout.Flexed(1, th.Label(12, c.Muted, detail).Wrapped(2).Layout),
		}
		if r.Stop {
			children = append(children, layout.Rigid(th.Badge(tr.T("notify.stops")).WithState(kit.StateUnknown).Layout))
		}
		children = append(children, u.rowButtons(
			th.IconButton(&cl.edit, "pencil").Layout,
			th.IconButton(&cl.remove, "trash-2").Layout)...)
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx, children...)
	}
}

func (u *ui) deliveryRow(d storage.Delivery) layout.Widget {
	f := &u.settings.notify
	th, tr := u.th, u.tr
	c := th.C
	return func(gtx C) D {
		state, word := kit.StateUnknown, d.State
		listed := d.State
		if listed == "waiting" { // held back too, for another reason
			listed = "held"
		}
		for _, s := range deliveryStates {
			if s.state == listed && s.state != "" {
				word = tr.T(s.key)
			}
		}
		switch d.State {
		case "sent":
			state = kit.StateGood
		case "dead":
			state = kit.StateBad
		case "pending":
			state = kit.StateWarn
		}
		line := []layout.FlexChild{
			layout.Rigid(func(gtx C) D {
				gtx.Constraints.Min.X = gtx.Dp(76)
				return th.Badge(word).WithState(state).Layout(gtx)
			}),
			layout.Rigid(layout.Spacer{Width: 8}.Layout),
			layout.Rigid(th.Label(12, c.Muted, eventTime(d.CreatedAt)).Layout),
			layout.Rigid(layout.Spacer{Width: 10}.Layout),
			layout.Rigid(th.Label(12, c.Text, sinkName(d.SinkID, f.sinks)).Medium().Layout),
			layout.Rigid(layout.Spacer{Width: 10}.Layout),
			layout.Flexed(1, th.Label(12, c.Text, d.Subject).Layout),
			layout.Rigid(layout.Spacer{Width: 10}.Layout),
		}
		if d.Attempts > 0 || d.State == "pending" {
			line = append(line, layout.Rigid(th.Label(12, c.Muted, tr.T("notify.deliveryAttempts", "count", d.Attempts)).Layout))
		}
		if click := f.retry[d.ID]; d.State == "dead" && click != nil {
			line = append(line, layout.Rigid(layout.Spacer{Width: 8}.Layout),
				layout.Rigid(th.Button(click, kit.Secondary, tr.T("notify.deliveryRetry")).Smaller().Layout))
		}
		rows := []layout.Widget{func(gtx C) D { return layout.Flex{Alignment: layout.Middle}.Layout(gtx, line...) }}
		switch {
		case d.State == "waiting":
			rows = append(rows, u.sub(tr.T("notify.heldWait", "time", eventTime(d.NextTryAt))))
		case d.State == "held":
			rows = append(rows, u.sub(tr.T("notify.heldGroup", "time", eventTime(d.NextTryAt))))
		case d.State == "dropped":
			rows = append(rows, u.sub(u.droppedText(d.LastError)))
		case d.LastError != "":
			rows = append(rows, th.Code(11, c.Bad, d.LastError).Wrapped(3).Layout)
		}
		// What a program printed, unless the failure above is all of it.
		if d.Output != "" && !strings.HasSuffix(d.LastError, d.Output) {
			rows = append(rows, th.Code(11, c.TextLight, d.Output).Wrapped(4).Layout)
		}
		return u.rows(gtx, 4, rows...)
	}
}

// routeEditor is the rule editor's form over the rule being edited: was is what it
// showed when it was opened, by which what was changed is known.
type routeEditor struct {
	base, was                                    notify.Route
	dlg                                          kit.Dialog
	list                                         widget.List
	name, priority, sources, oidPrefix, from, to widget.Editor
	severity                                     kit.Select
	categories                                   []string
	cats                                         [4]widget.Clickable
	sinkIDs                                      []string
	sinkClicks                                   map[string]*widget.Clickable
	clearQuiet                                   widget.Clickable
	enabled, stop, always                        widget.Bool
	pace                                         paceForm
	cancel, save, try                            widget.Clickable
	saving                                       bool
}

func (u *ui) openRouteEditor(r notify.Route) {
	e := &routeEditor{base: r, sinkClicks: map[string]*widget.Clickable{}}
	e.list.Axis = layout.Vertical
	e.name.SetText(r.Name)
	e.priority.SetText(strconv.Itoa(r.Priority))
	e.sources.SetText(strings.Join(r.Match.Sources, " "))
	e.oidPrefix.SetText(r.Match.OIDPrefix)
	if q := r.Match.QuietHours; q != nil {
		e.from.SetText(q.From)
		e.to.SetText(q.To)
	}
	e.severity.Selected = slices.Index(routeSeverities, r.Match.MinSeverity) + 1
	e.categories = slices.Clone(r.Match.Categories)
	e.sinkIDs = slices.Clone(r.SinkIDs)
	e.enabled.Value, e.stop.Value, e.always.Value = r.Enabled, r.Stop, r.Always
	e.pace.open(r.Pace, u.writtenOf)
	e.was = e.route()
	if pace, wrong := e.pace.pace(u.oidWritten); wrong == nil {
		e.was.Pace = pace
	}
	u.settings.notify.route = e
}

// toggleIn is toggleIn: a value added to a list, or taken out of it.
func toggleIn(list []string, v string) []string {
	if slices.Contains(list, v) {
		return slices.DeleteFunc(slices.Clone(list), func(s string) bool { return s == v })
	}
	return append(slices.Clone(list), v)
}

var (
	sourceSeparators    = regexp.MustCompile(`[,;\s]+`)
	recipientSeparators = regexp.MustCompile(`[,;]+`)
)

// splitList is a line split as the webview splits it, the empty parts left
// out.
func splitList(s string, sep *regexp.Regexp) []string {
	var out []string
	for _, p := range sep.Split(s, -1) {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// priorityOf is saveRoute's reading of the priority: a number typed is kept,
// 0 included, since routes are read in ascending priority and 0 is how one is
// read first; nothing typed, or not a number, is the default.
func priorityOf(s string) int {
	v, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return 100
	}
	return int(v)
}

// route is the rule as the form describes it, every field it does not show
// kept.
func (e *routeEditor) route() notify.Route {
	r := e.base
	r.Name, r.Enabled, r.Stop, r.Always = strings.TrimSpace(e.name.Text()), e.enabled.Value, e.stop.Value, e.always.Value
	r.Priority = priorityOf(e.priority.Text())
	r.Match.Categories = slices.Clone(e.categories)
	r.Match.MinSeverity = ""
	if e.severity.Selected > 0 {
		r.Match.MinSeverity = routeSeverities[e.severity.Selected-1]
	}
	r.Match.Sources = splitList(e.sources.Text(), sourceSeparators)
	r.Match.OIDPrefix = e.oidPrefix.Text()
	r.Match.QuietHours = nil
	if from, to := strings.TrimSpace(e.from.Text()), strings.TrimSpace(e.to.Text()); from != "" || to != "" {
		r.Match.QuietHours = &notify.Window{From: from, To: to}
	}
	r.SinkIDs = slices.Clone(e.sinkIDs)
	return r
}

func (u *ui) updateRouteEditor(gtx C) {
	f := &u.settings.notify
	e := f.route
	if e.dlg.Dismissed(gtx) || e.cancel.Clicked(gtx) {
		f.route = nil
		return
	}
	for i := range e.cats {
		if e.cats[i].Clicked(gtx) {
			e.categories = toggleIn(e.categories, eventCategories[i])
		}
	}
	for _, s := range f.sinks {
		click := e.sinkClicks[s.ID]
		if click == nil {
			click = new(widget.Clickable)
			e.sinkClicks[s.ID] = click
		}
		if click.Clicked(gtx) {
			e.sinkIDs = toggleIn(e.sinkIDs, s.ID)
		}
	}
	if e.clearQuiet.Clicked(gtx) {
		e.from.SetText("")
		e.to.SetText("")
	}
	e.severity.Update(gtx, len(routeSeverities)+1)
	e.pace.update(gtx)
	save, try := e.save.Clicked(gtx), e.try.Clicked(gtx)
	if (save || try) && !e.saving {
		r := e.route()
		if save && r.Name == "" {
			u.m.tell(message{key: "notify.nameRequired"}, kit.StateBad)
			return
		}
		pace, wrong := e.pace.pace(u.oidWritten)
		if wrong != nil {
			u.m.tell(*wrong, kit.StateBad)
			return
		}
		r.Pace = pace
		if try {
			u.openRuleTester(&r, nil)
			return
		}
		e.saving = true
		src, gen := u.app, f.gen
		go func() {
			_, err := src.SaveRoute(e.was, r)
			u.m.post(func() {
				if f.gen != gen || f.route != e {
					return
				}
				e.saving = false
				if err != nil {
					u.failed(err)
					return
				}
				f.route = nil
				u.m.tell(message{key: "notify.routeSaved"}, kit.StateGood)
				u.readNotify()
			})
		}()
	}
}

func (u *ui) routeEditorDialog(gtx C) {
	f := &u.settings.notify
	e := f.route
	th, tr := u.th, u.tr
	c := th.C
	field := func(label string, w layout.Widget, hint string) layout.Widget {
		return func(gtx C) D {
			return u.labelled(gtx, label, func(gtx C) D {
				if hint == "" {
					return w(gtx)
				}
				return u.rows(gtx, 4, w, u.sub(hint))
			})
		}
	}
	sevs := []string{tr.T("notify.any")}
	for _, s := range routeSeverities {
		sevs = append(sevs, u.vocabulary(severityKeys, s))
	}
	cats := make([]func(C) D, len(eventCategories))
	for i, k := range eventCategories {
		cats[i] = func(gtx C) D {
			return u.chip(gtx, &e.cats[i], u.vocabulary(categoryKeys, k), slices.Contains(e.categories, k), c.Accent, false, nil)
		}
	}
	var sinks []func(C) D
	for _, s := range f.sinks {
		click := e.sinkClicks[s.ID]
		if click == nil {
			continue
		}
		sinks = append(sinks, func(gtx C) D {
			return u.chip(gtx, click, s.Name, slices.Contains(e.sinkIDs, s.ID), c.Accent, false, nil)
		})
	}
	deliverTo := func(gtx C) D {
		rows := []layout.Widget{func(gtx C) D { return kit.Flow(gtx, 6, sinks...) }}
		if names := onlyTraps(e.categories, e.sinkIDs, f.sinks); names != "" {
			rows = append(rows, u.note(tr.T("notify.trap.onlyTraps", "sink", names), false))
		}
		return u.rows(gtx, 6, rows...)
	}
	during := []layout.Widget{th.Checkbox(&e.always, tr.T("native.maint.always")).Layout, u.sub(tr.T("native.maint.alwaysHint"))}
	if u.maint.earlier {
		during = nil // the server knows no maintenance, and would not keep it
	}
	body := func(gtx C) D {
		return u.rows(gtx, 14, slices.Concat([]layout.Widget{
			field(tr.T("notify.name"), th.Field(&e.name, "Critique → NOC").Layout, ""),
			field(tr.T("notify.matchCategories"), func(gtx C) D { return kit.Flow(gtx, 6, cats...) }, tr.T("notify.emptyMeansAll")),
			func(gtx C) D {
				return layout.Flex{}.Layout(gtx,
					layout.Flexed(1, field(tr.T("notify.minSeverity"), th.Select(&e.severity, sevs...).Layout, "")),
					layout.Rigid(layout.Spacer{Width: 12}.Layout),
					layout.Rigid(field(tr.T("notify.priority"), th.Field(&e.priority, "").Wide(110).Layout, "")),
				)
			},
			field(tr.T("notify.sources"), th.Field(&e.sources, "10.0.0.0/8 sw-*").Code().Layout, tr.T("notify.sourcesHint")),
			field(tr.T("notify.oidPrefix"), th.Field(&e.oidPrefix, "1.3.6.1.2.1.2").Code().Layout, ""),
			field(tr.T("notify.quietHours"), func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(th.Field(&e.from, "HH:MM").Code().Wide(110).Layout),
					layout.Rigid(layout.Spacer{Width: 8}.Layout),
					layout.Rigid(th.Label(13, c.Muted, "→").Layout),
					layout.Rigid(layout.Spacer{Width: 8}.Layout),
					layout.Rigid(th.Field(&e.to, "HH:MM").Code().Wide(110).Layout),
					layout.Rigid(layout.Spacer{Width: 8}.Layout),
					layout.Rigid(th.Button(&e.clearQuiet, kit.Tertiary, tr.T("common.clear")).Smaller().Layout),
				)
			}, tr.T("notify.quietHoursHint")),
			field(tr.T("notify.deliverTo"), deliverTo, ""),
			field(tr.T("notify.pace.title"), u.paceView(&e.pace, onlyTraps(nil, e.sinkIDs, f.sinks)), ""),
			th.Checkbox(&e.enabled, tr.T("notify.enabled")).Layout,
			th.Checkbox(&e.stop, tr.T("notify.stopAfter")).Layout,
			u.sub(tr.T("notify.stopHint")),
		}, during)...)
	}
	th.Dialog(&e.dlg, tr.T("notify.routeEditor")).WithIcon("route").Wide(560).Layout(gtx,
		func(gtx C) D {
			return material.List(th.Material(), &e.list).Layout(gtx, 1, func(gtx C, _ int) D {
				return layout.UniformInset(20).Layout(gtx, body)
			})
		},
		func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(th.Button(&e.try, kit.Tertiary, tr.T("native.trial.try")).WithIcon("zap").Off(e.saving).Layout),
				layout.Flexed(1, func(gtx C) D { return D{Size: gtx.Constraints.Min} }),
				layout.Rigid(th.Button(&e.cancel, kit.Secondary, tr.T("common.cancel")).Layout),
				layout.Rigid(layout.Spacer{Width: 10}.Layout),
				layout.Rigid(th.Button(&e.save, kit.Primary, tr.T("common.save")).Off(e.saving).Layout),
			)
		})
}
