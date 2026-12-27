package radius

import (
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"SnmpLens/pkg/enterprise"
)

// Attribute is one that a server sent, by its name.
type Attribute struct {
	Name  string `json:"name"`
	Value string `json:"value"`
	// Tag says which of an answer's tunnels it is of (RFC 2868, 3), 0 for none.
	Tag int `json:"tag,omitempty"`
	// Hidden is how many octets there are of a key or a password, which is not given.
	Hidden int `json:"hidden,omitempty"`
}

// How a value is written.
type kind int

const (
	octets kind = iota
	words
	whole
	address  // of IPv4
	address6 // of IPv6
	prefix6
	date
	tagWords // a tag before it, when the first octet is one
	tagWhole
	vlan      // tagged or not, and its number (RFC 4675, 2.1)
	vlanNamed // the same with a name (RFC 4675, 2.3)
	masked    // a key or a password, which is not shown
)

type known struct {
	name string
	kind kind
	of   map[uint32]string // the names of its numbers
}

const (
	vendorCisco     = 9
	vendorMicrosoft = 311
)

const (
	msCHAPError     = 2
	msCHAPChallenge = 11
	msSendKey       = 16
	msReceiveKey    = 17
	msCHAP2Response = 25
	msCHAP2Success  = 26
)

var tunnelTypes = map[uint32]string{1: "PPTP", 2: "L2F", 3: "L2TP", 4: "ATMP", 5: "VTP", 6: "AH", 7: "IP", 8: "MIN-IP", 9: "ESP", 10: "GRE", 11: "DVS", 12: "IP-in-IP", 13: "VLAN"}
var media = map[uint32]string{1: "IPv4", 2: "IPv6", 3: "NSAP", 4: "HDLC", 5: "BBN-1822", 6: "IEEE-802", 7: "E.163", 8: "E.164", 9: "F.69", 10: "X.121", 11: "IPX", 12: "Appletalk", 13: "DecNet-IV", 14: "Banyan-Vines", 15: "E.164-NSAP"}

