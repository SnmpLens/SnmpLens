package native

import (
	"fmt"
	"log"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"SnmpLens/internal/native/i18n"
	"SnmpLens/pkg/events"
)

// notifier is the system's notifications: a title, a body, and the alert
// sound beside them when asked.
type notifier interface {
	Notify(title, body string, sound bool) error
}

// activateWindow brings the window to the front when a notification is
// clicked, where the system says so (Windows' toasts).
var activateWindow atomic.Pointer[func()]

// deskPrefs are the settings that decide what the desktop is told:
// traps.nativeNotifications, monitor.systemNotifications and
// monitor.alertSound.
type deskPrefs struct{ traps, events, sound bool }

// How often the desktop is told, as the webview tells it: trapStore's
// nativeTrapGate lets the first trap of ten seconds through and sums up the
// rest once they are over, and eventsStore says an event at most every thirty
// seconds, so a flapping target cannot fill the desktop.
const (
	deskTrapWindow = 10 * time.Second
	deskEventEvery = 30 * time.Second
)

// desk is what the desktop is told, as trapStore and eventsStore tell it: a
// trap while the window is not the one in front, a major or critical event
// with the alert sound when the settings ask for it. It decides on a
// goroutine of its own and not in a frame: a window hidden on Wayland draws
// no frame, and a closed window in background mode has none to draw, while a
// notification is for exactly when the window is elsewhere. The model hands
// it what arrives without waiting (offer), from the trap listener's goroutine.
type desk struct {
	// out is the system's notifications (systemNotifier), or nothing.
	out   notifier
	in    chan any
	start sync.Once
	// dropped is what a storm brought faster than the desk could read it,
	// counted with the traps the gate held back.
	dropped atomic.Int64

	mu      sync.Mutex
	prefs   deskPrefs
	focused bool
	tr      *i18n.Catalog
	// details names a trap's OID, once the application can be asked.
	details func(oid string) string

	// The gates, the desk's goroutine's alone.
	trapEnds  time.Time
	trapMore  int
	lastEvent time.Time
	now       func() time.Time
	after     func(time.Duration, func())
}

// deskSummary is the end of a trap gate's window.
type deskSummary struct{}

func newDesk(out notifier) *desk {
	return &desk{out: out, in: make(chan any, 256), now: time.Now,
		after: func(d time.Duration, f func()) { time.AfterFunc(d, f) }}
}

// offer hands the desk a trap or an event, never waiting: what does not fit
// is counted, and said with the traps held back.
func (d *desk) offer(x any) {
	if d == nil {
		return
	}
	if t, ok := x.(*trapItem); ok {
		if t.quiet {
			return
		}
		// Whether the window is in front is read as the trap arrives, as
		// trapStore reads document.hasFocus().
		d.mu.Lock()
		focused := d.focused
		d.mu.Unlock()
		if focused {
			return
		}
	}
	d.start.Do(func() { go d.run() })
	select {
	case d.in <- x:
	default:
		if _, ok := x.(*trapItem); ok {
			d.dropped.Add(1)
		}
	}
}

func (d *desk) run() {
	for x := range d.in {
		switch v := x.(type) {
		case *trapItem:
			d.trap(v)
		case events.Event:
			d.event(v)
		case deskSummary:
			d.summary()
		}
	}
}

func (d *desk) setPrefs(p deskPrefs) {
	if d == nil {
		return
	}
	d.mu.Lock()
	d.prefs = p
	d.mu.Unlock()
}

func (d *desk) setFocused(on bool) {
	if d == nil {
		return
	}
	d.mu.Lock()
	d.focused = on
	d.mu.Unlock()
}

func (d *desk) setTranslator(tr *i18n.Catalog) {
	if d == nil {
		return
	}
	d.mu.Lock()
	d.tr = tr
	d.mu.Unlock()
}

func (d *desk) setDetails(f func(oid string) string) {
	if d == nil {
		return
	}
	d.mu.Lock()
	d.details = f
	d.mu.Unlock()
}

func (d *desk) state() (deskPrefs, *i18n.Catalog, func(string) string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.prefs, d.tr, d.details
}

// trap is trapStore's: told when the settings ask for it and the window is
// not in front, the gate asked last so that a trap never told does not open
// a window of ten seconds.
func (d *desk) trap(t *trapItem) {
	prefs, _, details := d.state()
	if !prefs.traps {
		return
	}
	now := d.now()
	if now.Before(d.trapEnds) {
		d.trapMore++
		return
	}
	d.trapEnds = now.Add(deskTrapWindow)
	d.after(deskTrapWindow, func() { d.offer(deskSummary{}) })
	body := ""
	if oid := trapOidText(trapOIDOf(t)); oid != "" {
		body = oid
		if details != nil {
			if label := details(oid); label != "" {
				body = label + " (" + oid + ")"
			}
		}
	}
	if body == "" {
		body = "Check application for details."
	}
	pdu := t.pdu
	if pdu == "" {
		pdu = "Trap"
	}
	d.send(fmt.Sprintf("SNMP %s from %s", pdu, t.source), body, false)
}

