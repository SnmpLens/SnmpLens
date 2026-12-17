//go:build !linux && !windows && !darwin && !freebsd && !netbsd && !openbsd && !dragonfly && !js

package ipscan

import "net/netip"

func neighbours() map[netip.Addr]string { return nil }
