package network

import (
	"errors"
	"slices"
	"time"
)

// A DNS lookup says what a server answered: the records with their TTL, which
// server it was, its response code and how long it took. Go's Resolver gives
// the values alone, so the question is asked here (dns_system.go), over UDP and
// then over TCP when the answer does not fit.

// dnsTypeNames is what a lookup may ask for, in the order a window offers them.
var dnsTypeNames = []string{"A", "AAAA", "CNAME", "MX", "NS", "TXT", "SOA", "SRV", "PTR"}

// DNSTypes names the record types a lookup may ask for.
func DNSTypes() []string { return slices.Clone(dnsTypeNames) }

// DNSQuery is one question.
type DNSQuery struct {
	// Name is a name, asked exactly as typed with no search domain added, or
	// an address, asked as its PTR whatever the type.
	Name string
	Type string
	// Server is an address or a name, with a port when it is not 53; "" asks
	// the system's servers, in their order.
	Server string
	// Timeout is how long one server is waited for, 2 s when it is zero.
	Timeout time.Duration
}

// DNSRecord is one record of an answer.
type DNSRecord struct {
	Name, Type, Value string
	TTL               uint32
}

// DNSAnswer is what a server answered. A name that does not exist is an
// answer, whose Code says so, and not an error.
type DNSAnswer struct {
	// Question and Type are what was really asked: the reverse name and PTR
	// for an address.
	Question, Type string
	Server         string
	// Code is the response code as dig writes it: NOERROR, NXDOMAIN.
	Code string
	// Authoritative says the server holds the zone, rather than having asked.
	Authoritative bool
	// TCP says the answer came over TCP; Truncated, that it is not whole
	// because TCP was refused.
	TCP, Truncated bool
	Records        []DNSRecord
	// Authority is what the server names when it has no record: the zone's
	// SOA, or the servers to ask.
	Authority []DNSRecord
	Took      time.Duration
}

// ErrNoDNSServer is a system with no DNS server set.
var ErrNoDNSServer = errors.New("this system has no DNS server set")
