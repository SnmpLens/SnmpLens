package mcpserver

import (
	"strings"
	"testing"
)

// What SnmpLens costs this computer, for an agent: it takes the access to be on, no grant, and
// says nothing of a device.
func TestAnAgentReadsWhatSnmpLensCosts(t *testing.T) {
	t.Run("alone", func(t *testing.T) { testAnAgentReadsWhatSnmpLensCosts(t, newBench(t), false) })
	t.Run("on a server", func(t *testing.T) {
		b, _ := newTeamBench(t)
		testAnAgentReadsWhatSnmpLensCosts(t, b, true)
	})
}

func testAnAgentReadsWhatSnmpLensCosts(t *testing.T, b *bench, team bool) {
	b.allow(true)
	var out diagnosticOut
	b.must("diagnostic", map[string]any{}, &out)
	for _, s := range []string{"SnmpLens ", "Processes", "Computer", "Supervision", "Kept", "mibs"} {
		if !strings.Contains(strings.ToLower(out.Report), strings.ToLower(s)) {
			t.Errorf("%q is not in\n%s", s, out.Report)
		}
	}
	for _, target := range []string{b.catalyst.Target(), b.linux.Target(), "Core switch"} {
		if strings.Contains(out.Report, target) {
			t.Errorf("%s is named in\n%s", target, out.Report)
		}
	}
	if team {
		if !strings.Contains(out.Report, "a server's") || out.Note != "" {
			t.Errorf("on a server: %+v", out)
		}
	} else {
		if out.Note == "" || !strings.Contains(out.Report, "Supervision      unknown") {
			t.Errorf("with nothing that supervises: %+v", out)
		}
		b.supervise()
		b.must("diagnostic", map[string]any{}, &out)
		if out.Note != "" || !strings.Contains(out.Report, "values a minute") {
			t.Errorf("with a supervision: %+v", out)
		}
	}
	b.allow(false)
	b.refused("diagnostic", "off", map[string]any{})
}
