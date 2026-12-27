package mcpserver

import (
	"cmp"
	"context"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"SnmpLens/internal/app"
	"SnmpLens/pkg/certificate"
	"SnmpLens/pkg/dnscheck"
	"SnmpLens/pkg/finding"
	"SnmpLens/pkg/ipscan"
	"SnmpLens/pkg/netaddr"
	"SnmpLens/pkg/network"
	"SnmpLens/pkg/ntp"
	"SnmpLens/pkg/oui"
	"SnmpLens/pkg/tlscheck"
)

// The network tests: they send something to an address, on a switch of their own, and only to
// what the person listed (app.AgentReader, agenttests.go). Each asks one question, as the
// tools of the Network tab do, and what it finds is said in their sentences.

const (
	pingDefault  = 5
	pingEach     = 20 // replies given one by one
	pathDefault  = 10
	scanDefault  = 50
	scanMost     = 200
	scanPorts    = "22,23,80,443,445,3389,8080" // as the window's scanner has them
	recordsMost  = 60
	namesMost    = 20
	weakMost     = 20
	timeReadings = 4
)

// whereMayBe is said of every test.
const whereMayBe = "It reaches only the granted targets, the reference servers of the settings and what the person listed in Settings > Agent; anything else is refused, and is theirs to add. It leaves from the computer SnmpLens runs on."

type pingIn struct {
	Target   string `json:"target" jsonschema:"an address, a name, or a granted target by its label"`
	Port     int    `json:"port,omitempty" jsonschema:"time a TCP connection to this port instead of an echo, for a host behind a firewall that drops them"`
	Count    int    `json:"count,omitempty" jsonschema:"how many: 5 unless given, 100 at most"`
	Every    int    `json:"everyMs,omitempty" jsonschema:"milliseconds from one to the next: 500 unless given"`
	Size     int    `json:"size,omitempty" jsonschema:"octets of data in each echo: 56 unless given"`
	Fragment bool   `json:"dontFragment,omitempty" jsonschema:"have routers drop an echo too large for a link instead of cutting it, to test a size"`
}

type pingOut struct {
	Target   string  `json:"target"`
	Over     string  `json:"over" jsonschema:"icmp, or the TCP port"`
	Sent     int     `json:"sent"`
	Answered int     `json:"answered" jsonschema:"by the host itself: a connection it refused is an answer too, the port being closed"`
	Refused  int     `json:"refused,omitempty" jsonschema:"of those, how many were refused: the host is there and the port closed"`
	Lost     float64 `json:"lostPercent"`
	MinMs    float64 `json:"minMs,omitempty"`
	AvgMs    float64 `json:"averageMs,omitempty"`
	MaxMs    float64 `json:"maxMs,omitempty"`
	// Replies are given for a short ping, and only what went wrong for a long one.
	Replies []reply `json:"replies,omitempty" jsonschema:"each of a short ping; of a long one, those that went wrong"`
}

type reply struct {
	Number int     `json:"number"`
	Status string  `json:"status"`
	Ms     float64 `json:"ms,omitempty"`
	From   string  `json:"from,omitempty" jsonschema:"who answered, when it is not the host asked"`
	Error  string  `json:"error,omitempty"`
}

type traceIn struct {
	Target  string `json:"target" jsonschema:"an address, a name, or a granted target by its label"`
	Port    int    `json:"port,omitempty" jsonschema:"follow the way of a TCP connection to this port, where this computer can"`
	Over    string `json:"over,omitempty" jsonschema:"icmp, udp or tcp: what this computer usually does when left out"`
	Rounds  int    `json:"rounds,omitempty" jsonschema:"how many times the way is followed, one a second: 10 unless given, 60 at most. More tell a loss from an accident"`
	Largest bool   `json:"largestPacket,omitempty" jsonschema:"look for the largest packet that goes through as well: for connections that open and then hang"`
}

