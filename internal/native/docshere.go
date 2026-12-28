package native

import (
	"strings"
	"time"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/widget"

	"SnmpLens/internal/app"
	"SnmpLens/internal/native/icon"
	"SnmpLens/internal/native/kit"
)

// What the documentation shows of here, in the pages themselves (data-here): how things
// are at this moment in this SnmpLens, beside what is said of them. It asks nothing of any
// device, and says no more than the window itself shows somewhere.

// docsHere is what has to be asked for to say it, read again while it is on screen.
type docsHere struct {
	read   time.Time
	asking bool
	// links open what a fact is about, by its place.
	links map[string]*widget.Clickable

	service   app.SystemServiceLink
	sinksRead bool
	sinksOn   int
	givenUp   int
	agent     app.AgentSettings
	dir       string
	profiles  int
}

// docsFact is a line of it.
type docsFact struct {
	state kit.State
	text  string
	// at is the place it is about.
	at string
}

// docsHereKinds are what a page may ask for, held by a test to what the pages do.
var docsHereKinds = map[string]func(u *ui, h *docsHere, f head) []docsFact{
	"targets": func(u *ui, h *docsHere, f head) []docsFact {
		out := []docsFact{{kit.StateValue, u.tr.T("native.docs.here.targets", "count", f.targets), "targets"}}
		silent := 0
		for _, c := range u.checks {
			if !c.running && c.Error != "" {
				silent++
			}
		}
		if silent > 0 {
			out = append(out, docsFact{kit.StateWarn, u.tr.T("native.docs.here.silent", "count", silent), "targets"})
		}
		return out
	},
	"traps": func(u *ui, h *docsHere, f head) []docsFact {
		out := []docsFact{{kit.StateWarn, u.tr.T("native.docs.here.deaf", "port", f.trapPort), "traps"}}
		if f.listening {
			out = []docsFact{
				{kit.StateGood, u.tr.T("native.docs.here.listening", "port", f.trapPort), "traps"},
				{kit.StateValue, u.tr.T("native.docs.here.received", "count", f.traps), "traps"},
			}
		}
		if n := len(u.traps.refused); n > 0 {
			out = append(out, docsFact{kit.StateWarn, u.tr.T("native.docs.here.refused", "count", n), "traps"})
		}
		return out
	},
	"mibs": func(u *ui, h *docsHere, f head) []docsFact {
		if u.mib.loading {
			return []docsFact{{kit.StateValue, u.tr.T("native.docs.here.loading"), "mib/library"}}
		}
		loaded, failed := countLoads(u.mib.diagnostics)
		out := []docsFact{{kit.StateGood, u.tr.T("native.docs.here.mibs", "count", loaded), "mib/library"}}
		if failed > 0 {
			out = append(out, docsFact{kit.StateWarn, u.tr.T("native.docs.here.mibsFailed", "count", failed), "mib/library"})
		}
		return out
	},
	"monitoring": func(u *ui, h *docsHere, f head) []docsFact {
		return []docsFact{{ifGood(u.drawn.watched > 0), u.tr.T("native.status.watched", "count", u.drawn.watched), "monitor"}}
	},
	"alerts": func(u *ui, h *docsHere, f head) []docsFact {
		state := kit.StateGood
		if f.unacked > 0 {
			state = kit.StateWarn
		}
		return []docsFact{{state, u.tr.T("native.docs.here.alerts", "count", f.unacked), "events"}}
	},
	"notify": func(u *ui, h *docsHere, f head) []docsFact {
		if !h.sinksRead {
			return nil // or it is not theirs to know
		}
		out := []docsFact{{ifGood(h.sinksOn > 0), u.tr.T("native.docs.here.sinks", "count", h.sinksOn), "settings/notify"}}
		if h.givenUp > 0 {
			out = append(out, docsFact{kit.StateBad, u.tr.T("native.docs.here.givenUp", "count", h.givenUp), "settings/notify"})
		}
		return out
	},
	"service": func(u *ui, h *docsHere, f head) []docsFact {
		key, state := "native.docs.here.serviceNone", kit.StateValue
		switch l := h.service; {
		case !l.Supported:
			key = "native.docs.here.serviceNever"
		case !l.Installed:
		case l.State != "running":
			key, state = "native.docs.here.serviceStopped", kit.StateWarn
		case l.Driving:
			key, state = "native.docs.here.serviceDriven", kit.StateGood
		default:
			key, state = "native.docs.here.serviceApart", kit.StateWarn
		}
		return []docsFact{{state, u.docsHereWord(key), "settings/service"}}
	},
	"agent": func(u *ui, h *docsHere, f head) []docsFact {
		out := []docsFact{{kit.StateValue, u.tr.T("native.docs.here.agentOff"), "settings/agent"}}
		if h.agent.Enabled {
			out[0] = docsFact{kit.StateGood, u.tr.T("native.docs.here.agentOn", "count", grantedTargets(h.agent)), "settings/agent"}
		}
		if u.m.assist.found {
			out = append(out, docsFact{kit.StateGood, u.tr.T("native.docs.here.assistant", "name", u.m.assist.program.Name), "assistant"})
		} else {
			out = append(out, docsFact{kit.StateValue, u.tr.T("native.docs.here.noAssistant"), ""})
		}
		return out
	},
	"team": func(u *ui, h *docsHere, f head) []docsFact {
		t := u.team.now
		switch {
		case !t.Joined:
			return []docsFact{{kit.StateValue, u.tr.T("native.docs.here.alone"), "settings/server"}}
		case !t.Connected:
			return []docsFact{{kit.StateBad, u.tr.T("native.team.signLost", "server", u.anon.shownText(u.teamName())), "settings/server"}}
		}
		return []docsFact{{kit.StateGood, u.tr.T("native.team.signTip", "server", u.anon.shownText(u.teamName()), "user", u.anon.shownText(t.Name), "role", u.say(roleWords[t.Role])), "settings/server"}}
	},
	"simulator": func(u *ui, h *docsHere, f head) []docsFact {
		return []docsFact{{ifGood(f.simulated.running > 0), u.tr.T("native.docs.here.simulated", "count", f.simulated.total, "running", f.simulated.running), "simulator"}}
	},
	"identifiers": func(u *ui, h *docsHere, f head) []docsFact {
		return []docsFact{
			{kit.StateValue, u.tr.T("native.docs.here.version", "version", f.version), "settings/snmp"},
			{kit.StateValue, u.tr.T("native.docs.here.profiles", "count", h.profiles), "settings/snmp"},
		}
	},
	"references": func(u *ui, h *docsHere, f head) []docsFact {
		var out []docsFact
		for _, r := range [][2]string{{u.tr.T("native.settings.timeServers"), f.refs.Time}, {u.tr.T("native.settings.dnsServers"), f.refs.DNS}, {u.tr.T("native.settings.dhcpServers"), f.refs.DHCP}} {
			said := u.anon.shownText(strings.TrimSpace(r[1]))
			if said == "" {
				said = u.tr.T("native.docs.here.none")
			}
			out = append(out, docsFact{ifGood(strings.TrimSpace(r[1]) != ""), strings.TrimSuffix(r[0], ":") + ": " + said, "settings/general"})
		}
		if f.time.On() {
			out = append(out, docsFact{kit.StateGood, u.tr.T("native.docs.here.timeWatched", "every", roundText(f.time.Every)), "network/clocks"})
		}
		return out
	},
	"files": func(u *ui, h *docsHere, f head) []docsFact {
		if u.anon.on || h.dir == "" {
			return nil // the name of an account is in it
		}
		return []docsFact{{kit.StateValue, u.tr.T("native.docs.here.kept", "path", h.dir), ""}}
	},
	"update": func(u *ui, h *docsHere, f head) []docsFact {
		out := []docsFact{{kit.StateValue, "SnmpLens " + u.version, "settings/general"}}
		if i := u.upd.info; i.Available {
			out = append(out, docsFact{kit.StateWarn, u.tr.T("native.docs.here.newer", "version", i.LatestVersion), "settings/general"})
		}
		return out
	},
}

