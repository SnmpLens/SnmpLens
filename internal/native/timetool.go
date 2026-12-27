package native

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"sync"
	"time"

	"gioui.org/widget"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/app"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/certificate"
	"SnmpLens/pkg/ntp"
)

// The time servers' tool: everything one says of itself in every version of NTP, its NTS
// when that is asked for, and a load on one of the person's own (design/ntp.md). This
// computer answering as one is the simulator's (timeserve.go).

// timeReadings are how many times a server may be asked.
var timeReadings = []int{4, 8, 1, 16, 50, ntp.MaxReadings}

// timeLoads are what a load may ask for, in the order they are offered.
var timeLoads = []string{ntp.LoadTime, ntp.LoadSealed, ntp.LoadKeys}

// timeReport is what was found of a server, whole: what is saved.
type timeReport struct {
	Time *ntp.Report     `json:"ntp,omitempty"`
	NTS  *ntp.NTSReport  `json:"nts,omitempty"`
	Load *ntp.LoadReport `json:"load,omitempty"`
}

type timeTool struct {
	init          bool
	server        widget.Editor
	offer         kit.Select
	port, ntsPort widget.Editor
	nts           widget.Bool
	more          toolMore

	// The key signs an analysis and a load.
	key              timeKey
	readings         kit.Select
	strangers, chain widget.Bool
	other, anyway    widget.Bool
	ca               widget.Editor

	// loading shows the load's form, and asking is what it is about to send.
	loading           bool
	openLoad          widget.Clickable
	what              kit.Select
	rate, seconds     widget.Editor
	climb             widget.Bool
	asking            *ntp.Load
	confirm, abort    widget.Clickable
	rateSt, answersSt chartState

	ask  toolRun[timeReport]
	load toolRun[ntp.LoadReport]
	list widget.List
}

func (t *timeTool) ensure() {
	if t.init {
		return
	}
	t.init = true
	for _, ed := range []*widget.Editor{&t.server, &t.port, &t.ntsPort, &t.rate, &t.seconds} {
		ed.SingleLine, ed.Submit = true, true
	}
	t.key.ensure()
	t.rate.SetText("1000")
	t.seconds.SetText("10")
	t.strangers.Value = true
}

// timeKey is a symmetric key as it is typed. It is kept nowhere.
type timeKey struct {
	kind       kit.Select
	id, secret widget.Editor
}

func (k *timeKey) ensure() {
	for _, ed := range []*widget.Editor{&k.id, &k.secret} {
		ed.SingleLine, ed.Submit = true, true
	}
	k.secret.Mask = '•'
	k.id.SetText("1")
}

func (k *timeKey) update(gtx C) bool { return k.kind.Update(gtx, len(ntp.KeyKinds)+1) }

// key is the one the form has, nil for none.
func (k *timeKey) key() (*ntp.Key, error) {
	if k.kind.Selected == 0 {
		return nil, nil
	}
	id, err := strconv.ParseUint(strings.TrimSpace(k.id.Text()), 10, 32)
	if err != nil {
		return nil, errors.New("the number of a key is a whole number, as the server's file has it")
	}
	return ntp.ParseKey(uint32(id), ntp.KeyKinds[k.kind.Selected-1], k.secret.Text())
}

func (u *ui) keyTyped(form *timeKey) (*ntp.Key, bool) {
	k, err := form.key()
	if err != nil {
		u.m.tell(message{key: "native.time.keyWrong", args: []any{"error", err.Error()}}, kit.StateBad)
		return nil, false
	}
	return k, true
}