type traceOut struct {
	Target   string  `json:"target"`
	Address  string  `json:"address,omitempty"`
	At       string  `json:"at"`
	Over     string  `json:"over"`
	Findings []found `json:"findings"`
	Rounds   int     `json:"rounds"`
	Reached  int     `json:"reached" jsonschema:"how many of the rounds the host answered"`
	Steps    []step  `json:"steps"`
	Changes  int     `json:"wayChanged,omitempty" jsonschema:"how many times the way became another"`
	Largest  int     `json:"largestPacket,omitempty" jsonschema:"in octets, the IP header counted"`
}

type step struct {
	Number  int      `json:"step"`
	Who     []string `json:"who,omitempty" jsonschema:"the routers heard there, those the way goes by now first; none when nobody answers at that step, which is common and no fault by itself"`
	Label   string   `json:"label,omitempty" jsonschema:"the granted target it is"`
	Lost    float64  `json:"lostPercent" jsonschema:"what this step did not answer. A loss at one step and not after it is only a router that answers little"`
	AvgMs   float64  `json:"averageMs,omitempty"`
	WorstMs float64  `json:"worstMs,omitempty"`
	Refuses string   `json:"refuses,omitempty" jsonschema:"what somebody there says of the way beyond"`
}

type lookIn struct {
	Name    string   `json:"name" jsonschema:"the name to look up, or an address for the name it has"`
	Type    string   `json:"type,omitempty" jsonschema:"A, AAAA, CNAME, MX, NS, TXT, SRV, SOA, PTR, CAA and the like; the usual ones together when left out"`
	Servers []string `json:"servers,omitempty" jsonschema:"the DNS servers to ask, each listed too: an address or a name, tls:// or https:// before it for DNS over TLS or HTTPS. This computer's own when left out. Several are compared"`
}

type lookOut struct {
	Name     string     `json:"name"`
	At       string     `json:"at"`
	Findings []found    `json:"findings"`
	Answers  []answered `json:"answers"`
}

type answered struct {
	Server        string   `json:"server"`
	Over          string   `json:"over,omitempty"`
	Type          string   `json:"type"`
	Code          string   `json:"code,omitempty" jsonschema:"the server's response code: NOERROR with no record is a name that has none of that type, NXDOMAIN a name that does not exist"`
	Error         string   `json:"error,omitempty" jsonschema:"why nothing came"`
	Authoritative bool     `json:"authoritative,omitempty"`
	Records       []record `json:"records,omitempty"`
	More          int      `json:"moreRecords,omitempty"`
	TookMs        float64  `json:"tookMs,omitempty"`
}

type record struct {
	Name  string `json:"name"`
	Type  string `json:"type"`
	TTL   uint32 `json:"ttl"`
	Value string `json:"value"`
}

type tlsIn struct {
	Server   string `json:"server" jsonschema:"an address or a name, with its port when it is not 443"`
	Port     int    `json:"port,omitempty"`
	Protocol string `json:"protocol,omitempty" jsonschema:"what is spoken before TLS begins: smtp, imap, pop3, ldap, ftp, postgresql and the like, or tls for none. The usual one of the port when left out"`
	Name     string `json:"name,omitempty" jsonschema:"the name to ask for, when the server is given by its address"`
}

type tlsOut struct {
	Server      string      `json:"server"`
	Name        string      `json:"name,omitempty" jsonschema:"the name the certificate was held to"`
	Address     string      `json:"address,omitempty"`
	Port        int         `json:"port"`
	Protocol    string      `json:"protocol,omitempty"`
	At          string      `json:"at"`
	Findings    []found     `json:"findings"`
	Certificate []certified `json:"certificates,omitempty" jsonschema:"those sent, the server's own first"`
	Trusted     string      `json:"trustedBy,omitempty" jsonschema:"the authority this computer trusts that vouches for it"`
	Version     string      `json:"version,omitempty" jsonschema:"what a client of today gets"`
	Cipher      string      `json:"cipher,omitempty"`
	Versions    []spoken    `json:"versions,omitempty"`
	Weak        []string    `json:"weakCiphers,omitempty"`
}

