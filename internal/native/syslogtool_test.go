package native

import (
	"context"
	"fmt"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"SnmpLens/pkg/finding"
	"SnmpLens/pkg/notify"
	"SnmpLens/pkg/syslog"
	"SnmpLens/pkg/testport"
)

func (f fakeTools) TrySyslog(_ context.Context, t syslog.Try, said func(syslog.TryReport)) (syslog.TryReport, error) {
	f.note(fmt.Sprintf("syslog %s old=%v %d.%d x%d %do host=%q name=%q", t.To, t.Old, t.Facility, t.Severity, t.Lines, t.Octets, t.Host, t.Name))
	r := syslog.TryReport{Collector: t.To, At: time.Now(), Mark: "AB12CD34"}
	said(r)
	r.Addresses, r.From, r.To = []string{"10.0.0.9"}, "10.0.0.2:40000", "10.0.0.9:6514"
	r.TLS = &syslog.TryTLS{Version: "TLS 1.3", Cipher: "TLS_AES_128_GCM_SHA256", Names: []string{"logs.example"}, Issuer: "Someone", Until: time.Now().Add(240 * time.Hour), Refused: "unknown authority"}
	r.Sent = []syslog.Sent{{Framing: syslog.Counted, Line: "<134>1 - sw1 SnmpLens - test - TEST AB12CD34", Lines: t.Lines, Octets: 90}, {Framing: syslog.Ended, Line: "<134>1 - x", Lines: t.Lines, Octets: 90, Closed: true, Error: "EOF"}}
	r.Findings = []finding.Finding{{Grade: finding.Good, Code: "counted", Args: []any{"mark", "AB12CD34"}}, {Grade: finding.Bad, Code: "silent", Args: []any{"at", "logs.example:7000"}}, {Grade: finding.Bad, Code: "untrusted", Args: []any{"error", "unknown authority of 10.0.0.9"}}}
	return r, nil
}

func TestACollectorIsTried(t *testing.T) {
	s := openNetwork(t, netSyslog)
	p := &s.u.network.pages.syslog
	s.push(&p.run.run)
	if got := s.app.netCalls(); len(got) != 0 {
		t.Errorf("asked of nobody: %v", got)
	}
	// An address that says its way chooses it.
	p.to.SetText("tls://logs.example:7000")
	s.frame()
	if p.way.Selected != 2 || p.to.Text() != "logs.example:7000" {
		t.Errorf("%d %q", p.way.Selected, p.to.Text())
	}
	p.how.Selected, p.level.Selected = 1, 4
	p.host.SetText("sw1")
	p.lines.SetText("101")
	s.push(&p.run.run)
	if got := s.app.netCalls(); len(got) != 0 {
		t.Errorf("a hundred and one lines: %v", got)
	}
	p.lines.SetText("3")
	s.push(&p.run.run)
	s.settle("the test", func() bool { return p.run.report != nil && p.run.cancel == nil })
	s.frame()
	if got := s.app.netCalls(); len(got) != 1 || got[0] != `syslog tls://logs.example:7000 old=true 16.4 x3 0o host="sw1" name=""` {
		t.Errorf("%q", got)
	}
	s.wants("Look for AB12CD34 there", "does not trust its certificate", "logs.example", "their length", "a line feed", "connection ended")
	s.u.anon.on = true
	s.frame()
	s.frame()
	// The name of the machine in the line is this computer's when none is typed.
	for _, secret := range []string{"10.0.0.9", "logs.example", " sw1 "} {
		if d := s.drawn(); strings.Contains(d, secret) {
			t.Errorf("Anonymous Mode shows %q:\n%s", secret, d)
		}
	}
}

