package dhcp

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/godbus/dbus/v5"
)

// given asks NetworkManager, and reads what systemd-networkd keeps: both say it to anybody.
func given(ctx context.Context) []Given {
	out := byNetworkManager(ctx)
	files, _ := filepath.Glob("/run/systemd/netif/leases/*")
	for _, f := range files {
		index, err := strconv.Atoi(filepath.Base(f))
		if err != nil {
			continue
		}
		card, err := net.InterfaceByIndex(index)
		if err != nil {
			continue
		}
		text, err := os.ReadFile(f)
		info, err2 := os.Stat(f)
		if err != nil || err2 != nil {
			continue
		}
		if g, ok := networkd(card.Name, string(text), info.ModTime()); ok {
			out = append(out, g)
		}
	}
	return out
}

const manager = "org.freedesktop.NetworkManager"

func byNetworkManager(ctx context.Context) []Given {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	bus, err := dbus.ConnectSystemBus(dbus.WithContext(ctx))
	if err != nil {
		return nil
	}
	defer bus.Close()
	get := func(path dbus.ObjectPath, of, name string, into any) bool {
		var v dbus.Variant
		err := bus.Object(manager, path).CallWithContext(ctx, "org.freedesktop.DBus.Properties.Get", dbus.FlagNoAutoStart, manager+of, name).Store(&v)
		return err == nil && v.Store(into) == nil
	}
	var devices []dbus.ObjectPath
	if !get("/org/freedesktop/NetworkManager", "", "Devices", &devices) {
		return nil
	}
	var out []Given
	for _, d := range devices {
		var card string
		var config dbus.ObjectPath
		if !get(d, ".Device", "Dhcp4Config", &config) || len(config) < 2 || !get(d, ".Device", "IpInterface", &card) {
			continue
		}
		var options map[string]dbus.Variant
		if !get(config, ".DHCP4Config", "Options", &options) {
			continue
		}
		of := func(name string) string {
			s, _ := options[name].Value().(string)
			return s
		}
		g, ok := lease(card, of, leaseNames{"ip_address", "subnet_mask", "dhcp_server_identifier"})
		if !ok {
			continue
		}
		if at, err := strconv.ParseInt(of("expiry"), 10, 64); err == nil && at > 0 {
			g.Until = time.Unix(at, 0)
		}
		out = append(out, g)
	}
	return out
}
