package network

import "time"

// What a window and a server said to each other of a DNS lookup before pkg/dnscheck, which
// looks names up now: what crosses is not changed while team.Number is the same.

// DNSQuery is one question.
type DNSQuery struct {
	// Name is a name, asked exactly as typed with no search domain added, or
	// an address, asked as its PTR whatever the type.
	Name string `json:"name"`
	Type string `json:"type"`
	// Server is an address or a name, with a port when it is not 53; "" asks
	// the system's servers, in their order.
	Server string `json:"server,omitempty"`
	// Timeout is how long one server is waited for.
	Timeout time.Duration `json:"-"`
}

// DNSRecord is one record of an answer.
type DNSRecord struct {
	Name  string `json:"name"`
	Type  string `json:"type"`
	Value string `json:"value"`
	TTL   uint32 `json:"ttl"`
}

// DNSAnswer is what a server answered. A name that does not exist is an
// answer, whose Code says so, and not an error.
type DNSAnswer struct {
	// Question and Type are what was really asked: the reverse name and PTR
	// for an address.
	Question string `json:"question"`
	Type     string `json:"type"`
	Server   string `json:"server"`
	// Code is the response code as dig writes it: NOERROR, NXDOMAIN.
	Code string `json:"code"`
	// Authoritative says the server holds the zone, rather than having asked.
	Authoritative bool `json:"authoritative,omitempty"`
	// TCP says the answer came over TCP; Truncated, that it is not whole
	// because TCP was refused.
	TCP       bool        `json:"tcp,omitempty"`
	Truncated bool        `json:"truncated,omitempty"`
	Records   []DNSRecord `json:"records,omitempty"`
	// Authority is what the server names when it has no record: the zone's
	// SOA, or the servers to ask.
	Authority []DNSRecord   `json:"authority,omitempty"`
	Took      time.Duration `json:"took"`
}
