package agent

import (
	"strings"
	"testing"
)

func TestAToolIsProposedWithWhatItTakes(t *testing.T) {
	for _, c := range []struct{ tool, target, want string }{
		{"radius", "192.0.2.12", ""},
		{"radius", "", ""},
		{"tls", "https://admin:pw@nas.example:8443/login", ""},
		{"wake", "00-00-5E-00-53-01", ""},
		{"wake", "nas.example", "mac"},
		{"discovery", "192.0.2.0/24", ""},
		{"ping", "192.0.2.0/24", "address or name"},
		{"dhcp", "192.0.2.1", "given nothing"},
		{"ping", "rm -rf /", "address or name"},
		{"shell", "", "there is no tool"},
		{"", "", "there is no tool"},
	} {
		err := OpenProposal{Tool: c.tool, Target: c.target}.Check()
		if c.want == "" && err != nil || c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)) {
			t.Errorf("%s of %q: %v, want %q", c.tool, c.target, err, c.want)
		}
	}
	if o := (OpenProposal{Tool: "tls", Target: "https://admin:pw@nas.example:8443/login"}); strings.Contains(o.What(), "pw") || !strings.HasPrefix(o.What(), "nas.example") {
		t.Errorf("filled with %q", o.What())
	}
}
