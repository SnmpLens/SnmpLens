package app

import (
	"fmt"
	"net/netip"
	"slices"
	"strings"

	"SnmpLens/pkg/netaddr"
)

// maxReferences is how many servers of a kind are kept: a list to choose from.
const maxReferences = 8

// References are the servers a network refers to, named once in the settings: the tools
// that ask one offer them, and the clocks are compared with the first of the time.
// Each is a list as it is typed, its servers separated by commas.
type References struct {
	Time string `json:"time,omitempty"`
	DNS  string `json:"dns,omitempty"`
	// DHCP are those that are ours, by the address each says is its own: another that
	// answers is somebody's.
	DHCP string `json:"dhcp,omitempty"`
}

func (r References) TimeServers() []string { return serversIn(r.Time) }
func (r References) DNSServers() []string  { return serversIn(r.DNS) }

func (r References) DHCPServers() []netip.Addr {
	var out []netip.Addr
	for _, s := range serversIn(r.DHCP) {
		if a, err := netip.ParseAddr(s); err == nil {
			out = append(out, a)
		}
	}
	return out
}

// serversIn are the servers of a list, each once, in its order.
func serversIn(list string) []string {
	var out []string
	for _, s := range strings.FieldsFunc(list, func(r rune) bool { return r == ',' || r == ';' || r == ' ' || r == '\n' || r == '\t' }) {
		if !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	return out
}

// CheckReferences says what is wrong with a list, nil for one that can be kept.
func CheckReferences(list string) error {
	servers := serversIn(list)
	if len(servers) > maxReferences {
		return fmt.Errorf("%d servers, of %d at most", len(servers), maxReferences)
	}
	for _, s := range servers {
		host, _ := netaddr.SplitTarget(s, 0)
		if err := netaddr.ValidTarget(host); err != nil {
			return fmt.Errorf("%q: %w", s, err)
		}
	}
	return nil
}

// CheckAddresses is the same of a list of IPv4 addresses.
func CheckAddresses(list string) error {
	for _, s := range serversIn(list) {
		if a, err := netip.ParseAddr(s); err != nil || !a.Is4() {
			return fmt.Errorf("%q is not an IPv4 address", s)
		}
	}
	return CheckReferences(list)
}

func (r References) check() error {
	for _, list := range []string{r.Time, r.DNS} {
		if err := CheckReferences(list); err != nil {
			return err
		}
	}
	return CheckAddresses(r.DHCP)
}

// written is each list the same way however it was typed.
func (r References) written() References {
	return References{Time: strings.Join(r.TimeServers(), ", "), DNS: strings.Join(r.DNSServers(), ", "), DHCP: strings.Join(serversIn(r.DHCP), ", ")}
}

// referencesOf are the document's, without a list nobody could have written here.
func referencesOf(d settingsDoc) References {
	var r References
	field(d, &r, "references")
	for _, list := range []*string{&r.Time, &r.DNS} {
		if CheckReferences(*list) != nil {
			*list = ""
		}
	}
	if CheckAddresses(r.DHCP) != nil {
		r.DHCP = ""
	}
	return r
}
