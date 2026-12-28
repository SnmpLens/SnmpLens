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
	"strings"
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
	return free(t, address, network)
}

// Both is a port nothing holds on address over TCP nor over UDP, for what listens on the two.
// One the system gives for TCP may be kept from UDP, and so may the next hundred: Windows
// keeps such ranges for itself.
func Both(t testing.TB, address string) int {
	t.Helper()
	return free(t, address, "tcp", "udp")
}

func free(t testing.TB, address string, networks ...string) int {
	t.Helper()
	var err error
	for range 3 * size {
		port := next()
		at := net.JoinHostPort(address, strconv.Itoa(port))
		for _, network := range networks {
			if err = opens(network, at); err != nil {
				break
			}
		}
		if err == nil && port != 0 {
			return port
		}
	}
	t.Skipf("no %s port on %q: %v", strings.Join(networks, " and "), address, err)
	return 0
}

// opens is why nothing can listen at an address, nil when something can.
func opens(network, at string) error {
	if network == "udp" {
		c, err := net.ListenPacket(network, at)
		if err == nil {
			c.Close()
		}
		return err
	}
	l, err := net.Listen(network, at)
	if err == nil {
		l.Close()
	}
	return err
}

// Closed is an address of this computer where nothing answers, "127.0.0.1:10042".
func Closed(t testing.TB, network string) string {
	t.Helper()
	return net.JoinHostPort("127.0.0.1", strconv.Itoa(Free(t, network, "127.0.0.1")))
}