type certified struct {
	Subject   string   `json:"subject"`
	Issuer    string   `json:"issuer"`
	Names     []string `json:"names,omitempty"`
	From      string   `json:"from"`
	Until     string   `json:"until"`
	DaysLeft  int      `json:"daysLeft"`
	Key       string   `json:"key,omitempty"`
	Signature string   `json:"signature,omitempty"`
	SHA256    string   `json:"sha256,omitempty"`
}

type spoken struct {
	Version string `json:"version"`
	State   string `json:"state" jsonschema:"accepted, refused, or unknown when the server stopped answering first"`
}

type timeIn struct {
	Server   string `json:"server" jsonschema:"an address or a name, with its port when it is not 123"`
	Readings int    `json:"readings,omitempty" jsonschema:"how many times it is asked: 4 unless given, 16 at most"`
	NTS      bool   `json:"nts,omitempty" jsonschema:"also exchange keys with it and ask the time with them: whether its NTS works"`
}

type timeOut struct {
	Server   string    `json:"server"`
	Address  string    `json:"address,omitempty"`
	Port     int       `json:"port,omitempty"`
	At       string    `json:"at"`
	Findings []found   `json:"findings"`
	AheadMs  *float64  `json:"aheadMs,omitempty" jsonschema:"how far it is ahead of this computer's clock, behind when it is negative"`
	DoubtMs  float64   `json:"doubtMs,omitempty" jsonschema:"how far off that may be"`
	DelayMs  float64   `json:"delayMs,omitempty"`
	Stratum  int       `json:"stratum,omitempty"`
	Source   string    `json:"source,omitempty" jsonschema:"where it has its time from: a kind of clock, or an address"`
	Versions []spokenT `json:"versions,omitempty" jsonschema:"each version of NTP it was asked in"`
	NTS      *sealed   `json:"nts,omitempty"`
}

type spokenT struct {
	Version  int    `json:"version"`
	Answered bool   `json:"answered"`
	Wrong    string `json:"wrong,omitempty"`
}

type sealed struct {
	Works      bool        `json:"works" jsonschema:"whether it gave the time sealed with the keys"`
	Failed     string      `json:"failed,omitempty"`
	TimeServer string      `json:"timeServer,omitempty" jsonschema:"who gives the time, when it is another"`
	Cert       []certified `json:"certificates,omitempty"`
}

type scanIn struct {
	Addresses string `json:"addresses" jsonschema:"an address, a range (192.0.2.0/24, 192.0.2.10-50) or several of them separated by commas: 1024 addresses at most, all of them listed"`
	Ports     string `json:"ports,omitempty" jsonschema:"the TCP ports to try on each beside the echo, 100 at most: 22,80,443,8000-8010. The usual few when left out"`
	After     string `json:"after,omitempty" jsonschema:"next of the previous page, to go on from it"`
	Limit     int    `json:"limit,omitempty" jsonschema:"machines in a page: 50 unless given, 200 at most"`
}

type scanOut struct {
	At       string `json:"at"`
	Asked    int    `json:"asked" jsonschema:"how many addresses were asked"`
	Total    int    `json:"answered" jsonschema:"how many answered, on every page. One that answers nothing may still be there, behind a firewall"`
	NoEcho   string `json:"noEcho,omitempty" jsonschema:"why no echo could be sent: only the ports were tried"`
	Machines []host `json:"machines"`
	page
}

type host struct {
	Address string    `json:"address"`
	Label   string    `json:"label,omitempty" jsonschema:"the granted target it is"`
	Name    string    `json:"name,omitempty"`
	MAC     string    `json:"mac,omitempty"`
	Maker   string    `json:"maker,omitempty"`
	EchoMs  *float64  `json:"echoMs,omitempty" jsonschema:"absent when it answered no echo"`
	Ports   []int     `json:"openPorts,omitempty"`
	Says    []service `json:"services,omitempty"`
}

type service struct {
	Port   int      `json:"port"`
	Kind   string   `json:"kind,omitempty"`
	Says   string   `json:"says,omitempty"`
	Title  string   `json:"title,omitempty"`
	SendTo string   `json:"sendsTo,omitempty" jsonschema:"where the page sends whoever asks for it, which was not followed"`
	Names  []string `json:"certificateNames,omitempty"`
	Until  string   `json:"certificateUntil,omitempty"`
}

