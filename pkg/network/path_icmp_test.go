//go:build !js

package network

import (
	"encoding/hex"
	"strings"
	"testing"
)

func octets(t testing.TB, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(strings.Join(strings.Fields(s), ""))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// The probes as a router quotes them: an IPv4 or IPv6 header, then the beginning of what it
// carried.
const (
	quoted4 = "4500 0040 9c1f 4000 0101 88f5 0a4d 000a 0a4d 0414"
	quoted6 = "6000 0000 0018 %s 01 fd77 0000 0000 0000 0000 0000 0000 0010 fd77 0004 0000 0000 0000 0000 0000 0020"
)

func TestWhatICMPSaysOfAProbe(t *testing.T) {
	udp4 := strings.Replace(quoted4, "0101", "0111", 1)
	tcp4 := strings.Replace(quoted4, "0101", "0106", 1)
	options := strings.Replace(quoted4, "4500", "4600", 1) + "9404 0000" // a router alert
	v6 := func(proto string) string { return strings.Replace(quoted6, "%s", proto, 1) }
	for name, c := range map[string]struct {
		v6   bool
		m    string
		want icmpSaid
	}{
		"an echo's answer":           {false, "0000 1c2d 1234 0007 6162", icmpSaid{PathEnd, 0, protoICMP, 0x1234, 7}},
		"a router's, of an echo":     {false, "0b00 f4ff 0000 0000" + quoted4 + "0800 e3c4 1234 0007", icmpSaid{PathStep, 0, protoICMP, 0x1234, 7}},
		"of a datagram":              {false, "0b00 f4ff 0000 0000" + udp4 + "c001 829a 002c 0000", icmpSaid{PathStep, 0, protoUDP, 0xc001, 33434}},
		"of a connection":            {false, "0b00 f4ff 0000 0000" + tcp4 + "c001 01bb 1111 2222", icmpSaid{PathStep, 0, protoTCP, 0xc001, 443}},
		"of one with options":        {false, "0b00 f4ff 0000 0000" + options + "0800 e3c4 1234 0007", icmpSaid{PathStep, 0, protoICMP, 0x1234, 7}},
		"a port nothing listens on":  {false, "0303 f4ff 0000 0000" + udp4 + "c001 829a 002c 0000", icmpSaid{PathEnd, 0, protoUDP, 0xc001, 33434}},
		"too big, and what would do": {false, "0304 f4ff 0000 0578" + quoted4 + "0800 e3c4 1234 0007", icmpSaid{PathTooBig, 1400, protoICMP, 0x1234, 7}},
		"too big, by an old router":  {false, "0304 f4ff 0000 0000" + quoted4 + "0800 e3c4 1234 0007", icmpSaid{PathTooBig, 0, protoICMP, 0x1234, 7}},
		"no host":                    {false, "0301 f4ff 0000 0000" + quoted4 + "0800 e3c4 1234 0007", icmpSaid{PathNoHost, 0, protoICMP, 0x1234, 7}},
		"prohibited":                 {false, "030d f4ff 0000 0000" + quoted4 + "0800 e3c4 1234 0007", icmpSaid{PathFiltered, 0, protoICMP, 0x1234, 7}},
		"IPv6, an echo's answer":     {true, "8100 1c2d 1234 0007 6162", icmpSaid{PathEnd, 0, protoICMPv6, 0x1234, 7}},
		"IPv6, a router's":           {true, "0300 f4ff 0000 0000" + v6("3a") + "8000 e3c4 1234 0007", icmpSaid{PathStep, 0, protoICMPv6, 0x1234, 7}},
		"IPv6, a port":               {true, "0104 f4ff 0000 0000" + v6("11") + "c001 829a 0018 0000", icmpSaid{PathEnd, 0, protoUDP, 0xc001, 33434}},
		"IPv6, too big":              {true, "0200 f4ff 0000 0500" + v6("3a") + "8000 e3c4 1234 0007", icmpSaid{PathTooBig, 1280, protoICMPv6, 0x1234, 7}},
		"IPv6, prohibited":           {true, "0101 f4ff 0000 0000" + v6("06") + "c001 01bb 1111 2222", icmpSaid{PathFiltered, 0, protoTCP, 0xc001, 443}},
	} {
		if got, ok := parseICMP(c.v6, octets(t, c.m)); !ok || got != c.want {
			t.Errorf("%s: %+v, %v", name, got, ok)
		}
	}
	for name, c := range map[string]struct {
		v6 bool
		m  string
	}{
		"nothing":                   {false, ""},
		"an echo somebody sends us": {false, "0800 e3c4 1234 0007"},
		"cut short":                 {false, "0b00 f4ff 0000 0000" + quoted4},
		"about IPv6":                {false, "0b00 f4ff 0000 0000" + v6("3a") + "8000 e3c4 1234 0007"},
		"about IPv4":                {true, "0300 f4ff 0000 0000" + quoted4 + quoted4 + "0800 e3c4 1234 0007"},
		"a header that is no size":  {false, "0b00 f4ff 0000 0000" + strings.Replace(quoted4, "4500", "4200", 1) + "0800 e3c4 1234 0007"},
		"one longer than it holds":  {false, "0b00 f4ff 0000 0000" + strings.Replace(quoted4, "4500", "4f00", 1) + "0800 e3c4 1234 0007"},
		"a neighbour's":             {true, "8700 e3c4 0000 0000" + v6("3a") + "8000 e3c4 1234 0007"},
	} {
		if got, ok := parseICMP(c.v6, octets(t, c.m)); ok {
			t.Errorf("%s is read as %+v", name, got)
		}
	}
}

func FuzzParseICMP(f *testing.F) {
	f.Add(false, octets(f, "0b00 f4ff 0000 0000"+quoted4+"0800 e3c4 1234 0007"))
	f.Add(true, octets(f, "0200 f4ff 0000 0500"+strings.Replace(quoted6, "%s", "3a", 1)+"8000 e3c4 1234 0007"))
	f.Fuzz(func(t *testing.T, v6 bool, m []byte) {
		if got, ok := parseICMP(v6, m); ok && (got.what == PathLost || got.mtu < 0 || got.mtu > 1<<16) {
			t.Errorf("%+v", got)
		}
	})
}

// The replies as Windows lays them out: up to the round trip they are the same for programs
// of 32 bits and of 64, which differ by the pointer that follows.
func TestWhatWindowsSaysOfAnEcho(t *testing.T) {
	router := "0a4d 010c" // 10.77.1.12
	const (
		rest32 = "2400 0000 4433 2211 0100 0000 4433 2211"
		rest64 = "2400 0000 8877 6655 4433 2211 0100 0000 0000 0000 0000 0000 0000 0000"
		// A port, a flow, fd77:1::12 and its scope, then the padding.
		six = "0000 0000 0000 fd77 0001 0000 0000 0000 0000 0000 0012 0000 0000 0000"
	)
	for name, c := range map[string]struct {
		v6     bool
		reply  string
		failed uint32
		what   string
		from   string
	}{
		"the host, 32 bits":             {false, router + "0000 0000 0c00 0000" + rest32, 0, PathEnd, "10.77.1.12"},
		"the host, 64 bits":             {false, router + "0000 0000 0c00 0000" + rest64, 0, PathEnd, "10.77.1.12"},
		"a router, 32 bits":             {false, router + "052b 0000 0c00 0000" + rest32, 0, PathStep, "10.77.1.12"},
		"a router, 64 bits":             {false, router + "052b 0000 0c00 0000" + rest64, 0, PathStep, "10.77.1.12"},
		"a router, said by the error":   {false, router + "052b 0000 0c00 0000" + rest64, winStep, PathStep, "10.77.1.12"},
		"nothing in time":               {false, "0000 0000 0000 0000 0000 0000" + rest64, winTimedOut, PathLost, ""},
		"too big for this computer":     {false, "0000 0000 0000 0000 0000 0000" + rest64, winTooBig, PathTooBig, ""},
		"too big for a router":          {false, router + "012b 0000 0c00 0000" + rest64, 0, PathTooBig, "10.77.1.12"},
		"no host":                       {false, router + "fb2a 0000 0c00 0000" + rest64, 0, PathNoHost, "10.77.1.12"},
		"IPv6, the host":                {true, six + "0000 0000 0c00 0000", 0, PathEnd, "fd77:1::12"},
		"IPv6, a router":                {true, six + "052b 0000 0c00 0000", 0, PathStep, "fd77:1::12"},
		"IPv6, prohibited":              {true, six + "fc2a 0000 0c00 0000", 0, PathFiltered, "fd77:1::12"},
		"a call that could not be made": {false, "", 1231, PathUnsent, ""}, // ERROR_NETWORK_UNREACHABLE
	} {
		reply := octets(t, c.reply)
		if len(reply) == 0 {
			reply = make([]byte, 64)
		}
		a := windowsAnswer(c.v6, reply, c.failed)
		from := ""
		if a.from.IsValid() {
			from = a.from.String()
		}
		if a.what != c.what || from != c.from || (a.err != nil) != (c.what == PathUnsent) {
			t.Errorf("%s: %+v", name, a)
		}
	}
	if a := windowsAnswer(false, nil, 0); a.what != PathUnsent {
		t.Errorf("no reply at all: %+v", a)
	}
}

func FuzzWindowsReply(f *testing.F) {
	f.Add(false, uint32(0), octets(f, "0a4d 010c 052b 0000 0c00 0000"))
	f.Add(true, uint32(winStep), make([]byte, 40))
	f.Fuzz(func(t *testing.T, v6 bool, failed uint32, reply []byte) {
		windowsAnswer(v6, reply, failed)
	})
}

func TestTheOptionsOfAnEcho(t *testing.T) {
	// ttl, tos, flags, size, then a pointer to nothing: 8 octets on 32 bits, 16 on 64.
	if b := winOptions(7, true, 4); hex.EncodeToString(b) != "0700020000000000" {
		t.Errorf("%x", b)
	}
	if b := winOptions(7, false, 8); hex.EncodeToString(b) != "07000000000000000000000000000000" {
		t.Errorf("%x", b)
	}
}

func TestAnEchoAsItIsSent(t *testing.T) {
	b := echoRequest(false, 0x1234, 7, 64)
	sum := uint32(0)
	for i := 0; i < len(b); i += 2 {
		sum += uint32(b[i])<<8 | uint32(b[i+1])
	}
	for sum>>16 > 0 {
		sum = sum&0xffff + sum>>16
	}
	if len(b) != 44 || b[0] != 8 || sum != 0xffff {
		t.Errorf("%d octets, a sum of %x: %x", len(b), sum, b)
	}
	if b := echoRequest(true, 0x1234, 7, 1280); len(b) != 1240 || b[0] != 128 || b[2]|b[3] != 0 {
		t.Errorf("IPv6: %d octets, %x", len(b), b[:8])
	}
	// Its own answer is known by the same two numbers.
	b[0] = 0
	if s, ok := parseICMP(false, b); !ok || s.a != 0x1234 || s.b != 7 {
		t.Errorf("%+v", s)
	}
}
