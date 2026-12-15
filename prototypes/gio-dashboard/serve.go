package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"SnmpLens/internal/engine"
	"SnmpLens/internal/headless"
	"SnmpLens/pkg/preset"
	"SnmpLens/pkg/simulator"
	"SnmpLens/pkg/snmp"
	"SnmpLens/pkg/storage"
)

// demoMarker marks a data directory this prototype made, and is the only kind
// it will wipe: `serve --demo` starts from nothing every time, since the
// simulated devices come back on other ports.
const demoMarker = "giodash-demo"

// demoInterval is the demo's poll period. The bundled presets poll every 30 s,
// which is right for a network and too slow to judge a chart by.
const demoInterval = 2 * time.Second

// serve is the other process: the supervision, run as `--headless` runs it,
// listening on a Unix socket for the window. What design/mcp.md step 1 makes
// every supervision do; here only for this prototype, on Linux and macOS.
func serve(args []string) error {
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	dataDir := fs.String("data-dir", defaultDemoDir(), "the data directory to supervise")
	socket := fs.String("socket", "", "where the window connects (default: control.sock in the data directory)")
	demo := fs.Bool("demo", false, "start from an empty directory, with simulated devices and the bundled presets bound to them")
	presets := fs.String("presets", "", "the bundled presets (default: found from the working directory or the executable)")
	_ = fs.Parse(args)
	if *socket == "" {
		*socket = filepath.Join(*dataDir, "control.sock")
	}

	if *demo {
		if err := resetDemoDir(*dataDir); err != nil {
			return err
		}
	}

	var fleet *simulator.Fleet
	var devices []demoDevice
	if *demo {
		dir := *presets
		if dir == "" {
			dir = findPresets()
		}
		if dir == "" {
			return fmt.Errorf("the bundled presets were not found; give --presets <repository>/presets")
		}
		*presets = dir
		var err error
		fleet, devices, err = startDevices()
		if err != nil {
			return err
		}
		defer fleet.StopAll()
	}

	_ = os.Remove(*socket)
	ln, err := net.Listen("unix", *socket)
	if err != nil {
		return fmt.Errorf("listening on %s: %w", *socket, err)
	}
	// Only this account may drive the supervision; design/mcp.md step 1 also
	// checks the peer's uid, which a prototype does not.
	if err := os.Chmod(*socket, 0o600); err != nil {
		ln.Close()
		return err
	}

	h, err := headless.Start(headless.Options{DataDir: *dataDir, Version: "dev", Control: ln})
	if err != nil {
		return err
	}
	defer h.Stop()

	if *demo {
		client := snmp.NewClient(context.Background())
		client.SetEmitter(func(string, ...interface{}) {})
		for _, d := range devices {
			for _, file := range d.presets {
				s, err := bind(h.Engine(), client, filepath.Join(*presets, file), d)
				if err != nil {
					log.Printf("binding %s to %s: %v", file, d.name, err)
					continue
				}
				log.Printf("bound %s to %s (%s): %d OIDs", file, d.name, d.target, len(strings.Split(s.OID, ",")))
			}
		}
	}

	log.Printf("supervising %s; the window connects to %s", *dataDir, *socket)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	<-ctx.Done()
	log.Printf("stopping")
	return nil
}

func defaultDemoDir() string {
	return filepath.Join(os.TempDir(), fmt.Sprintf("giodash-%d", os.Getuid()))
}

func resetDemoDir(dir string) error {
	if _, err := os.Stat(dir); err == nil {
		if _, err := os.Stat(filepath.Join(dir, demoMarker)); err != nil {
			return fmt.Errorf("%s exists and is not a directory this prototype made; --demo will not wipe it", dir)
		}
		if err := os.RemoveAll(dir); err != nil {
			return err
		}
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, demoMarker), nil, 0o600)
}

// findPresets looks for the repository's presets/ above the working directory
// and above the executable.
func findPresets() string {
	var starts []string
	if wd, err := os.Getwd(); err == nil {
		starts = append(starts, wd)
	}
	if exe, err := os.Executable(); err == nil {
		starts = append(starts, filepath.Dir(exe))
	}
	for _, dir := range starts {
		for {
			p := filepath.Join(dir, "presets")
			if _, err := os.Stat(filepath.Join(p, "switch-ports.json")); err == nil {
				return p
			}
			parent := filepath.Dir(dir)
			if parent == dir {
				break
			}
			dir = parent
		}
	}
	return ""
}

type demoDevice struct {
	name, model, target string
	port                int
	presets             []string
}