type addressIn struct {
	Target string `json:"target" jsonschema:"an address, a name, or a granted target by its label"`
}

type addressOut struct {
	Target  string       `json:"target"`
	Address string       `json:"address,omitempty"`
	At      string       `json:"at"`
	Name    *lookOut     `json:"name,omitempty"`
	Ping    *pingOut     `json:"ping,omitempty"`
	Path    *traceOut    `json:"path,omitempty"`
	Machine *host        `json:"machine,omitempty" jsonschema:"its open ports, of the thirty that say the most, and what each says"`
	TLS     []tlsOut     `json:"tls,omitempty" jsonschema:"the certificate of each port that has one: tls_check says the rest"`
	SNMP    *diagnoseOut `json:"snmp,omitempty" jsonschema:"of a granted target only"`
	Time    *timeOut     `json:"time,omitempty"`
	DNS     *lookOut     `json:"dns,omitempty" jsonschema:"what it says as a DNS server"`
	Silent  []string     `json:"notAnswered,omitempty" jsonschema:"what it is not, or does not say: no DNS server, no time server, no certificate, no open port"`
	Failed  []notRead    `json:"failed,omitempty" jsonschema:"what could not be tested"`
}

// writtenServers is what the record keeps of the DNS servers an agent names, which may be given
// as a page with a password in it.
func writtenServers(list []string) string {
	out := make([]string, len(list))
	for i, text := range list {
		if out[i] = "?"; len(text) < 200 {
			if at, err := dnscheck.ParseServer(text); err == nil {
				out[i] = at.Host
			}
		}
	}
	return strings.Join(out, ", ")
}

func addTests(s *mcp.Server, rs source) {
	add(s, rs, tool[addressIn, addressOut]{
		name: "test_address", title: "Everything about an address", device: true,
		description: "Everything about one address at once: its name, whether it answers, the way there, its open ports and what they say, its certificates, SNMP when it is a granted target, whether it gives the time or answers DNS. Start here when somebody says that a machine does not answer. It takes up to a minute: ask again when told to. " + whereMayBe,
		asked:       func(in addressIn) (string, string) { return netaddr.Pasted(in.Target), "" },
		run:         tools.testAddress,
	})
	add(s, rs, tool[pingIn, pingOut]{
		name: "ping", title: "Ping", device: true,
		description: "Whether a host answers, how fast, and what is lost: echoes, or connections to a TCP port. " + whereMayBe,
		asked: func(in pingIn) (string, string) {
			if in.Port != 0 {
				return netaddr.Pasted(in.Target), "TCP port " + strconv.Itoa(in.Port)
			}
			return netaddr.Pasted(in.Target), ""
		},
		run: tools.ping,
	})
	add(s, rs, tool[traceIn, traceOut]{
		name: "trace_path", title: "The way to a host", device: true,
		description: "The routers on the way to a host, from which step packets are lost or slow, and the largest packet that goes through. network_path follows the routing tables of the granted devices instead, and sends nothing. " + whereMayBe,
		asked: func(in traceIn) (string, string) {
			return netaddr.Pasted(in.Target), asked(in.Over, number("TCP port", in.Port))
		},
		run: tools.tracePath,
	})
	add(s, rs, tool[lookIn, lookOut]{
		name: "dns_lookup", title: "Look up a name", device: true,
		description: "The records of a name, or the name of an address, as this computer's DNS servers or those named give them, and what is wrong with the answers. What a record leads to, a mail server or an alias, is given and not looked into. The name is held to the list as an address is, whoever is asked. " + whereMayBe,
		asked: func(in lookIn) (string, string) {
			return netaddr.Pasted(in.Name), asked(in.Type, writtenServers(in.Servers))
		},
		run: tools.lookUp,
	})
	add(s, rs, tool[tlsIn, tlsOut]{
		name: "tls_check", title: "Certificate and TLS", device: true,
		description: "A server's certificate (its names, its end, who vouches for it), the versions of TLS and the ciphers it accepts, and what is wrong with any of it, with what to do. HTTPS, or mail, directory and database servers in their own protocol. " + whereMayBe,
		asked: func(in tlsIn) (string, string) {
			return netaddr.Pasted(in.Server), asked(number("port", in.Port), in.Protocol, netaddr.Pasted(in.Name))
		},
		run: tools.checkTLS,
	})
	add(s, rs, tool[timeIn, timeOut]{
		name: "time_check", title: "Time server", device: true,
		description: "What a time server gives: how far it is from this computer's clock, its stratum and source, the versions of NTP it answers, whether its NTS works, and what is wrong. For the clocks of the granted devices themselves, use clocks. " + whereMayBe,
		asked: func(in timeIn) (string, string) {
			if in.NTS {
				return netaddr.Pasted(in.Server), "NTS"
			}
			return netaddr.Pasted(in.Server), ""
		},
		run: tools.checkTime,
	})
	add(s, rs, tool[scanIn, scanOut]{
		name: "ip_scan", title: "What is in a range", device: true,
		description: "The machines of a range that answer an echo or have one of the ports open: their name, hardware address and maker, open ports, and what each service says it is. It takes up to a few minutes: ask again when told to. " + whereMayBe,
		asked:       func(in scanIn) (string, string) { return netaddr.Pasted(in.Addresses), in.Ports },
		run:         tools.scan,
	})
}

