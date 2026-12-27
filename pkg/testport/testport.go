// Package testport gives a test ports that no other test has, for as long as its process
// runs. It is for tests only.
//
// A port asked of the system and let go of is anybody's again, and tests run in several
// processes at once (go test gives one to a package, tools/testrun several): a device that a
// test had stopped answered, because another process had started one of its own there, and so
// did the port of a server that was not to be there.
package testport

import (
	"math/rand/v2"
	"net"
	"strconv"
	"sync"
	"testing"
)

// The ports there are, in blocks of which a process has as many as it needs. They are below
// those any of the three systems gives to whoever asks for none in particular: 32768 and up
// on Linux, 49152 and up on Windows and macOS.
const (
	first  = 10000
	blocks = 90
	size   = 100
)

// The blocks this process has. The first port of each is held over TCP until the process
// ends, which is how another knows that it is taken, and is given to nobody.
var mine struct {
	sync.Mutex
	held   []net.Listener
	starts []int
	given  int
}

// next is a port of this process, one it has not given before unless every block is taken.
func next() int {
	m := &mine
	m.Lock()
	defer m.Unlock()
	const each = size - 1
	if m.given == each*len(m.starts) {
		from := rand.IntN(blocks)
		for i := range blocks {
			start := first + (from+i)%blocks*size
			if l, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(start))); err == nil {
				m.held, m.starts = append(m.held, l), append(m.starts, start)
				break
			}
		}
	}
	if len(m.starts) == 0 {
		return 0
	}
	n := m.given % (each * len(m.starts))
	m.given++
	return m.starts[n/each] + 1 + n%each
}

// Free is a port nothing holds on address, every address when it is empty, over network,
// "tcp" or "udp". Nothing answers there until the test has something do so.
func Free(t testing.TB, network, address string) int {
	t.Helper()
	var err error
	for range 2 * size {
		port := next()
		at := net.JoinHostPort(address, strconv.Itoa(port))
		if network == "udp" {
			var c net.PacketConn
			if c, err = net.ListenPacket(network, at); err == nil {
				defer c.Close()
			}
		} else {
			var l net.Listener
			if l, err = net.Listen(network, at); err == nil {
				defer l.Close()
			}
		}
		if err == nil && port != 0 {
			return port
		}
	}
	t.Skipf("no %s port on %q: %v", network, address, err)
	return 0
}

// Closed is an address of this computer where nothing answers, "127.0.0.1:10042".
func Closed(t testing.TB, network string) string {
	t.Helper()
	return net.JoinHostPort("127.0.0.1", strconv.Itoa(Free(t, network, "127.0.0.1")))
}
