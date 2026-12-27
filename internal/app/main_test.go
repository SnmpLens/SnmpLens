package app

import (
	"log"
	"net"
	"os"
	"strconv"
	"testing"
)

// TestMain keeps the tests out of the configuration of whoever runs them. An
// App with no dataDir uses this account's own, and a test that saved a
// setting through one wrote it into the settings of the SnmpLens installed
// there. macOS has no such variable but HOME, which its Keychain needs.
func TestMain(m *testing.M) {
	aside = func(write func()) { write() }
	dir, err := os.MkdirTemp("", "snmplens-tests")
	if err != nil {
		log.Fatal(err)
	}
	for _, name := range []string{"XDG_CONFIG_HOME", "APPDATA"} {
		if err := os.Setenv(name, dir); err != nil {
			log.Fatal(err)
		}
	}
	mine := ownNetworks()
	code := m.Run()
	if mine != nil {
		mine.Close()
	}
	os.RemoveAll(dir)
	os.Exit(code)
}

// ownNetworks has the simulated networks of this process answer where those of no other do:
// tools/testrun runs these tests in several, and two networks at one address are neither. A
// process has the first number whose port it holds, until it ends.
func ownNetworks() net.Listener {
	for k := range 12 {
		if l, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(19000+k))); err == nil {
			networksFrom = 20 + 8*k
			return l
		}
	}
	return nil
}