func number(what string, n int) string {
	if n == 0 {
		return ""
	}
	return what + " " + strconv.Itoa(n)
}

func millis(d time.Duration) float64 { return thousandth(float64(d) / float64(time.Millisecond)) }

// thousandth rounds what was measured to what it is worth: a microsecond, of a time in milliseconds.
func thousandth(v float64) float64 { return math.Round(v*1000) / 1000 }

func (t tools) ping(ctx context.Context, in pingIn) (pingOut, error) {
	o := network.PingOptions{
		Count: clamp(in.Count, pingDefault, app.AgentPingMost), Interval: time.Duration(clamp(in.Every, 500, 60_000)) * time.Millisecond,
		Size: in.Size, DontFragment: in.Fragment, Port: in.Port,
	}
	if o.DontFragment && !network.DontFragmentSupported {
		return pingOut{Target: in.Target}, fmt.Errorf("this computer's system does not let an echo be sent that must not be cut")
	}
	at, replies, all, err := t.r.Ping(ctx, in.Target, o)
	if err != nil && len(replies) == 0 {
		return pingOut{Target: in.Target}, err
	}
	out := pinged(at, &all, in.Port)
	for _, p := range replies {
		if p.Status == network.PingRefused {
			out.Refused++
		}
		if len(replies) > pingEach && p.Answered() || len(out.Replies) >= pingEach*2 {
			continue
		}
		line := reply{Number: p.Seq, Status: p.Status, Ms: thousandth(p.RttMs), Error: cut(oneLine(p.Err), readingLength)}
		if p.From != at {
			line.From = p.From
		}
		out.Replies = append(out.Replies, line)
	}
	return out, nil
}

func pinged(at string, r *network.PingResult, port int) pingOut {
	out := pingOut{Target: at, Over: "icmp", Sent: r.Sent, Answered: r.Received, Lost: thousandth(r.LossPercent), MinMs: thousandth(r.MinMs), AvgMs: thousandth(r.AvgMs), MaxMs: thousandth(r.MaxMs)}
	if port != 0 {
		out.Over = "tcp " + strconv.Itoa(port)
	}
	return out
}

func (t tools) tracePath(ctx context.Context, in traceIn) (traceOut, error) {
	none := traceOut{Target: in.Target, Findings: []found{}, Steps: []step{}}
	over, err := oneOf("way", in.Over, []string{network.PathICMP, network.PathUDP, network.PathTCP})
	if err != nil {
		return none, err
	}
	r, _, err := t.r.TracePath(ctx, in.Target, network.PathRequest{Over: over, Port: in.Port, Rounds: clamp(in.Rounds, pathDefault, app.AgentPathRounds), Largest: in.Largest})
	if err != nil {
		return none, err
	}
	return t.followed(&r), nil
}

