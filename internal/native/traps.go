package native

// The Traps tab: the notifications that arrived since the window opened, as
// TrapPanel.svelte lists them, who the listener hears, and a trap or an
// INFORM sent by hand. The durable record is the Events tab's.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"gioui.org/op"
	"gioui.org/widget"

	"SnmpLens/internal/app"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/mib"
	"SnmpLens/pkg/snmp"
)

// trapSource is what the Traps tab asks of the application.
type trapSource interface {
	ListenForTraps() (snmp.TrapListenerInfo, error)
	StopTrapListener()
	TrapListenerEngineID() string
	SendTrap(target string, port int, community, version, trapOid string, variables []snmp.TrapVariable) error
	SendInform(target string, port int, community, version, trapOid string, variables []snmp.TrapVariable) snmp.InformResult
	GetOidDetails(oid string) mib.OidDetails
	ResolveOid(oid string) mib.OidInfo
}

// maxTraps is how many the list keeps, trapStore's MAX_TRAPS_DEFAULT: the
// newest, the oldest dropped.
const maxTraps = 1000

// trapGateWindow is how long one toast stands for the traps after it, as
// trapStore's trapToastGate: the first is said, the rest as "and N more".
const trapGateWindow = 3 * time.Second

// clearConfirmFor is how long Clear All waits for its confirmation.
const clearConfirmFor = 3 * time.Second

// snmpTrapOID is snmpTrapOID.0, whose value names the notification, and
// messageVar the column of a string some vendors carry the message in
// (Trap.svelte's .1.4.1.8955.1.8.1.6).
const (
	snmpTrapOID = "1.3.6.1.6.3.1.1.4.1.0"
	messageVar  = ".1.4.1.8955.1.8.1.6"
)

// trapVar is one varbind of a notification, as the "newTrap" event carries
// it.
type trapVar struct {
	OID   string
	Type  string
	Value any
	// Sent are its octets in hexadecimal, when Value does not say them.
	Sent string
	// copyOID and copyValue are its copy buttons.
	copyOID, copyValue widget.Clickable
}

// trapItem is one notification of the list.
type trapItem struct {
	seq     int
	at      time.Time
	source  string
	version string // gosnmp's: "1", "2c", "3"
	pdu     string // Trap or Inform
	vars    []*trapVar
	// v1 is an SNMPv1 trap's header: generic-trap and specific-trap.
	v1    map[string]any
	quiet bool // its device is in maintenance
	// raw is the payload as it came, which the exports write.
	raw json.RawMessage
	// searched is what a search looks in, in lower case, made by the first.
	searched        string
	open            bool
	row, copySource widget.Clickable
	ask             widget.Clickable
	askTip          kit.Tip
	messageTip      kit.Tip
	sourceTip       kit.Tip
}

// readTrap is a "newTrap" event's payload read as the renderer reads it,
// through its JSON. A number stays the integer it was sent as.
func readTrap(data any) (*trapItem, error) {
	raw, err := json.Marshal(data)
	if err != nil {
		return nil, err
	}
	var msg struct {
		Source    string           `json:"source"`
		Version   string           `json:"version"`
		PduType   string           `json:"pduType"`
		Timestamp string           `json:"timestamp"`
		Variables []map[string]any `json:"variables"`
		V1        map[string]any   `json:"v1"`
		// Maintenance says that its device is in one: the desktop is not told.
		Maintenance bool `json:"maintenance"`
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&msg); err != nil {
		return nil, err
	}
	t := &trapItem{source: msg.Source, version: msg.Version, pdu: msg.PduType, v1: msg.V1, raw: raw, quiet: msg.Maintenance}
	if t.pdu == "" {
		t.pdu = "Trap"
	}
	if at, err := time.Parse(time.RFC3339Nano, msg.Timestamp); err == nil {
		t.at = at
	} else {
		t.at = time.Now()
	}
	for _, v := range msg.Variables {
		oid, _ := v["oid"].(string)
		typ, _ := v["type"].(string)
		sent, _ := v["octets"].(string)
		t.vars = append(t.vars, &trapVar{OID: strings.TrimPrefix(oid, "."), Type: typ, Value: plainNumber(v["value"]), Sent: sent})
	}
	return t, nil
}