func TestTheCollectorsOfTheAlertsAreOffered(t *testing.T) {
	got := sinkCollectors([]notify.SinkConfig{
		{Kind: notify.SinkSyslog, Syslog: notify.SyslogConfig{Address: "logs.example:6514", Protocol: "tls"}},
		{Kind: notify.SinkWebhook}, {Kind: notify.SinkSyslog},
		{Kind: notify.SinkSyslog, Syslog: notify.SyslogConfig{Address: "10.0.0.9"}},
		{Kind: notify.SinkSyslog, Syslog: notify.SyslogConfig{Address: "10.0.0.9:514", Protocol: "udp"}},
	})
	if strings.Join(got, " ") != "tls://logs.example:6514 udp://10.0.0.9:514" {
		t.Errorf("%q", got)
	}
}

// What a device sends to this computer is shown, with what is wrong with it.
func TestWhatDevicesSendIsHeard(t *testing.T) {
	s := openNetwork(t, netSyslog)
	p := &s.u.network.pages.syslog
	free, err := syslog.Listen(testport.Both(t, ""))
	if err != nil {
		t.Fatal(err)
	}
	port := free.Port()
	p.hearing = true
	p.port.SetText(strconv.Itoa(port))
	s.frame()
	s.push(&p.hear)
	if p.on != 0 {
		t.Fatal("it listens on a port that is taken")
	}
	over, stop := context.WithCancel(context.Background())
	stop()
	free.Run(over, nil) // which lets go of the port
	s.push(&p.hear)
	s.wants("Listening on port " + strconv.Itoa(port))
	if !p.running() {
		t.Error("it is not said to run")
	}
	c, err := net.Dial("udp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	for _, line := range []string{"<11>1 " + time.Now().Format(time.RFC3339) + " sw1 snmpd 412 - - all is well", "no priority at all"} {
		if _, err := c.Write([]byte(line)); err != nil {
			t.Fatal(err)
		}
	}
	s.settle("the lines", func() bool { return len(p.heard) == 2 })
	s.frame()
	s.frame()
	s.wants("Lines received: 2", "Only those with something wrong (1)", "all is well", "user.err", "sw1", "It does not begin with a priority")
	p.wrongOnly.Value = true
	s.frame()
	s.frame()
	if len(p.rows) != 1 || p.rows[0].Text != "no priority at all" {
		t.Errorf("%+v", p.rows)
	}
	p.table.Select(p.rows[0].n)
	s.frame()
	s.frame()
	s.wants("A line received", "It has neither a date nor a host")
	s.push(&p.mute)
	s.settle("the end", func() bool { return p.on == 0 })
	if len(p.heard) != 2 {
		t.Error("what was heard goes with the listening")
	}
	s.push(&p.clear)
	if len(p.heard) != 0 {
		t.Error("they are not cleared")
	}
}

func TestTheNewestLinesAreKept(t *testing.T) {
	var p syslogTool
	h := syslog.Heard{From: netip.MustParseAddrPort("10.0.0.1:1")}
	for range 3 {
		p.hears(make([]syslog.Heard, maxHeard/2), 1)
	}
	p.hears([]syslog.Heard{h}, 0)
	if len(p.heard) != maxHeard || p.lost != 3 || p.heard[maxHeard-1].From != h.From || p.heard[0].n != maxHeard/2+2 {
		t.Errorf("%d lines from %d, %d lost", len(p.heard), p.heard[0].n, p.lost)
	}
}

func TestEverySyslogFindingIsSaid(t *testing.T) {
	s := openNetwork(t, netSyslog)
	files, _ := filepath.Glob("../../pkg/syslog/*.go")
	code := regexp.MustCompile(`(?:add\(finding\.(?:Good|Note|Warn|Bad)|say\(protocol), "([A-Za-z]+)"`)
	codes := map[string]bool{}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range code.FindAllStringSubmatch(string(b), -1) {
			codes[m[1]] = true
		}
	}
	if len(codes) < 35 {
		t.Errorf("only %d were found", len(codes))
	}
	for c := range codes {
		for _, ahead := range []string{"yes", "no"} {
			if text := s.u.syslogText(finding.Finding{Code: c, Args: []any{"seconds", 3600, "ahead", ahead}}); text == c || !strings.Contains(text, " ") {
				t.Errorf("%s is said as %q", c, text)
			}
		}
	}
}
