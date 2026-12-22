package mcpserver

import (
	"context"
	"fmt"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// The questions ready to ask, which the agent's program lists — Claude Code as
// /mcp__snmplens__diagnose. Each says which tools answer it, and in what
// order, so that a short question gets the reading a person who knows SNMP
// would do.

type prompt struct {
	name, title, description string
	argument, about          string
	required                 bool
	text                     func(arg string) string
}

var prompts = []prompt{
	{
		name: "diagnose", title: "Diagnose a device", description: "What a device is, how it is, and what is wrong with it",
		argument: "target", about: "the device, by its address or label", required: true,
		text: func(target string) string {
			return fmt.Sprintf(`Diagnose the device %q with SnmpLens.

1. Read what it is: sysDescr, sysName, sysLocation, sysUpTime, sysObjectID.
2. With snmp_survey, find the interfaces that are administratively up and operationally down, then those with errors or discards (ifInErrors, ifOutErrors, ifInDiscards, ifOutDiscards not 0).
3. Read what its kind of device says of its health when its MIB is loaded (hrProcessorLoad and hrStorageTable for a server, ENTITY-SENSOR-MIB, UPS-MIB, the vendor's own).
4. Read its events of the last 7 days, and the monitoring sessions that poll it.

Report the state in a few lines, then the problems from the worst, each with the reading that shows it, then what to check next. Say what could not be read.`, target)
		},
	},
	{
		name: "summary", title: "Sum up what happened", description: "The journal of a period: incidents, traps, what is still open",
		argument: "period", about: "how far back: 12h, 24h, 7d; 24h when left out",
		text: func(period string) string {
			if period == "" {
				period = "24h"
			}
			return fmt.Sprintf(`Sum up what SnmpLens recorded over the last %s.

Read the events of that period, every page of them, the severe ones first (minSeverity major), then the rest. Group what belongs together: one device that went down and came back is one incident with a duration, and a trap repeated is one line with a count. Say what is still open, and what nobody has acknowledged.

Report the incidents still open first, then those that ended, then what repeats. If nothing was recorded, say whether SnmpLens was listening for traps and polling anything: an empty journal is not a quiet network.`, period)
		},
	},
	{
		name: "down_ports", title: "Find the ports that are down", description: "On every granted device: the ports that should be up and are not",
		argument: "group", about: "only the devices of this group",
		text: func(group string) string {
			where := "every granted device"
			if group != "" {
				where = fmt.Sprintf("the devices of the group %q", group)
			}
			return fmt.Sprintf(`Find the ports that should be up and are not, on %s.

Use snmp_survey with ifDescr, ifAlias, ifAdminStatus, ifOperStatus and ifLastChange, where ifAdminStatus is up and ifOperStatus is not up. Read sysUpTime of the same devices, to say how long each port has been down.

An access port nobody is plugged into is down and is no fault: put first the ports with an alias, those that changed lately, and those whose name says uplink or trunk. A table for each device.`, where)
		},
	},
	{
		name: "explain", title: "Explain an OID or a trap", description: "What an object or a notification means, and which module defines it",
		argument: "object", about: "its name or its numeric OID", required: true,
		text: func(object string) string {
			return fmt.Sprintf(`Explain %q to someone who runs a network.

Look it up with mib_describe. If no loaded MIB defines it, find the module that does with mib_find_module and say the person can fetch it in SnmpLens, MIB > Library. For a notification, read its latest events and say what the varbinds of the newest one mean.

Say what it is, when it matters, and what to do about it, in a few lines.`, object)
		},
	},
}

func addPrompts(s *mcp.Server) {
	for _, p := range prompts {
		s.AddPrompt(&mcp.Prompt{
			Name: p.name, Title: p.title, Description: p.description,
			Arguments: []*mcp.PromptArgument{{Name: p.argument, Description: p.about, Required: p.required}},
		}, func(_ context.Context, req *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
			arg := cut(oneLine(strings.TrimSpace(req.Params.Arguments[p.argument])), 200)
			return &mcp.GetPromptResult{Description: p.description, Messages: []*mcp.PromptMessage{
				{Role: "user", Content: &mcp.TextContent{Text: p.text(arg)}},
			}}, nil
		})
	}
}