// plainNumber is a JSON number as the integer it was, or the float it was
// written as.
func plainNumber(v any) any {
	n, ok := v.(json.Number)
	if !ok {
		return v
	}
	if i, err := n.Int64(); err == nil {
		return i
	}
	if u, err := strconv.ParseUint(n.String(), 10, 64); err == nil {
		return u
	}
	f, _ := n.Float64()
	return f
}

// trapOIDOf is the notification's snmpTrapOID.0 value, or "".
func (t *trapItem) trapOIDOf() string {
	for _, v := range t.vars {
		if v.OID == snmpTrapOID || strings.HasSuffix(v.OID, ".1.6.3.1.1.4.1.0") || v.OID == "snmpTrapOID.0" {
			s := strings.TrimPrefix(fmt.Sprint(v.Value), ".")
			if s != "<nil>" {
				return s
			}
		}
	}
	return ""
}

// trapLabel is utils/vendor.js's: the name a MIB gives it, or its vendor
// beside the OID — the vendor alone does not say which trap.
func trapLabel(d mib.OidDetails, oid string) string {
	if d.Vendor != "" {
		return d.Vendor + " · " + oid
	}
	if d.Name != "" {
		return d.Name
	}
	return oid
}

// oidLabel is utils/vendor.js's: the vendor, else the name, else nothing.
func oidLabel(d mib.OidDetails) string {
	if d.Vendor != "" {
		return d.Vendor
	}
	return d.Name
}

// trapMessage is Trap.svelte's headline: the trap's name, with the
// message a vendor carries in a string after it.
func (u *ui) trapMessage(t *trapItem) string {
	var desc string
	if oid := t.trapOIDOf(); oid != "" {
		desc = trapLabel(u.traps.details(u.app, oid), oid)
	} else if t.version == "1" {
		desc = u.tr.T("traps.snmpv1Trap")
	} else {
		desc = u.tr.T("traps.snmpv2v3Inform")
	}
	for _, v := range t.vars {
		if strings.HasSuffix(v.OID, messageVar) && v.Value != nil && fmt.Sprint(v.Value) != "" {
			return desc + ": " + fmt.Sprint(v.Value)
		}
	}
	return desc
}

// shown is a varbind's value as the Operations tab writes it.
func (x *trapVar) shown(info mib.OidInfo, locale string) string {
	v := x.Value
	if v == nil {
		return "-"
	}
	if f, ok := v.(float64); ok && f == math.Trunc(f) && math.Abs(f) < 1<<53 {
		v = int64(f)
	}
	switch v.(type) {
	case map[string]any, []any:
		raw, _ := json.Marshal(v)
		return string(raw)
	}
	return resultText(&snmp.Result{Oid: x.OID, Type: x.Type, Value: v, Sent: x.Sent}, info, locale)
}

// trapsPage is the tab's state.
type trapsPage struct {
	list []*trapItem // newest first
	seq  int
	// names are the MIB's details by OID, asked once each.
	names map[string]mib.OidDetails
	// labels are the targets' labels by address, read again now and then.
	labels   map[string]string
	labelsAt time.Time

	toggle, sendToggle, clear, manage widget.Clickable
	// exportCSV and exportJSON write the notifications the filters leave.
	exportCSV, exportJSON widget.Clickable
	busy                  bool
	sendOpen              bool
	// clearAsked is when Clear All was pressed once; a second press within
	// clearConfirmFor clears.
	clearAsked time.Time
	// refused are the users the listener would not take when it was last
	// handed them, with its reasons.
	refused  []snmp.TrapUserRefusal
	engineID string

	search             widget.Editor
	version, pdu, span kit.Select
	rows               kit.Rows
	// users are who the listener hears, read when the tab is opened and
	// after the settings are saved; shown is whether it was open last frame.
	users                                  []receptionUser
	shown                                  bool
	userTips                               map[string]*kit.Tip
	excludedTip, anyTip, offTip, engineTip kit.Tip

	// gateEnds is when the current toast window ends, and more how many
	// traps arrived in it after the first.
	gateEnds time.Time
	more     int

	send trapSender
}