// standard are those of the RFCs: 2865, 2866, 2868, 2869, 3162, 3576, 4372, 4675, 5580, 5607
// and 6911.
var standard = map[byte]known{
	1: {"User-Name", words, nil}, 2: {"User-Password", masked, nil}, 3: {"CHAP-Password", masked, nil}, 4: {"NAS-IP-Address", address, nil}, 5: {"NAS-Port", whole, nil},
	6: {"Service-Type", whole, map[uint32]string{1: "Login-User", 2: "Framed-User", 3: "Callback-Login-User", 4: "Callback-Framed-User", 5: "Outbound-User", 6: "Administrative-User",
		7: "NAS-Prompt-User", 8: "Authenticate-Only", 9: "Callback-NAS-Prompt", 10: "Call-Check", 11: "Callback-Administrative", 17: "Authorize-Only", 18: "Framed-Management"}},
	7: {"Framed-Protocol", whole, map[uint32]string{1: "PPP", 2: "SLIP", 3: "ARAP", 4: "Gandalf-SLML", 5: "Xylogics-IPX-SLIP", 6: "X.75-Synchronous"}},
	8: {"Framed-IP-Address", address, nil}, 9: {"Framed-IP-Netmask", address, nil},
	10: {"Framed-Routing", whole, map[uint32]string{0: "None", 1: "Broadcast", 2: "Listen", 3: "Broadcast-Listen"}}, 11: {"Filter-Id", words, nil}, 12: {"Framed-MTU", whole, nil},
	13: {"Framed-Compression", whole, map[uint32]string{0: "None", 1: "Van-Jacobson-TCP-IP", 2: "IPX-Header-Compression", 3: "Stac-LZS"}}, 14: {"Login-IP-Host", address, nil},
	15: {"Login-Service", whole, map[uint32]string{0: "Telnet", 1: "Rlogin", 2: "TCP-Clear", 3: "PortMaster", 4: "LAT", 5: "X25-PAD", 6: "X25-T3POS", 8: "TCP-Clear-Quiet"}},
	16: {"Login-TCP-Port", whole, nil}, 18: {"Reply-Message", words, nil}, 19: {"Callback-Number", words, nil}, 20: {"Callback-Id", words, nil}, 22: {"Framed-Route", words, nil},
	23: {"Framed-IPX-Network", address, nil}, 24: {"State", octets, nil}, 25: {"Class", octets, nil}, 27: {"Session-Timeout", whole, nil}, 28: {"Idle-Timeout", whole, nil},
	29: {"Termination-Action", whole, map[uint32]string{0: "Default", 1: "RADIUS-Request"}}, 30: {"Called-Station-Id", words, nil}, 31: {"Calling-Station-Id", words, nil},
	32: {"NAS-Identifier", words, nil}, 33: {"Proxy-State", octets, nil}, 34: {"Login-LAT-Service", words, nil}, 35: {"Login-LAT-Node", words, nil}, 36: {"Login-LAT-Group", octets, nil},
	37: {"Framed-AppleTalk-Link", whole, nil}, 38: {"Framed-AppleTalk-Network", whole, nil}, 39: {"Framed-AppleTalk-Zone", words, nil}, 40: {"Acct-Status-Type", whole, nil},
	41: {"Acct-Delay-Time", whole, nil}, 42: {"Acct-Input-Octets", whole, nil}, 43: {"Acct-Output-Octets", whole, nil}, 44: {"Acct-Session-Id", words, nil}, 45: {"Acct-Authentic", whole, nil},
	46: {"Acct-Session-Time", whole, nil}, 47: {"Acct-Input-Packets", whole, nil}, 48: {"Acct-Output-Packets", whole, nil}, 49: {"Acct-Terminate-Cause", whole, nil},
	50: {"Acct-Multi-Session-Id", words, nil}, 51: {"Acct-Link-Count", whole, nil}, 52: {"Acct-Input-Gigawords", whole, nil}, 53: {"Acct-Output-Gigawords", whole, nil},
	55: {"Event-Timestamp", date, nil}, 56: {"Egress-VLANID", vlan, nil}, 57: {"Ingress-Filters", whole, map[uint32]string{1: "Enabled", 2: "Disabled"}}, 58: {"Egress-VLAN-Name", vlanNamed, nil},
	59: {"User-Priority-Table", octets, nil}, 60: {"CHAP-Challenge", octets, nil}, 61: {"NAS-Port-Type", whole, portTypes}, 62: {"Port-Limit", whole, nil}, 63: {"Login-LAT-Port", words, nil},
	64: {"Tunnel-Type", tagWhole, tunnelTypes}, 65: {"Tunnel-Medium-Type", tagWhole, media}, 66: {"Tunnel-Client-Endpoint", tagWords, nil}, 67: {"Tunnel-Server-Endpoint", tagWords, nil},
	68: {"Acct-Tunnel-Connection", words, nil}, 69: {"Tunnel-Password", masked, nil}, 70: {"ARAP-Password", masked, nil}, 71: {"ARAP-Features", octets, nil},
	72: {"ARAP-Zone-Access", whole, map[uint32]string{1: "Default-Zone", 2: "Zone-Filter-Inclusive", 4: "Zone-Filter-Exclusive"}}, 73: {"ARAP-Security", whole, nil}, 74: {"ARAP-Security-Data", words, nil},
	75: {"Password-Retry", whole, nil}, 76: {"Prompt", whole, map[uint32]string{0: "No-Echo", 1: "Echo"}}, 77: {"Connect-Info", words, nil}, 78: {"Configuration-Token", words, nil},
	79: {"EAP-Message", octets, nil}, 80: {"Message-Authenticator", octets, nil}, 81: {"Tunnel-Private-Group-Id", tagWords, nil}, 82: {"Tunnel-Assignment-Id", tagWords, nil},
	83: {"Tunnel-Preference", tagWhole, nil}, 84: {"ARAP-Challenge-Response", octets, nil}, 85: {"Acct-Interim-Interval", whole, nil}, 86: {"Acct-Tunnel-Packets-Lost", whole, nil},
	87: {"NAS-Port-Id", words, nil}, 88: {"Framed-Pool", words, nil}, 89: {"Chargeable-User-Identity", octets, nil}, 90: {"Tunnel-Client-Auth-Id", tagWords, nil}, 91: {"Tunnel-Server-Auth-Id", tagWords, nil},
	92: {"NAS-Filter-Rule", words, nil}, 95: {"NAS-IPv6-Address", address6, nil}, 96: {"Framed-Interface-Id", octets, nil}, 97: {"Framed-IPv6-Prefix", prefix6, nil}, 98: {"Login-IPv6-Host", address6, nil},
	99: {"Framed-IPv6-Route", words, nil}, 100: {"Framed-IPv6-Pool", words, nil},
	101: {"Error-Cause", whole, map[uint32]string{201: "Residual-Context-Removed", 202: "Invalid-EAP-Packet", 401: "Unsupported-Attribute", 402: "Missing-Attribute", 403: "NAS-Identification-Mismatch",
		404: "Invalid-Request", 405: "Unsupported-Service", 406: "Unsupported-Extension", 407: "Invalid-Attribute-Value", 501: "Administratively-Prohibited", 502: "Proxy-Request-Not-Routable",
		503: "Session-Context-Not-Found", 504: "Session-Context-Not-Removable", 505: "Proxy-Processing-Error", 506: "Resources-Unavailable", 507: "Request-Initiated",
		508: "Multiple-Session-Selection-Unsupported", 509: "Location-Info-Required"}},
	102: {"EAP-Key-Name", octets, nil}, 123: {"Delegated-IPv6-Prefix", prefix6, nil}, 126: {"Operator-Name", words, nil}, 127: {"Location-Information", octets, nil}, 128: {"Location-Data", octets, nil},
	129: {"Basic-Location-Policy-Rules", octets, nil}, 130: {"Extended-Location-Policy-Rules", words, nil}, 131: {"Location-Capable", whole, nil}, 132: {"Requested-Location-Info", whole, nil},
	133: {"Framed-Management", whole, map[uint32]string{1: "SNMP", 2: "Web-Based", 3: "Netconf", 4: "FTP", 5: "TFTP", 6: "SFTP", 7: "RCP", 8: "SCP"}},
	134: {"Management-Transport-Protection", whole, nil}, 135: {"Management-Policy-Id", words, nil}, 136: {"Management-Privilege-Level", whole, nil},
	168: {"Framed-IPv6-Address", address6, nil}, 169: {"DNS-Server-IPv6-Address", address6, nil}, 170: {"Route-IPv6-Information", prefix6, nil}, 171: {"Delegated-IPv6-Prefix-Pool", words, nil},
	172: {"Stateful-IPv6-Address-Pool", words, nil},
}

