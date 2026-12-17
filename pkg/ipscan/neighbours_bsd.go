//go:build darwin || freebsd || netbsd || openbsd || dragonfly

package ipscan

import (
	"context"
	"net/netip"
	"os/exec"
	"time"
)

// neighbours runs arp, numeric so that no name is looked up for each entry.
func neighbours() map[netip.Addr]string {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "arp", "-an").Output()
	if err != nil {
		return nil
	}
	return parseArpAN(string(out))
}
