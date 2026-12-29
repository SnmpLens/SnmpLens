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

1. Read its device_sheet: what it is, how loaded it is, its memory, its disks, its power. If it does not answer, or answers badly, snmp_diagnose says why.
2. Read what is wrong with it: problems, with around the device. Then with snmp_survey, find the interfaces that are administratively up and operationally down, then those with errors or discards (ifInErrors, ifOutErrors, ifInDiscards, ifOutDiscards not 0).
3. Read what else its kind of device says of its health when its MIB is loaded (ENTITY-SENSOR-MIB, UPS-MIB, the vendor's own).
4. Read its events of the last 7 days, its incidents, for what was already found and how it ended, and the monitoring sessions that poll it.

Report the state in a few lines, then the problems from the worst, each with the reading that shows it, then what to check next. Say what could not be read.`, target)
		},
	},
	{
		name: "unreachable", title: "Find out why something does not answer", description: "A machine, a site or a service that does not answer: where it stops, and why",
		argument: "address", about: "its address, its name or its label", required: true,
		text: func(address string) string {
			return fmt.Sprintf(`Somebody says that %q does not answer. Find out where it stops, with SnmpLens.

1. Ask test_address about it, or tls_check and time_check for one service of it. If the network tests are switched off, or do not reach it, say that the person can allow it in SnmpLens, Settings > Agent, and go on with the rest.
2. If it is a granted device, snmp_diagnose tells whether it is the device, its identifiers or the way there.
3. Find where it is on the network: port_map for the switch and the port, topology around the device next to it, network_path towards it. A port that is down, a link that loses packets or a route that is missing explains more than the machine does.
4. Read the events of the last 7 days about it and about the switch it is on.

Report where it stops first, with what shows it, then why, then what to do. What answers is worth saying too: it says what the fault is not. Say what could not be tested.`, address)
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

Read the events of that period, every page of them, the severe ones first (minSeverity major), then the rest. Group what belongs together: one device that went down and came back is one incident with a duration, and a trap repeated is one line with a count. Say what is still open, and what nobody has acknowledged. Read the incidents too: what somebody sees to already, and what was written of it.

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
		name: "review_network", title: "Review the network", description: "The map of the granted devices: what is wrong, what everything depends on, what to do first",
		argument: "site", about: "only the devices of this site or this group",
		text: func(site string) string {
			where := "the granted devices"
			if site != "" {
				where = fmt.Sprintf("the devices of the site, or else of the group, %q", site)
			}
			return fmt.Sprintf(`Review the network of %s with SnmpLens.

1. Read what is wrong with problems, every page of it, with site or group when only a part is asked about; then once more about traffic alone, for the links that are nearly full or lose packets.
2. Read the first page of topology, for what the network depends on, and the devices and the links of what is wrong.
3. Read the events of the last 7 days of the devices with a severe problem, to say since when and whether it comes back.

Report what is wrong from the worst, each with the devices and the ports, the reading that shows it, since when, and what it does to the people who use the network. Then what the network depends on: the devices and the links with no second way, and what stops with them. Then what to do first, in a short list.

A device that did not answer, a neighbour that is not granted and a layer a device does not give are not faults: say them apart, for what they leave unknown. A link the spanning tree holds closed is a second way kept ready, as it should be.`, where)
		},
	},
	{
		name: "alert", title: "Find out why an alert came, or did not", description: "What the alert rules make of what happened, and where it stopped",
		argument: "about", about: "what it is about: a device, a trap, a time", required: true,
		text: func(about string) string {
			return fmt.Sprintf(`Find out why an alert was sent, or was not, about %q.

1. Find what happened in events. If it is not there, say whether SnmpLens was listening for traps and polling that device: what is not in the journal alerts nobody.
2. Ask alert_rules about that event, by its id: which rule takes it, what each other one lacks, what it waits for, and what became of what was sent.
3. If a reading was to raise it, look at the bounds of the session that polls it.

Say what stopped it, or what sent it, then what to change, and where in SnmpLens that is. The rules and the destinations are the person's to change.`, about)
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