var portTypes = map[uint32]string{0: "Async", 1: "Sync", 2: "ISDN", 3: "ISDN-V120", 4: "ISDN-V110", 5: "Virtual", 6: "PIAFS", 7: "HDLC-Clear-Channel", 8: "X.25", 9: "X.75", 10: "G.3-Fax",
	11: "SDSL", 12: "ADSL-CAP", 13: "ADSL-DMT", 14: "IDSL", 15: "Ethernet", 16: "xDSL", 17: "Cable", 18: "Wireless-Other", 19: "Wireless-802.11"}

// ofVendors are those of the vendors that what a switch, an access point or a VPN is told is
// usually written with.
var ofVendors = map[uint32]map[byte]known{
	vendorCisco: {1: {"Cisco-AVPair", words, nil}, 2: {"Cisco-NAS-Port", words, nil}, 57: {"Cisco-In-ACL", words, nil}},
	vendorMicrosoft: {msCHAPError: {"MS-CHAP-Error", words, nil}, 7: {"MS-MPPE-Encryption-Policy", whole, map[uint32]string{1: "Encryption-Allowed", 2: "Encryption-Required"}},
		8: {"MS-MPPE-Encryption-Types", whole, nil}, 10: {"MS-CHAP-Domain", words, nil}, 12: {"MS-CHAP-MPPE-Keys", masked, nil}, msSendKey: {"MS-MPPE-Send-Key", masked, nil},
		msReceiveKey: {"MS-MPPE-Recv-Key", masked, nil}, msCHAP2Success: {"MS-CHAP2-Success", words, nil}, 28: {"MS-Primary-DNS-Server", address, nil},
		29: {"MS-Secondary-DNS-Server", address, nil}, 30: {"MS-Primary-NBNS-Server", address, nil}, 31: {"MS-Secondary-NBNS-Server", address, nil}, 42: {"MS-Service-Class", words, nil}},
	11:    {25: {"HP-User-Role", words, nil}, 64: {"HP-Egress-VLANID", vlan, nil}, 65: {"HP-Egress-VLAN-Name", vlanNamed, nil}},
	2636:  {1: {"Juniper-Local-User-Name", words, nil}, 10: {"Juniper-User-Permissions", words, nil}, 44: {"Juniper-Firewall-filter-name", words, nil}, 48: {"Juniper-Switching-Filter", words, nil}},
	12356: {1: {"Fortinet-Group-Name", words, nil}, 3: {"Fortinet-Vdom-Name", words, nil}, 6: {"Fortinet-Access-Profile", words, nil}},
	14122: {4: {"WISPr-Redirection-URL", words, nil}, 5: {"WISPr-Bandwidth-Min-Up", whole, nil}, 6: {"WISPr-Bandwidth-Min-Down", whole, nil}, 7: {"WISPr-Bandwidth-Max-Up", whole, nil}, 8: {"WISPr-Bandwidth-Max-Down", whole, nil}},
	14179: {1: {"Airespace-Wlan-Id", whole, nil}, 2: {"Airespace-QOS-Level", whole, nil}, 5: {"Airespace-Interface-Name", words, nil}, 6: {"Airespace-ACL-Name", words, nil}, 11: {"Airespace-Guest-Role-Name", words, nil}},
	14823: {1: {"Aruba-User-Role", words, nil}, 2: {"Aruba-User-Vlan", whole, nil}, 4: {"Aruba-Admin-Role", words, nil}, 9: {"Aruba-Named-User-Vlan", words, nil}, 23: {"Aruba-CPPM-Role", words, nil}, 44: {"Aruba-MPSK-Passphrase", masked, nil}},
	14988: {3: {"Mikrotik-Group", words, nil}, 7: {"Mikrotik-Wireless-Enc-Key", masked, nil}, 8: {"Mikrotik-Rate-Limit", words, nil}, 16: {"Mikrotik-Wireless-PSK", masked, nil}, 19: {"Mikrotik-Address-List", words, nil},
		20: {"Mikrotik-Wireless-MPKey", masked, nil}, 26: {"Mikrotik-Wireless-VLANID", whole, nil}},
	25053: {1: {"Ruckus-User-Groups", words, nil}, 9: {"Ruckus-VLAN-ID", whole, nil}},
}