// startDevices runs the simulated devices the demo binds presets to, on the
// loopback at ports the system picks, as the simulator's own tests do.
func startDevices() (*simulator.Fleet, []demoDevice, error) {
	wanted := []demoDevice{
		{name: "access-sw-02", model: "cisco-catalyst-24", presets: []string{"switch-ports.json", "switch-drawing.json"}},
		{name: "srv-linux-01", model: "linux-server", presets: []string{"host-resources.json"}},
		{name: "ups-room-b", model: "apc-smart-ups", presets: []string{"ups.json"}},
	}
	fleet := simulator.NewFleet()
	var out []demoDevice
	for _, d := range wanted {
		id := simulator.NewDeviceID()
		engineID, err := simulator.NewEngineID(d.model, id)
		if err != nil {
			fleet.StopAll()
			return nil, nil, err
		}
		dev := simulator.Device{
			ID: id, Name: d.name, Model: d.model, Address: "127.0.0.1",
			Versions: []string{"v2c"}, Community: "public", EngineID: engineID, EngineBoots: 1,
		}
		var startErr error
		for attempt := 0; attempt < 5; attempt++ {
			dev.Port, startErr = freePort()
			if startErr != nil {
				break
			}
			if startErr = fleet.Start(dev); startErr == nil {
				break
			}
		}
		if startErr != nil {
			fleet.StopAll()
			return nil, nil, fmt.Errorf("starting %s: %w", d.name, startErr)
		}
		d.port = dev.Port
		d.target = net.JoinHostPort(dev.Address, fmt.Sprint(dev.Port))
		out = append(out, d)
		log.Printf("simulated %s (%s) on %s", d.name, d.model, d.target)
	}
	return fleet, out, nil
}

func freePort() (int, error) {
	c, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer c.Close()
	return c.LocalAddr().(*net.UDPAddr).Port, nil
}

// bind is internal/app's PresetBind without the App: discovery walked once,
// the preset validated again, the bands materialised, one session created and
// started on the engine.
func bind(eng *engine.Engine, client *snmp.Client, path string, d demoDevice) (storage.Session, error) {
	p, errs, err := preset.LoadFile(path)
	if err != nil {
		return storage.Session{}, err
	}
	if len(errs) > 0 {
		return storage.Session{}, fmt.Errorf("%d problem(s): %s", len(errs), errs[0].Error())
	}
	conn := engine.MonitorConnection{Port: d.port, TimeoutSec: 2, Retries: 1, Community: "public", Profile: "default"}
	if preset.HasDiscovery(p) {
		byColumn := map[string][]preset.Instance{}
		for _, column := range preset.DiscoveryWalks(p) {
			results := client.Walk([]string{d.target}, column, conn.Community, "v2c", conn.Port, conn.TimeoutSec, conn.Retries, snmp.V3Params{})
			if len(results) == 0 || results[0].Error != "" || results[0].Result == nil {
				return storage.Session{}, fmt.Errorf("discovering %s: no answer", column)
			}
			rows, _ := results[0].Result.Value.([]*snmp.Result)
			oids := make([]string, 0, len(rows))
			values := map[string]string{}
			for _, r := range rows {
				if r != nil {
					oids = append(oids, r.Oid)
					values[r.Oid] = fmt.Sprintf("%v", r.Value)
				}
			}
			byColumn[column] = preset.InstancesFrom(column, oids, func(oid string) string { return values[oid] })
		}
		found := map[int][]preset.Instance{}
		for i, w := range p.Widgets {
			if w.Discover != nil {
				found[i] = byColumn[strings.TrimPrefix(w.Discover.Walk, ".")]
			}
		}
		p = preset.Expand(p, found)
		if errs := preset.Validate(p); len(errs) > 0 {
			return storage.Session{}, fmt.Errorf("after discovery: %s", errs[0].Error())
		}
	}
	var thresholds map[string]*storage.Thresholds
	for oid, b := range preset.ThresholdsFor(p) {
		if thresholds == nil {
			thresholds = map[string]*storage.Thresholds{}
		}
		thresholds[oid] = &storage.Thresholds{Min: b.Min, Max: b.Max, ForSeconds: b.ForSeconds, AlertEnabled: b.Alerts()}
	}
	name := p.Name + " — " + d.name
	return eng.MonitorCreatePresetSession(name, preset.PollOIDs(p), d.target, int(demoInterval/time.Millisecond), "v2c",
		thresholds, conn, &storage.SessionPreset{
			File: filepath.Base(path), Name: p.Name, FormatVersion: p.FormatVersion,
			BoundAt: time.Now().UTC().Format(time.RFC3339), Widgets: p.Widgets,
		})
}
