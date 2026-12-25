package app

import (
	"log"
	"os"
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
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}
