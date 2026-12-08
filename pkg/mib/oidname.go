package mib

// OidName is an OID as a MIB names it: the module, the object, and what the OID
// carries past the object — the instance. "IF-MIB::ifDescr.3" is what someone
// looks a MIB up for; ".1.3.6.1.2.1.2.2.1.2.3" is not.
type OidName struct {
	Module   string `json:"module"`
	Object   string `json:"object"`
	Instance string `json:"instance"`
}

// String is the name as net-snmp writes one, or "" when no loaded MIB names
// the OID.
func (n OidName) String() string {
	if n.Object == "" {
		return ""
	}
	out := n.Object
	if n.Module != "" {
		out = n.Module + "::" + out
	}
	if n.Instance != "" {
		out += "." + n.Instance
	}
	return out
}

// NameOIDs names each OID from the loaded MIBs, all from one world. Only an
// object that holds a value — a scalar or a column — names an OID: any OID
// has a closest node, and "SNMPv2-SMI::enterprises" followed by nine arcs says
// nothing a search could use. An OID no loaded MIB names is left out of the
// map.
func (s *Service) NameOIDs(oids []string) map[string]OidName {
	m := loaded().mib
	out := make(map[string]OidName, len(oids))
	for _, o := range oids {
		if name, ok := gomibNameOID(m, o); ok {
			out[o] = name
		}
	}
	return out
}
