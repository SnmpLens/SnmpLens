package vpn

import "strconv"

// CISCO-IPSEC-FLOW-MONITOR-MIB: a table of IKE SAs, one of the tunnels they
// opened, one of the networks each carries and one of its SAs. The names are the
// MIB's, whose enumerations stop at what was in use in 2000: a device may well
// send a number they have no name for, and it is shown as the number.

var (
	peerTypes   = []string{"ipAddrPeer", "namePeer"}
	ikeModes    = []string{"main", "aggressive"}
	ikeHashes   = []string{"none", "md5", "sha"}
	ikeAuths    = []string{"none", "preSharedKey", "rsaSig", "rsaEncrypt", "revPublicKey"}
	dhGroups    = []string{"none", "dhGroup1", "dhGroup2"}
	keyTypes    = []string{"ike", "manual"}
	encapModes  = []string{"tunnel", "transport"}
	encryptions = []string{"none", "des", "des3"}
	hashes      = []string{"none", "hmacMd5", "hmacSha"}
	compresses  = []string{"none", "ldf"}
	tunStatuses = []string{"active", "destroy"}
	spiProtos   = []string{"ah", "esp", "ipcomp"}
	spiStatuses = []string{"active", "expiring"}
)

const (
	ciscoIKEKey    = "cikeTunnelTable."
	ciscoTunnelKey = "cipSecTunnelTable."
	ciscoSPIKey    = "cipSecSpiTable."
)

// there is the state of a row that exists only while what it is about does.
func there(status Word) State {
	if status.Given && status.N == 1 {
		return Up
	}
	return NotSaid
}

func readCiscoIKE(t *Table, r row) bool {
	if len(r.arcs()) != 1 {
		return false
	}
	e := Entry{Kind: IKE, Key: ciscoIKEKey + r.Instance, ID: r.Instance, Local: r.peer(4), Remote: r.peer(8),
		Status: r.word(35, tunStatuses), Active: r.seconds(16), In: r.count(19), Out: r.count(27)}
	e.State = there(e.Status)
	if r.word(6, peerTypes).N == 2 {
		e.RemoteName, _ = r.text(7)
	}
	e.Facts = []Fact{r.said(LocalIdentity, 3), r.said(RemoteIdentity, 7), r.named(Mode, 10, ikeModes), r.named(Authentication, 14, ikeAuths),
		r.named(DHGroup, 11, dhGroups), r.named(Encryption, 12, encryptions), r.named(Hash, 13, ikeHashes), r.counted(Lifetime, 15, 1),
		r.counted(Refreshes, 18, 1), r.counted(InPackets, 20, 1), r.counted(OutPackets, 28, 1), r.counted(InDrops, 21, 1), r.counted(OutDrops, 29, 1)}
	t.add(e)
	return true
}

func readCiscoTunnel(t *Table, r row) bool {
	if len(r.arcs()) != 1 {
		return false
	}
	e := Entry{Kind: Tunnel, Key: ciscoTunnelKey + r.Instance, ID: r.Instance, Local: r.peer(4), Remote: r.peer(5),
		Status: r.word(51, tunStatuses), Active: r.seconds(10), In: r.wide(27, 26, 28), Out: r.wide(40, 39, 41)}
	e.State = there(e.Status)
	if n, ok := r.number(2); ok && n > 0 {
		e.ParentID = strconv.FormatInt(n, 10)
		e.Parent = ciscoIKEKey + e.ParentID
	}
	e.Facts = []Fact{r.named(KeyType, 6, keyTypes), r.named(Encapsulation, 7, encapModes), r.counted(Lifetime, 9, 1), r.counted(LifeSize, 8, 1024),
		r.counted(Refreshes, 13, 1), r.counted(CurrentSAs, 15, 1),
		r.named(InEncryption, 17, encryptions), r.named(InESP, 19, hashes), r.named(InAH, 18, hashes), r.named(InDHGroup, 16, dhGroups), r.named(InCompression, 20, compresses),
		r.named(OutEncryption, 22, encryptions), r.named(OutESP, 24, hashes), r.named(OutAH, 23, hashes), r.named(OutDHGroup, 21, dhGroups), r.named(OutCompression, 25, compresses),
		r.counted(InPackets, 32, 1), r.counted(OutPackets, 45, 1), r.counted(InDrops, 33, 1), r.counted(OutDrops, 46, 1), r.counted(InReplays, 34, 1),
		r.counted(InAuthFailures, 36, 1), r.counted(InDecryptFailures, 38, 1), r.counted(OutAuthFailures, 48, 1), r.counted(OutEncryptFailures, 50, 1)}
	t.add(e)
	return true
}

// wide is a count of octets: the 64-bit counter, or the 32-bit one with the
// number of times it went round, which the MIB counts beside it.
func (r row) wide(counter64, counter32, wraps int) *uint64 {
	if n := r.count(counter64); n != nil {
		return n
	}
	n := r.count(counter32)
	if w := r.count(wraps); n != nil && w != nil {
		*n += *w << 32
	}
	return n
}

// readCiscoEndPoint gives a tunnel one more pair of networks. The tunnel may
// have ended since its own row was read.
func readCiscoEndPoint(t *Table, r row) bool {
	at := r.arcs()
	if len(at) != 2 {
		return false
	}
	tunnel := t.Entry(ciscoTunnelKey + strconv.Itoa(at[0]))
	if tunnel == nil {
		return true
	}
	s := Selector{Local: r.endPoint(3), Remote: r.endPoint(9)}
	if !s.Local.From.IsValid() && !s.Remote.From.IsValid() {
		return false
	}
	protocol, _ := r.number(6)
	local, _ := r.number(7)
	remote, _ := r.number(13)
	s.Protocol, s.LocalPort, s.RemotePort = int(protocol), int(local), int(remote)
	tunnel.Selectors = append(tunnel.Selectors, s)
	return true
}

// endPoint reads one side of a selector: its type, then two addresses that are
// the same one, the ends of a range, or a network and its mask.
func (r row) endPoint(column int) Range {
	kind, _ := r.number(column)
	a, b := r.address(column+1), r.address(column+2)
	switch {
	case kind == 1 || !b.IsValid():
		return Range{a, a}
	case kind == 3:
		return masked(a, b)
	}
	return Range{a, b}
}

func readCiscoSPI(t *Table, r row) bool {
	at := r.arcs()
	spi, ok := r.number(3)
	if len(at) != 2 || !ok || spi < 0 || spi > 1<<32-1 {
		return false
	}
	way, _ := r.number(2)
	if way != int64(Inbound) && way != int64(Outbound) {
		return false
	}
	e := Entry{Kind: SA, Key: ciscoSPIKey + r.Instance, ID: r.Instance, ParentID: strconv.Itoa(at[0]), Parent: ciscoTunnelKey + strconv.Itoa(at[0]),
		Way: Way(way), SPI: uint32(spi), Protocol: r.word(4, spiProtos), Status: r.word(5, spiStatuses), Active: -1}
	switch e.Status.N {
	case 1:
		e.State = Up
	case 2:
		e.State = Expiring
	}
	t.add(e)
	return true
}