func (t tools) followed(r *network.PathReport) traceOut {
	out := traceOut{
		Target: r.Request.Target, Address: r.Address, At: stamp(r.At), Over: r.Request.Over, Rounds: r.Rounds, Reached: r.Reached, Changes: len(r.Changes), Steps: []step{},
		Findings: foundIn(r.Found, func(f finding.Finding) string { return t.words().Path(r, f) }),
	}
	if r.Request.Port != 0 {
		out.Over += " " + strconv.Itoa(r.Request.Port)
	}
	if l := r.Largest; l != nil {
		out.Largest = l.Octets
	}
	labels := t.labels()
	for _, h := range r.Hops {
		line := step{Number: h.Hop, Lost: thousandth(h.Loss()), AvgMs: thousandth(h.Avg), WorstMs: thousandth(h.Worst), Refuses: h.Refusal}
		for _, s := range h.Seen {
			line.Who = append(line.Who, s.Address)
			line.Label = cmp.Or(line.Label, labels[s.Address])
		}
		out.Steps = append(out.Steps, line)
	}
	return out
}

// labels are the granted targets' by the address each is asked at, which is nobody's label when
// several are asked there.
func (t tools) labels() map[string]string {
	out, seen := map[string]string{}, map[string]bool{}
	devices, _ := t.r.Devices()
	for _, d := range devices {
		at, _ := netaddr.SplitTarget(d.Address, 0)
		out[at] = d.Label
		if seen[at] {
			out[at] = ""
		}
		seen[at] = true
	}
	return out
}

func (t tools) lookUp(ctx context.Context, in lookIn) (lookOut, error) {
	r, err := t.r.LookUp(ctx, in.Name, in.Type, in.Servers)
	if err != nil {
		return lookOut{Name: in.Name, Findings: []found{}, Answers: []answered{}}, err
	}
	return *t.looked(&r), nil
}

func (t tools) looked(r *dnscheck.Report) *lookOut {
	out := &lookOut{Name: r.Asked, At: stamp(r.At), Findings: foundIn(r.Findings, t.words().DNS), Answers: []answered{}}
	left := recordsMost
	for i := range r.Answers {
		a := &r.Answers[i]
		line := answered{Server: a.Server, Over: a.Over, Type: a.Type, Code: a.Code, Authoritative: a.Authoritative, TookMs: millis(a.Took)}
		if a.Code == "" {
			line.Error = cut(oneLine(cmp.Or(a.Detail, a.Why, "nothing came back")), readingLength)
		}
		for _, x := range a.Records {
			if left--; left < 0 {
				line.More++
				continue
			}
			line.Records = append(line.Records, record{Name: x.Name, Type: x.Type, TTL: x.TTL, Value: cut(oneLine(x.Value), valueMax)})
		}
		out.Answers = append(out.Answers, line)
	}
	return out
}

func (t tools) checkTLS(ctx context.Context, in tlsIn) (tlsOut, error) {
	protocol := strings.ToLower(strings.TrimSpace(in.Protocol))
	known := make([]string, len(tlscheck.Protocols))
	for i, p := range tlscheck.Protocols {
		known[i] = p.Name
	}
	none := tlsOut{Server: in.Server, Port: in.Port, Findings: []found{}}
	if protocol != "" && !slices.Contains(known, protocol) {
		return none, fmt.Errorf("%q is no protocol SnmpLens knows how to begin TLS in: it is one of %s", cut(protocol, 40), strings.Join(known, ", "))
	}
	r, _, err := t.r.CheckTLS(ctx, in.Server, tlscheck.Request{Port: in.Port, Protocol: protocol, Name: netaddr.Pasted(in.Name)})
	if err != nil {
		return none, err
	}
	return t.secured(&r, r.Findings), nil
}

