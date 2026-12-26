package team

import "SnmpLens/pkg/ipscan"

// ScanNews is where a scan of addresses from the server is: the hosts that answered since
// the last, and how many addresses were asked, of how many.
type ScanNews struct {
	Found []ipscan.Host `json:"found,omitempty"`
	Done  int           `json:"done,omitempty"`
	Total int           `json:"total,omitempty"`
}
