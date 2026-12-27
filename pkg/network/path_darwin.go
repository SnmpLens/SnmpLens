package network

import "net/netip"

// PathOffered is what this computer allows. Not the largest packet: nothing says that an
// echo may be kept whole without rights on every macOS.
func PathOffered() PathOffer { return PathOffer{Over: []string{PathICMP, PathUDP, PathTCP}} }

func openPath(to netip.Addr, over string, port int) (pathLink, error) {
	network := "udp4"
	if to.Is6() {
		network = "udp6"
	}
	return listenPath(network, to, over, port)
}