func (t tools) secured(r *tlscheck.Report, list []finding.Finding) tlsOut {
	out := tlsOut{
		Server: r.Server, Name: r.Name, Address: r.Address, Port: r.Port, Protocol: r.Protocol, At: stamp(r.At),
		Findings: foundIn(list, func(f finding.Finding) string { return t.words().TLS(f, r.Protocol) }),
	}
	if c := r.Certificate; c != nil {
		out.Certificate, out.Trusted = certificates(c.Certificates), cut(c.Trusted, nameLength)
	}
	if c := r.Connection; c != nil {
		out.Version, out.Cipher = c.Version, c.Suite
	}
	for _, v := range r.Versions {
		if v.State == "" {
			continue
		}
		out.Versions = append(out.Versions, spoken{v.Name, v.State})
		for _, s := range v.Suites {
			if s.Grade >= finding.Warn && len(out.Weak) < weakMost && !slices.Contains(out.Weak, s.Name) {
				out.Weak = append(out.Weak, s.Name)
			}
		}
	}
	return out
}

func certificates(all []certificate.Certificate) []certified {
	var out []certified
	for _, c := range all[:min(len(all), 8)] {
		line := certified{
			Subject: cut(c.Subject, nameLength), Issuer: cut(c.Issuer, nameLength), From: stamp(c.From), Until: stamp(c.Until), DaysLeft: int(time.Until(c.Until).Hours() / 24),
			Key: c.Key, Signature: c.Signature, SHA256: c.SHA256,
		}
		for _, n := range c.Names[:min(len(c.Names), namesMost)] {
			line.Names = append(line.Names, cut(n, nameLength))
		}
		out = append(out, line)
	}
	return out
}

func (t tools) checkTime(ctx context.Context, in timeIn) (timeOut, error) {
	r, _, err := t.r.CheckTime(ctx, in.Server, clamp(in.Readings, timeReadings, 16), in.NTS)
	if err != nil {
		return timeOut{Server: in.Server, Findings: []found{}}, err
	}
	out := t.timed(&r.Report)
	if s := r.Sealed; s != nil {
		out.NTS = &sealed{Failed: cut(oneLine(s.Detail), readingLength)}
		if best := s.Best(); best != nil {
			out.NTS.Works = best.Sealed
		}
		if at, _ := netaddr.SplitTarget(s.TimeServer, 0); at != s.Address {
			out.NTS.TimeServer = at
		}
		if s.Secured != nil {
			out.NTS.Cert = certificates(s.Secured.Certificates)
		}
		out.Findings = append(out.Findings, foundIn(s.Findings, t.words().Time)...)
	} else if r.Err != "" {
		out.NTS = &sealed{Failed: cut(oneLine(r.Err), readingLength)}
	}
	return *out, nil
}

func (t tools) timed(r *ntp.Report) *timeOut {
	out := &timeOut{Server: r.Server, Address: r.Address, Port: r.Port, At: stamp(r.At), Findings: foundIn(r.Findings, t.words().Time)}
	if best := r.Best(); best != nil {
		ahead := millis(best.Offset)
		out.AheadMs, out.DoubtMs, out.DelayMs, out.Stratum = &ahead, millis(best.Distance()), millis(best.Delay), int(best.Answer.Stratum)
		clock, address := best.Answer.Source()
		if out.Source = clock; address.IsValid() {
			out.Source = address.String()
		}
	}
	for _, v := range r.Versions {
		out.Versions = append(out.Versions, spokenT{Version: v.Version, Answered: v.Answer != nil, Wrong: v.Why})
	}
	return out
}

func (t tools) scan(ctx context.Context, in scanIn) (scanOut, error) {
	out := scanOut{Machines: []host{}}
	from, err := pageStart(in.After)
	if err != nil {
		return out, err
	}
	r, at, err := t.r.ScanIPs(ctx, netaddr.Pasted(in.Addresses), cmp.Or(strings.TrimSpace(in.Ports), scanPorts), from == 0)
	if err != nil {
		return out, err
	}
	out.At, out.Asked, out.Total, out.NoEcho = stamp(at), r.Scanned, len(r.Hosts), cut(r.EchoError, readingLength)
	labels, limit, size := t.labels(), clamp(in.Limit, scanDefault, scanMost), 0
	from = min(from, len(r.Hosts))
	for _, h := range r.Hosts[from:] {
		line := machine(&h, labels)
		if size += sizeOf(line); len(out.Machines) > 0 && (size > pageBytes || len(out.Machines) >= limit) {
			out.page = pageOf(true, nil, func() string { return strconv.Itoa(from + len(out.Machines)) })
			break
		}
		out.Machines = append(out.Machines, line)
	}
	return out, nil
}