// details is what the loaded MIBs say of oid, asked once.
func (p *trapsPage) details(src trapSource, oid string) mib.OidDetails {
	if p.names == nil {
		p.names = map[string]mib.OidDetails{}
	}
	d, ok := p.names[oid]
	if !ok {
		d = src.GetOidDetails(oid)
		p.names[oid] = d
	}
	return d
}

// arrived puts what came since the last frame at the top of the list, and
// says it as trapStore does when the tab is not the one shown: the first of
// a burst at once, the rest as one "and N more" when the burst is over.
func (u *ui) trapsArrived(gtx C, in []*trapItem) {
	p := &u.traps
	now := gtx.Now
	shown := tabs[u.tab.Selected].id == tabTraps
	if !shown {
		// Opened again, the tab reads who the listener hears again.
		p.shown = false
	}
	if p.more > 0 && !now.Before(p.gateEnds) {
		u.announce(gtx, u.tr.T("traps.moreTrapsReceived", "count", p.more), kit.StateValue)
		p.more = 0
	}
	if len(in) == 0 {
		return
	}
	for _, t := range in {
		p.seq++
		t.seq = p.seq
		if shown {
			continue
		}
		if now.Before(p.gateEnds) {
			p.more++
			continue
		}
		p.gateEnds = now.Add(trapGateWindow)
		u.announce(gtx, u.tr.T("traps.newTrapReceived", "type", t.pdu, "source", t.source), kit.StateValue)
	}
	// They came oldest first; the list is newest first.
	for i, j := 0, len(in)-1; i < j; i, j = i+1, j-1 {
		in[i], in[j] = in[j], in[i]
	}
	p.list = append(in, p.list...)
	if len(p.list) > maxTraps {
		p.list = p.list[:maxTraps]
	}
	if p.more > 0 {
		gtx.Execute(op.InvalidateCmd{At: p.gateEnds})
	}
}

// startOrStop is the tab's first button.
func (u *ui) startOrStop(listening bool, port int) {
	p := &u.traps
	if p.busy {
		return
	}
	p.busy = true
	src := u.app
	go func() {
		if listening {
			src.StopTrapListener()
			u.m.tell(message{key: "traps.listenerStopped2"}, kit.StateValue)
			u.m.post(func() { p.busy = false })
			u.m.refreshHead()
			return
		}
		info, err := src.ListenForTraps()
		if err != nil {
			u.m.tell(message{key: "traps.listenerStartFailed", args: []any{"error", u.reason(err)}}, kit.StateBad)
			u.m.post(func() { p.busy = false })
			u.m.refreshHead()
			return
		}
		u.m.tell(message{key: "traps.listenerStarted", args: []any{"port", port}}, kit.StateGood)
		for _, r := range info.Refused {
			u.m.tell(message{key: "profiles.trapUserRefused", args: []any{"user", r.User, "reason", r.Reason}}, kit.StateWarn)
		}
		u.m.post(func() { p.busy, p.refused = false, info.Refused })
		u.m.refreshHead()
	}()
}

// filtered is the list as the filters leave it, TrapPanel.svelte's
// reactive block.
func (p *trapsPage) filtered(now time.Time) []*trapItem {
	search := strings.ToLower(p.search.Text())
	version := []string{"", "1", "2c", "3"}[p.version.Selected]
	pdu := []string{"", "Trap", "Inform"}[p.pdu.Selected]
	minutes := []int{0, 5, 15, 30, 60}[p.span.Selected]
	var out []*trapItem
	for _, t := range p.list {
		if search != "" && !t.matches(search) {
			continue
		}
		if version != "" && t.version != version {
			continue
		}
		if pdu != "" && t.pdu != pdu {
			continue
		}
		if minutes > 0 && t.at.Before(now.Add(-time.Duration(minutes)*time.Minute)) {
			continue
		}
		out = append(out, t)
	}
	return out
}

