package native

// netPage is a tool of the Network tab that has a file of its own: the page is asked for
// what the tab, the list and the assistant need, and nothing else of the window knows it.
type netPage interface {
	update(u *ui, gtx C)
	view(u *ui, gtx C) D
	// running says that something of it goes on.
	running() bool
	// take gives it what was typed in the list, and asks nothing.
	take(u *ui, typed string)
	// said is what an agent is told of the page (assistantscreen.go): never a password.
	said(u *ui, s *screenSaid, about func(string), whole bool)
}

// pageOf is the page of a view, nil for one that has none.
func (u *ui) pageOf(view int) netPage {
	p := &u.network.pages
	switch view {
	case netDNS:
		return &p.dns
	case netSNMP:
		return &p.snmp
	case netTLS:
		return &p.tls
	case netRADIUS:
		return &p.radius
	case netDHCP:
		return &p.dhcp
	case netSyslog:
		return &p.syslog
	case netAll:
		return &p.all
	}
	return nil
}

type netPages struct {
	dns    dnsTool
	snmp   snmpTool
	tls    tlsTool
	radius radiusTool
	dhcp   dhcpTool
	syslog syslogTool
	all    allTool
}
