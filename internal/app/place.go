package app

import (
	"context"
	"net"
	"net/netip"
	"slices"
	"strings"

	"SnmpLens/internal/team"
	"SnmpLens/pkg/ipscan"
	"SnmpLens/pkg/notify"
	"SnmpLens/pkg/snmp"
)

// place is where the identifiers are kept and the devices are asked from: this
// computer, or the server this window is one of several of (teamwindow.go). What
// takes the identifiers themselves is done there, and what says where it was done
// from; a request to a target goes through devices, and a document through
// documents, which know no credential.
type place interface {
	// changeIdentifiers, changeOverride and saveAsProfile write identifiers given
	// opened, and have what was built from them follow.
	changeIdentifiers(changes []team.Edit) (SnmpSaved, error)
	changeOverride(address string, changes []team.Edit) error
	saveAsProfile(address string, p CredentialProfile, transport TargetOverride) (SnmpSaved, error)
	// keyStatus says whether the ones written before can be read.
	keyStatus() SettingsKeyState
	// changeSink and changeRoute write where an alert may go and which ones go there.
	changeSink(id string, changes []team.Edit, secret string) (notify.SinkConfig, error)
	changeRoute(id string, changes []team.Edit) (notify.Route, error)
	// test asks a device who it is with identifiers that are not saved yet.
	test(ctx context.Context, t TestedIdentifiers) *snmp.BulkResult
	// find and scan ask addresses who they are with the identifiers of profiles,
	// each by its ID and "" for the default ones.
	find(ctx context.Context, addresses, profiles []string, found func(snmp.DiscoveryResult)) error
	scan(ctx context.Context, cidr string, profiles []string, timeout int, progress func(snmp.Scanned)) ([]snmp.DiscoveryResult, error)
	// listen starts the trap listener on the port and with the users of the
	// settings.
	listen() (snmp.TrapListenerInfo, error)
	// names has the DNS asked for those of addresses, each told once it is known, and
	// try asks addresses that are no device whether something is there.
	names(ctx context.Context, ips []string, each func(ip string, names []string))
	try(ctx context.Context, addresses []netip.Addr, found func(ipscan.Host)) error
	// readMap is a round of a map, which reaches devices nobody listed with the
	// default identifiers.
	readMap(ctx context.Context, round MapRound, progress func(TopologyProgress)) (MapReading, error)
	// readLayers asks the devices of a map for its layers.
	readLayers(ctx context.Context, round LayerRound, said func(device string, r LayerReading)) error
	// outage is what stops with some devices.
	outage(ctx context.Context, addresses []string) (Outage, error)
	// readings are the newest of some sessions, session by session.
	readings(ctx context.Context, most int, of []string, each func(team.SessionCurves)) error
	// addresses are the ones the devices know it by.
	addresses() []netip.Addr
}

// place is the one this window works from.
func (a *App) place() place {
	if a.team != nil {
		return a.team
	}
	return here{a}
}

// here is this computer.
type here struct{ a *App }

func (h here) changeIdentifiers(changes []team.Edit) (SnmpSaved, error) {
	return h.a.changeIdentifiers(changes, nil)
}

func (h here) changeOverride(address string, changes []team.Edit) error {
	return h.a.changeOverride(address, changes, nil)
}

func (h here) changeSink(id string, changes []team.Edit, secret string) (notify.SinkConfig, error) {
	return h.a.changeSink(id, changes, secret)
}

func (h here) changeRoute(id string, changes []team.Edit) (notify.Route, error) {
	return h.a.changeRoute(id, changes)
}

func (h here) saveAsProfile(address string, p CredentialProfile, transport TargetOverride) (SnmpSaved, error) {
	return h.a.saveTargetAsProfile(address, p, transport)
}

func (h here) keyStatus() SettingsKeyState { return h.a.SettingsKeyStatus() }

func (h here) test(ctx context.Context, t TestedIdentifiers) *snmp.BulkResult {
	const sysDescr = "1.3.6.1.2.1.1.1.0"
	r := h.a.testRequest(t)
	for _, res := range h.a.snmpClient.GetWatched(snmp.SnmpRequest{
		Targets: []string{r.Target}, OID: sysDescr, Community: r.Community, Version: r.Version,
		Port: r.Port, Timeout: r.Timeout, Retries: 1, V3: r.V3,
	}, &snmp.Watch{Context: func(string) context.Context { return ctx }}) {
		return res
	}
	return &snmp.BulkResult{Target: t.Target, Error: "No response"}
}

func (h here) find(ctx context.Context, addresses, profiles []string, found func(snmp.DiscoveryResult)) error {
	timeout := defaultIdentity(h.a.loadSettings()).Timeout
	creds, port, err := h.a.discoverCredentials("", profiles, timeout)
	if err != nil {
		return err
	}
	h.a.snmpClient.FindTargets(ctx, addresses, creds, port, timeout, found)
	return nil
}

func (h here) scan(ctx context.Context, cidr string, profiles []string, timeout int, progress func(snmp.Scanned)) ([]snmp.DiscoveryResult, error) {
	creds, port, err := h.a.discoverCredentials(cidr, profiles, timeout)
	if err != nil {
		return nil, err
	}
	return h.a.snmpClient.DiscoverWith(ctx, strings.TrimSpace(cidr), creds, port, timeout, progress), nil
}

