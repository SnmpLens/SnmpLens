package layers

import (
	"net/netip"
	"reflect"
	"testing"
)

// What a Cisco was configured with: the server it follows, one that does not
// answer, and those it was never told of.
func TestTheServicesADeviceAsks(t *testing.T) {
	s := ReadServices(walked(
		ciscoNTPLeap+".0", 0, ciscoNTPStratum+".0", 3, ciscoNTPPeer+".0", 7,
		ciscoNTPAddress+".7", "10.0.0.5", ciscoNTPGiven+".7", 1, ciscoNTPDistance+".7", 2, ciscoNTPReach+".7", 255, ciscoNTPName+".7", []byte{10, 0, 0, 5},
		ciscoNTPAddress+".8", "192.0.2.123", ciscoNTPGiven+".8", 1, ciscoNTPReach+".8", 0, ciscoNTPName+".8", "ntp.example.com",
		ciscoNTPAddress+".9", "10.0.0.77", ciscoNTPGiven+".9", 2, ciscoNTPReach+".9", 1,
		ciscoNTPAddress+".10", "127.127.1.1", ciscoNTPGiven+".10", 1, ciscoNTPReach+".10", 255,
		dnsServer+".1", []byte{10, 0, 0, 6}, dnsServer+".2", []byte{0, 0, 0, 0},
		casAddress+".2.1", "10.0.0.6", casPort+".2.1", 1812, casState+".2.1", 2, casAddress+".1.1", "10.0.0.6", casState+".1.1", 1,
		radiusServers+".2.1", "10.0.0.6", radiusServers+".3.1", 1812, radiusServers+".7.1", uint(40), radiusServers+".8.1", uint(2), radiusServers+".13.1", uint(9),
		syslogServer+".1.4.10.0.0.5", 1, syslogServer+".1.4.10.0.0.9", 2,
		targetDomain+".65", ".1.3.6.1.6.1.1", targetAddress+".65", []byte{10, 0, 0, 5, 0, 162}, targetStatus+".65", 1,
		targetDomain+".66", ".1.3.6.1.6.1.1", targetAddress+".66", []byte{10, 0, 0, 8, 0, 162}, targetStatus+".66", 2))
	want := []Ask{
		{Kind: Time, Server: ip("10.0.0.5"), Port: 123, Is: AnswerYes, Used: true, Stratum: 2},
		{Kind: Time, Server: ip("192.0.2.123"), Name: "ntp.example.com", Port: 123, Is: AnswerNo},
		{Kind: Names, Server: ip("10.0.0.6"), Port: 53},
		{Kind: Radius, Server: ip("10.0.0.6"), Port: 1812, Is: AnswerNo, Answers: 42, Timeouts: 9},
		{Kind: Tacacs, Server: ip("10.0.0.6"), Is: AnswerYes},
		{Kind: Traps, Server: ip("10.0.0.5"), Port: 162},
		{Kind: Logs, Server: ip("10.0.0.5"), Port: 514},
	}
	if !reflect.DeepEqual(s.Asks, want) || s.Clock != ClockSet || s.Stratum != 3 {
		t.Errorf("clock %d, stratum %d", s.Clock, s.Stratum)
		for _, a := range s.Asks {
			t.Errorf("%+v", a)
		}
	}

	adrift := ReadServices(walked(ciscoNTPLeap+".0", 3, ciscoNTPStratum+".0", 16, ciscoNTPAddress+".1", "10.0.0.5", ciscoNTPReach+".1", 0))
	if adrift.Clock != ClockAdrift || adrift.Stratum != 0 {
		t.Errorf("a clock nobody sets: %+v", adrift)
	}
	if none := ReadServices(walked(ciscoNTPLeap+".0", 3, ciscoNTPStratum+".0", 16)); none.Clock != ClockUntold {
		t.Errorf("one that was given no server: %+v", none)
	}
	if other := ReadServices(walked(ntpMode+".0", 6, ntpStratum+".0", 2, ntpUsed+".0", uint(4), ntpAssocAddress+".4", []byte{10, 0, 0, 5}, ntpAssocName+".4", "time",
		ntpAssocAddress+".5", []byte{10, 0, 0, 4}, ntpAssocName+".5", "10.0.0.4")); len(other.Asks) != 2 || !other.Asks[1].Used || other.Asks[1].Name != "time" || other.Asks[0].Name != "" || other.Clock != ClockSet {
		t.Errorf("by NTPv4-MIB: %+v", other)
	}
	if s := (Said{Services: ReadServices(nil)}); !s.Nothing(Served) {
		t.Error("a device that says nothing of them")
	}
}

