//go:build !js

package ipscan

import (
	"context"
	"encoding/hex"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"time"

	"golang.org/x/net/dns/dnsmessage"
)

// ownTimeout is how long a machine has to say its name: it is there, and near.
const ownTimeout = 800 * time.Millisecond

// askName asks a machine its name, by multicast DNS sent to it alone, whose name others can
// find it by, and by NetBIOS, which has its workgroup as well.
func askName(ctx context.Context, a netip.Addr) OwnName {
	ctx, cancel := context.WithTimeout(ctx, ownTimeout)
	defer cancel()
	windows := make(chan OwnName, 1)
	go func() {
		var n OwnName
		if a.Is4() {
			n, _ = netbiosName(exchange(ctx, a, 137, netbiosQuestion))
		}
		windows <- n
	}()
	question, name := mdnsQuestion(a)
	n, ok := mdnsName(exchange(ctx, a, 5353, question), name)
	other := <-windows
	if !ok {
		return other
	}
	n.Group = other.Group
	return n
}

// exchange sends a datagram, and gives the first that comes back from where it went.
func exchange(ctx context.Context, a netip.Addr, port int, question []byte) []byte {
	c, err := new(net.Dialer).DialContext(ctx, "udp", net.JoinHostPort(a.String(), strconv.Itoa(port)))
	if err != nil {
		return nil
	}
	defer c.Close()
	defer context.AfterFunc(ctx, func() { c.Close() })()
	if _, err := c.Write(question); err != nil {
		return nil
	}
	b := make([]byte, 4096)
	n, err := c.Read(b)
	if err != nil {
		return nil
	}
	return b[:n]
}

// netbiosQuestion asks for the table of names (RFC 1002, 4.2.17), of the name "*" as
// NetBIOS writes it.
var netbiosQuestion = append(append([]byte{0x53, 0x4c, 0, 0, 0, 1, 0, 0, 0, 0, 0, 0, 32}, "CK"+strings.Repeat("A", 30)...),
	0, 0, 0x21, 0, 1)

// netbiosName reads the table: the machine is the name of its own under 0x00, and its
// workgroup or domain the group's.
func netbiosName(b []byte) (OwnName, bool) {
	const fixed = 10 // type, class, how long it is good for, how long it is
	if len(b) < 12 || b[2]&0x80 == 0 {
		return OwnName{}, false
	}
	i := 12
	for i < len(b) && b[i] != 0 && b[i] < 0xc0 {
		i += int(b[i]) + 1
	}
	if i >= len(b) {
		return OwnName{}, false
	}
	if b[i] != 0 {
		i++
	}
	i += 1 + fixed
	if i >= len(b) {
		return OwnName{}, false
	}
	n := OwnName{By: ByNetBIOS}
	for count, at := int(b[i]), i+1; count > 0 && at+18 <= len(b); count, at = count-1, at+18 {
		name, suffix, group := said(text(b[at:at+15])), b[at+15], b[at+16]&0x80 != 0
		switch {
		case suffix != 0:
		case group && n.Group == "":
			n.Group = name
		case !group && n.Name == "":
			n.Name = name
		}
	}
	if n.Name == "" {
		return OwnName{}, false
	}
	return n, true
}

// mdnsQuestion asks a machine the name of its address, for an answer to whoever asks and
// not to everybody (RFC 6762, 5.5).
func mdnsQuestion(a netip.Addr) ([]byte, string) {
	name, err := dnsmessage.NewName(reversed(a))
	if err != nil {
		return nil, ""
	}
	m := dnsmessage.Message{Header: dnsmessage.Header{ID: 0x534c},
		Questions: []dnsmessage.Question{{Name: name, Type: dnsmessage.TypePTR, Class: dnsmessage.ClassINET | 1<<15}}}
	b, _ := m.Pack()
	return b, name.String()
}

func reversed(a netip.Addr) string {
	if a.Is4() {
		b := a.As4()
		return strconv.Itoa(int(b[3])) + "." + strconv.Itoa(int(b[2])) + "." + strconv.Itoa(int(b[1])) + "." + strconv.Itoa(int(b[0])) + ".in-addr.arpa."
	}
	b := a.As16()
	digits := hex.EncodeToString(b[:])
	var s strings.Builder
	for i := len(digits) - 1; i >= 0; i-- {
		s.WriteByte(digits[i])
		s.WriteByte('.')
	}
	return s.String() + "ip6.arpa."
}

func mdnsName(b []byte, asked string) (OwnName, bool) {
	var p dnsmessage.Parser
	h, err := p.Start(b)
	if err != nil || !h.Response || p.SkipAllQuestions() != nil {
		return OwnName{}, false
	}
	for range 64 {
		r, err := p.AnswerHeader()
		if err != nil {
			break
		}
		if r.Type != dnsmessage.TypePTR || !strings.EqualFold(r.Name.String(), asked) {
			if p.SkipAnswer() != nil {
				break
			}
			continue
		}
		ptr, err := p.PTRResource()
		if err != nil {
			break
		}
		name := said(strings.TrimSuffix(ptr.PTR.String(), "."))
		return OwnName{Name: name, By: ByMDNS}, name != ""
	}
	return OwnName{}, false
}
