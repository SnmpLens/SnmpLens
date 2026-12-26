package server

import (
	"fmt"
	"log/slog"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"SnmpLens/internal/team"
	"SnmpLens/pkg/database"
	"SnmpLens/pkg/logs"
	"SnmpLens/pkg/syslog"
)

// Forwarder sends what a server says of itself, and who did what on it, to a syslog collector:
// what is written on the computer it is about can be taken away with the computer.
//
// The two are not kept alike. The lines of the log wait in memory, and the oldest go when the
// collector is away for long. The record is in the database, where each of its lines is marked
// once it was sent: what was done while the collector was away, or while nothing ran, is sent
// afterwards, and rather twice than never.
type Forwarder struct {
	link       syslog.Link
	host, proc string
	// first is how long a collector that is away is left alone, twice as long each time.
	first time.Duration
	// began is when this server began to send.
	began time.Time

	wake, stop, done chan struct{}
	// last asks that what waits be sent at once, and the record left alone afterwards.
	last chan chan struct{}

	mu     sync.Mutex
	lines  []logs.Line // that wait, the oldest first
	lost   int
	record *Record
	state  team.Forwarding
}

const (
	// maxWaiting is how many lines of the log wait, and goAtOnce how many go together when
	// there are more.
	maxWaiting = 10_000
	goAtOnce   = 1_000
	// sentAtOnce is how many lines are sent before the collector is looked at.
	sentAtOnce = 200
	// longestAway is the longest a collector that is away is left alone.
	longestAway = time.Minute
	// lookAgain is how often the record is looked at for what a command wrote in it.
	lookAgain = 30 * time.Second
	// lastWords bounds what is sent when the server stops.
	lastWords = 5 * time.Second
	// itsName is what the server is called in a line of syslog.
	itsName = "snmplens-server"
)

// Forward begins to send what l says.
func Forward(to syslog.Collector, l *logs.Log) *Forwarder {
	host, _ := os.Hostname()
	f := &Forwarder{link: syslog.Link{Collector: to}, host: host, proc: strconv.Itoa(os.Getpid()), first: time.Second, began: time.Now(),
		wake: make(chan struct{}, 1), stop: make(chan struct{}), last: make(chan chan struct{}), done: make(chan struct{}), state: team.Forwarding{To: to.String()}}
	l.Also(f.take)
	go f.run()
	return f
}

// take has a line wait. It is called by whoever says it, and neither waits nor says anything.
func (f *Forwarder) take(l logs.Line) {
	if strings.HasPrefix(l.With, "record=") {
		return // which is sent from the database
	}
	f.mu.Lock()
	if len(f.lines) >= maxWaiting {
		f.lines = append(f.lines[:0], f.lines[goAtOnce:]...)
		f.lost += goAtOnce
	}
	f.lines = append(f.lines, l)
	f.mu.Unlock()
	f.look()
}

func (f *Forwarder) look() {
	select {
	case f.wake <- struct{}{}:
	default:
	}
}

// follows has a record be sent, but for what was in it before any of it ever was: a collector
// that is given to a server of two years is not told these two years. The first account of a new
// server is made once it has begun to send, and is sent.
func (f *Forwarder) follows(r *Record) error {
	const begun = "record forwarded since"
	values, err := r.db.Values()
	if err != nil {
		return err
	}
	if since, err := values.Get(begun); err != nil {
		return err
	} else if since == "" {
		if _, err := r.db.Exec(`UPDATE record SET forwarded = TRUE WHERE NOT forwarded AND at < ?`, database.Stamp(f.began)); err != nil {
			return err
		}
		if err := values.Set(begun, r.now().UTC().Format(time.RFC3339)); err != nil {
			return err
		}
	}
	r.mu.Lock()
	r.wrote = f.look
	r.mu.Unlock()
	f.mu.Lock()
	f.record = r
	f.mu.Unlock()
	f.look()
	return nil
}

func (f *Forwarder) run() {
	defer close(f.done)
	defer f.link.Close()
	away := time.Duration(0)
	for {
		more, err := f.send()
		f.says(err)
		wake, wait := f.wake, lookAgain
		switch {
		case err != nil:
			away = min(max(2*away, f.first), longestAway)
			wake, wait = nil, away
		case more:
			away, wait = 0, 0
		default:
			away = 0
		}
		t := time.NewTimer(wait)
		select {
		case <-f.stop:
			t.Stop()
			f.ends()
			return
		case gone := <-f.last:
			t.Stop()
			f.ends()
			f.mu.Lock()
			f.record = nil
			f.mu.Unlock()
			close(gone)
		case <-wake:
			t.Stop()
		case <-t.C:
		}
	}
}

// ends sends what is left, for as long as a server that stops may take.
func (f *Forwarder) ends() {
	was := f.link.Timeout
	defer func() { f.link.Timeout = was }()
	f.link.Timeout = lastWords / 2
	for deadline := time.Now().Add(lastWords); time.Now().Before(deadline); {
		if more, err := f.send(); err != nil || !more {
			return
		}
	}
}