func machine(h *ipscan.Host, labels map[string]string) host {
	out := host{Address: h.IP, Label: labels[h.IP], Name: cut(oneLine(h.Name), nameLength), MAC: h.MAC, Maker: oui.Maker(h.MAC), Ports: h.Ports}
	if h.Echoed {
		ms := millis(h.RTT)
		out.EchoMs = &ms
	}
	for _, s := range h.Services {
		line := service{Port: s.Port, Kind: s.Kind, Says: cut(oneLine(s.Says), nameLength), Title: cut(oneLine(s.Title), nameLength), SendTo: cut(oneLine(s.To), nameLength)}
		for _, n := range s.Names[:min(len(s.Names), 5)] {
			line.Names = append(line.Names, cut(n, nameLength))
		}
		if line.Until = stamp(s.Until); s.Kind != "" || line.Says != "" || line.Title != "" || line.Until != "" {
			out.Says = append(out.Says, line)
		}
	}
	return out
}

func (t tools) testAddress(ctx context.Context, in addressIn) (addressOut, error) {
	r, at, err := t.r.TestAddress(ctx, in.Target)
	if err != nil {
		return addressOut{Target: in.Target}, err
	}
	return t.everything(&r, at), nil
}

func (t tools) everything(r *app.AddressReport, at time.Time) addressOut {
	out := addressOut{Target: r.Target, Address: r.Address, At: stamp(at)}
	for _, w := range r.Went {
		if w.Error != "" {
			out.Failed = append(out.Failed, notRead{w.Part, cut(oneLine(w.Error), readingLength)})
		}
	}
	silent := func(what string) { out.Silent = append(out.Silent, what) }
	if r.Name != nil {
		out.Name = t.looked(r.Name)
	}
	if r.Ping != nil {
		p := pinged(r.Target, r.Ping, 0)
		out.Ping = &p
	}
	if r.Path != nil {
		p := t.followed(r.Path)
		out.Path = &p
	}
	if r.Ports != nil {
		if len(r.Ports.Hosts) > 0 {
			h := machine(&r.Ports.Hosts[0], t.labels())
			out.Machine = &h
		}
		if out.Machine == nil || len(out.Machine.Ports) == 0 {
			silent("no open port, of the " + strconv.Itoa(strings.Count(app.AddressPorts, ",")+1) + " tried")
		}
	}
	for i := range r.TLS {
		out.TLS = append(out.TLS, t.secured(&r.TLS[i], r.TLS[i].Certificate.Findings))
	}
	if w := r.Ended("tls"); w != nil && w.Error == "" && len(r.TLS) == 0 {
		silent("no certificate")
	}
	if r.SNMP != nil {
		d := t.diagnosed(r.SNMP)
		d.Read = stamp(r.SNMP.At)
		out.SNMP = &d
	} else if r.Ended("snmp") != nil && !slices.ContainsFunc(out.Failed, func(f notRead) bool { return f.Section == "snmp" }) {
		silent("SNMP was not asked: it is no granted target")
	}
	if r.Time != nil {
		if r.Time.Best() != nil || slices.ContainsFunc(r.Time.Versions, func(e ntp.Exchange) bool { return e.Answer != nil }) {
			out.Time = t.timed(r.Time)
		} else {
			silent("no time server")
		}
	}
	if r.DNS != nil {
		if slices.ContainsFunc(r.DNS.Answers, func(a dnscheck.Answer) bool { return a.Code != "" }) {
			out.DNS = t.looked(r.DNS)
		} else {
			silent("no DNS server")
		}
	}
	return out
}
