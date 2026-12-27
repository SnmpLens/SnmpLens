package dhcp

import (
	"context"
	"net/netip"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// given reads the addresses of the cards, with the server that gave each, and in the registry
// when that ends.
func given(context.Context) []Given {
	const flags = windows.GAA_FLAG_SKIP_ANYCAST | windows.GAA_FLAG_SKIP_MULTICAST | windows.GAA_FLAG_SKIP_DNS_SERVER
	size := uint32(16 << 10)
	var first *windows.IpAdapterAddresses
	var held []byte
	for range 4 {
		held = make([]byte, size)
		first = (*windows.IpAdapterAddresses)(unsafe.Pointer(&held[0]))
		err := windows.GetAdaptersAddresses(windows.AF_INET, flags, 0, first, &size)
		if err == nil {
			break
		}
		if err != windows.ERROR_BUFFER_OVERFLOW {
			return nil
		}
		first = nil
	}
	var out []Given
	for a := first; a != nil; a = a.Next {
		if a.OperStatus != windows.IfOperStatusUp || a.Dhcpv4Server.Sockaddr == nil || a.FirstUnicastAddress == nil {
			continue
		}
		server, ok := netip.AddrFromSlice(a.Dhcpv4Server.IP().To4())
		if !ok || server.IsUnspecified() || server == netip.AddrFrom4([4]byte{255, 255, 255, 255}) {
			continue
		}
		u := a.FirstUnicastAddress
		own, ok := netip.AddrFromSlice(u.Address.IP().To4())
		if !ok {
			continue
		}
		g := Given{Card: windows.UTF16PtrToString(a.FriendlyName), Address: netip.PrefixFrom(own, int(u.OnLinkPrefixLength)), Server: server}
		id := windows.BytePtrToString(a.AdapterName)
		if k, err := registry.OpenKey(registry.LOCAL_MACHINE, `SYSTEM\CurrentControlSet\Services\Tcpip\Parameters\Interfaces\`+id, registry.QUERY_VALUE); err == nil {
			if at, _, err := k.GetIntegerValue("LeaseTerminatesTime"); err == nil && at > 0 && at < 1<<31-1 {
				g.Until = time.Unix(int64(at), 0)
			}
			k.Close()
		}
		out = append(out, g)
	}
	return out
}