// summary closes a gate's window: what it held back is said once.
func (d *desk) summary() {
	n := d.trapMore + int(d.dropped.Swap(0))
	d.trapMore, d.trapEnds = 0, time.Time{}
	if n == 0 {
		return
	}
	_, tr, _ := d.state()
	if tr == nil {
		return
	}
	d.send("SnmpLens", tr.T("traps.moreTrapsReceived", "count", n), false)
}

// event is eventsStore's announce: a major or critical event not yet
// acknowledged, of a device that is not in maintenance, at most one every thirty seconds — the pause taken before the
// settings are read, as the webview takes it — with the sound when asked.
func (d *desk) event(e events.Event) {
	if e.Acked || e.Maintenance > 0 || (e.Severity != "major" && e.Severity != "critical") {
		return
	}
	now := d.now()
	if !d.lastEvent.IsZero() && now.Sub(d.lastEvent) < deskEventEvery {
		return
	}
	d.lastEvent = now
	prefs, tr, _ := d.state()
	if !prefs.events || tr == nil {
		return
	}
	d.send(tr.T("events.title"), eventTitleIn(tr, e), prefs.sound)
}

func (d *desk) send(title, body string, sound bool) {
	if d.out == nil {
		return
	}
	if err := d.out.Notify(notificationText(title), notificationText(body), sound); err != nil {
		log.Printf("native: a desktop notification: %v", err)
	}
}

// trapOIDOf is the value of a notification's snmpTrapOID.0, as trapStore
// finds the varbind: by name or by OID, with or without its leading dot.
func trapOIDOf(t *trapItem) string {
	for _, v := range t.vars {
		o := strings.TrimPrefix(v.OID, ".")
		if v.OID == "snmpTrapOID.0" || o == snmpTrapOID || strings.HasSuffix(o, ".1.6.3.1.1.4.1.0") {
			return fmt.Sprint(v.Value)
		}
	}
	return ""
}

// notificationMax is how long a notification's text may be, in characters.
const notificationMax = 256

var (
	controlChars = regexp.MustCompile(`[\x00-\x1f\x7f-\x{9f}]`)
	dottedOID    = regexp.MustCompile(`^\d+(\.\d+){1,127}$`)
)

// notificationText is notifyText.js's: what a notification says, made safe
// for the system to show. Part of it is written by the network — a trap's
// snmpTrapOID.0 carries whatever its sender typed — and it goes into a
// toast's XML inside a CDATA section that "]]>" closes, into markup on Linux,
// and into whatever the next platform does with it: no control character, no
// CDATA terminator, neither of the characters PowerShell expands, and no
// longer than notificationMax characters, cut between two.
func notificationText(s string) string {
	s = controlChars.ReplaceAllString(s, " ")
	s = strings.ReplaceAll(s, "]]>", "] ]>")
	s = strings.NewReplacer("$", "", "`", "").Replace(s)
	if r := []rune(s); len(r) > notificationMax {
		s = string(r[:notificationMax])
	}
	return s
}

// trapOidText is a trap's OID as a notification may show it: numeric and
// dotted, or nothing. snmpTrapOID.0 is an OBJECT IDENTIFIER, so a value that
// is not one is the sender's text, and the desktop does not repeat it.
func trapOidText(s string) string {
	s = strings.TrimPrefix(s, ".")
	if dottedOID.MatchString(s) {
		return s
	}
	return ""
}

// eventTitleIn is renderTitle in a language: the stored key, or the English
// written when the event was recorded. A notice of SnmpLens's own is said by that
// English alone, its key being one for them all, "Service notice"; and so is an event
// with nothing for its key to say it of.
func eventTitleIn(tr *i18n.Catalog, e events.Event) string {
	generic := e.Kind == events.KindSystemInfo || len(e.Params) == 0
	if generic && e.Summary != "" {
		return e.Summary
	}
	if e.TitleKey != "" && tr.Has(e.TitleKey) {
		var args []any
		for k, v := range e.Params {
			args = append(args, k, v)
		}
		if t := tr.T(e.TitleKey, args...); t != "" && t != e.TitleKey {
			return t
		}
	}
	return e.Summary
}