func (u *ui) timeUpdate(gtx C) {
	t := &u.network.tools.time
	t.ensure()
	t.more.update(gtx)
	offeredUpdate(gtx, &t.offer, &t.server, u.network.refs.TimeServers())
	t.key.update(gtx)
	t.readings.Update(gtx, len(timeReadings))
	t.what.Update(gtx, len(timeLoads))
	if t.openLoad.Clicked(gtx) {
		t.loading, t.asking = !t.loading, nil
	}
	if t.ask.wants(gtx, &t.server, &t.port, &t.ntsPort, &t.key.id, &t.key.secret) {
		u.askTime()
	}
	if t.load.wants(gtx, &t.rate, &t.seconds) {
		u.askLoad()
	}
	if t.abort.Clicked(gtx) {
		t.asking = nil
	}
	if t.confirm.Clicked(gtx) && t.asking != nil {
		u.loadTime(*t.asking)
		t.asking = nil
	}
	if whole := t.whole(); whole != nil {
		if t.ask.copy.Clicked(gtx) {
			u.copyAs(gtx, sectionsText(u.timeSections()), u.tr.T("native.tool.report"))
		}
		if t.ask.save.Clicked(gtx) {
			u.saveJSON("ntp", gtx.Now, whole)
		}
	}
	if t.ask.csv.Clicked(gtx) && t.load.report != nil {
		u.saveExport(export{name: "snmplens-ntp-load-" + fileStamp(t.load.report.At) + ".csv", filter: csvFilter, data: loadCSV(t.load.report)})
	}
}

// whole is all that there is of a server, nil when that is nothing.
func (t *timeTool) whole() *timeReport {
	if t.ask.report == nil && t.load.report == nil {
		return nil
	}
	var r timeReport
	if t.ask.report != nil {
		r = *t.ask.report
	}
	r.Load = t.load.report
	return &r
}

// timeServerTyped is the server and what a port's field holds, and false when they cannot
// be asked.
func (u *ui) timeServerTyped(port *widget.Editor, why string) (server string, at int, ok bool) {
	ed := &u.network.tools.time.server
	if server = strings.TrimSpace(ed.Text()); server == "" {
		server = firstOr(u.network.refs.TimeServers(), "")
		ed.SetText(server)
	}
	if server == "" {
		u.m.tell(message{key: "native.time.serverMissing"}, kit.StateBad)
		return "", 0, false
	}
	if why != "" {
		u.m.tell(message{text: why}, kit.StateBad)
		return "", 0, false
	}
	at, ok = u.numberTyped(port, 0, 1, 65535)
	return server, at, ok
}

func (u *ui) askTime() {
	t := &u.network.tools.time
	server, port, ok := u.timeServerTyped(&t.port, u.notFromServer())
	if !ok {
		return
	}
	key, ok := u.keyTyped(&t.key)
	if !ok {
		return
	}
	q := ntp.Request{Server: server, Port: port, Readings: timeReadings[t.readings.Selected], Key: key, Strangers: t.strangers.Value, Chain: t.chain.Value}
	var sealed *ntp.NTSRequest
	if t.nts.Value {
		at, ok := u.numberTyped(&t.ntsPort, 0, 1, 65535)
		if !ok {
			return
		}
		sealed = &ntp.NTSRequest{Server: server, Port: at, Readings: 4, CA: t.authority(), Anyway: t.anyway.Value}
		if _, err := certificate.Authorities(sealed.CA); err != nil {
			u.failed(err) // before anything is asked, or the rest would be lost with it
			return
		}
	}
	if t.load.cancel == nil {
		t.load.report, t.load.failed = nil, "" // it was another server's, or is of before
	}
	begin(u, &t.ask, func(ctx context.Context, tools app.NetTools, said func(timeReport)) (timeReport, error) {
		return examineTime(ctx, tools, q, sealed, said)
	})
}

