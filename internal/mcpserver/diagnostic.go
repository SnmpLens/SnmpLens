package mcpserver

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// What SnmpLens itself costs the computer (design/diagnostic.md), as the text the person copies
// from the settings: it is short, and made to be read by whoever helps.

type diagnosticIn struct{}

type diagnosticOut struct {
	Report string `json:"report" jsonschema:"cpu is of the whole computer, every core together; window is the application, service or headless its supervision without one, mcp the processes that answer you; unknown is a figure the system does not give"`
	Note   string `json:"note,omitempty"`
}

func addDiagnostic(s *mcp.Server, rs source) {
	add(s, rs, tool[diagnosticIn, diagnosticOut]{
		name: "diagnostic", title: "Read what SnmpLens costs this computer",
		description: "What SnmpLens itself uses of the computer it runs on: processor and memory of each of its processes beside the whole computer's, how much its supervision polls, whether it is late or has alerts to send, and the room it takes on the disk. For whether SnmpLens is what slows a computer or fills a disk, or to write a bug report: it holds no address, no device and no identifier. Measured for a second. Nothing here is about the network: problems is.",
		run:         tools.diagnostic,
	})
}

func (t tools) diagnostic(ctx context.Context, _ diagnosticIn) (diagnosticOut, error) {
	d, err := t.r.SelfCosts(ctx)
	if err != nil {
		return diagnosticOut{}, err
	}
	out := diagnosticOut{Report: d.Report(d.Costs)}
	if d.Why != "" {
		out.Note = "nothing is said of the supervision: " + d.Why
	}
	return out, nil
}
