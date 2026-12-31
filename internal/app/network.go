package app

import (
	"errors"
	"slices"
	"strings"

	"SnmpLens/pkg/snmp"
)

// The Network tab's requests for the native window, resolved in Go as the
// renderer builds them: every device asked with its own identifiers
// (getEffectiveSettings), opened, and a sealed string never sent.

// snmpRequest is buildSnmpRequest over an identity, opened.
func (a *App) snmpRequest(id identity, targets []string) (snmp.SnmpRequest, error) {
	opened, err := a.open(id)
	if err != nil {
		return snmp.SnmpRequest{}, err
	}
	return snmp.SnmpRequest{
		Targets: targets, Community: opened.Community, Version: opened.SnmpVersion,
		Port: opened.Port, Timeout: opened.Timeout, Retries: opened.Retries, V3: opened.v3(), Repetitions: opened.Repetitions,
	}, nil
}

// discoverRequest is buildDiscoverRequest(withProfile(settings, profile)):
// the defaults, or a profile's identifiers over them, with the scan's
// timeout.
func (a *App) discoverRequest(cidr, withProfile string, timeout int) (snmp.DiscoverRequest, error) {
	d := a.loadSettings()
	id := defaultIdentity(d)
	if withProfile != "" {
		if i := slices.IndexFunc(profilesOf(d), func(p profile) bool { return p.ID == withProfile }); i >= 0 {
			id = profilesOf(d)[i].over(id)
		}
	}
	opened, err := a.open(id)
	if err != nil {
		return snmp.DiscoverRequest{}, err
	}
	return snmp.DiscoverRequest{
		CIDR: strings.TrimSpace(cidr), Community: opened.Community, Version: opened.SnmpVersion,
		Port: opened.Port, Timeout: timeout, V3: opened.v3(),
	}, nil
}

// discoverCredentials are the identifiers a scan tries, opened, in the order
// they are given. A profile that is gone is left out, and not replaced by the
// defaults: they were not chosen.
func (a *App) discoverCredentials(cidr string, profiles []string, timeout int) (creds []snmp.DiscoveryCredential, port int, err error) {
	known := profilesOf(a.loadSettings())
	for _, id := range profiles {
		if id != "" && !slices.ContainsFunc(known, func(p profile) bool { return p.ID == id }) {
			continue
		}
		req, err := a.discoverRequest(cidr, id, timeout)
		if err != nil {
			return nil, 0, err
		}
		creds, port = append(creds, snmp.DiscoveryCredential{ID: id, Community: req.Community, Version: req.Version, V3: req.V3}), req.Port
	}
	if len(creds) == 0 {
		return nil, 0, errors.New("no identifiers to scan with")
	}
	if creds, err = a.allowedOf(creds); err != nil {
		return nil, 0, err
	}
	return creds, port, nil
}

// portMapRequest is buildPortMapRequest: the switch and each gateway asked
// as every request to it is, the switch never among the gateways.
func (a *App) portMapRequest(sw string, gateways []string, resolveNames bool) (PortMapRequest, error) {
	d := a.loadSettings()
	req := PortMapRequest{ResolveNames: resolveNames, Gateways: []snmp.SnmpRequest{}}
	var err error
	if req.Switch, err = a.snmpRequest(targetIdentity(d, sw), []string{sw}); err != nil {
		return PortMapRequest{}, err
	}
	for _, g := range gateways {
		if g == "" || g == sw {
			continue
		}
		r, err := a.snmpRequest(targetIdentity(d, g), []string{g})
		if err != nil {
			return PortMapRequest{}, err
		}
		req.Gateways = append(req.Gateways, r)
	}
	return req, nil
}

// topologyRequest is buildTopologyRequest: the devices chosen, each with its
// own identifiers; every target's own, for a neighbour the walk reaches that
// is one; the defaults for one that is not; and the depth, within 0 to 3.
func (a *App) topologyRequest(seeds []string, depth int) (TopologyRequest, error) {
	d := a.loadSettings()
	identity := identitiesOf(d)
	req := TopologyRequest{Depth: min(max(depth, 0), 3), Seeds: []snmp.SnmpRequest{}, Known: []snmp.SnmpRequest{}}
	var err error
	if req.Template, err = a.snmpRequest(defaultIdentity(d), []string{}); err != nil {
		return TopologyRequest{}, err
	}
	for _, s := range seeds {
		if s == "" {
			continue
		}
		r, err := a.snmpRequest(identity(s), []string{s})
		if err != nil {
			return TopologyRequest{}, err
		}
		req.Seeds = append(req.Seeds, r)
	}
	for _, t := range readTargetBook(d).List {
		if !t.Enabled {
			// getTargetsAsArray leaves a target switched off out.
			continue
		}
		r, err := a.snmpRequest(identity(t.Address), []string{t.Address})
		if err != nil {
			return TopologyRequest{}, err
		}
		req.Known = append(req.Known, r)
	}
	return req, nil
}
