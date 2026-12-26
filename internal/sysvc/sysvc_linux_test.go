//go:build linux

package sysvc

import (
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// What systemd says of the unit is read as it says it.
func TestSystemdIsReadAsItSays(t *testing.T) {
	info := parseShow([]byte("LoadState=loaded\nActiveState=active\nMainPID=4242\n" +
		"ExecStart={ path=/usr/bin/snmplens ; argv[]=/usr/bin/snmplens service run ; ignore_errors=no }\nUser=snmplens\n"))
	if !info.Installed || info.State != "running" || info.PID != 4242 || info.Executable != "/usr/bin/snmplens" || info.Account != "snmplens" {
		t.Errorf("read %+v", info)
	}
	if info := parseShow([]byte("LoadState=not-found\nActiveState=inactive\n")); info.Installed {
		t.Errorf("a unit that is not there: %+v", info)
	}
}

// The unit runs as its own user with the right to bind the trap port and
// nothing more, and quotes a path that needs it.
func TestTheUnitHoldsOnlyWhatItNeeds(t *testing.T) {
	unit := unitFile("/usr/bin/snmplens")
	for _, want := range []string{
		"ExecStart=/usr/bin/snmplens service run", "User=snmplens", "StateDirectory=snmplens",
		"AmbientCapabilities=CAP_NET_BIND_SERVICE", "CapabilityBoundingSet=CAP_NET_BIND_SERVICE",
		"NoNewPrivileges=yes", "ProtectSystem=strict",
	} {
		if !strings.Contains(unit, want) {
			t.Errorf("the unit lacks %q", want)
		}
	}
	if got := quoteExec("/opt/Snmp Lens/snmplens"); got != `"/opt/Snmp Lens/snmplens"` {
		t.Errorf("quoted as %s", got)
	}
}

// The server's unit says where the server listens, which installing it again keeps, and
// asks for no credential: where systemd can give none, it would not start.
func TestTheServersUnit(t *testing.T) {
	unit := serverUnitFile("/opt/snmplens", "[::1]:7161")
	for _, want := range []string{
		"ExecStart=/opt/snmplens server --data-dir /var/lib/snmplens-server --listen [::1]:7161\n", "User=snmplens-server", "EnvironmentFile=-/etc/snmplens/server.env\n",
	} {
		if !strings.Contains(unit, want) {
			t.Errorf("the unit lacks %q", want)
		}
	}
	if strings.Contains(unit, "Credential") {
		t.Error("it asks for a credential")
	}
	for _, at := range []string{":7161", "[fe80::1%eth0]:7161", `a "host":1`} {
		if got := listenOf(serverUnitFile("/opt/Snmp Lens/snmplens", at)); got != at {
			t.Errorf("installed to listen on %s, it reads as %s", at, got)
		}
	}
	if got := listenOf(""); got != "" {
		t.Errorf("a server that is not installed listens on %q", got)
	}
}

// systemd is asked for what is sealed and for nothing else.
func TestOnlyWhatIsSealedIsAskedFor(t *testing.T) {
	dir, names := t.TempDir(), []string{"the-key", "the-key.old", "the-address"}
	if conf, err := passed(dir, names); conf != "" || err != nil {
		t.Errorf("nothing is sealed, and it is asked for %q, %v", conf, err)
	}
	for _, name := range []string{"the-address", "the-key", "the-key.new"} {
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	conf, err := passed(dir, names)
	if want := "[Service]\nLoadCredentialEncrypted=the-key:" + dir + "/the-key\nLoadCredentialEncrypted=the-address:" + dir + "/the-address\n"; err != nil || !strings.HasSuffix(conf, want) {
		t.Errorf("it is asked for %q, %v", conf, err)
	}
}

// serveLines answers every connection with a line, as the service's hello is.
func serveLines(l net.Listener) {
	for {
		c, err := l.Accept()
		if err != nil {
			return
		}
		_, _ = c.Write([]byte(`{"hello":{"protocol":1,"version":"test"}}` + "\n"))
		c.Close()
	}
}

// A window hands the service its credentials, so it checks that what answers on
// the socket is the service's process.
func TestAWindowTalksOnlyToTheServiceOnLinux(t *testing.T) {
	dir := t.TempDir()
	l, err := listenControl(filepath.Join(dir, controlSocket), dir)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	go serveLines(l)

	c, err := dialControl(filepath.Join(dir, controlSocket), time.Second, uint32(os.Getpid()))
	if err != nil {
		t.Fatalf("the service's own process: %v", err)
	}
	c.Close()
	if _, err := dialControl(filepath.Join(dir, controlSocket), time.Second, uint32(os.Getpid())+1); !errors.Is(err, ErrNotService) {
		t.Errorf("another process on the socket: %v", err)
	}
}

// An account that is no operator is told so, and an operator added later is let
// in without a restart.
func TestOnlyOperatorsStay(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root is always let in")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, controlSocket)
	raw, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	l := &operatorListener{Listener: raw, dataDir: dir, self: -1}
	defer l.Close()
	go serveLines(l)

	if _, err := dialControl(path, time.Second, 0); !errors.Is(err, ErrAccessDenied) {
		t.Fatalf("an account that is no operator: %v", err)
	}
	uid, _ := CurrentUserSID()
	if _, err := addOperator(dir, uid); err != nil {
		t.Fatal(err)
	}
	c, err := dialControl(path, time.Second, 0)
	if err != nil {
		t.Fatalf("once allowed: %v", err)
	}
	c.Close()
}

// The packages' scripts name the units this package installs: an upgrade restarts
// the service, and the server, onto the new binary, and a removal stops them rather
// than leaving them to fail at every boot. A unit renamed here and not there would do
// neither, and nothing would say so until someone upgraded.
func TestThePackagesRestartWhatTheyReplace(t *testing.T) {
	units := []string{
		"systemctl try-restart " + unitName, "systemctl disable --now " + unitName,
		"systemctl try-restart " + serverUnit, "systemctl disable --now " + serverUnit,
	}
	for path, scripts := range map[string][]string{
		".github/workflows/release.yml": {"DEBIAN/postinst", "DEBIAN/prerm", "chmod 755 deb-pkg/DEBIAN/postinst deb-pkg/DEBIAN/prerm"},
		"build/linux/snmplens.spec":     {"%post", "%preun"},
	} {
		raw, err := os.ReadFile(filepath.Join("..", "..", filepath.FromSlash(path)))
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range append(scripts, units...) {
			if !strings.Contains(string(raw), want) {
				t.Errorf("%s does not carry %q", path, want)
			}
		}
	}
}