// attributes names what a packet holds. EAP is not an attribute to whoever reads it, and is
// told by the exchange.
func (p *packet) attributes() []Attribute {
	var out []Attribute
	for _, a := range p.attrs {
		switch a.kind {
		case attrEAPMessage, attrMAC:
			continue
		case attrVendor:
			if !eachOfVendor(a.value, func(v uint32, k byte, value []byte) {
				out = append(out, named(ofVendors[v][k], vendorName(v)+" "+strconv.Itoa(int(k)), value))
			}) {
				out = append(out, Attribute{Name: unread(a.value), Value: inHex(a.value)})
			}
		default:
			out = append(out, named(standard[a.kind], "Attribute "+strconv.Itoa(int(a.kind)), a.value))
		}
	}
	return out
}

func vendorName(n uint32) string {
	if name := enterprise.Name(n); name != "" {
		return Clean(name)
	}
	return "Vendor " + strconv.FormatUint(uint64(n), 10)
}

// unread is a vendor's attribute that is written in a way of its own.
func unread(b []byte) string {
	if len(b) < 4 {
		return "Vendor-Specific"
	}
	return vendorName(binary.BigEndian.Uint32(b))
}

func named(k known, otherwise string, b []byte) Attribute {
	a := Attribute{Name: k.name}
	if k.name == "" {
		a.Name = otherwise
	}
	tagged := k.kind == tagWords || k.kind == tagWhole
	if tagged && len(b) > 0 && b[0] <= 0x1f {
		a.Tag = int(b[0])
		if k.kind == tagWords {
			b = b[1:]
		} else if len(b) == 4 {
			b = append([]byte{0}, b[1:]...)
		}
	}
	if k.kind == masked {
		a.Hidden = len(b)
		return a
	}
	a.Value = k.write(b)
	return a
}

