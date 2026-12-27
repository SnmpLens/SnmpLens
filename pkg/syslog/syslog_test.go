package syslog

import (
	"net"
	"strings"
	"testing"
	"time"

	"SnmpLens/pkg/moment/momenttest"
	"SnmpLens/pkg/syslog/syslogtest"
)

func TestALine(t *testing.T) {
	at := time.Date(2026, 12, 26, 19, 0, 1, 2_000, time.FixedZone("", 3600))
	m := Message{Facility: AuthPriv, Severity: 5, At: at, Host: "srv 1", App: "snmplens-server", Proc: "42", ID: "account.add",
		Data: []Param{{"who", `a "b" \ ]`}, {"about", "two\nlines"}}, Text: "Zoé\n<14>1 a forged one"}
	if got, want := m.String(), `<85>1 2026-12-26T18:00:01.000002Z srv1 snmplens-server 42 account.add [snmplens@0 who="a \"b\" \\ \]" about="two\\nlines"] `+"\xEF\xBB\xBF"+`Zoé\n<14>1 a forged one`; got != want {
		t.Errorf("%q\n%q", got, want)
	}
	if got := (Message{At: at}).String(); got != "<0>1 2026-12-26T18:00:01.000002Z - - - - - \xEF\xBB\xBF" {
		t.Errorf("%q", got)
	}
	if Framed("é") != "2 é" {
		t.Error("the octets are not what is counted")
	}
}

func TestTheAddressOfACollector(t *testing.T) {
	for in, want := range map[string]string{
		"tls://logs.example.com":  "tls://logs.example.com:6514",
		"tcp://10.0.0.5:1514/":    "tcp://10.0.0.5:1514",
		" udp://logs ":            "udp://logs:514",
		"tls://[2001:db8::5]":     "tls://[2001:db8::5]:6514",
		"udp://[2001:db8::5]:514": "udp://[2001:db8::5]:514",
	} {
		if c, err := Parse(in); err != nil || c.String() != want {
			t.Errorf("%q is %q, %v", in, c, err)
		}
	}
	for _, in := range []string{"", "logs.example.com", "logs.example.com:514", "https://logs", "tls://", "tls://me:secret@logs", "tls://logs/there", "tls://logs?x=1"} {
		if c, err := Parse(in); err == nil {
			t.Errorf("%q is %q", in, c)
		}
	}
	c, _ := Parse("tls://[2001:db8::5]:6514")
	if is, err := c.TLS(); err != nil || is.ServerName != "2001:db8::5" {
		t.Errorf("its certificate is to be for %v, %v", is, err)
	}
}

func each(t *testing.T, test func(*testing.T, *syslogtest.Collector, *Link)) {
	for _, way := range []string{UDP, TCP, TLS} {
		t.Run(way, func(t *testing.T) {
			at := syslogtest.New(t, way)
			c, err := Parse(at.Address)
			if err != nil {
				t.Fatal(err)
			}
			c.Authorities = at.Authority
			l := &Link{Collector: c, Timeout: 2 * time.Second}
			defer l.Close()
			test(t, at, l)
		})
	}
}

func TestLinesArriveOneByOne(t *testing.T) {
	each(t, func(t *testing.T, at *syslogtest.Collector, l *Link) {
		long := strings.Repeat("é", 700)
		for _, lines := range [][]string{{"one", "two\nof two"}, {long}} {
			if err := l.Send(lines...); err != nil {
				t.Fatal(err)
			}
		}
		at.Wait(t, "one", "two\nof two", long)
		if l.Protocol != UDP && at.Connections() != 1 {
			t.Errorf("%d connections", at.Connections())
		}
	})
}

// A collector that starts again is found again, and what was sent to the one before is not
// taken for sent.
func TestACollectorThatGoesAndComesBack(t *testing.T) {
	each(t, func(t *testing.T, at *syslogtest.Collector, l *Link) {
		if l.Protocol == UDP {
			t.Skip("nobody knows")
		}
		if err := l.Send("one"); err != nil {
			t.Fatal(err)
		}
		at.Wait(t, "one")
		at.Hang()
		time.Sleep(20 * time.Millisecond)
		if err := l.Send("two"); err != nil {
			t.Fatal(err)
		}
		at.Wait(t, "one", "two")
		at.Close()
		if err := l.Send("three"); err == nil {
			t.Error("sent to nobody")
		}
		if err := l.Send("three"); err == nil {
			t.Error("sent to nobody again")
		}
	})
}

func TestAnotherAuthoritysCollector(t *testing.T) {
	at := syslogtest.New(t, TLS)
	c, _ := Parse(at.Address)
	if err := (&Link{Collector: c}).Send("one"); err == nil || !strings.Contains(err.Error(), "certificate") {
		t.Errorf("%v", err)
	}
}

// One that takes the connection and never answers holds nobody for long.
func TestOneThatNeverAnswers(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	l := &Link{Collector: Collector{Protocol: TLS, Address: ln.Addr().String()}, Timeout: 300 * time.Millisecond}
	momenttest.Within(t, 3*time.Second, func() { // and not the five of a link that says nothing of it
		if err := l.Send("one"); err == nil {
			t.Error("it is taken for sent")
		}
	})
}