// A server that stopped has its timeouts grow, and nothing else.
func TestWhetherARadiusServerAnswers(t *testing.T) {
	at := func(answers, timeouts uint64) *Services {
		return &Services{Asks: []Ask{{Kind: Radius, Server: ip("10.0.0.6"), Answers: answers, Timeouts: timeouts}}}
	}
	for _, c := range []struct {
		before, now *Services
		want        Answer
	}{
		{at(10, 2), at(12, 3), AnswerYes},
		{at(10, 2), at(10, 5), AnswerNo},
		{at(10, 2), at(10, 2), AnswerUntold},
		{at(10, 2), at(0, 1), AnswerUntold},
		{nil, at(0, 1), AnswerUntold},
	} {
		if c.now.Against(c.before); c.now.Asks[0].Is != c.want {
			t.Errorf("%+v then %+v", c.before, c.now)
		}
	}
	before, now := at(10, 2), at(10, 2)
	before.Asks[0].Is = AnswerNo
	if now.Against(before); now.Asks[0].Is != AnswerNo {
		t.Error("nobody asked it since: it is as it was")
	}
}

// A server says what it listens on and who is connected, and a machine what it is
// connected to: neither says anything of the time by listening on its port.
func TestTheServicesSeenByTheirPorts(t *testing.T) {
	tcp := func(near string, far string) string { return tcpState + "." + near + "." + far }
	s := ReadServices(walked(
		tcp("0.0.0.0.389", "0.0.0.0.0"), 2, tcp("0.0.0.0.636", "0.0.0.0.0"), 2, tcp("127.0.0.1.10051", "0.0.0.0.0"), 2, tcp("0.0.0.0.22", "0.0.0.0.0"), 2,
		tcp("10.0.0.6.389", "10.0.0.20.40001"), 5, tcp("10.0.0.6.389", "10.0.0.20.40002"), 5, tcp("10.0.0.6.636", "10.0.0.21.40001"), 5,
		tcp("10.0.0.6.389", "10.0.0.6.40009"), 5, // itself
		tcp("10.0.0.6.10050", "10.0.0.5.51000"), 11, tcp("10.0.0.6.51001", "10.0.0.7.389"), 5, tcp("10.0.0.6.51002", "192.0.2.53.53"), 5,
		tcp("10.0.0.6.51003", "10.0.0.8.443"), 5, tcp("10.0.0.6.51004", "10.0.0.8.636"), 3,
		tcpListener+".2.16.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.53", 0, tcpListener+".0.0.88", 0,
		tcpConnection+".1.4.10.0.0.6.10050.1.4.10.0.0.5.51020", 11,
		udpPort+".0.0.0.0.123", 123, udpPort+".127.0.0.1.514", 514,
		udpEndpoint+".1.4.0.0.0.0.162.1.4.0.0.0.0.0.77", 0, udpEndpoint+".1.4.10.0.0.6.48000.1.4.10.0.0.5.123.78", 0))
	want := &Services{
		Asks: []Ask{{Kind: Time, Server: ip("10.0.0.5"), Port: 123, Seen: true}, {Kind: Directory, Server: ip("10.0.0.7"), Port: 389, Seen: true}, {Kind: Zabbix, Server: ip("10.0.0.5"), Seen: true}},
		Gives: []Give{{Kind: Names, Port: 53}, {Kind: Directory, Port: 389, Clients: []netip.Addr{ip("10.0.0.20"), ip("10.0.0.21")}, Count: 2},
			{Kind: Tickets, Port: 88}, {Kind: Traps, Port: 162}},
		UDP: []int{123, 162},
	}
	if !reflect.DeepEqual(s, want) {
		t.Errorf("%+v", s)
	}
	server := ReadServices(walked(tcp("10.0.0.5.51000", "10.0.0.6.10050"), 11, tcp("10.0.0.5.51001", "10.0.0.7.10050"), 11, tcp("0.0.0.0.10051", "0.0.0.0.0"), 2))
	if len(server.Asks) != 0 || !reflect.DeepEqual(server.Gives, []Give{{Kind: Zabbix, Port: 10051, Clients: []netip.Addr{ip("10.0.0.6"), ip("10.0.0.7")}, Count: 2}}) {
		t.Errorf("the one that asks the machines: %+v", server)
	}
}