// matches is the search: the source, or any varbind's OID or value.
func (t *trapItem) matches(lower string) bool {
	if t.searched == "" {
		// Nothing of a notification changes once it is here, and each frame
		// searches a thousand. A search is one line, so it finds nothing
		// that runs from one of these to the next.
		in := []string{t.source}
		for _, v := range t.vars {
			raw, _ := json.Marshal(v.Value)
			in = append(in, v.OID, string(raw))
		}
		t.searched = strings.ToLower(strings.Join(in, "\n"))
	}
	return strings.Contains(t.searched, lower)
}

// reception is utils/credentialProfiles.js's trapReception: every SNMPv3
// identity, and whether the listener accepts it.
type receptionUser struct {
	ref, name, user, level string
	accepted               bool
}

func reception(ids app.SnmpIdentifiers) []receptionUser {
	var out []receptionUser
	if ids.V3.User != "" {
		out = append(out, receptionUser{ref: "default", user: ids.V3.User, level: ids.V3.SecLevel, accepted: ids.AcceptDefaultUser})
	}
	for _, p := range ids.Profiles {
		if p.Version != "v3" || p.V3.User == "" {
			continue
		}
		out = append(out, receptionUser{ref: p.ID, name: p.Name, user: p.V3.User, level: p.V3.SecLevel, accepted: p.AcceptTraps})
	}
	return out
}

// readReception reads who the listener hears, and the engine ID a device
// sending INFORMs is told, away from the window's goroutine.
func (u *ui) readReception() {
	p := &u.traps
	src := u.app
	go func() {
		ids, err := src.SnmpIdentifiers()
		id := src.TrapListenerEngineID()
		u.m.post(func() {
			p.engineID = id
			if err == nil {
				p.users = reception(ids)
			}
		})
	}()
}

// trapSender is the form TrapPanel.svelte shows under Send Trap.
type trapSender struct {
	target, port, community, oid widget.Editor
	version, kind                kit.Select
	vars                         []*sendVar
	add, send                    widget.Clickable
	sending                      bool
	ready                        bool
	// defaultCommunity is what an empty community field sends, shown in
	// it as the webview shows it.
	defaultCommunity string
}

// sendVar is one varbind the form sends.
type sendVar struct {
	oid, value widget.Editor
	typ        kit.Select
	remove     widget.Clickable
}

// sendTypes are the types a varbind may be sent as, by gosnmp's names.
var sendTypes = []string{"Integer", "OctetString", "OID", "TimeTicks"}

// prepare gives the form TrapPanel.svelte's first values.
func (f *trapSender) prepare() {
	if f.ready {
		return
	}
	f.ready = true
	for _, ed := range []*widget.Editor{&f.target, &f.port, &f.community, &f.oid} {
		single(ed, "")
	}
	f.port.Filter, f.port.MaxLen = "0123456789", 5
	f.port.SetText(strconv.Itoa(snmp.DefaultTrapPort))
	f.oid.SetText("1.3.6.1.4.1.99999.1")
	f.version.Selected = 1 // v2c
}

// usualCommunity is what notifications are sent with where nobody chose another.
const usualCommunity = "public"

// sendVersions and sendKinds are the form's selects, by value.
var (
	sendVersions = []string{"v1", "v2c"}
	sendKinds    = []string{"trap", "inform"}
)

