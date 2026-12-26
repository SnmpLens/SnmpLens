//go:build !js

package database

import (
	"net/url"
	"testing"
)

// What is said to a database that is on another computer is in TLS, and with one that proves
// who it is, unless its address says otherwise.
func TestAnotherComputersDatabaseIsSpokenToInTLS(t *testing.T) {
	t.Setenv("PGSSLMODE", "")
	for at, want := range map[string]struct{ tls, checked, falls bool }{
		"postgres://u:p@db.example/x":                   {tls: true, checked: true},
		"postgres://u:p@db.example/x?sslmode=require":   {tls: true},
		"postgres://u:p@db.example/x?sslmode=disable":   {},
		"postgres://u:p@localhost/x":                    {tls: true, falls: true},
		"postgres://u:p@127.0.0.1:5433/x":               {tls: true, falls: true},
		"postgres://u:p@[::1]/x":                        {tls: true, falls: true},
		"postgres:///x?host=/var/run/postgresql&user=u": {},
	} {
		config, name, err := postgresAt(at)
		if err != nil {
			t.Errorf("%s: %v", at, err)
			continue
		}
		clear := config.TLSConfig == nil
		for _, f := range config.Fallbacks {
			clear = clear || f.TLSConfig == nil
		}
		got := struct{ tls, checked, falls bool }{config.TLSConfig != nil, config.TLSConfig != nil && !config.TLSConfig.InsecureSkipVerify, config.TLSConfig != nil && clear}
		if got != want {
			t.Errorf("%s (%s): %+v", at, name, got)
		}
	}
	// What an address says besides is left as it is written: PostgreSQL reads no "+" as a space.
	if config, _, err := postgresAt("postgres://u:p@db.example/x?options=-c%20work_mem%3D8MB"); err != nil || config.RuntimeParams["options"] != "-c work_mem=8MB" {
		t.Errorf("its options are %v, %v", config.RuntimeParams, err)
	}
	u, _ := url.Parse("postgres://u:p@10.0.0.5/x")
	if onThisComputer(u, "") || !onThisComputer(u, "/run/postgresql") {
		t.Error("which computer it is on")
	}
}