// examineTime asks a server its time, and tests its NTS beside when that is asked for.
func examineTime(ctx context.Context, tools app.NetTools, q ntp.Request, sealed *ntp.NTSRequest, said func(timeReport)) (timeReport, error) {
	var mu sync.Mutex
	var all timeReport
	change := func(do func()) {
		mu.Lock()
		defer mu.Unlock()
		do()
		said(all)
	}
	var of sync.WaitGroup
	var failed [2]error
	of.Go(func() {
		r, err := tools.AskTime(ctx, q, func(r ntp.Report) { change(func() { all.Time = &r }) })
		if failed[0] = err; err == nil {
			change(func() { all.Time = &r })
		}
	})
	if sealed != nil {
		of.Go(func() {
			r, err := tools.CheckNTS(ctx, *sealed, func(r ntp.NTSReport) { change(func() { all.NTS = &r }) })
			if failed[1] = err; err == nil {
				change(func() { all.NTS = &r })
			}
		})
	}
	of.Wait()
	if failed[0] != nil {
		return all, failed[0]
	}
	return all, failed[1]
}

// analyseTime opens the tool on a server and asks it: what a device says of its time
// server leads to what that server says itself.
func (u *ui) analyseTime(server string) {
	t := &u.network.tools.time
	t.ensure()
	u.network.view = netTime
	t.server.SetText(server)
	t.port.SetText("")
	t.key.kind.Selected = 0
	t.nts.Value, t.loading = false, false
	u.askTime()
}

// authority is the certificate given, "" when the system's are enough.
func (t *timeTool) authority() string {
	if !t.other.Value {
		return ""
	}
	return strings.TrimSpace(t.ca.Text())
}

// notLoaded says why this account may not load a server from where the tools leave.
func (u *ui) notLoaded() string {
	if why := u.notFromServer(); why != "" {
		return why
	}
	if u.leaves() == fromServer && !u.may(accounts.Admin) {
		return u.tr.T("native.time.loadAdmin")
	}
	return ""
}

// askLoad says what is about to be sent, and to whom: nothing leaves before that is
// confirmed.
func (u *ui) askLoad() {
	t := &u.network.tools.time
	l := ntp.Load{What: timeLoads[t.what.Selected], Climb: t.climb.Value}
	port, most := &t.ntsPort, ntp.MaxRate
	switch l.What {
	case ntp.LoadTime:
		port = &t.port
	case ntp.LoadKeys:
		most = ntp.MaxKeysRate
	}
	var ok bool
	if l.Server, l.Port, ok = u.timeServerTyped(port, u.notLoaded()); !ok {
		return
	}
	if l.Rate, ok = u.numberTyped(&t.rate, -1, 1, most); !ok {
		return
	}
	if l.Seconds, ok = u.numberTyped(&t.seconds, -1, 1, ntp.MaxSeconds); !ok {
		return
	}
	if l.What == ntp.LoadTime {
		if l.Key, ok = u.keyTyped(&t.key); !ok {
			return
		}
	} else {
		l.CA, l.Anyway = t.authority(), t.anyway.Value
	}
	t.asking = &l
}

func (u *ui) loadTime(l ntp.Load) {
	begin(u, &u.network.tools.time.load, func(ctx context.Context, tools app.NetTools, said func(ntp.LoadReport)) (ntp.LoadReport, error) {
		return tools.LoadTime(ctx, l, said)
	})
}

// loadCSV is a load, a second a line.
func loadCSV(r *ntp.LoadReport) []byte {
	ms := func(d time.Duration) string {
		return strconv.FormatFloat(float64(d)/float64(time.Millisecond), 'f', 3, 64)
	}
	lines := []string{"second,rate,sent,answered,lost,refused,median(ms),p95(ms),p99(ms),longest(ms)"}
	for _, s := range r.Seconds {
		lines = append(lines, strings.Join([]string{strconv.Itoa(s.At), strconv.Itoa(s.Rate), strconv.Itoa(s.Sent), strconv.Itoa(s.Answered), strconv.Itoa(s.Lost()),
			strconv.Itoa(s.Denied), ms(s.Half), ms(s.Most95), ms(s.Most99), ms(s.Longest)}, ","))
	}
	return []byte(strings.Join(lines, "\n") + "\n")
}