// sendNow sends what the form says, as handleSendTrap does: a trap is said
// sent, an INFORM acknowledged or not — an unacknowledged INFORM is one that
// did not arrive.
func (u *ui) sendNow(defaultCommunity string) {
	f := &u.traps.send
	target := strings.TrimSpace(f.target.Text())
	oid := strings.TrimSpace(f.oid.Text())
	if target == "" {
		u.m.tell(message{key: "traps.enterTarget"}, kit.StateBad)
		return
	}
	if oid == "" {
		u.m.tell(message{key: "traps.enterTrapOid"}, kit.StateBad)
		return
	}
	port, _ := strconv.Atoi(f.port.Text())
	community := f.community.Text()
	if community == "" {
		community = defaultCommunity
	}
	version := sendVersions[f.version.Selected]
	inform := sendKinds[f.kind.Selected] == "inform"
	var vars []snmp.TrapVariable
	for _, v := range f.vars {
		if o := strings.TrimSpace(v.oid.Text()); o != "" {
			vars = append(vars, snmp.TrapVariable{Oid: o, Type: sendTypes[v.typ.Selected], Value: v.value.Text()})
		}
	}
	f.sending = true
	src := u.app
	go func() {
		defer u.m.post(func() { f.sending = false })
		if inform {
			res := src.SendInform(target, port, community, version, oid, vars)
			if res.Error != "" || !res.Acknowledged {
				why := res.Error
				if why == "" {
					why = u.tr.T("traps.informNoAck")
				}
				u.m.tell(message{key: "traps.informFailed", args: []any{"error", why}}, kit.StateBad)
				return
			}
			u.m.tell(message{key: "traps.informAcked", args: []any{"target", target, "ms", res.ResponseTimeMs}}, kit.StateGood)
			return
		}
		if err := src.SendTrap(target, port, community, version, oid, vars); err != nil {
			u.m.tell(message{key: "traps.trapSendFailed", args: []any{"error", u.reason(err)}}, kit.StateBad)
			return
		}
		u.m.tell(message{key: "traps.trapSent", args: []any{"target", target, "port", port}}, kit.StateGood)
	}()
}

// trapsUpdate reads what was done on the tab since the last frame.
func (u *ui) trapsUpdate(gtx C, f frame) {
	p := &u.traps
	if !p.shown {
		p.shown = true
		u.readReception()
	}
	if p.toggle.Clicked(gtx) {
		u.startOrStop(f.head.listening, f.head.trapPort)
	}
	if p.exportCSV.Clicked(gtx) {
		u.saveExport(export{name: "traps-" + fileStamp(time.Now()) + ".csv", filter: csvFilter,
			data: []byte(trapsCSV(p.filtered(gtx.Now)))})
	}
	if p.exportJSON.Clicked(gtx) {
		u.saveExport(export{name: "traps-" + fileStamp(time.Now()) + ".json", filter: jsonFilter,
			data: []byte(trapsJSON(p.filtered(gtx.Now)))})
	}
	if p.sendToggle.Clicked(gtx) {
		p.sendOpen = !p.sendOpen
		p.send.prepare()
		if p.sendOpen {
			src, s := u.app, &p.send
			go func() {
				if ids, err := src.SnmpIdentifiers(); err == nil {
					community := ids.Community
					if app.KeptByServer(community) {
						// A trap is sent from here, and the server's stays there.
						community = usualCommunity
					}
					u.m.post(func() { s.defaultCommunity = community })
				}
			}()
		}
	}
	if p.clear.Clicked(gtx) {
		if !p.clearAsked.IsZero() && gtx.Now.Sub(p.clearAsked) < clearConfirmFor {
			p.list, p.clearAsked = nil, time.Time{}
			u.m.clearTraps()
			u.announce(gtx, u.tr.T("traps.allCleared"), kit.StateValue)
		} else {
			p.clearAsked = gtx.Now
			gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(clearConfirmFor)})
		}
	}
	if p.manage.Clicked(gtx) {
		u.openSection("snmp")
	}
	s := &p.send
	if s.add.Clicked(gtx) {
		v := &sendVar{}
		single(&v.oid, "")
		single(&v.value, "")
		v.typ.Selected = 1 // OctetString
		s.vars = append(s.vars, v)
	}
	for i := 0; i < len(s.vars); i++ {
		if s.vars[i].remove.Clicked(gtx) {
			s.vars = append(s.vars[:i], s.vars[i+1:]...)
			i--
		}
	}
	if sendKinds[s.kind.Selected] == "inform" && sendVersions[s.version.Selected] == "v1" {
		// RFC 1157 has no InformRequest: an INFORM goes as v2c.
		s.version.Selected = 1
	}
	if s.send.Clicked(gtx) && !s.sending {
		u.sendNow(s.defaultCommunity)
	}
	for _, t := range p.list {
		if t.row.Clicked(gtx) {
			t.open = !t.open
		}
		if t.copySource.Clicked(gtx) {
			u.copyAs(gtx, t.source, "Source")
		}
		if t.ask.Clicked(gtx) {
			u.askAboutTrap(t)
		}
		if !t.open {
			continue
		}
		for _, v := range t.vars {
			if v.copyOID.Clicked(gtx) {
				u.copyAs(gtx, v.OID, u.tr.T("common.oid"))
			}
			if v.copyValue.Clicked(gtx) {
				u.copyAs(gtx, fmt.Sprint(v.Value), u.tr.T("common.value"))
			}
		}
	}
	u.labelsFollow(gtx)
}

