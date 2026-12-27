package updater

import "testing"

func TestAServerIsUpdatedByWhatInstalledIt(t *testing.T) {
	for _, c := range []struct {
		manager string
		alone   bool
		arch    string
		want    string
	}{
		{"", true, "amd64", "SnmpLens-linux-amd64-server.tar.gz"},
		{"", true, "arm64", "SnmpLens-linux-arm64-server.tar.gz"},
		{"", true, "riscv64", ""},
		{"", false, "amd64", "SnmpLens-linux-amd64"},
		{"", false, "arm64", ""},
		{"dpkg", false, "amd64", "SnmpLens-linux-amd64.deb"},
		{"rpm", false, "amd64", "SnmpLens-linux-amd64.rpm"},
		{"dpkg", false, "arm64", ""},
		{"pacman", false, "amd64", ""},
	} {
		if got := ServerPackage(c.manager, c.alone, c.arch); got != c.want {
			t.Errorf("%+v: %q", c, got)
		}
		if c.want != "" && !carried(c.want) {
			t.Errorf("%s is not in the one file", c.want)
		}
	}
}
