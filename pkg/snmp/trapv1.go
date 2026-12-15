package snmp

import (
	"fmt"
	"strings"

	"github.com/gosnmp/gosnmp"
)

// The objects RFC 3584 3.1 translates an SNMPv1 Trap-PDU with, named as gosnmp
// names a received varbind: numeric, with the leading dot.
const (
	oidSysUpTimeInstance  = ".1.3.6.1.2.1.1.3.0"
	oidSnmpTrapOID        = "." + snmpTrapOIDInstance
	oidSnmpTraps          = ".1.3.6.1.6.3.1.1.5"
	oidSnmpTrapEnterprise = ".1.3.6.1.6.3.1.1.4.3.0"
	oidSnmpTrapAddress    = ".1.3.6.1.6.3.18.1.3.0"
	oidSnmpTrapCommunity  = ".1.3.6.1.6.3.18.1.4.0"
)

// v1TrapOID is the snmpTrapOID.0 of an SNMPv1 trap, by RFC 3584 3.1: a generic
// trap is the notification RFC 3418 defines for it, coldStart(0) to
// egpNeighborLoss(5) as snmpTraps.1 to .6; an enterpriseSpecific(6) one is the
// enterprise, then 0, then the specific-trap.
//
// It used to be the enterprise alone. A v1 linkDown was then journalled under
// the device's sysObjectID, so a route written on linkDown, the dedup key and
// {{trapOid}} all saw something else, and a v1 and a v2c linkDown from one
// device looked like two different notifications.
//
// Empty when there is none to give: a generic-trap past 6, a specific-trap
// below zero (an arc cannot be), an enterpriseSpecific trap with no enterprise.
// The trap is journalled all the same, as a v2c one naming no snmpTrapOID is.
func v1TrapOID(enterprise string, generic, specific int) string {
	switch {
	case generic >= 0 && generic <= 5:
		return fmt.Sprintf("%s.%d", oidSnmpTraps, generic+1)
	case generic == 6:
		e := strings.Trim(enterprise, ".")
		if e == "" || specific < 0 {
			return ""
		}
		return fmt.Sprintf(".%s.0.%d", e, specific)
	}
	return ""
}

// v1AsV2 is an SNMPv1 Trap-PDU as the SNMPv2 notification RFC 3584 3.1 makes of
// it: sysUpTime.0 from the time-stamp, snmpTrapOID.0 (v1TrapOID), the trap's own
// variable-bindings, then snmpTrapAddress.0 from the agent-addr and
// snmpTrapEnterprise.0 from the enterprise, each unless the trap carries it
// already. So the header's fields are all on the list, by the names a MIB gives
// them, and the trap reads as a v2c one does.
//
// Not the third object the RFC appends, snmpTrapCommunity.0: its value would be
// the community the trap was sent with, which is the sender's credential, and
// the journal is a file anyone holding a copy of monitoring.db can read. The
// debug log scrubs that community for the same reason (scrubSecrets).
func v1AsV2(p *gosnmp.SnmpPacket) []gosnmp.SnmpPDU {
	out := make([]gosnmp.SnmpPDU, 0, len(p.Variables)+4)
	out = append(out, gosnmp.SnmpPDU{Name: oidSysUpTimeInstance, Type: gosnmp.TimeTicks, Value: uint32(p.Timestamp)})
	if oid := v1TrapOID(p.Enterprise, p.GenericTrap, p.SpecificTrap); oid != "" {
		out = append(out, gosnmp.SnmpPDU{Name: oidSnmpTrapOID, Type: gosnmp.ObjectIdentifier, Value: oid})
	}
	out = append(out, p.Variables...)
	if p.AgentAddress != "" && !carries(p.Variables, oidSnmpTrapAddress) {
		out = append(out, gosnmp.SnmpPDU{Name: oidSnmpTrapAddress, Type: gosnmp.IPAddress, Value: p.AgentAddress})
	}
	if e := strings.Trim(p.Enterprise, "."); e != "" && !carries(p.Variables, oidSnmpTrapEnterprise) {
		out = append(out, gosnmp.SnmpPDU{Name: oidSnmpTrapEnterprise, Type: gosnmp.ObjectIdentifier, Value: "." + e})
	}
	return out
}

// v1Header is the SNMPv1 Trap-PDU's own fields, as the Traps tab shows them and
// as a message template reads them ({{params.genericTrap}}). The translation
// puts each on the varbind list as well; generic-trap and specific-trap only
// inside snmpTrapOID.0, which is why they are kept apart too.
func v1Header(p *gosnmp.SnmpPacket) map[string]any {
	return map[string]any{
		"enterprise":   p.Enterprise,
		"agentAddress": p.AgentAddress,
		"genericTrap":  p.GenericTrap,
		"specificTrap": p.SpecificTrap,
		"timestamp":    p.Timestamp,
	}
}

// carries reports whether vars name oid, with or without the leading dot.
func carries(vars []gosnmp.SnmpPDU, oid string) bool {
	want := strings.TrimPrefix(oid, ".")
	for _, v := range vars {
		if strings.TrimPrefix(v.Name, ".") == want {
			return true
		}
	}
	return false
}

// isTrapCommunity reports whether name is snmpTrapCommunity.0. A proxy that
// translated an SNMPv1 trap appends it (RFC 3584 3.1) with the community that
// trap was sent with: somebody's credential, which the journal does not keep
// whoever wrote it there. handleTrap keeps the varbind, so the list still says
// what arrived, and blanks its value.
func isTrapCommunity(name string) bool {
	return strings.TrimPrefix(name, ".") == strings.TrimPrefix(oidSnmpTrapCommunity, ".")
}