func (k known) write(b []byte) string {
	switch k.kind {
	case words, tagWords:
		return hideKey(readable(b))
	case whole, tagWhole:
		if len(b) == 4 {
			n := binary.BigEndian.Uint32(b)
			if name := k.of[n]; name != "" {
				return fmt.Sprintf("%s (%d)", name, n)
			}
			return strconv.FormatUint(uint64(n), 10)
		}
	case date:
		if len(b) == 4 {
			return time.Unix(int64(binary.BigEndian.Uint32(b)), 0).UTC().Format("2006-01-02 15:04:05 UTC")
		}
	case address:
		if len(b) == 4 {
			return netip.AddrFrom4([4]byte(b)).String()
		}
	case address6:
		if len(b) == 16 {
			return netip.AddrFrom16([16]byte(b)).String()
		}
	case prefix6:
		if len(b) >= 2 && len(b) <= 18 && b[1] <= 128 {
			var a [16]byte
			copy(a[:], b[2:])
			return netip.PrefixFrom(netip.AddrFrom16(a), int(b[1])).String()
		}
	case vlan:
		if len(b) == 4 {
			return tagging(b[0]) + strconv.Itoa(int(binary.BigEndian.Uint32(b)&0xfff))
		}
	case vlanNamed:
		if len(b) > 1 {
			return tagging(b[0]) + readable(b[1:])
		}
	}
	return inHex(b)
}

// tagging is how a VLAN leaves the port, as RFC 4675 writes it: '1' or '2'.
func tagging(b byte) string {
	switch b {
	case '1':
		return "tagged "
	case '2':
		return "untagged "
	}
	return ""
}

// hideKey keeps the key of a Wi-Fi or of a tunnel out of what is shown: Cisco has them in
// clear, each in a pair with its name.
func hideKey(s string) string {
	name, _, ok := strings.Cut(s, "=")
	secret := func(end string) bool { return strings.HasSuffix(strings.ToLower(strings.TrimSpace(name)), end) }
	if ok && slices.ContainsFunc([]string{"psk", "password", "passphrase", "secret", "session-key", "shared-key"}, secret) {
		return name + "=(…)"
	}
	return s
}

// readable is a text, or its octets when it is none.
func readable(b []byte) string {
	b = []byte(strings.TrimRight(string(b), "\x00"))
	if !utf8.Valid(b) {
		return inHex(b)
	}
	return Clean(string(b))
}

func inHex(b []byte) string {
	if len(b) == 0 {
		return ""
	}
	out := "0x" + hex.EncodeToString(b)
	for _, c := range b {
		if c < 0x20 || c > 0x7e {
			return out
		}
	}
	return out + " (" + string(b) + ")"
}

// Clean is a text of the network's with nothing in it that would move what is around it.
func Clean(s string) string {
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		switch {
		case r == '\n' || r == '\r' || r == '\t':
			return ' '
		case unicode.IsControl(r) || unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp):
			return -1
		}
		return r
	}, s))
}

// vlanOf is the VLAN an answer puts who comes in, "" for none: complete says that the two
// attributes that make a tunnel a VLAN are there (RFC 3580, 3.31).
func (p *packet) vlanOf() (id string, complete bool) {
	type tunnel struct {
		group        string
		typed, media bool
	}
	of := map[byte]*tunnel{}
	at := func(tag byte) *tunnel {
		if tag > 0x1f {
			tag = 0
		}
		if of[tag] == nil {
			of[tag] = &tunnel{}
		}
		return of[tag]
	}
	for _, a := range p.attrs {
		if len(a.value) == 0 {
			continue
		}
		b := a.value
		switch a.kind {
		case attrTunnelGroup:
			t := at(b[0])
			if b[0] <= 0x1f {
				b = b[1:]
			}
			t.group = readable(b)
		case attrTunnelType:
			at(b[0]).typed = len(b) == 4 && b[3] == 13
		case attrTunnelMedium:
			at(b[0]).media = len(b) == 4 && b[3] == 6
		}
	}
	for tag := byte(0); tag <= 0x1f; tag++ {
		if t := of[tag]; t != nil && t.group != "" {
			if t.typed && t.media {
				return t.group, true
			}
			if id == "" {
				id = t.group
			}
		}
	}
	return id, false
}