// listen hears the SNMPv3 users the settings accept (trapUsers), opened: ones
// that cannot be opened refuse it, rather than start a listener deaf to every v3
// device.
func (h here) listen() (snmp.TrapListenerInfo, error) {
	ids, err := h.a.snmpIdentifiers()
	if err != nil {
		return snmp.TrapListenerInfo{}, err
	}
	return h.a.StartTrapListener(snmp.TrapListenerRequest{Port: h.a.windowSettings().TrapPort, Users: trapUsers(ids)})
}

func (here) names(ctx context.Context, ips []string, each func(ip string, names []string)) {
	lookNames(ctx, ips, each)
}

func (h here) readMap(ctx context.Context, round MapRound, progress func(TopologyProgress)) (MapReading, error) {
	return h.a.readMap(ctx, round, progress)
}

func (h here) readLayers(ctx context.Context, round LayerRound, said func(string, LayerReading)) error {
	return h.a.readLayers(ctx, round, said)
}

func (h here) readings(ctx context.Context, most int, of []string, each func(team.SessionCurves)) error {
	return newestReadings(ctx, h.a.host, most, of, each)
}

func (here) addresses() []netip.Addr {
	list, err := net.InterfaceAddrs()
	if err != nil {
		return nil
	}
	var out []netip.Addr
	for _, a := range list {
		if n, ok := a.(*net.IPNet); ok {
			if ip, ok := netip.AddrFromSlice(n.IP); ok && !ip.Unmap().IsLoopback() && !ip.IsLinkLocalUnicast() {
				out = append(out, ip.Unmap())
			}
		}
	}
	return out
}

// --- What a window drawn in Go asks of it ---

// SnmpIdentifiers is the SNMP section of the settings, opened: the default
// identifiers, the credential profiles and which targets each is given. An
// error when the stored credentials cannot be opened, and the window then
// edits none of them: saving blanks would overwrite what is sealed. A credential
// a server keeps is one KeptByServer knows, never the credential.
func (l *Lifecycle) SnmpIdentifiers() (SnmpIdentifiers, error) { return l.a.snmpIdentifiers() }

// IdentifiersKey says whether the credentials written before can be read, where
// they are kept.
func (l *Lifecycle) IdentifiersKey() SettingsKeyState { return l.a.place().keyStatus() }

// TargetOverrides is what a target's overrides form shows, its credentials
// opened; refused when they cannot be.
func (l *Lifecycle) TargetOverrides(address string) (TargetOverrides, error) {
	return l.a.targetOverrides(address)
}

// SaveTargetAsProfile makes a credential profile of what a target
// authenticates with and gives it the target, with transport as its own.
func (l *Lifecycle) SaveTargetAsProfile(address string, p CredentialProfile, transport TargetOverride) (SnmpSaved, error) {
	return l.a.place().saveAsProfile(address, p, transport)
}

// TestIdentifiers asks a device who it is with identifiers that are not saved
// yet.
func (l *Lifecycle) TestIdentifiers(ctx context.Context, t TestedIdentifiers) *snmp.BulkResult {
	return l.a.place().test(ctx, t)
}

// FoundTarget is what an address said when it was asked who it is, and the
// presets that claim it, the closest first, by their files.
type FoundTarget struct {
	snmp.DiscoveryResult
	Presets []string
}

// DetectTargets asks addresses what they are, each told as its fate is known:
// with the identifiers profile names ("" for the defaults), or, when it is nil,
// with every one there is: the defaults, then each profile.
func (l *Lifecycle) DetectTargets(ctx context.Context, addresses []string, profile *string, found func(FoundTarget)) error {
	if len(addresses) == 0 {
		return ErrNoTargets
	}
	ids := []string{""}
	if profile != nil {
		ids[0] = *profile
	} else {
		for _, p := range profilesOf(l.a.loadSettings()) {
			ids = append(ids, p.ID)
		}
	}
	list := l.a.ListPresets()
	return l.a.place().find(ctx, addresses, ids, func(r snmp.DiscoveryResult) {
		f := FoundTarget{DiscoveryResult: r}
		if r.Reachable {
			ranked, n := rankForDevice(slices.Clone(list), r.SysObjectID)
			for _, p := range ranked[:min(n, len(ranked))] {
				if p.Problems == 0 {
					f.Presets = append(f.Presets, p.File)
				}
			}
		}
		found(f)
	})
}

// Discover scans a network with the identifiers chosen, each profile by its ID
// and "" for the default ones, and says which each device answered to. progress is
// told of each address done with, from several goroutines.
func (l *Lifecycle) Discover(ctx context.Context, cidr string, profiles []string, timeout int, progress func(snmp.Scanned)) ([]snmp.DiscoveryResult, error) {
	return l.a.place().scan(ctx, cidr, profiles, timeout, progress)
}

// ListenForTraps starts the trap listener of the supervision this window
// drives, as the Traps tab's button does.
func (l *Lifecycle) ListenForTraps() (snmp.TrapListenerInfo, error) { return l.a.place().listen() }

// ReadMap asks the devices of a map whether they answer and, with links, walks
// the neighbours of those that do. progress is told of the walks.
func (l *Lifecycle) ReadMap(ctx context.Context, round MapRound, progress func(TopologyProgress)) (MapReading, error) {
	return l.a.place().readMap(ctx, round, progress)
}

// OwnAddresses are those the devices are asked from and send their notifications
// to, by which a map knows which of them is it.
func (l *Lifecycle) OwnAddresses() []netip.Addr { return l.a.place().addresses() }

// Readings are the newest of some sessions, at most most of each of their curves,
// told session by session: what a window shows when it opens.
func (l *Lifecycle) Readings(ctx context.Context, most int, of []string, each func(team.SessionCurves)) error {
	return l.a.place().readings(ctx, most, of, each)
}