// Close sends what is left and ends it.
func (f *Forwarder) Close() {
	close(f.stop)
	<-f.done
}

// leaves sends what is left of the record, whose database is about to be closed.
func (f *Forwarder) leaves() {
	gone := make(chan struct{})
	f.last <- gone
	<-gone
}

// send sends the oldest of what waits, and says whether there is more.
func (f *Forwarder) send() (more bool, err error) {
	f.mu.Lock()
	batch := append([]logs.Line(nil), f.lines[:min(len(f.lines), sentAtOnce)]...)
	more = len(f.lines) > len(batch)
	lost, record := f.lost, f.record
	f.mu.Unlock()

	var out []string
	if lost > 0 {
		out = append(out, f.ofLog(logs.Line{At: time.Now(), Level: slog.LevelWarn,
			Text: fmt.Sprintf("%d lines of the log are missing before this one: the collector was away for too long", lost)}))
	}
	for _, l := range batch {
		out = append(out, f.ofLog(l))
	}
	if len(out) > 0 {
		if err := f.link.Send(out...); err != nil {
			return false, err
		}
		f.mu.Lock()
		f.lost -= lost
		n := 0
		for n < len(f.lines) && f.lines[n].Seq <= batch[len(batch)-1].Seq {
			n++
		}
		f.lines = append(f.lines[:0], f.lines[n:]...)
		f.state.Last = time.Now()
		f.mu.Unlock()
	}
	if record == nil {
		return more, nil
	}

	list, err := record.unsent(sentAtOnce)
	if err != nil || len(list) == 0 {
		return more, f.waits(record, err)
	}
	out = out[:0]
	for _, d := range list {
		out = append(out, f.ofRecord(d))
	}
	if err := f.link.Send(out...); err != nil {
		return false, err
	}
	if err := record.sent(list); err != nil {
		return false, f.waits(record, err)
	}
	f.mu.Lock()
	f.state.Last = time.Now()
	f.mu.Unlock()
	return more || len(list) == sentAtOnce, f.waits(record, nil)
}

// waits counts what of the record was not sent. A database that is away is no fault of the
// collector's, and is said by who looks after it.
func (f *Forwarder) waits(r *Record, err error) error {
	if err != nil {
		return nil
	}
	if n, err := r.waiting(); err == nil {
		f.mu.Lock()
		f.state.Waiting = n
		f.mu.Unlock()
	}
	return nil
}

// says says once that the collector is away, and once that it is back.
func (f *Forwarder) says(err error) {
	f.mu.Lock()
	record, was := f.record, f.state.Error
	f.state.Error = ""
	if err != nil {
		f.state.Error = err.Error()
		if was == "" {
			f.state.Since = time.Now()
		}
	} else {
		f.state.Since = time.Time{}
	}
	f.mu.Unlock()
	switch {
	case err != nil && was == "":
		logs.Warnf("syslog: what this server says and does cannot be sent to %s, and waits: %v", f.link.Collector, err)
	case err == nil && was != "":
		logs.Infof("syslog: %s is there again, and is sent what waited", f.link.Collector)
	}
	if err != nil && record != nil {
		_ = f.waits(record, nil)
	}
}

// State is how it goes.
func (f *Forwarder) State() team.Forwarding {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.state
}

func (f *Forwarder) ofLog(l logs.Line) string {
	return syslog.Message{Facility: syslog.Daemon, Severity: logs.Severity(l.Level), At: l.At, Host: f.host, App: itsName, Proc: f.proc, ID: "log", Text: l.String()}.String()
}

// ofRecord is a line of the record: who did what for whoever reads it, and each part by its
// name for a program.
func (f *Forwarder) ofRecord(d kept) string {
	m := syslog.Message{Facility: syslog.AuthPriv, Severity: 5, At: d.At, Host: f.host, App: itsName, Proc: f.proc, ID: d.What}
	if d.turnedAway || d.Error != "" {
		m.Severity = 4
	} else if d.agent {
		m.Severity = 6
	}
	who := d.Who
	if who == "" {
		who = "the server"
	}
	m.Text = who + ": " + d.What
	if d.About != "" {
		m.Text += " (" + d.About + ")"
	}
	if d.From != "" {
		m.Text += ", from " + d.From
	}
	if d.Error != "" {
		m.Text += ": " + d.Error
	}
	for _, p := range [][2]string{{"record", strconv.FormatInt(d.Seq, 10)}, {"who", d.Who}, {"from", d.From}, {"did", d.What}, {"about", d.About}, {"error", d.Error}, {"code", d.Code}} {
		if p[1] != "" {
			m.Data = append(m.Data, syslog.Param{Name: p[0], Value: p[1]})
		}
	}
	return m.String()
}
