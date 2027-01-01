package app

import (
	"context"
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"

	"SnmpLens/internal/engine"
	"SnmpLens/pkg/calc"
	"SnmpLens/pkg/devicesheet"
	"SnmpLens/pkg/simulator"
	"SnmpLens/pkg/simulator/simtest"
	"SnmpLens/pkg/snmp"
)

// Every simulated device has a sheet: who made it, what it runs on where its
// agent says so, its interfaces with their addresses, and no section that is
// empty. What the sheet offers to follow gives the figure it shows.
func TestEverySimulatedDeviceHasASheet(t *testing.T) {
	const cpu, memory, disks, processes, software = 1, 2, 4, 8, 16
	has := map[string]int{
		"linux-server":              cpu | memory | disks | processes | software,
		"windows-server":            cpu | memory | disks | processes | software,
		"synology-nas":              cpu | memory | disks | processes | software,
		"unifi-u6-pro":              cpu | memory | disks | processes,
		"mikrotik-rb4011":           cpu | memory | disks,
		"fortigate-60f":             cpu | memory | disks,
		"cisco-catalyst-24":         cpu | memory,
		"cisco-catalyst-48":         cpu | memory,
		"cisco-catalyst-9300":       cpu | memory,
		"cisco-catalyst-9200-stack": cpu | memory,
		"cisco-isr-4331":            cpu | memory,
		"hp-laserjet":               memory | disks,
		"vmware-esxi":               cpu | memory | disks | processes | software,
		"pfsense-firewall":          cpu | memory | disks | processes | software,
		"paloalto-pa3410":           cpu | memory | disks,
		"qnap-ts873":                cpu | memory | disks | processes,
		"cisco-nexus-9300":          cpu | memory,
		"f5-bigip-4200":             cpu | memory | disks | processes,
		"truenas-scale":             cpu | memory | disks | processes,
		"ricoh-imc3000":             memory | disks,
		"meinberg-lantime":          memory,
	}
	l := newLiveApp(t)
	life := &Lifecycle{a: l.App}
	ctx := context.Background()
	for _, m := range simulator.Models() {
		d := simtest.Start(t, simulator.Device{Model: m.ID, Name: "dev-1"})
		device := d.Target()
		var s devicesheet.Sheet
		for _, section := range devicesheet.Sections {
			part, err := life.ReadDevice(ctx, device, "", section)
			if err != nil {
				t.Fatalf("%s, section %d: %v", m.ID, section, err)
			}
			s.Take(section, part)
		}
		f, h := s.System, s.Hardware
		if f.Name != "dev-1" || f.Vendor == "" || f.Description == "" {
			t.Errorf("%s: %+v", m.ID, f)
		}
		got := 0
		for bit, here := range map[int]bool{cpu: len(h.Processors) > 0, memory: len(h.Memory) > 0, disks: len(h.Disks) > 0,
			processes: s.Has(devicesheet.Processes), software: s.Has(devicesheet.Software)} {
			if here {
				got |= bit
			}
		}
		if got != has[m.ID] {
			t.Errorf("%s has %05b, want %05b", m.ID, got, has[m.ID])
		}
		// The lists are offered before they are read: only where there is one.
		if f.ListsProcesses != s.Has(devicesheet.Processes) || f.ListsSoftware != s.Has(devicesheet.Software) {
			t.Errorf("%s: lists processes %v, software %v", m.ID, f.ListsProcesses, f.ListsSoftware)
		}
		if bridges := strings.HasPrefix(m.ID, "cisco-catalyst") || m.ID == "aruba-2930f-24" || m.ID == "juniper-ex4300" || slices.Contains([]string{"huawei-s5720", "cisco-nexus-9300", "aruba-cx-6300", "tplink-sg2218p"}, m.ID); f.Bridges != bridges {
			t.Errorf("%s bridges: %v", m.ID, f.Bridges)
		}
		addressed := 0
		for _, p := range s.Interfaces.Reading.Ports {
			for _, a := range s.Interfaces.Also[p.Index].Addresses {
				if !strings.Contains(a, "/") {
					t.Errorf("%s: %s has %s and no prefix", m.ID, p.Name, a)
				}
				addressed++
			}
		}
		if addressed == 0 {
			t.Errorf("%s: no interface has an address", m.ID)
		}

		// What is followed is read after what is shown, and the device goes on meanwhile: a
		// point apart is the same figure, and more than that is asked again, both of them.
		apart := func(h *devicesheet.Resources) (wrong []string) {
			same := func(what, formula string, shown float64) {
				f, err := calc.Parse(formula)
				if err != nil {
					wrong = append(wrong, fmt.Sprintf("%s: %q: %v", what, formula, err))
					return
				}
				read := l.App.snmpClient.GetMany(ctx, []string{device}, f.OIDs(), "public", "v2c", 161, 5, 1, snmp.V3Params{})[0]
				v, ok, err := f.Eval(func(oid string) (calc.Reading, bool) {
					r := engine.ToReading(device, oid, read.Results[oid], read.Errors[oid], 0)
					return calc.Reading{Value: r.Value, Err: r.Error}, true
				})
				if err != nil || !ok || math.Abs(v-shown) > 1.001 {
					wrong = append(wrong, fmt.Sprintf("%s is %v %%, and followed %v (%v, %v)", what, shown, v, ok, err))
				}
			}
			if n := len(h.Processors); n > 0 {
				sum := 0.0
				for _, p := range h.Processors {
					sum += p.Load
				}
				same("the processors", h.Formula, sum/float64(n))
			}
			for _, store := range append(h.Memory, h.Disks...) {
				if use, ok := store.Use(); ok {
					same(store.Name, store.Formula, use)
				}
			}
			return wrong
		}
		wrong := apart(h)
		for try := 0; try < 4 && len(wrong) > 0; try++ {
			part, err := life.ReadDevice(ctx, device, "", devicesheet.Hardware)
			if err != nil {
				t.Fatalf("%s: %v", m.ID, err)
			}
			wrong = apart(part.Hardware)
		}
		for _, w := range wrong {
			t.Errorf("%s: %s", m.ID, w)
		}
		d.Stop()
	}
}

// A device that does not answer is an error on its first section, and reading
// one can be given up.
func TestASheetOfADeviceThatDoesNotAnswer(t *testing.T) {
	l := newLiveApp(t)
	life := &Lifecycle{a: l.App}
	d := simtest.Start(t, simulator.Device{Model: "linux-server"})
	device := d.Target()
	d.Stop()
	saveSettings(t, l.App, map[string]any{"targets": device, "timeout": 1, "retries": 0})
	if s, err := life.ReadDevice(context.Background(), device, "", devicesheet.System); err == nil || s.System != nil {
		t.Errorf("%+v, %v", s.System, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := life.ReadDevice(ctx, device, "", devicesheet.Interfaces); err == nil {
		t.Error("read after it was given up")
	}
}