// labelsFollow keeps the names the targets have, for the tabs that name where something is
// from: the notifications, the journal, the history.
func (u *ui) labelsFollow(gtx C) {
	if p := &u.traps; gtx.Now.Sub(p.labelsAt) > 2*time.Second {
		p.labels, p.labelsAt = targetLabels(u.app.Targets()), gtx.Now
	}
}

// bindCauses are utils/trapListenerError.js's: what Go read from the system
// when the listener could not open its port, by the key that says it.
var bindCauses = map[string]string{
	"taken":      "traps.bind.taken",
	"privileged": "traps.bind.privileged",
	"reserved":   "traps.bind.reserved",
}

// trapListenerMessage is trapListenerMessage: the cause in words, or the
// system's error for a cause the list does not name.
func trapListenerMessage(data any) message {
	raw, _ := json.Marshal(data)
	var d struct {
		Port  int    `json:"port"`
		Cause string `json:"cause"`
		Error string `json:"error"`
	}
	if json.Unmarshal(raw, &d) != nil {
		return message{key: "traps.listenerError", args: []any{"error", fmt.Sprint(data)}}
	}
	if key, ok := bindCauses[d.Cause]; ok {
		return message{key: key, args: []any{"port", d.Port}}
	}
	return message{key: "traps.listenerError", args: []any{"error", d.Error}}
}

// trapRecord is a notification as the webview's list keeps it: the payload
// as it came, with an id, its type and its time where it had none.
func (t *trapItem) trapRecord() map[string]any {
	rec := map[string]any{}
	dec := json.NewDecoder(bytes.NewReader(t.raw))
	dec.UseNumber()
	_ = dec.Decode(&rec)
	if rec == nil {
		rec = map[string]any{}
	}
	if s, _ := rec["id"].(string); s == "" {
		rec["id"] = "trap-" + strconv.Itoa(t.seq)
	}
	if s, _ := rec["pduType"].(string); s == "" {
		rec["pduType"] = t.pdu
	}
	if s, _ := rec["timestamp"].(string); s == "" {
		rec["timestamp"] = t.at.UTC().Format("2006-01-02T15:04:05.000Z")
	}
	return rec
}

// trapsCSV is TrapPanel.svelte's exportCSV: a notification a line, its
// varbinds as OID=value pairs.
func trapsCSV(items []*trapItem) string {
	lines := []string{"Timestamp,Source,Version,Type,Variables"}
	for _, t := range items {
		rec := t.trapRecord()
		var vars []string
		list, _ := rec["variables"].([]any)
		for _, v := range list {
			vb, _ := v.(map[string]any)
			vars = append(vars, rawOr(vb["oid"])+"="+jsonText(vb["value"]))
		}
		lines = append(lines, csvRow(rawOr(rec["timestamp"]), rawOr(rec["source"]), rawOr(rec["version"]),
			rawOr(rec["pduType"]), strings.Join(vars, "; ")))
	}
	return strings.Join(lines, "\n")
}

// trapsJSON is exportJSON: the notifications as the list keeps them.
func trapsJSON(items []*trapItem) string {
	recs := make([]map[string]any, len(items))
	for i, t := range items {
		recs[i] = t.trapRecord()
	}
	b, err := marshalJS(recs, "  ")
	if err != nil {
		return "[]"
	}
	return string(b)
}
