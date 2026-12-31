package app

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"SnmpLens/pkg/snmp"
)

// What the native window does with a simulated device that the webview does
// in the renderer: make it a target (addDeviceAsTarget in utils/simulator.js)
// and record a device into a model (recordRequest).

// SimulatedTarget is what adding a device as a target did: the target it is,
// the version it is asked in, and whether the list gained it or it was there.
type SimulatedTarget struct {
	Target  string
	Version string
	Added   bool
}

// SimulatedTargetOf is a simulated device as a target is written.
func SimulatedTargetOf(d SimulatedDevice) string { return simTargetOf(d.Address, d.Port) }

// simTargetOf is targetOf: the device's address, with its port unless that
// is 161, an IPv6 address in brackets.
func simTargetOf(address string, port int) string {
	if port == 161 {
		return address
	}
	host := address
	if strings.Contains(address, ":") {
		host = "[" + address + "]"
	}
	return host + ":" + strconv.Itoa(port)
}

// preferredVersion is the most secure version a device answers, of those that may be
// spoken when it has one.
func preferredVersion(versions []string, off snmp.Versions) string {
	best := ""
	for _, v := range []string{"v3", "v2c", "v1"} {
		if !slices.Contains(versions, v) {
			continue
		}
		if !off.Has(v) {
			return v
		}
		best = cmp.Or(best, v)
	}
	return cmp.Or(best, "v2c")
}

// addSimulatedTarget is addDeviceAsTarget: the device listed as a target
// named after it, unless the list holds it already, and its override
// replaced by the identifiers it answers to in its most secure version —
// the ones that write when it has any, since a device on a bench is there
// to be written to. The port is overridden only when the target does not
// name it.
func (a *App) addSimulatedTarget(id string) (SimulatedTarget, error) {
	i := slices.IndexFunc(a.ListSimulatedDevices(), func(d SimulatedDevice) bool { return d.ID == id })
	if i < 0 {
		return SimulatedTarget{}, fmt.Errorf("no simulated device %q", id)
	}
	d := a.ListSimulatedDevices()[i]
	creds, err := a.SimulatorDeviceCredentials(id)
	if err != nil {
		return SimulatedTarget{}, err
	}
	target, version := simTargetOf(d.Address, d.Port), preferredVersion(d.Versions, a.versionsOff())
	o := TargetOverride{SnmpVersion: &version}
	if target == d.Address {
		o.Port = &d.Port
	}
	if version == "v3" && len(d.Users) > 0 {
		u := d.Users[0]
		if w := slices.IndexFunc(d.Users, func(u SimulatedUser) bool { return u.Write }); w >= 0 {
			u = d.Users[w]
		}
		secret := creds.Users[u.Name]
		o.V3 = &V3Block{User: u.Name, SecLevel: u.SecLevel, AuthProto: u.AuthProto, AuthPass: secret.AuthPass,
			PrivProto: u.PrivProto, PrivPass: secret.PrivPass}
	} else {
		community := cmp.Or(creds.WriteCommunity, creds.Community)
		o.Community = &community
	}
	raw, err := a.sealedOverride(target, o)
	if err != nil {
		return SimulatedTarget{}, err
	}
	added := false
	err = a.changeTargets(func(b *TargetBook) error {
		if b.From = FromSimulator; b.index(target) < 0 {
			if err := b.Add(target, d.Name, "", ""); err != nil {
				return err
			}
			added = true
		}
		b.maps()
		b.overrides[target] = raw
		return nil
	})
	return SimulatedTarget{Target: target, Version: version, Added: added}, err
}

// recordSimulatedDevice is recordRequest then SimulatorRecordDevice: the
// target walked with its own identifiers, as getEffectiveSettings resolves
// them, into a model of that name.
func (a *App) recordSimulatedDevice(target, name, description, vendor, category string) (SimulatorModelImportResult, error) {
	id, err := a.open(targetIdentity(a.loadSettings(), target))
	if err != nil {
		return SimulatorModelImportResult{}, err
	}
	req := SimulatorRecordRequest{Name: name, Description: description, Vendor: vendor, Category: category}
	req.Targets = []string{target}
	req.Community, req.Version, req.V3 = id.Community, id.SnmpVersion, id.v3()
	req.Port, req.Timeout, req.Retries, req.Repetitions = id.Port, id.Timeout, id.Retries, id.Repetitions
	return a.SimulatorRecordDevice(req)
}