func ifGood(on bool) kit.State {
	if on {
		return kit.StateGood
	}
	return kit.StateValue
}

// docsHereWord is a state of the service in words.
func (u *ui) docsHereWord(key string) string { return u.say(message{key: key}) }

// docsHereView is the block of a page that says how things are here.
func (u *ui) docsHereView(gtx C, kind string) D {
	d, th, c := &u.docs, u.th, u.th.C
	facts := docsHereKinds[kind]
	if facts == nil || u.closed() {
		return D{}
	}
	u.docsHereRead(gtx)
	lines := facts(u, &d.here, u.m.headNow())
	if len(lines) == 0 {
		return D{}
	}
	if d.here.links == nil {
		d.here.links = map[string]*widget.Clickable{}
	}
	return th.Card(gtx, 10, func(gtx C) D {
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		rows := []layout.Widget{th.Label(11.5, c.Muted, u.tr.T("native.docs.here.title")).Bold().Layout}
		for i, l := range lines {
			w := func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx C) D { return th.Mark(gtx, c.Kind(l.state), 8) }),
					layout.Rigid(layout.Spacer{Width: 10}.Layout),
					layout.Flexed(1, th.Label(13, c.Text, l.text).Wrapped(3).Layout),
					layout.Rigid(func(gtx C) D {
						if l.at == "" {
							return D{}
						}
						return icon.Layout(gtx, "arrow-up-right", 13, c.Muted)
					}))
			}
			if l.at == "" {
				rows = append(rows, func(gtx C) D { return layout.Inset{Left: 8, Top: 4, Bottom: 4, Right: 8}.Layout(gtx, w) })
				continue
			}
			key := kind + string(rune('0'+i)) + l.at
			click := d.here.links[key]
			if click == nil {
				click = new(widget.Clickable)
				d.here.links[key] = click
			}
			rows = append(rows, func(gtx C) D { return u.docsRow(gtx, click, w) })
		}
		return u.rows(gtx, 0, rows...)
	})
}

func (u *ui) docsHereUpdate(gtx C) {
	for key, click := range u.docs.here.links {
		if click.Clicked(gtx) {
			for i := range key {
				if key[i] >= '0' && key[i] <= '9' {
					u.goPlace(gtx, key[i+1:], "")
					break
				}
			}
		}
	}
}

// docsHereRead asks for what is not in the window already, now and then.
func (u *ui) docsHereRead(gtx C) {
	h := &u.docs.here
	if due := h.read.Add(docsHereEvery); h.asking || gtx.Now.Before(due) {
		if !h.asking {
			gtx.Execute(op.InvalidateCmd{At: due})
		}
		return
	}
	h.asking, h.read = true, gtx.Now
	src := u.app
	go func() {
		var got docsHere
		got.service = src.SystemServiceStatus()
		if sinks, err := src.NotifyListSinks(); err == nil {
			got.sinksRead = true
			for _, s := range sinks {
				if s.Enabled {
					got.sinksOn++
				}
			}
		}
		if dead, err := src.NotifyListDeliveries("dead", 200); err == nil {
			got.givenUp = len(dead)
		}
		got.agent = src.AgentSettings()
		got.dir = src.KeptIn()
		got.profiles = len(src.Targets().Profiles)
		u.m.post(func() {
			got.links, got.read = h.links, h.read
			*h = got
		})
	}()
}
