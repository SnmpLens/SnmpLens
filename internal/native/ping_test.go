package native

import (
	"slices"
	"strings"
	"testing"

	"SnmpLens/pkg/network"
)

// A ping sends what the form says and lists each echo in its place as its
// fate is known: answered with its round trip, TTL and size, lost, or too big
// to leave unfragmented; the statistics count them all.
func TestAPingSaysEachEchoAsItsFateIsKnown(t *testing.T) {
	s := openNetwork(t, netPing)
	p := &s.u.network.ping
	if p.port.Text() != "22" || p.size.Text() != "56" || p.interval.Selected != 2 || p.timeout.Selected != 2 {
		t.Errorf("offered port %q, size %q, interval %d, timeout %d", p.port.Text(), p.size.Text(), p.interval.Selected, p.timeout.Selected)
	}
	if drawn := s.drawn(); !strings.Contains(drawn, "Size (bytes):") || strings.Contains(drawn, "Port:") {
		t.Errorf("ICMP asks for a size and no port:\n%s", drawn)
	}
	p.target.SetText(" 10.0.0.1 ")
	p.count.Choose(1)
	p.timeout.Choose(3)
	p.size.SetText("1472")
	p.df.Value = true
	s.push(&p.run)
	s.settle("the ping", func() bool { return !p.running && len(p.replies) == 4 })
	want := "ping 10.0.0.1 icmp 1472 x8 1s 5s"
	if network.DontFragmentSupported {
		want = "ping 10.0.0.1 icmp 1472 df x8 1s 5s"
	}
	if got := s.app.netCalls(); len(got) != 1 || got[0] != want {
		t.Errorf("asked %q, want %q", got, want)
	}
	if seqs := []int{p.replies[0].Seq, p.replies[1].Seq, p.replies[2].Seq, p.replies[3].Seq}; !slices.Equal(seqs, []int{1, 2, 3, 4}) {
		t.Errorf("listed in the order %v", seqs)
	}
	s.frame()
	drawn := s.drawn()
	for _, w := range []string{"Reply", "No reply", "Too big to send unfragmented", "2.00 ms", "1480", "64", "10.0.0.1", "50%", "3.00 ms"} {
		if !strings.Contains(drawn, w) {
			t.Errorf("%q is not drawn:\n%s", w, drawn)
		}
	}
	// Anonymous Mode masks where the replies came from.
	s.u.anon.on = true
	s.frame()
	if drawn := s.drawn(); strings.Contains(drawn, "10.0.0.1") {
		t.Errorf("an address drawn in Anonymous Mode:\n%s", drawn)
	}
	s.u.anon.on = false
}

// What the form cannot send is said; TCP asks for a port, times connections
// and draws no TTL and no size.
func TestAPingSaysWhatItCannotSendAndTimesTCP(t *testing.T) {
	s := openNetwork(t, netPing)
	p := &s.u.network.ping
	p.target.SetText("10.0.0.1")
	p.size.SetText("10")
	s.push(&p.run)
	if said := s.settle("the size", func() bool { return len(s.said) > 0 }); said[0] != "An echo carries between 24 and 65507 bytes" {
		t.Errorf("said %q", said)
	}
	p.mode.Choose(pingTCP)
	s.frame()
	if drawn := s.drawn(); !strings.Contains(drawn, "Port:") || strings.Contains(drawn, "Size (bytes):") {
		t.Errorf("TCP asks for a port and no size:\n%s", drawn)
	}
	p.port.SetText("70000")
	s.said = nil
	s.push(&p.run)
	if said := s.settle("the port", func() bool { return len(s.said) > 0 }); said[0] != "The port is a number between 1 and 65535" {
		t.Errorf("said %q", said)
	}
	if got := s.app.netCalls(); len(got) != 0 {
		t.Errorf("asked %q", got)
	}
	p.port.SetText("443")
	s.push(&p.run)
	s.settle("the connections", func() bool { return !p.running && len(p.replies) == 2 })
	if got := s.app.netCalls(); len(got) != 1 || got[0] != "ping 10.0.0.1 tcp/443 x4 1s 2s" {
		t.Errorf("asked %q", got)
	}
	s.frame()
	drawn := s.drawn()
	for _, w := range []string{"Port open", "Port closed (reset)", "3.50 ms", "0.250 ms", "0%"} {
		if !strings.Contains(drawn, w) {
			t.Errorf("%q is not drawn:\n%s", w, drawn)
		}
	}
	if strings.Contains(drawn, "TTL") {
		t.Errorf("TCP draws a TTL:\n%s", drawn)
	}

	s.app.netErr = errTest("no such host")
	s.said = nil
	s.push(&p.run)
	if said := s.settle("a failure", func() bool { return len(s.said) > 0 }); said[0] != "Ping failed: no such host" {
		t.Errorf("said %q", said)
	}

	// Where nothing comes back there is no time, and not one of 0 ms.
	lost := network.PingReply{Seq: 1, Status: network.PingLost}
	p.replies = []network.PingReply{lost}
	p.tally.Add(lost)
	s.frame()
	if drawn := s.drawn(); !strings.Contains(drawn, "100%") || strings.Contains(drawn, "0.000 ms") {
		t.Errorf("a ping that is lost:\n%s", drawn)
	}
}

// Until stopped runs until Stop, which is no failure, and keeps the table
// to its newest replies while the statistics count every one.
func TestAPingUntilStoppedRunsUntilStop(t *testing.T) {
	s := openNetwork(t, netPing)
	p := &s.u.network.ping
	p.target.SetText("10.0.0.1")
	p.count.Choose(len(pingCounts) - 1)
	s.push(&p.run)
	s.settle("three replies", func() bool { return len(p.replies) >= 3 })
	if !p.running || !strings.Contains(s.drawn(), "Stop") {
		t.Fatal("a ping until stopped offers no Stop")
	}
	s.push(&p.stop)
	s.settle("the stop", func() bool { return !p.running })
	if len(s.said) > 0 {
		t.Errorf("a stop said %q", s.said)
	}
	if got := p.tally.Result(""); got.Sent != len(p.replies) || got.Received != got.Sent {
		t.Errorf("counted %+v for %d replies", got, len(p.replies))
	}

	var q pingPage
	for n := 1; n <= pingRowsKept+5; n++ {
		q.add(network.PingReply{Seq: n, Status: network.PingAnswered, RttMs: 1})
	}
	if len(q.replies) != pingRowsKept || q.hidden != 5 || q.replies[0].Seq != 6 || q.tally.Result("").Sent != pingRowsKept+5 {
		t.Errorf("kept %d from #%d, %d hidden", len(q.replies), q.replies[0].Seq, q.hidden)
	}
}

type errTest string

func (e errTest) Error() string { return string(e) }
