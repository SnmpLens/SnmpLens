package ntp

import (
	"context"
	"encoding/binary"
	"fmt"
	"net"
	"net/netip"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestMain(m *testing.M) {
	patience, answerWait, stepSeconds = minEvery, time.Second, 1
	os.Exit(m.Run())
}

func serve(t *testing.T, with Serving) *Service {
	t.Helper()
	s, err := Serve(t.Context(), with)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	return s
}

func analyse(t *testing.T, at netip.AddrPort, q Request) Report {
	t.Helper()
	q.Server, q.Every = at.String(), minEvery
	if q.Timeout == 0 {
		q.Timeout = 200 * time.Millisecond
	}
	r, err := Analyse(t.Context(), q, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !r.Done {
		t.Fatal("not done")
	}
	return r
}

// codes are the findings of a grade or worse.
func codes(r Report, least Grade) []string {
	var out []string
	for _, f := range r.Findings {
		if f.Grade >= least {
			out = append(out, f.Code)
		}
	}
	return out
}

// A server in order is asked in each version, and read as many times as wanted.
func TestAServerInOrder(t *testing.T) {
	t.Parallel()
	key := &Key{ID: 5, Kind: "SHA256", Octets: []byte("shared")}
	s := serve(t, Serving{Stratum: 3, Key: key})
	r := analyse(t, s.Addr(), Request{Readings: 3, Key: key, Strangers: true, Chain: true})
	if len(r.Versions) != 4 || len(r.Readings) != 3 {
		t.Fatalf("%d versions, %d readings", len(r.Versions), len(r.Readings))
	}
	for i, e := range r.Versions {
		if !e.Good() || e.Version != 4-i || int(e.Answer.Version) != e.Version {
			t.Errorf("version %d: %+v", 4-i, e)
		}
	}
	best := r.Best()
	if best == nil || best.Offset.Abs() > 50*time.Millisecond || best.Delay > 50*time.Millisecond || best.Answer.Stratum != 3 || best.Octets != 48 {
		t.Errorf("%+v", best)
	}
	if k := r.Key; k == nil || !k.Signed || k.Nak || !k.Tried || k.Fooled {
		t.Errorf("%+v", r.Key)
	}
	if r.Told == nil || r.Told.Octets != 0 || r.Told.Listed != 0 || r.Interleaved || r.Chain != nil {
		t.Errorf("%+v", r)
	}
	// Its reference is its own clock.
	if got := codes(r, Warn); !slices.Equal(got, []string{"itself"}) {
		t.Errorf("%v", got)
	}
	clients, asked, refused := s.Clients()
	if len(clients) != 1 || clients[0].Address != "127.0.0.1" || asked != 12 || refused != 0 || clients[0].Asked != 12 {
		t.Errorf("%+v, %d, %d", clients, asked, refused)
	}
}

// What is wrong with a server is said, and first.
func TestAServerThatIsWrong(t *testing.T) {
	t.Parallel()
	key := &Key{ID: 5, Kind: "MD5", Octets: []byte("shared")}
	for name, c := range map[string]struct {
		with Serving
		ask  Request
		want []string
	}{
		"not synchronised": {Serving{NotSet: true}, Request{}, []string{"notSet"}},
		"ahead":            {Serving{Ahead: -time.Hour}, Request{}, []string{"itself", "apart"}},
		"kiss":             {Serving{Kiss: "RSTR"}, Request{}, []string{"kiss"}},
		"silent":           {Serving{Lose: 100}, Request{}, []string{"silent"}},
		"another key":      {Serving{Key: &Key{ID: 5, Kind: "MD5", Octets: []byte("other")}}, Request{Key: key}, []string{"key.refused", "itself"}},
	} {
		c.ask.Readings, c.ask.Timeout = 1, minEvery
		if got := codes(analyse(t, serve(t, c.with).Addr(), c.ask), Warn); !slices.Equal(got, c.want) {
			t.Errorf("%s: %v", name, got)
		}
	}
	// Nothing listens there.
	conn, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	at := netip.MustParseAddrPort(conn.LocalAddr().String())
	conn.Close()
	if got := codes(analyse(t, at, Request{Readings: 1}), Warn); !slices.Equal(got, []string{Refused}) {
		t.Errorf("%v", got)
	}
}

// answering has a server of its own answer as each says.
func answering(t *testing.T, how func(q []byte) [][]byte) netip.AddrPort {
	t.Helper()
	conn, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	go func() {
		b := make([]byte, 2048)
		for {
			n, from, err := conn.ReadFrom(b)
			if err != nil {
				return
			}
			for _, out := range how(slices.Clone(b[:n])) {
				_, _ = conn.WriteTo(out, from)
			}
		}
	}()
	return netip.MustParseAddrPort(conn.LocalAddr().String())
}

// told is a time as a server gives it, changed by how.
func told(q []byte, how func(p *Packet)) []byte {
	asked, _ := Read(q)
	now := Stamp(time.Now())
	p := Packet{Version: asked.Version, Mode: ModeServer, Stratum: 2, Precision: -20, Reference: [4]byte{192, 0, 2, 1},
		Updated: now, Origin: asked.Transmit, Receive: now, Transmit: now}
	how(&p)
	return p.Append(nil)
}

// An answer to another question is said, and does not hide the right one.
func TestAnAnswerToAnotherQuestion(t *testing.T) {
	t.Parallel()
	stray := func(p *Packet) { p.Origin++ }
	at := answering(t, func(q []byte) [][]byte { return [][]byte{told(q, stray), told(q, func(*Packet) {})} })
	if got := codes(analyse(t, at, Request{Readings: 1}), Warn); got != nil {
		t.Errorf("%v", got)
	}
	for want, how := range map[string]func(p *Packet){
		"wrong.origin": stray,
		"wrong.mode":   func(p *Packet) { p.Mode = ModeBroadcast },
		"wrong.order":  func(p *Packet) { p.Transmit -= 1 << 33 },
		"aged":         func(p *Packet) { p.Updated -= 200_000 << 32 },
		"far":          func(p *Packet) { p.RootDispersion = 3 * time.Second },
	} {
		at := answering(t, func(q []byte) [][]byte { return [][]byte{told(q, how)} })
		if got := codes(analyse(t, at, Request{Readings: 1, Timeout: minEvery}), Warn); !slices.Equal(got, []string{want}) {
			t.Errorf("%s: %v", want, got)
		}
	}
	at = answering(t, func(q []byte) [][]byte { return [][]byte{{1, 2, 3}} })
	if got := codes(analyse(t, at, Request{Readings: 1, Timeout: minEvery}), Warn); !slices.Equal(got, []string{"wrong.unreadable"}) {
		t.Errorf("%v", got)
	}
}

// One of version 3, which knows no other, and answers whatever it is asked with it.
func TestAnOldServer(t *testing.T) {
	t.Parallel()
	at := answering(t, func(q []byte) [][]byte {
		if q[0]>>3&7 > 3 {
			return nil
		}
		return [][]byte{told(q, func(p *Packet) { p.Version = 3 })}
	})
	r := analyse(t, at, Request{Readings: 2, Timeout: minEvery})
	if r.Readings[1].Version != 3 || !r.Readings[1].Good() {
		t.Errorf("%+v", r.Readings)
	}
	if got := codes(r, Note); !slices.Equal(got, []string{"noFour", "otherVersion"}) {
		t.Errorf("%v", got)
	}
}

// What a server tells strangers, in parts that come out of order.
func TestWhatAServerTellsStrangers(t *testing.T) {
	t.Parallel()
	system := `version="ntpd 4.2.8p15, of a day", stratum=2,` + "\r\n" + `refid=192.0.2.1, offset=0.123`
	part := func(q []byte, data string, at int, more byte) []byte {
		b := append(slices.Clone(q[:controlHead]), data...)
		b[1] = 0x80 | more | q[1]&0x1f
		binary.BigEndian.PutUint16(b[8:], uint16(at))
		binary.BigEndian.PutUint16(b[10:], uint16(len(data)))
		return b
	}
	at := answering(t, func(q []byte) [][]byte {
		switch Mode(q[0] & 7) {
		case ModeControl:
			switch association := binary.BigEndian.Uint16(q[6:]); {
			case q[1] == opStatus:
				return [][]byte{part(q, "\x12\x34\x96\x14\x12\x35\x80\x11", 0, 0)}
			case association == 0:
				return [][]byte{part(q, system[30:], 30, 0), part(q, system[:30], 0, 0x20)}
			default:
				return [][]byte{part(q, fmt.Sprintf("srcadr=192.0.2.%d, reach=377", association&0xff), 0, 0)}
			}
		case ModePrivate:
			b := make([]byte, 440)
			copy(b, q)
			b[0], b[5] = b[0]|0x80, 6
			return [][]byte{b, b, b}
		}
		return [][]byte{told(q, func(*Packet) {})}
	})
	r := analyse(t, at, Request{Readings: 1, Strangers: true})
	if r.Told == nil || len(r.Told.Peers) != 2 {
		t.Fatalf("%+v", r.Told)
	}
	if got := Get(r.Told.Vars, "version"); got != "ntpd 4.2.8p15, of a day" || Get(r.Told.Vars, "refid") != "192.0.2.1" || len(r.Told.Vars) != 4 {
		t.Errorf("%+v", r.Told.Vars)
	}
	if p := r.Told.Peers[0]; p.Selected != 6 || !p.Reachable || Get(p.Vars, "srcadr") != "192.0.2.52" || r.Told.Peers[1].Reachable {
		t.Errorf("%+v", r.Told.Peers)
	}
	if r.Told.Asked != 12 || r.Told.Octets != len(system)+24 || r.Told.Listed != 3*440 {
		t.Errorf("%+v", r.Told)
	}
	if got := codes(r, Warn); !slices.Equal(got, []string{"list", "control"}) {
		t.Errorf("%v", got)
	}
}

// A server that gives its variables and nothing else has not answered with its list.
func TestARefusalIsNoList(t *testing.T) {
	if isList([]byte{0x97, 0, 3, 42, 0x40, 0, 0, 0, 0, 0}) || isList(listQuestion) || !isList([]byte{0x97, 0, 3, 42, 0, 6, 0, 72, 1}) {
		t.Error("what is a list")
	}
}

func TestTheVariablesOfAServer(t *testing.T) {
	got := variables("a=1, b=\"x, y=2\",\r\nclock=0xeb1.f, alone, \x01=3")
	if s := fmt.Sprint(got); s != "[{a 1} {b x, y=2} {clock 0xeb1.f} {alone }]" {
		t.Error(s)
	}
}

// One that is stopped says what it has, and ends at once.
func TestAnAnalysisIsStopped(t *testing.T) {
	t.Parallel()
	s := serve(t, Serving{})
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	start := time.Now()
	r, err := Analyse(ctx, Request{Server: s.Addr().String(), Readings: 100, Every: time.Second}, func(r Report) {
		if len(r.Versions) == 1 {
			stop()
		}
	})
	if err != nil || r.Done || len(r.Versions) != 1 || time.Since(start) > 900*time.Millisecond {
		t.Errorf("%+v, %v after %v", r, err, time.Since(start))
	}
}

func TestWhatIsNoServer(t *testing.T) {
	for _, bad := range []string{"", "-h", "a b"} {
		if _, err := Analyse(t.Context(), Request{Server: bad}, nil); err == nil {
			t.Errorf("%q is a server", bad)
		}
	}
}

// Where a server has its time from: a clock, an address, or itself.
func TestTheSourceOfAServer(t *testing.T) {
	for _, c := range []struct {
		stratum uint8
		ref     string
		clock   string
		from    string
		itself  bool
	}{{1, "GPS\x00", "GPS", "invalid IP", false}, {2, "\x0a\x00\x00\x01", "", "10.0.0.1", false}, {5, "LOCL", "LOCL", "invalid IP", true},
		{10, "\x7f\x7f\x01\x01", "", "127.127.1.1", true}, {1, "\x01\x02\x03\x04", "", "invalid IP", false}} {
		p := Packet{Stratum: c.stratum, Reference: [4]byte([]byte(c.ref))}
		clock, from := p.Source()
		if clock != c.clock || strings.TrimSpace(from.String()) != c.from || p.Itself() != c.itself {
			t.Errorf("%+v: %q %v %v", c, clock, from, p.Itself())
		}
	}
}

// What only wants to know whether there is a server, and how far its clock is, asks little.
func TestAServerIsAskedQuickly(t *testing.T) {
	r := analyse(t, serve(t, Serving{Stratum: 3}).Addr(), Request{Quick: true, Readings: 2, Strangers: true, Chain: true})
	if len(r.Versions) != 1 || len(r.Readings) != 2 || r.Best() == nil || r.Told != nil || r.Chain != nil || !r.Done || !slices.Equal(codes(r, Warn), []string{"itself"}) {
		t.Errorf("%+v", r)
	}
	silent, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer silent.Close()
	began := time.Now()
	r = analyse(t, silent.LocalAddr().(*net.UDPAddr).AddrPort(), Request{Quick: true, Readings: 2, Timeout: 100 * time.Millisecond})
	if len(r.Versions) != 1 || r.Best() != nil || time.Since(began) > 5*time.Second {
		t.Errorf("nobody: %+v in %v", r, time.Since(began))
	}
}
