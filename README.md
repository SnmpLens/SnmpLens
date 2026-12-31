<p align="center">
  <img src="docs/assets/img/SnmpLens.png" alt="SnmpLens" width="128" />
</p>

<h1 align="center">SnmpLens</h1>

<p align="center">
  A modern, cross-platform SNMP MIB browser, MIB editor and monitoring desktop application —
  dashboards drawn from shareable presets, a trap receiver, and alerts routed to syslog, a webhook or email.
  <br />
  One binary written in Go for Windows, macOS and Linux, its window drawn with <a href="https://gioui.org/">Gio</a>.
</p>

<p align="center">
  <a href="https://snmplens.com/"><strong>Website</strong></a>
  &nbsp;·&nbsp;
  <a href="https://snmplens.com/demo.html"><strong>Try it in your browser</strong></a>
  &nbsp;·&nbsp;
  <a href="https://snmplens.com/documentation.html">Documentation</a>
  &nbsp;·&nbsp;
  <a href="https://snmplens.com/download.html">Download</a>
</p>

<p align="center">
  <a href="https://github.com/SnmpLens/SnmpLens/actions/workflows/ci.yml"><img src="https://github.com/SnmpLens/SnmpLens/actions/workflows/ci.yml/badge.svg" alt="CI" /></a>
  <a href="https://github.com/SnmpLens/SnmpLens/releases"><img src="https://img.shields.io/github/v/release/SnmpLens/SnmpLens?include_prereleases" alt="Release" /></a>
  <a href="https://github.com/SnmpLens/SnmpLens/releases"><img src="https://img.shields.io/github/downloads/SnmpLens/SnmpLens/total" alt="Downloads" /></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-MIT-blue.svg" alt="License" /></a>
  <img src="https://img.shields.io/badge/platform-Windows%20%7C%20macOS%20%7C%20Linux-brightgreen" alt="Platform" />
  <img src="https://img.shields.io/badge/SNMPv1%20%7C%20v2c%20%7C%20v3-supported-orange" alt="SNMP Versions" />
</p>

---

## Guides

- [Try it without a device](#try-it-without-a-device) — a simulated server or switch on this machine, in two minutes
- [Credential profiles](#credential-profiles) — named SNMP identifiers, given to targets instead of the defaults
- [Writing a dashboard preset](#writing-a-dashboard-preset) — what to poll on one kind of equipment, and how to draw it
- [Message templates](#message-templates) — the subject and body an alert is sent with
- [Adding MIBs](#adding-mibs) — importing, enabling, diagnosing and editing MIB modules
- [Simulated devices](#simulated-devices) and [custom simulator models](#custom-simulator-models) — the simulator in full
- [Configuration](#configuration) — the settings, and every file SnmpLens writes
- [How SnmpLens compares](#how-snmplens-compares) — against iReasoning, ManageEngine and SnmpB, with sources

The same, with screenshots, is on the [documentation site](https://snmplens.com/documentation.html).

---

## Screenshots

<p align="center">
  <img src="docs/assets/img/native-walk-1200.webp" alt="The interfaces of a simulated Catalyst switch after a walk" width="90%" />
  <br /><em>A walk read by interface on a simulated Catalyst switch: what <code>ifTable</code> and <code>ifXTable</code> say of one of them, a pencil before what can be written</em>
</p>

<table>
  <tr>
    <td width="33%"><img src="docs/assets/img/native-dashboard-1200.webp" alt="A dashboard drawing the front panel of a 24-port switch" width="100%" /><br /><em>A dashboard drawing a switch's front panel, each port coloured by its state</em></td>
    <td width="33%"><img src="docs/assets/img/native-monitor-1200.webp" alt="The Monitor tab, one line per device" width="100%" /><br /><em>The Monitor tab: one line per device, those in trouble first</em></td>
    <td width="33%"><img src="docs/assets/img/native-library-1200.webp" alt="The MIB Library" width="100%" /><br /><em>The MIB Library: every module with its verdict, the index's 23,000 too</em></td>
  </tr>
  <tr>
    <td width="33%"><img src="docs/assets/img/native-write-dark-1200.webp" alt="Changing the state of a port" width="100%" /><br /><em>A value changed where it is read, on that device alone</em></td>
    <td width="33%"><img src="docs/assets/img/native-compare-dark-1200.webp" alt="Two switches compared" width="100%" /><br /><em>Two switches compared, interface by interface</em></td>
    <td width="33%"><img src="docs/assets/img/native-themes-dark-1340.webp" alt="The themes" width="100%" /><br /><em>Thirteen themes, and those you import</em></td>
  </tr>
</table>

<p align="center">
  <img src="docs/assets/img/native-map-light-1200.webp" alt="The network map of 160 simulated devices on four sites" width="90%" />
  <br /><em>The network map: a simulated network of 160 devices, gathered by site, with the VPN tunnels between them</em>
</p>

The window above is the one SnmpLens draws itself, the default since v1.12.0. The pictures below are of the
classic window, a choice away in *Settings › General › Interface*, whose Monitor is still a chart per OID.

<table>
  <tr>
    <td width="50%"><img src="docs/assets/img/dashboard-preset-dark-1200.webp" alt="Dashboard drawn from a preset" width="100%" /><br /><em>A dashboard drawn from a preset: tiles, a chart, a wall of port states and a map of the rack</em></td>
    <td width="50%"><img src="docs/assets/img/dashboard-group-dark-1200.webp" alt="One preset across two switches" width="100%" /><br /><em>One preset drawn across two switches of different sizes</em></td>
  </tr>
  <tr>
    <td width="50%"><img src="docs/assets/img/mib-browser-dark-1200.webp" alt="MIB Browser" width="100%" /><br /><em>The MIB tree, searchable across name, OID, description and syntax</em></td>
    <td width="50%"><img src="docs/assets/img/mib-editor-dark-1200.webp" alt="MIB Editor" width="100%" /><br /><em>The MIB editor, reporting an unknown type and a duplicated OID by line and column</em></td>
  </tr>
  <tr>
    <td width="50%"><img src="docs/assets/img/monitor-charts-dark-1200.webp" alt="Monitoring" width="100%" /><br /><em>Polling sessions charted as values, deltas, rates or latency</em></td>
    <td width="50%"><img src="docs/assets/img/events-journal-dark-1200.webp" alt="Event journal" width="100%" /><br /><em>The event journal — traps, thresholds, reachability, and deliveries that failed</em></td>
  </tr>
  <tr>
    <td width="50%"><img src="docs/assets/img/settings-notifications-dark-1200.webp" alt="Alert routing" width="100%" /><br /><em>Alert routing: destinations, rules and the delivery log</em></td>
    <td width="50%"><img src="docs/assets/img/trap-listener-dark-1200.webp" alt="Trap Listener" width="100%" /><br /><em>Received traps, with the trap OID resolved through your MIBs</em></td>
  </tr>
  <tr>
    <td width="50%"><img src="docs/assets/img/network-discovery-dark-1200.webp" alt="Network Discovery" width="100%" /><br /><em>CIDR discovery, then ping and traceroute without elevated privileges</em></td>
    <td width="50%"><img src="docs/assets/img/history-diff-dark-1200.webp" alt="History and Diff" width="100%" /><br /><em>Two walks of the same device, diffed</em></td>
  </tr>
  <tr>
    <td width="50%"><img src="docs/assets/img/anonymous-mode-dark-1200.webp" alt="Anonymous Mode" width="100%" /><br /><em>Anonymous Mode — addresses and credentials masked for safe screenshots</em></td>
    <td width="50%"><img src="docs/assets/img/mib-library-symbols-dark-1200.webp" alt="MIB Library" width="100%" /><br /><em>The MIB Library searching the sources for <code>temperature</code>, modules found by an object they define</em></td>
  </tr>
  <tr>
    <td width="50%"><img src="docs/assets/img/simulator-dark-1200.webp" alt="Simulated devices" width="100%" /><br /><em>Simulated devices on this machine: a server sending traps, a switch made to misbehave, a UPS</em></td>
    <td width="50%"><img src="docs/assets/img/native-simulated-device-dark-1200.webp" alt="The page of a simulated device" width="100%" /><br /><em>A simulated server living by itself, with a fan stopped and a power supply without the mains</em></td>
  </tr>
  <tr>
    <td width="50%"><img src="docs/assets/img/native-plan-dark-1200.webp" alt="The plan of a network" width="100%" /><br /><em>The plan of a network that is not there yet: what is to come in dashes, what is there already in full</em></td>
    <td width="50%"><img src="docs/assets/img/settings-profile-dark-1200.webp" alt="A credential profile" width="100%" /><br /><em>A credential profile: an SNMPv3 user, the targets given it, and a test</em></td>
  </tr>
</table>

---

## How SnmpLens compares

The three desktop tools most people reach for before this one. Every cell about another product
is taken from that product's own page and dated, because a table like this stops being true
quietly — it is generated from [`tools/comparison.json`](tools/comparison.json) so that this
copy and [the one on the site](https://snmplens.com/comparison.html) cannot disagree.

<!-- comparison:start -->
<!-- Generated by tools/comparison.mjs from tools/comparison.json — do not edit by hand. -->

| | **SnmpLens** | **iReasoning MIB Browser** | **ManageEngine MIB Browser** | **SnmpB** |
| --- | --- | --- | --- | --- |
| **Licence** | MIT, open source | Proprietary | Proprietary | GPLv2, open source |
| **Price** | Free | Free / $495 / $895 | Free | Free |
| **The free version may be used at work** | Yes | No — private use only | Yes | Yes |
| **Windows / macOS / Linux** | All three | All three | Windows and Linux | All three, and BSD |
| **SNMPv3 in the version you can use for free** | Yes | No — Professional and above | Yes | Yes |
| **MIB modules the free version loads** | No limit | 10 | No stated limit | No stated limit |
| **Trap receiver** | Yes | Yes | Yes | Yes |
| **MIB editor** | Yes, with diagnostics | Not listed | Not listed | Yes |
| **Monitoring that continues with the window closed** | Yes | Enterprise | Not listed | Not listed |
| **Alerts routed to syslog, a webhook or email** | All three | Email (Pro) | Email | Not listed |
| **Device simulator for testing without hardware** | Built in, 36 models, cabled to each other | Separate product | Not listed | Not listed |
| **Source code available** | Yes, MIT | No | No | Yes, GPLv2 |
| **Latest release the project itself dates** | v1.20.0, December 2026 | Not dated on the product page | Not dated on the product page | 0.9, June 2019 |

Every cell about another product is what that product's own documentation stated on **2026-10-13**:
[ireasoning.com](https://www.ireasoning.com/mibbrowser.shtml), [manageengine.com](https://www.manageengine.com/products/mibbrowser-free-tool/), [sourceforge.net](https://sourceforge.net/projects/snmpb/). "Not listed" means their feature list does not mention it — a fact about their
documentation, not a claim about their software. The long form, with what each of them is better
at, is on [the comparison page](https://snmplens.com/comparison.html).
<!-- comparison:end -->

---

## Features

### SNMP Operations

- **GET / SET / GETNEXT / GETBULK / WALK** with concurrent multi-target execution
- **Conceptual tables** — a walk is pivoted into columns and split by INDEX following RFC 2578 §7.7, so `tcpConnTable` reads as four index fields instead of one opaque sub-OID, name-keyed tables show names, and rows sort numerically. Sortable, filterable, exportable to CSV
- **A walk read by instance** — an interface, a sensor or a disk by the name the device gives it, with what `ifTable`, `ifXTable` and the others say of it together; several ticked show only what differs. In the native window
- **Values changed where they are read** — a pencil before what can be written, a small panel for the new value, sent to that device alone, and a refusal said in plain words. In the native window
- **Isolated targets** — right-click one target or a few among hundreds, and what you ask by hand goes to them alone, while monitoring, traps and the map go on. In the native window
- **Row creation and deletion** on tables that define a `RowStatus` column, written as one atomic SET so the agent never sees a half-built row
- **Smart Value Formatting** — TimeTicks as a readable duration (e.g. `127d 3h 46m`), enumerations as `ethernetCsmacd(6)`, large numbers with thousand separators
- **Several OIDs in one GET** — one request, so the values are of one instant. *Add to the GET* is in the menus of the MIB tree, the results and the tables. In the native window
- **Automatic refresh** — a GET or a table read again every 5, 10, 30 or 60 seconds, in place, with what changed marked. In the native window
- **Walks as files** — save a walk as `.snmprec`, open it again later, or open what `snmpwalk -On` printed: names and tables as for a live one, with no device asked. In the native window
- **Progress, and a real Stop** — what each device is doing, and a stop for one device or all of them. A walk that was stopped or failed keeps what it read and goes on from there. A timeout per operation, and a longest time for a walk. In the native window
- **Result Filtering** — regex-capable filter bar on WALK/GETBULK results to search across OIDs, names, types, and values
- **One-click Copy** — copy any OID, value, or target to clipboard with a single click
- **Device Comparison** — side-by-side multi-target comparison with delta and percentage differences. In the native window the devices of a walk are ticked and compared interface by interface, by name, even between two makers
- **Double-click GET** — double-click any MIB tree node to instantly perform a GET operation
- **SNMPv3 Full Support** — authentication (MD5, SHA, SHA-256, SHA-512) and privacy (DES, AES, AES-256)
- **IPv6** — targets, the trap listener and traceroute, including link-local addresses with a zone
- **SNMP Debug** — live packet inspection, with community strings and passphrases scrubbed from the log

### Dashboards & Presets (`Ctrl + 8`)

- **Made in the window** — start from an empty page or a preset, add a widget from an object of the MIBs with the device's own values shown, then move, resize, duplicate and undo. One dashboard can hold several devices, and one made for a device can be saved as a preset. In the native window
- **Thirteen kinds of widget** — latest value, per-second rate, chart, state, grid of states (a switch's port panel), gauge, ranking, table, timeline of states, availability against a goal, the device's events, text, and a **map**. The classic window draws six of them
- **Options on each widget** — size, a period from 5 minutes to 30 days, how a chart is drawn, the order, the colour of each state, and two limits: one that only colours, one that can alert. In the native window
- **Computed values** — a formula over what the device answers, such as a port's traffic in percent of its speed or how full a disk is, drawn and held to a limit like any reading
- **Presets** — small JSON files describing what to poll on one kind of equipment and how to draw it. Meant to be shared: a preset picks from a fixed vocabulary of widgets and cannot carry anything that executes
- **Preset library** — *Monitor → Models*, where a preset is called a model: import a file, see what it reads and its limits, change them. A preset with problems is kept and listed with them, and cannot be bound until they are fixed
- **Cost stated before binding** — OIDs, cadence, requests and values a day, how many readings carry a threshold and how many of those can raise an alert
- **Device detection** — asks an equipment what it is and which objects it has, and puts the presets written for it first
- **Discovery at bind time** — a widget can name a column to walk instead of listing its instances, so one preset fits a 24-port switch and a 48-port chassis, with every port named the way the equipment names it. It can keep the Ethernet ports alone, and read a processor wherever each make keeps it
- **Layout** — widgets placed on a twelve-column grid, collapsing to one column on a narrow window
- **Thresholds carried by the preset** — materialised into the monitoring session when it is bound, and editable afterwards like any other
- **Maps** — boxes, lines, labels and dots bound to OIDs and coloured by what each reading is doing, drawn over a picture of your rack or site. Backgrounds are yours: PNG, JPEG or GIF, checked by decoding them; SVG is deliberately refused
- **Several equipments on one dashboard** — one monitoring session per equipment, drawn together as a group
- **A snapshot, not a link** — editing or deleting a preset never changes a device already watched with it; the page of the models says what a change comes to and gives it to them when you ask
- **Thirty-six presets included** — switches, the power their ports give, Cisco Nexus pairs, Brocade Fibre Channel switches, routers, servers, VMware ESXi hosts, FortiGate, Palo Alto and pfSense firewalls, F5 load balancers, Synology, QNAP and TrueNAS NAS, UPSs, rack PDUs, printers, UniFi access points, Cisco wireless controllers, Axis cameras, Dell iDRAC, HPE iLO, Meinberg time servers and environment probes, with simpler ones to learn from and a tour of every widget

### Simulator

- **Simulated devices on this machine** — SNMP agents on loopback addresses, answering v1, v2c and v3 (the whole USM) from thirty-six models: Linux and Windows servers, a VMware ESXi host, an iDRAC, an HPE server's iLO, Catalyst access and core switches, stacks of Catalyst and of Juniper EX switches, two Aruba, a Huawei and a TP-Link switch, a Cisco Nexus of a pair, a Brocade Fibre Channel switch, a router, a MikroTik, FortiGate, pfSense and Palo Alto firewalls, a UniFi access point, a Cisco wireless controller, a desk phone, Synology, QNAP and TrueNAS NAS, an F5 load balancer, APC and Eaton UPSs, a rack PDU, two printers, a camera, a time server and an environment probe
- **Settings and breakdowns, live** — the page of a device sets its temperatures, fans, disks and power supplies while it runs, and breaks it down: a fan stops, the processors heat up, the notifications leave. Make breakdowns of your own without writing a file, or write the whole device as one
- **Devices that live by themselves** — tick **Autopilot** and the traffic goes with the office hours, the temperatures with the day and the night, the fans after the processors, the battery with its load; breakdowns may come by themselves and bring others. Give any value one of twelve shapes, and see why each thing changed. One box does it for a whole simulated network
- **A whole agent's walk** — IF-MIB, IP, TCP, UDP, ENTITY, BRIDGE, LLDP, HOST-RESOURCES, UCD and each vendor's own MIBs, agreeing with each other, with counters that move and wrap
- **Notifications** — traps and INFORMs in every version, to SnmpLens or anywhere on the network: at boot, on a refused request, on a schedule, or on demand
- **Writable** — a write community, or SNMPv3 users allowed to SET; `RowStatus` rows created and destroyed as the loaded MIBs describe them
- **Faults** — latency, loss, a device that goes silent, `genErr` or `tooBig`, and counters running up to 1000× faster
- **Shaped data** — a model's size (ports, disks, outlets, processors), values of its own OID by OID, and a live preview of what it answers
- **A whole network in one press** — 25 to 500 devices on up to 12 sites: routers, switches, access points, telephones, servers, printers and UPSs, cabled, on subnets of their own, among the targets and with their map. VPN tunnels, breakdowns and notifications if you want them. In the native window
- **Devices cabled to each other** — port to port: each names the other in LLDP and CDP, switches learn what is behind each cable, and the Catalyst 9300 core routes the bench's VLANs, so the network map and the port map can be tried without hardware
- **Your own models** — a JSON file, a package carrying recorded walks, or a real device recorded from SnmpLens
- **A bench as a file** — devices exported with or without their passwords, and imported on another machine

### AI agents

- **An MCP server** — `SnmpLens mcp` lets Claude Code, Claude Desktop, Codex, Gemini CLI or any MCP client read the devices you grant it, the MIBs, the journal and its incidents, the monitoring sessions and their models, the network map with its layers, the plans, the repeated discoveries and the simulated devices, follow a path, and list everything that is wrong in one call. Off until you allow it, and connected in one click from *Settings → Agent*
- **Assistant** (`Ctrl + I`) — a panel that runs the Claude Code installed on your computer with SnmpLens's tools and none of its own. Ask it about a trap, a result, a MIB or a device of the map. It is told what is on your screen, which you can read and leave out
- **Proposals** — a MIB correction, a dashboard, devices to watch, an incident, a plan, a view of the map, something of the simulator, or values to write to a device: shown as a card, applied only when you press its button. An agent connected from outside makes them too, if you let it

### MIB Browser

- **Hierarchical Tree** navigation with collapsible nodes, in one piece or divided by MIB module
- **Global Search** across name, OID, description, and syntax
- **Filter Chips** for dynamic filtering
- **Favorites** — bookmark frequently used OIDs
- **Node Details** panel with full OID metadata (syntax, access, status, units, parent, defining modules, INDEX membership, description)
- **Custom MIBs** — load your own MIB files from a persistent directory, and switch any module off
- **Import** — MIB files, or a ZIP archive holding any number of them, from the MIB Library or *Settings → MIBs*. A module is stored once, whatever the releases and duplicates of it, and a report says what was kept
- **Why a MIB did not load** — the stage it reached, the line and column with an excerpt, the imports that could not be satisfied and the symbols each was needed for, and a plain answer for the files people download by mistake (an HTML page, a PDF, a zip, UTF-16)
- **Folders loaded where they are** — any folder of your own, with every folder under it, and on Linux net-snmp's, offered when it holds MIBs

### MIB Library (`Ctrl + 7`)

- **Every module in one list** — the ones you have, and the 23,000 an index of four public collections knows (Cisco's,
  netdisco's, LibreNMS's and pysnmp's), each in one state: loaded, loaded with errors, failed, switched off, built
  in, missing, or only in a source
- **Search by name, OID or object** — a dotted OID finds the modules on its path; a word finds the modules named after
  it, then the modules that define an object by that name, with the object and its OID on the row
- **Which module defines this OID?** — offered on a walk's row the loaded MIBs cannot name past its parent: fetch one of
  the modules that define it and the row is named
- **Fetched with what it imports** — from the commit the index names, every import your library lacks with it, each file
  held to its size and SHA-256 before it is imported, and nothing imported when one file fails
- **Dependencies drawn** — what a module imports and what imports it, as a diagram
- **A signed index** — SnmpLens carries one and checks it against its key; a newer one, and the object names of each
  source, are downloaded when you ask

### MIB Editor (the MIB tab's second view)

- **Syntax highlighting**, find and replace (`Ctrl + F`), undo and redo grouped by edit rather than by keystroke
- **Three kinds of checking** — syntax errors with line and column as you type, whether the module loads, and a semantic pass on a pause that catches what loading does not: unknown types, duplicate OIDs, unresolved parents, missing modules in `FROM`, undefined `INDEX` objects
- **Fix imports** — works out which symbol comes from which module and edits the IMPORTS clause as text, so comments and alignment survive
- **Outline** — every definition in the file with its kind, syntax, access and status, filterable, and still there above a syntax error
- **Context menu in the text** (right-click or `Shift + F10`, in the native window) — go to a definition (`F12`), in the file or in the module that defines it; copy an object's OID, show it in the MIB tree, GET or WALK it; fix or mute the problem under the pointer; highlight a name wherever it is written; comment or uncomment lines (`Ctrl + /`)
- **Safe to use on standard MIBs** — bundled MIBs are backed up before they are overwritten, can be restored to the shipped version, and the tree is health-checked after a reload. Unsaved work survives closing the window

### Monitoring

- **One line a device** — its state, the worst of what is read of it in words, and its last hour. What is wrong comes first, the rest is grouped by site, group or kind of device. A device opens beside the list, with its ports, disks and figures. In the native window
- **Watch…** — choose devices by site, by group or one at a time: SnmpLens asks each what it is and proposes the model that fits, with what it reads and what it costs. Or watch one object, tried on a device first. In the native window
- **Models** — what is worth watching on each kind of device, and within what limits. Change one, see which devices would follow and what would be in alert, then apply it; a limit given to one device stays. In the native window
- **The next devices by themselves** — a model can be given to the devices added from now on, by you or by a repeated discovery. In the native window
- **The same list by what is watched** — every disk of every device, the fullest first, compared in one chart. In the native window
- **Real-time OID Polling** with interactive charts: zoom, pan, full screen, CSV and PNG
- **Multiple View Modes** — raw values, delta, rate (per-second), and latency. Counter wraps are corrected, and rates derived from the time that actually elapsed
- **Threshold Alerts** — a minimum, a maximum and how long it must be breached for, or the states that are wrong. A value oscillating around its threshold is one alert, not forty; a device that stops answering is its own kind of alert
- **Computed values** — a percentage of a total, bits per second, a sum, a difference or your own formula, stored, charted and held to a threshold like a reading. Added in the native window
- **Runs in the background** — the poll clock lives in the Go backend, so sessions, thresholds and alerts keep running with the window closed. Tray icon, start at login (per-user, never asks for elevation), and sessions resumed at startup
- **Runs as a system service** — from boot, with nobody signed in: a Windows service under its own virtual account, or a systemd unit with only the right to bind port 162. Installed from *Settings → Background* or by the installer, it takes over the window's sessions, destinations, trap users and history, and the window drives it while it runs; removing it brings them back. `SnmpLens --headless` runs the same supervision in a terminal or under any service manager
- **Overload guardrail** — when a round no longer fits inside its cadence, the session widens its own period and says so, instead of polling the device flat out. *Keep my cadence* overrides it
- **Session Management** — create, pause, resume, and delete monitoring sessions
- **Historical Data** — SQLite storage for long-term trending with time-range queries

### Events & Alert Routing (`Ctrl + 6`)

- **Event journal** — traps, threshold episodes opened and resolved, devices that stopped answering, deliveries that failed. Filterable and exportable
- **Incidents** — put a few events together, give the case a name, write what you try, and resolve it when it is over. While it is open, the next events of the same kind come into it by themselves; it keeps its own copy of them, and gives a report as text. In a team, it can be given to somebody. In the native window
- **Routing rules** — match on category, severity, source and OID prefix, with priorities, a "stop here" flag and quiet hours in your own timezone
- **Fewer messages** — a rule can wait before alerting, so what ends by itself is never sent, and gather its alerts in one message, by device, by kind of alert or all together, sent sooner once it holds so many. Set up in the native window
- **Try the rules** — give an example or an event of the journal: which rules take it, why the others do not, and the message each destination would get. Nothing leaves unless you press *Send a test*, and every test says it is one. In the native window
- **Destinations** — syslog (UDP, TCP, or TLS per RFC 5425, with mutual TLS), webhook (bearer token, custom headers), email (implicit TLS or STARTTLS), and another manager as an SNMP trap. The first three accept a CA certificate, so an internal collector can be trusted without turning verification off
- **Message templates** — per destination, over a fixed list of variables. A webhook can send its own JSON — which is how you talk to Slack, Teams or Alertmanager — with a preview rendered by the same code that sends it
- **Trap forwarding** — the traps a rule lets through are sent on to another manager in SNMPv1, v2c or v3, as traps or acknowledged INFORMs, with the values they came with and the address of the device they are from. Never back to where they came from, and the same trap once a minute at most, so two managers may forward to each other. Set up in the native window
- **A program of yours** — run for an alert with a time limit, the alert given to it as JSON and environment variables, never in the command line. As a system service, SnmpLens runs only what an administrator put in its programs folder. Set up in the native window, not in the Flatpak
- **Durable outbox** — deliveries survive a closed window or an unreachable relay, with retries and backoff. A delivery log shows what was sent, what is waiting, and what was given up on, with a retry button

### Trap Management

- **Trap Listener** — receive SNMPv1/v2c/v3 traps and acknowledged INFORMs on a configurable port
- **Built for storms** — an 8 MiB receive buffer; measured with no loss at 2000 traps per second sustained
- **Trap Sender** — send traps, or INFORMs to check a receiver acknowledges them (refused on v1, which has no such PDU)
- **Native OS Notifications** — Windows toast / macOS / Linux notifications with MIB-resolved trap names
- **Filtering & Export** — filter received traps and export to CSV

### Network Tools

In the native window, the *Network* tab drops the list of all of them, sorted by what they are for. Type an address in it and press Enter to have everything tested at once: its name, the ping, the way there, its open ports, certificates, SNMP, time and DNS, a line each, each line opening its tool with what was found.

- **CIDR Discovery** — scan IP ranges for SNMP-responsive devices. In the native window, one scan tries the default identifiers and every credential profile you tick, says which one each device answered to, and adds it to the targets with it; a community is sent only where no SNMPv3 user was accepted. A discovery can be repeated by itself, every few hours or at a time of the day or week: the new devices are added, or wait for your approval, and an event says so
- **IP scanner** — every host that answers on a range, whether or not it speaks SNMP: an echo request and a TCP connection to the ports you choose, then its name by reverse DNS, its MAC address, the round trip and TTL, and the ports open, with what answers behind each one (SSH version, web page title, certificate). A machine without a DNS name is asked for its own, and a scan is compared with the ones before it: what came, what went, which port opened. Prefixes, spans (`10.0.0.10-50`) and lists, IPv4 or IPv6, up to 65 536 addresses; add what it found to the targets or export it to CSV. In the native window
- **Network map** — your devices and what LLDP and CDP say of their neighbours, kept from one session to the next, each device coloured by whether it answers and has open alerts. A device without LLDP is placed where a switch has learnt its MAC address
  - *Groups and maps* — by network, site, floor, room, rack, VLAN, switch or role; a group folds into one bubble, and a site, a floor or what is behind a switch opens as a map of its own
  - *Layers* — VPN tunnels, cabling, VLANs, spanning tree, routing, services, and everything plugged into the switches. Each is off until you switch it on
  - *Questions* — traffic on the links, weak points, and the path from a device to an address through the routing tables
  - *Plans* — draw a network that is not there yet: devices to come, cables with their ports, the targets you already have. Begin with a blank sheet, a copy of a map or a list from a spreadsheet; once the devices are installed, make targets of those you choose. Nothing on a plan is asked or watched
  - *Export* — PNG, SVG, draw.io or CSV, and the map in a window of its own. All of this is in the native window; the classic one draws a map when asked, up to three hops and 64 devices, and exports it to SVG
- **Traffic, routes and VPN** — the use of each port of a device in percent of its speed, with its errors; routing tables of up to 100,000 routes, and the route an address takes; the IPsec tunnels of Cisco and FortiGate devices. In the native window
- **Clocks** — what time each device says it is, how far that is from your computer or from your own time server, and which one it follows. Your own time servers can be asked every few minutes, with an alert when one gives no time or when your computer's clock is off. In the native window
- **Port map** — what is plugged into which port of a switch: MAC addresses from BRIDGE-MIB or Q-BRIDGE-MIB (Cisco read VLAN by VLAN), IP addresses from ARP caches, names by reverse DNS, LLDP and CDP neighbours, uplinks marked. Filter by port, MAC (in any notation), IP or name, and export to CSV
- **Ping** — cross-platform, no elevated privileges required (pure Go). In the native window, each echo is listed as it is answered or lost, a set number of times or until stopped, with the interval, the timeout, the size and, on Linux, don't-fragment for MTU tests; or TCP connections timed to a port, for a host whose firewall drops ICMP. A chart of the round trips, and a search for the largest packet that goes through
- **Traceroute** — hop-by-hop route tracing, over IPv4 or IPv6. In the native window the way is followed until you stop it, as `mtr` does, over ICMP, UDP or TCP: the loss and the delay of each step, where a loss really begins, the changes of route, and where large packets disappear. Windows allows ICMP alone
- **SNMP diagnostic** — why a device does not answer: a closed port, a refused community, an unknown SNMPv3 user, a wrong password or level, a clock out of step; then its response time and the largest answer it can give, with the settings to use. In the native window
- **Device sheet** — one page about one device: what it is, its processors, memory and disks, its interfaces with their traffic, its processes and installed software, each when the device gives it. Tick a disk or the memory to have it watched and alerted on; export any of it to CSV. In the native window
- **DNS lookup** — the records with their TTL and the server that answered; every usual type at once, several servers compared, the way down from the root, DNSSEC checked here, DNS over TLS and HTTPS, and what a server of yours should not do (open resolver, zone transfer). In the native window
- **TLS and certificates** — what is wrong with a server's certificate and until when it is good, then the versions, ciphers and groups it accepts, old ones included. Web, mail, LDAP, FTP, PostgreSQL and Remote Desktop. In the native window
- **RADIUS test** — one account tried on a server by PAP, CHAP, MS-CHAPv2, PEAP, EAP-TTLS or EAP-TLS, over UDP or RadSec: the verdict, the VLAN and the attributes given, and the certificate shown, before any password is sent. In the native window
- **DHCP servers** — who hands out addresses on this network, what each one gives, and any that is not one of yours. In the native window; on Linux it needs a right that desktops do not give, which is said
- **Syslog test** — send test lines to a collector over UDP, TCP or TLS to see what it takes, or listen here to read what a device sends and what is wrong with it. In the native window
- **Wake-on-LAN and a subnet calculator** — a wake-up packet on every network of this computer, with a list of machines; the range, the masks and the division of an IPv4 or IPv6 network. In the native window
- **NTP and NTS analyser** — a time server asked in versions 1 to 4, with an MD5, SHA or AES-CMAC key or none: its offset, delay and jitter, where it has its time from, whether it really checks the key, and what it tells strangers. NTS: the certificate, the key exchange, and what the server does with a forged request. A load test for a server of your own, at a fixed rate or climbing until it loses answers, and a listening mode where SnmpLens answers as a time server to try clients with. In the native window

### Query History

- Full operation history with timestamps and results
- **Diff Comparison** — side-by-side diff between any two query results
- **Saved Queries** — bookmark and re-run frequent queries

### Target Management

- Multiple targets with comma or newline separation
- **A window for them** — groups, states and sites on the left, a table to search and sort, and the target you open on the right. Change the group, identifiers, location or dashboard of several at once. In the native window
- **Locations** — site, building, floor, room, rack and position, used to group devices on the network map
- **Asset ID** — what your own asset register calls the device: a column to sort and search, found on the network map too, and saved with the list of targets as CSV
- **Adding with detection** — paste addresses or open a file: each device is asked who it is, and its name, the identifiers it accepts and a dashboard are proposed
- **Target Groups** for organizing devices
- **Columns of the target list** — the type of each device and the day it was added, then vendor, model, last answer, response time, open alerts and more, as you choose. In the native window
- **Labels** — a device's label appears in operations, traps, history and events, with the address on hover
- **Per-target Overrides** — custom SNMP version, community, port per device
- **Credential profiles** — named communities and SNMPv3 users, each with its version, given to targets instead of the defaults — see [the guide](#credential-profiles)
- **Connection Testing** — verify reachability before operations
- **Bind a model** — choose one when you add an equipment, or later

### Anonymous Mode

- **One-click privacy** — hide all sensitive data for safe screenshots and demos
- **Stable aliases** — IPs become `Device-1`, `Device-2`, etc. (consistent within a session)
- **Comprehensive masking** — covers IP addresses, community strings, SNMPv3 credentials, hostnames, device descriptions, trap sources, debug logs
- **Quick toggle** — `Ctrl+Shift+A` or the checkbox in *Settings → General*
- **Visual indicator** — pulsing `ANON` badge in the tab bar when active
- **Non-persistent** — automatically disabled on restart to prevent accidental data hiding

### Documentation

- **In SnmpLens** (`F1`, or the question mark in the header) — the pages of the site in a window of their own, open on the place you are at, without Internet access. In the native window
- **Search** — a question in any of the five languages, an error pasted whole, a setting or an object of the loaded MIBs. The pages themselves are in English
- **Links that open the place they speak of**, filled in, and start nothing

### A team's server

- **One SnmpLens for several people** — `snmplens server` watches the network day and night and keeps the targets, their SNMP identifiers, the maps, the dashboards, the events and the history. Each person works from their own window, over TLS 1.3. In the native window
- **The server asks the devices** — a window names a target and gets the answer: no community and no passphrase ever reaches it, and only the server needs a route to the devices
- **Accounts and roles** — read, operate or administer, targets by group, and writing to a device given person by person. A second factor by a code or a security key
- **Your directory or your browser sign-in** — Active Directory, LDAP, or OpenID Connect (Keycloak, Entra ID, Google), with roles given by groups
- **A log and a record** — what the server does, in journald, in Docker or in a syslog collector; and who did what, kept for two years
- **One command to install** — a systemd service on Linux, or Docker Compose with PostgreSQL; SQLite otherwise, nothing else needed
- **One command to update** — `snmplens server update`, with or without Internet access. It puts the version before back if the new one does not answer, and each window then takes its update from the server

[How it works, what protects it and what it was tested with](https://snmplens.com/team-server.html).

### Security

- **Credentials held by the operating system** — the community string and SNMPv3 passphrases are sealed with a key kept by DPAPI on Windows, the Keychain on macOS, or a protected file on Linux, rather than stored beside the ciphertext
- **Signed updates** — an Ed25519-signed checksum manifest, bound to its release tag, verified before anything is applied; build provenance is attested
- **Content from the network is escaped** for every protocol it is written into — SMTP, mail headers, the syslog header — and exported CSV neutralises cells that a spreadsheet would run as a formula
- **Presets cannot execute anything** — a fixed widget and shape vocabulary, numeric OIDs only, no SVG, and map backgrounds named rather than carried

See the [security policy](SECURITY.md) for how to report a vulnerability.

### Backup & Restore

- **One file for the whole configuration** — targets, groups, credential profiles and settings; alert destinations and routes; monitoring sessions; presets and map backgrounds; simulated devices and models; background mode; optionally the MIBs you added. Never the history
- **Secrets under your passphrase** — communities, SNMPv3 passphrases and tokens are encrypted with a passphrase you choose (Argon2id and AES-256-GCM); without it, everything else still restores
- **Nothing is deleted** — a restore adds, or replaces what is the same item; a monitoring session that already exists keeps its history
- **Undo** — the configuration as it was is backed up automatically before every restore, and the last five are one click away

### UI / UX

- **A window SnmpLens draws itself** — the default, drawn in Go with [Gio](https://gioui.org/), with the same pages,
  shortcuts and documents as the classic one. The classic window, drawn in a webview, is a choice away in
  *Settings › General › Interface* and opens at the next start; `SnmpLens webview` opens it once. **v1.21 is the last
  version that has it**, and says so each time that window opens. Whatever keeps you on it is worth
  [an issue](https://github.com/SnmpLens/SnmpLens/issues/new?template=native-window.yml) before then.
- **Themes** — dark, light or as the system is. In the native window thirteen of them, one with high contrast, others imported from a file or written by you, a size for the text and a density for the lists
- **Native Desktop Notifications** — configurable per feature (traps, monitoring alerts)
- **5 Languages** — English, French, German, Spanish, Chinese (auto-detected)
- **Resizable Panels** — adjustable MIB browser width (persisted)
- **Keyboard Shortcuts** — see table below
- **Browser demo** — the application itself, compiled to WebAssembly, on a bench of simulated devices, at
  [snmplens.com/demo.html](https://snmplens.com/demo.html). What you change there is kept in that browser until *Start over*

---

## Keyboard Shortcuts

| Shortcut           | Action                                  |
| ------------------ | --------------------------------------- |
| `Ctrl + 1`         | Operations tab                          |
| `Ctrl + 2`         | Traps tab                               |
| `Ctrl + 3`         | History tab                             |
| `Ctrl + 4`         | Monitor tab                             |
| `Ctrl + 5`         | Network / Discovery tab                 |
| `Ctrl + 6`         | Events tab                              |
| `Ctrl + 7`         | MIB tab: the Library and the Editor     |
| `Ctrl + 8`         | Dashboard tab                           |
| `Ctrl + I`         | The Assistant                           |
| `F8`               | The next problem on the network map     |
| `Ctrl + ,`         | Open Settings                           |
| `Ctrl + B`         | Show or hide the MIB panel              |
| `Ctrl + Shift + A` | Toggle Anonymous Mode                   |
| `Ctrl + F`         | Find and replace, in the MIB editor     |
| `F5`               | Reload MIB files                        |
| `Esc`              | Close the open dialog                   |

On macOS these use the Control key, not Command — except find and replace in the MIB editor, which accepts either.

---

## Tech Stack

| Layer    | Technology                                                                 |
| -------- | -------------------------------------------------------------------------- |
| Window   | [Gio](https://gioui.org/), drawn in Go; the classic window in [Wails v2](https://wails.io/) — both in one binary |
| Backend  | Go 1.26 — [gosnmp](https://github.com/gosnmp/gosnmp), [gomib](https://github.com/gosnmp/gomib), [SQLite](https://pkg.go.dev/modernc.org/sqlite), [pro-bing](https://github.com/prometheus-community/pro-bing) |
| Classic window | [Svelte 5](https://svelte.dev/) + [Vite 8](https://vitejs.dev/), charts by [Chart.js](https://www.chartjs.org/), MIB editor by [CodeMirror 6](https://codemirror.net/) |
| MIB editor (native window) | [gvcode](https://github.com/oligo/gvcode), patched (`third_party/gvcode`) |
| i18n     | One set of locale files for both windows (en, fr, de, es, zh)              |
| Browser demo | The same Go, compiled to WebAssembly, over SQLite's own WebAssembly build |
| Database | SQLite (embedded, WAL mode)                                                |
| Credentials | Key held by DPAPI (Windows), the Keychain (macOS) or a protected file (Linux) |

---

## Build

### Prerequisites

| Requirement | Version |
| ----------- | ------- |
| [Go](https://go.dev/) | 1.26+ |
| [Node.js](https://nodejs.org/) | 20.19+ or 22.12+ (what Vite 8 requires) |
| [Wails CLI](https://wails.io/docs/gettingstarted/installation) | v2 |

**Linux only** — install the libraries of the window SnmpLens draws itself, the default, and the GTK and WebKit
development libraries of the classic one (`SnmpLens webview`):

```bash
sudo apt-get install -y libgtk-3-dev libwebkit2gtk-4.1-dev pkg-config \
  libwayland-dev libegl-dev libvulkan-dev libxkbcommon-x11-dev libx11-xcb-dev libxcursor-dev libxfixes-dev
```

### Development

```bash
wails dev
```

Starts a hot-reload development server with live frontend updates.

### Production

```bash
wails build
```

The compiled binary is output to `build/bin/`, with both windows in it.

```bash
go build -tags nowebview .
```

Builds the executable without Wails, WebKit or the Svelte interface: it opens the window SnmpLens draws, whatever it
is asked. On Linux it needs Gio's libraries above and not GTK's or WebKit's; `-tags nowebview,nox11` leaves X11 out
and runs on Wayland alone.

### Platform-Specific Builds

```bash
wails build -platform windows/amd64          # Windows
wails build -platform linux/amd64 -tags webkit2_41   # Linux
wails build -platform darwin/universal       # macOS (Intel + Apple Silicon)
```

---

## Auto-Update

SnmpLens updates itself from GitHub Releases. On startup (and via **Settings → General → Updates → Check now**) it queries the latest release and, if a newer version exists, shows a banner with the release notes.

**Applying an update** depends on how the app was installed:

| Platform / install | Action |
| --- | --- |
| Windows (installer) | downloads and runs `SnmpLens-windows-amd64-setup.exe`, then relaunches |
| Windows / Linux (portable binary) | replaces the running executable in place, then relaunches |
| Linux `.deb`, `.rpm` and Flatpak | downloads the package, checks it, and gives the command that installs it |
| macOS | downloads the disk image, checks it, and opens it |
| winget, Scoop, Chocolatey, Homebrew, AUR | says which command of that program updates it |

The classic window opens the download in the browser where the package is not installed by SnmpLens itself.

**Without Internet access**, bring in one file, `SnmpLens-offline.tar.gz`, from the [latest release](https://github.com/SnmpLens/SnmpLens/releases/latest). It holds the packages of every system, the server and its Docker image, signed like the rest. *Settings → General → From a file…* takes it on one computer, and `snmplens server update FILE` on a server, which then updates its windows. [Updating SnmpLens](https://snmplens.com/update.html) says all of it, going back included.

The running version is embedded at build time via ldflags; local (`wails build`) builds report `dev`, which disables the update check.

### Release integrity & authenticity

Every release includes `SnmpLens-checksums.txt` (SHA-256 of all assets) and its Ed25519 signature `SnmpLens-checksums.txt.sig`. Before applying an update the app verifies the signature against the public key embedded in `pkg/updater/verify.go`, then verifies the asset's SHA-256 against the now-authenticated manifest — the "signed manifest" model Linux package repositories use.

- **Signing is mandatory.** The release workflow fails when the key is missing, rather than publishing a release every installed copy would refuse.
- **The manifest names its tag** on its first line (`version v1.2.3`), so an older signed manifest cannot be replayed to install a previous, possibly vulnerable, release.
- **Build provenance is attested**, and can be checked without trusting this repository:

  ```bash
  gh attestation verify SnmpLens-windows-amd64.exe --repo SnmpLens/SnmpLens
  ```

**Rotating the signing key:**

```bash
go run ./tools/updatersign keygen
```

1. Add the printed **public key** to `pkg/updater/verify.go` (`updaterPublicKeys`).
2. Store the printed **private key** as the `UPDATER_PRIVATE_KEY` secret of the `release` environment (*Settings → Environments → release*). That environment should carry a protection rule — a required reviewer or a tag policy — so a run has to be admitted before the key is handed to it.

**Rotating the key** takes two releases, because a copy already installed trusts only the keys embedded in the binary it is running:

1. Add the new key to `updaterPublicKeys` beside the current one, and publish that release **signed with the old key** — every copy can verify it, and from then on trusts both.
2. Wait for it to be adopted. Nothing but time provides that, and it is the whole safety of the operation.
3. Point `UPDATER_PRIVATE_KEY` at the new key. Copies that installed step 1 accept it; copies that skipped it cannot update again and have to be reinstalled by hand.
4. Later, drop the retired key from the list — every key in it may install software on someone's machine, so one stays only while there are copies that trust nothing else.

---

## Architecture

```
SnmpLens
├── main.go                     # Entry point: the embedded files, then the window settings choose
├── internal/app/               # The application both windows run, one file per feature
├── internal/native/            # The window SnmpLens draws, with Gio: kit/ (components), i18n/, icon/
├── internal/webview/           # The classic window: Wails, its options, the GTK calls
├── internal/demo/              # The browser demo's bench, made through the application's own calls
├── internal/engine/            # The supervision: polling, thresholds, traps, journal, notifications
├── internal/remote/            # A window driving an engine in another process (the service)
├── internal/sysvc/             # The system service: Windows service, systemd unit
├── internal/headless/ cli/     # Running with no window; the command line
├── pkg/
│   ├── snmp/                   # SNMP client: operations, walks, traps and informs, discovery
│   ├── simulator/              # Simulated SNMP agents: v1/v2c/v3, models, notifications, recordings
│   ├── mib/                    # MIB loading (gomib), diagnostics, editor analysis, dependency graph
│   ├── mibindex/ mibfetch/     # The signed index of 23,000 modules, and fetching what it names
│   ├── enterprise/             # Whose an OID under enterprises is: IANA's registry, reduced
│   ├── portmap/ topology/      # What is plugged into which port; the network drawn from LLDP and CDP
│   ├── layers/ routes/ vpn/    # What the map draws over the cables, the routing tables, the tunnels
│   ├── traffic/ devicesheet/   # The use of each port; one page about one device
│   ├── clocks/                 # What time a device says it is, and how far that is
│   ├── calc/                   # The formulas of computed values
│   ├── program/                # Running a program of yours for an alert
│   ├── backup/                 # The backup file: format, passphrase, limits
│   ├── monitor/                # The poll clock, threshold episodes, counter wraps, overload guardrail
│   ├── preset/                 # Dashboard presets: validation, cost, discovery, layout, thresholds, maps
│   ├── imagegate/              # The decode check a map background has to pass
│   ├── events/ incidents/      # The event journal vocabulary; what an incident is and what comes into it
│   ├── notify/                 # Alert routing: syslog, webhook, email, program, templates, durable outbox
│   ├── storage/                # SQLite (WAL): history, sessions, events, rules, outbox
│   ├── secrets/                # Credential store held by the operating system
│   ├── updater/                # Signed-manifest auto-update
│   ├── service/ tray/ autostart/  # Background operation: early preferences, tray icon, login entry
│   ├── network/                # Pure-Go ping and traceroute
│   ├── snmpdiag/ dnscheck/ tlscheck/ radius/ dhcp/ syslog/  # The tools that look further, one package each
│   ├── certificate/ finding/   # What a certificate is worth, and what a tool concludes
│   ├── ntp/                    # NTP 1 to 4 and NTS: asking a time server, loading one, being one
│   ├── ipscan/                 # The IP scanner: ranges, echo and TCP probes, neighbour tables
│   └── netaddr/                # Address handling shared by snmp and network (IPv6, zones)
├── mibs/                       # Bundled standard MIBs, extracted on first run
├── presets/                    # Example dashboard presets, extracted on first run
└── frontend/src/               # The classic window's interface (Svelte)
    ├── App.svelte              # Tabbed shell, shortcuts, resizable MIB panel, file drop
    ├── MibPanel.svelte         # MIB tree browser
    ├── OperationsPanel.svelte  # SNMP operations and conceptual tables
    ├── TrapPanel.svelte        # Trap and inform listener and sender
    ├── HistoryPanel.svelte     # Query history and diff
    ├── MonitorPanel.svelte     # Polling sessions and charts
    ├── DashboardPanel.svelte   # Dashboards drawn from presets
    ├── DiscoveryPanel.svelte   # CIDR discovery, ping, traceroute
    ├── EventsPanel.svelte      # Event journal
    ├── MibTabPanel.svelte      # The MIB tab: MibLibraryPanel and MibEditorPanel
    ├── SettingsModal.svelte    # Settings dialog; each section lives in settings/
    ├── stores/                 # Svelte stores (state management)
    ├── utils/                  # Helpers (CSV, formatting, layout, dashboard grouping…)
    └── i18n/                   # Translation files (en, fr, de, es, zh)
```

Both windows run the same application, `internal/app`: the one SnmpLens draws calls it directly, and the classic one
through [Wails bindings](https://wails.io/docs/howdoesitwork). The interface's documents — settings, targets,
favourites — are kept by Go in `state/`, so the two windows share them. SNMP operations run concurrently using goroutines for multi-target execution. Monitoring runs in Go, one goroutine per session, so it keeps going with the window closed. Data is persisted in an embedded SQLite database with WAL mode. Credentials are sealed with a key held by the operating system, which the frontend never sees.

The reasoning behind the less obvious decisions — and the measurements that settled them — is written down in [CLAUDE.md](CLAUDE.md).

---

## Configuration

Everything is set in the in-app **Settings** dialog (`Ctrl + ,`), in eight sections:

- **General** — theme, size of the text, density, language, which window opens (the one SnmpLens draws, or the classic one), SNMP timeout and retries, confirmation before a SET, data retention, notifications, update checks, Anonymous Mode
- **MIBs** — the MIB directory, folders loaded where they are, which sources the MIB finder asks and in what order, and the index: its date, a newer one, and each source's object names
- **Models and pictures** — the way to the models, and the map backgrounds. The classic window keeps the preset library there
- **SNMP** — default community, SNMPv3 credentials, and a connection test
- **Notifications** — alert destinations, routing rules, message templates and the delivery log
- **Agent** — whether an AI agent may read, which targets, and what it asked
- **Service** — the system service, background operation, start at login, what to resume at startup, and the SET audit
- **Backup** — the whole configuration to one file and back, and the configuration as it was before each of the last five restores, one click away

Everything SnmpLens writes lives in the user config directory:

| OS      | Path                              |
| ------- | --------------------------------- |
| Windows | `%APPDATA%\SnmpLens\`             |
| macOS   | `~/Library/Application Support/SnmpLens/` |
| Linux   | `~/.config/SnmpLens/`             |
| Linux (Flatpak) | `~/.var/app/com.snmplens.SnmpLens/config/SnmpLens/` |

| Item            | Contents                                                         |
| --------------- | ---------------------------------------------------------------- |
| `mibs/`         | The bundled MIBs, extracted on first run, plus everything you add |
| `presets/`      | Dashboard presets                                                |
| `assets/`       | Map backgrounds                                                  |
| `mib-backups/`  | Backups taken before a bundled MIB is overwritten                |
| `mib-drafts/`   | Unsaved MIB editor buffers                                       |
| `mib-index/`    | A newer MIB index than the one SnmpLens carries, and the sources' object names, when downloaded |
| `state/`        | What you build up in the interface: the settings and targets, favourites, saved queries, the views chosen |
| `monitoring.db` | SQLite: history, events, sessions, rules, destinations, outbox   |
| `backups/`      | The configuration as it was before each restore                  |
| `service.json`  | The few preferences read before the window exists                |
| `window.json`   | Which window opens: the one SnmpLens draws, or the classic one   |
| `simulator.json` | Simulated devices (their passwords are in the system keychain)  |
| `simulator-models/` | Custom simulator models, and their icons                     |

The system service keeps its own, apart from any user's: `%ProgramData%\SnmpLens\` on Windows — open to the service, SYSTEM and administrators only, its credentials sealed for the computer — and `/var/lib/snmplens/` on Linux.

---

## Try It Without a Device

SnmpLens carries its own SNMP agents, so everything in this README can be tried against devices running on your own machine — nothing to install and no equipment to touch.

1. Click **Simulator** in the header, then **New device**.
2. Pick a model — the Linux server comes first — and keep the address SnmpLens suggests: a loopback address of the device's own, such as `127.0.0.2`. Loopback is the only kind of address a simulated device may answer on.
3. **Save**, then **Start**. The device answers v2c with the community `public` until you give it other identifiers in the editor's **Access** tab.
4. **Add as target** puts it in your target list, with its port and its identifiers, in the most secure version it answers.
5. In **Operations** (`Ctrl + 1`), pick `ifTable` in the MIB tree and **WALK** it.

To see notifications arrive, start the listener in the **Traps** tab (`Ctrl + 2`), give the device a destination in its **Notifications** tab — a new one is SnmpLens on this machine, at the listener's port — and send any of its notifications from its menu in the list. The **Data** tab previews everything the device answers, before it is even started.

macOS answers on `127.0.0.1` alone unless aliases are added, so there devices are told apart by port: `127.0.0.1:1161` is a target of its own. The rest of the simulator — faults, writing, bench files, your own models — is under [Simulated devices](#simulated-devices).

---

## Credential Profiles

A **credential profile** is a named set of SNMP identifiers that targets are given instead of the defaults: a community for v1 or v2c, or an SNMPv3 user — name, security level, protocols and passphrases. A profile carries its SNMP version, because "this switch speaks v3 as `ops-ro`" is one statement.

**Creating one.** *Settings → SNMP → Credential profiles*, then **Community profile** or **SNMPv3 user**. Name it, fill in the identifiers, and tick the targets that use it under **Targets using this profile**. **Test these identifiers** tries them against one of your targets first; **Apply** keeps the profile, and saving the settings stores it.

**From a target.** A target that has identifiers of its own can turn them into a profile: in its overrides, **Save as a profile** creates one and gives it to the target.

**Which identifiers a target uses** comes from exactly one place, in this order:

1. its profile, when it has one — a profile *replaces* the target's own identifiers rather than being layered under them;
2. otherwise its own overrides — a community, a version, an SNMPv3 user;
3. otherwise the default identifiers (*Settings → SNMP*), in the version chosen in the header.

Transport stays per target: the port, the timeout and the retries are never part of a profile. Deleting a profile sends its targets back to the default identifiers.

**Monitoring follows.** A monitoring session keeps the identifiers it was started with, and it is updated when the profile they came from changes: a rotated passphrase reaches every session built from the profile when the settings are saved, with nothing to rebind. Polling several targets that do not authenticate the same way starts one session per set of identifiers, and says so.

**Traps.** The trap listener authenticates received SNMPv3 notifications against the default user and every SNMPv3 profile at once — except those whose **Accept SNMPv3 traps from this user** is unticked, for a user only used to poll. The **Traps** tab lists who is heard, and marks a user the listener refused with the reason. v1 and v2c notifications are received whatever their community: there is nothing to accept or refuse.

**Where they are kept.** Communities and passphrases are sealed with a key the operating system holds — DPAPI on Windows, the Keychain on macOS, a file only your account can read on Linux — each profile's under its own ID, so renaming or reordering profiles never mixes them up. A profile still on MD5 or DES is flagged as using weak algorithms.

---

## Writing a Dashboard Preset

A **preset** is one JSON file describing what to poll on one kind of equipment and how to draw it. It picks from a fixed vocabulary — thirteen widget kinds, four map shapes, numeric OIDs — and cannot describe anything of its own, which is what makes a preset written by someone else safe to open. Those that come with SnmpLens are in [`presets/`](presets/). In the window, a preset is called a **model**: it is what a device is watched with. The quickest way to write one is to make the dashboard in the native window and save it as a model.

This one watches an access switch: two tiles on the left, a wall of its ports — discovered when it is bound — beside them, and the uplink traffic across the bottom.

```json
{
  "formatVersion": 1,
  "name": "Access switch",
  "author": "you",
  "description": "Port states and uplink traffic. The ports are discovered when you bind it.",
  "match": { "vendor": "Cisco", "sysObjectIdPrefix": ["1.3.6.1.4.1.9"] },
  "intervalSec": 60,
  "widgets": [
    { "kind": "value", "title": "Uptime", "oids": ["1.3.6.1.2.1.1.3.0"],
      "layout": { "x": 0, "y": 0, "w": 3 } },
    { "kind": "value", "title": "Interfaces", "oids": ["1.3.6.1.2.1.2.1.0"],
      "layout": { "x": 0, "y": 1, "w": 3 } },
    { "kind": "grid", "title": "Ports",
      "oids": ["1.3.6.1.2.1.2.2.1.8.{#}"],
      "discover": { "walk": "1.3.6.1.2.1.2.2.1.2" },
      "labels": { "1": "up", "2": "down" },
      "layout": { "x": 3, "y": 0, "w": 9, "h": 2 } },
    { "kind": "chart", "title": "Uplink traffic", "unit": "bit/s",
      "oids": ["1.3.6.1.2.1.2.2.1.10.1", "1.3.6.1.2.1.2.2.1.16.1"],
      "layout": { "x": 0, "y": 2, "w": 12, "h": 2 } }
  ]
}
```

| Field | Required | What it is |
| ----- | -------- | ---------- |
| `formatVersion` | yes | `1`, `2` for computed values and the kinds marked * below, or `3` for what is marked †. A version of SnmpLens that does not know a format refuses the file rather than misread it |
| `name` | yes | What the library shows, up to 120 characters |
| `author`, `description` | no | The description can run to 600 characters |
| `match` | no | Which devices it is for. `sysObjectIdPrefix`, any of those listed; `kinds`, what a device is by its own account: `switch`, `router` or `host`; `answers`, up to 16 objects it must have. All that is said must be true. `vendor` is for the reader. `addition` says that it goes beside a device's own model |
| `intervalSec` | yes | How often to poll, from 5 to 86400 seconds |
| `widgets` | yes | From 1 to 40 of them |

### Widgets

| Field | What it is |
| ----- | ---------- |
| `kind` | One of the thirteen below |
| `title`, `unit` | What the widget is called, and what its readings are in — `bit/s`, `%` |
| `oids` | Numeric OIDs, never names — at most 5000 across the whole preset |
| `calcs` | Values computed at each reading, beside the OIDs or instead of them: `name` and `formula` — see below |
| `labels` | A state number to a word, for the kinds that show states: `{"1": "up", "2": "down"}` |
| `states` | The colour of a state whose word does not say it: `good`, `warn`, `bad` or `none` |
| `view` | How it is drawn: `size`, `periodSec`, `style`, `sort` and the other options |
| `discover` | `walk`, the column to walk, and optionally `max`; the OIDs then carry `{#}` where the instance goes. `where` †, `skip` † and `together` † choose among the rows — see below |
| `variant` † | One way among several of showing the same thing — see below |
| `layout` | `x` 0–11, `y` 0–64, `w` 1–12 and `h` 1–12, in cells of a twelve-column grid; `h` defaults to 1 |
| `threshold` | `min`, `max`, `warnMin`, `warnMax`, `forSeconds` and `alertEnabled`, or `is` †, the states that are wrong — see below |
| `map` | The drawing, for a `map` widget only — see below |

| Kind | Draws | Readings |
| ---- | ----- | -------- |
| `value` | The latest reading | 1 |
| `rate` | A counter's per-second rate, corrected for wraps | 1 |
| `chart` | Readings over time | 8 |
| `status` | One reading as a state, named by the labels | 1 |
| `grid` | One cell per reading — a switch's port panel | 480 |
| `map` | A drawing whose shapes are readings | 96 |
| `gauge` * | A figure on a dial or a bar, with its limits marked | 16 |
| `ranking` * | The highest or the lowest first, each with a bar | 480 |
| `table` * | A line per instance and a column per object, through `columns` | 8 columns |
| `timeline` * | What each state was over a day, a week or a month | 64 |
| `availability` * | The share of the time something was in a good state, against a goal | 64 |
| `events` * | The device's latest traps and alerts | none |
| `text` * | A heading or a note | none |

\* Needs `"formatVersion": 2`, and is drawn by the native window. [`presets/widget-tour.json`](presets/widget-tour.json) uses every kind and every option.

† Needs `"formatVersion": 3`.

**Discovery.** A widget can say *where* its instances come from instead of listing them: its OIDs carry `{#}`, and `discover.walk` names the column to walk — usually `ifDescr`. The walk happens once, when the preset is bound, and also names each instance, so a discovered port reads `Gi0/1` rather than `8`. A discovering widget takes at most 128 instances unless its `max` says more, or as many as its kind can draw, whichever is smaller. If the walk fails — the wrong community, an access list — the bind is refused and the message names the column.

**Which rows.** `where` keeps the rows by another column of theirs, and `skip` leaves out those called so, a star at the end standing for the rest of the name. This takes the Ethernet ports, without the management one:

```json
"discover": { "walk": "1.3.6.1.2.1.31.1.1.1.1", "max": 480,
  "where": { "column": "1.3.6.1.2.1.2.2.1.3", "is": ["6"] },
  "skip": ["mgmt*"] }
```

With `together`, a formula is worked out over every row and gives one figure: `mean(1.3.6.1.2.1.25.3.3.1.2.{#})` is the load of all the processors of a server.

**Several ways of one thing.** Every make keeps its processor somewhere else. Of the widgets that share a `variant`, the first the device answers is kept, and none when it answers none: write each as a gauge with the same variant, title and place. A widget with a variant of its own is one a device may not have, a battery or a fan. [`presets/switch.json`](presets/switch.json) does both.

**Layout.** Widgets are placed on a twelve-column grid, which divides into halves, thirds and quarters; widgets that are not placed find room on their own. A layout past the twelfth column, or two widgets on the same cells, is refused. Below 900 pixels the dashboard collapses to one column, in the author's order: top to bottom, then left to right.

**Computed values.** A formula holds numeric OIDs, numbers, `+ - * /`, brackets, `rate()` per second, `delta()` since the last reading and `max()`; with format 3, `max()` and `mean()` of any number of values and `pow10()`. It is worked out each time the device is read, then stored and compared with its limits like a reading:

```json
{ "kind": "chart", "title": "Use of the ports", "unit": "%",
  "calcs": [{ "name": "in",
    "formula": "rate(1.3.6.1.2.1.31.1.1.1.6.{#}) * 8 / (1.3.6.1.2.1.31.1.1.1.15.{#} * 1000000) * 100" }],
  "discover": { "walk": "1.3.6.1.2.1.31.1.1.1.1", "max": 8 },
  "threshold": { "max": 90, "forSeconds": 300 } }
```

**Thresholds.** A widget can carry a band, and binding the preset fills it in on the monitoring session as if you had typed it — yours to edit afterwards:

```json
{ "kind": "status", "title": "Battery", "oids": ["1.3.6.1.2.1.33.1.2.1.0"],
  "labels": { "1": "unknown", "2": "normal", "3": "low", "4": "depleted" },
  "threshold": { "max": 2 } }
```

```json
{ "kind": "value", "title": "Charge", "unit": "%", "oids": ["1.3.6.1.2.1.33.1.2.4.0"],
  "threshold": { "min": 30, "forSeconds": 300 } }
```

The first is true on the first sample; the second has to hold for five minutes, so a UPS self-test raises nothing. With `alertEnabled` left out a band is evaluated; set to `false`, it is only drawn as a reference line. `warnMin` and `warnMax`, inside the band, only change the colour. A band cannot go on a `rate` widget — it is compared with the raw reading, and a counter only goes up: put it on a computed value instead — and a reading carries one band at most. A state is held to those that are wrong, as the device gives them: `"threshold": { "is": ["3", "6"] }` beside its `labels`.

**Maps.** A map is a drawing whose parts are readings — boxes, lines, labels and dots, placed in percentages of the widget, each optionally bound to one of the widget's own OIDs and coloured by what it reads. Deliberately not SVG: a preset picks among four shapes and cannot draw anything else.

```json
{ "kind": "map", "title": "Front panel",
  "oids": ["1.3.6.1.2.1.2.2.1.8.1", "1.3.6.1.2.1.2.2.1.8.2"],
  "labels": { "1": "up", "2": "down" },
  "map": {
    "background": "rack-a.png",
    "aspect": 6,
    "shapes": [
      { "type": "rect", "x": 5, "y": 30, "w": 10, "h": 40, "oid": "1.3.6.1.2.1.2.2.1.8.1", "text": "1" },
      { "type": "rect", "x": 17, "y": 30, "w": 10, "h": 40, "oid": "1.3.6.1.2.1.2.2.1.8.2", "text": "2" },
      { "type": "line", "x": 27, "y": 50, "x2": 60, "y2": 50 },
      { "type": "label", "x": 70, "y": 50, "text": "Core" }
    ]
  } }
```

| Shape | Fields |
| ----- | ------ |
| `rect` | `x`, `y` for its top left, `w` and `h` for its size |
| `line` | From `x`, `y` to `x2`, `y2` |
| `label` | `x`, `y` and the `text`, centred on the point |
| `dot` | `x`, `y` — a marker for something too small to draw |

Coordinates are percentages from the top left, 0 to 100, and nothing may run off the edge; a drawing holds up to 200 shapes. `aspect` is its width over its height, 0.2 to 12 — a rack front panel wants about eight to one. `background` is a file name, never a path: the picture itself is added in *Settings → Models and pictures* — PNG, JPEG or GIF, up to 4 MiB — and stays on your machine.

### Adding and binding it

1. *Monitor → Models*: import the file. A preset with problems is kept and listed with them — each with the path to its field, such as `widgets[2].layout` — and cannot be bound until they are fixed. 2. *Monitor → Watch…*: choose the devices. Those whose `match` fits are proposed, with what each reads, how many devices it is for and how many requests a minute it makes; any other can be chosen. A preset can also be picked in the Targets window as an equipment is added.
3. One monitoring session starts per equipment, polled with that equipment's own identifiers, and the **Dashboard** (`Ctrl + 8`) draws it. Watch several equipments with one preset and the dashboard can draw them together.

What is watched is a **snapshot**: editing or deleting the file afterwards changes nothing already watched. The page of the model says how many devices are behind it, what would change, and gives them the new version when you ask. A preset file is at most 1 MiB, and lives in `presets/` in the configuration directory.

---

## Message Templates

Each alert destination (*Settings → Notifications*) can carry its own subject and body, written as a template over a fixed vocabulary. The editor lists every variable with an example, and previews the result through the same path the destination uses.

| Syntax | Renders |
| ------ | ------- |
| `{{variable}}` | The variable's value, or nothing |
| `{{variable\|default}}` | The value, or `default` when it is empty |
| `{{#variable}}…{{/variable}}` | What is between, only when the variable has a value |
| `{{lb}}` | Two literal opening braces |

| Variable | What it is | Example |
| -------- | ---------- | ------- |
| `severity` | Severity name (info, warning, minor, major, critical) | `major` |
| `severityUpper` | Severity in capitals, for a subject line | `MAJOR` |
| `severityNumber` | Severity as a number from 1 to 5 | `4` |
| `category` | Event family: trap, threshold, reachability, system | `threshold` |
| `kind` | Exact event kind, stable across versions | `threshold.opened` |
| `state` | `oneshot`, `open` or `resolved` | `open` |
| `summary` | The one-line description SnmpLens writes | `ifInOctets above 900 on 10.0.0.1` |
| `source` | Address of the device concerned | `10.0.0.1` |
| `oid` | OID concerned, when there is one | `1.3.6.1.2.1.2.2.1.10.1` |
| `value` | Measured value, when the event carries one | `912.5` |
| `sessionName`, `sessionId` | The monitoring session, by the name you gave it and by its identifier | `WAN Paris` |
| `dedupKey`, `corrId` | What recognises a repeat of the same alert, and ties a resolution to its alert | |
| `id`, `seq` | The event's unique identifier, and its number in the journal | `1042` |
| `ts`, `tsLocal` | The time in UTC (ISO 8601), and in this machine's time zone | `2026-09-01T09:12:44Z` |
| `hostname`, `appVersion` | The machine running SnmpLens, and its version | `workstation` |
| `sinkName` | The destination this message is going to | `NOC mail` |
| `startedAt`, `endedAt`, `duration` | When an alert that is over began and ended, and how long it lasted | `4 min 34 s` |
| `digest`, `count` | The list of alerts in a grouped message, and how many it holds | `57` |
| `test` | A mark on a message sent to try the rules or a destination, nothing otherwise | `[TEST]` |

A subject and a body for email:

```text
[{{severityUpper}}] {{summary}}
```

```text
{{summary}}
Source: {{source}}
{{#oid}}OID: {{oid}}
{{/oid}}{{#value}}Value: {{value}}
{{/value}}Session: {{sessionName|none}}
{{tsLocal}} — SnmpLens {{appVersion}} on {{hostname}}
```

**A webhook's payload can be the template itself**, which is how SnmpLens talks to Slack, Teams or Alertmanager. Values are then escaped as JSON string fragments while your own punctuation is left alone — a trap's OID arrives from the network, and one quote in it would otherwise make a different document — and the result is checked as JSON before it is posted, and against a sample of every kind of event when you save. For Slack:

```json
{ "text": "*{{severityUpper}}* {{summary}}\n{{source}} · {{tsLocal}}" }
```

**No credential goes in a template**: `secret`, `password`, `token`, `community`, `authpass`, `privpass` and `apikey` are reserved names. A destination's one secret — the SMTP password, the bearer token, the syslog client key — is drawn into a header value or the URL with `{{secret}}`, which is how the address of a Slack or Teams webhook, which *is* its credential, stays in the keychain rather than in the configuration.

Two rules keep a template safe: substituted text is never scanned again, so a trap OID reading `{{secret}}` comes out as those characters; and masking is applied to the event before the template sees it.

---

## Adding MIBs

The standard MIBs are bundled and extracted on first run; vendor MIBs are yours to add.

- **Import** — *Import…* in the MIB Library (`Ctrl + 7`) or in *Settings → MIBs* takes MIB files, or a ZIP archive of them as a vendor ships it, with nothing to extract. The classic window also takes files, folders and archives dropped on it. A file that is not a MIB at all — an HTML page saved by mistake, a PDF, a file in UTF-16 — is named as such rather than reported as a failed load. A module is stored once, under the name it declares: a vendor's archive holding several releases of one keeps the newest, and the report says which and lets you take another.
- **Fetch** — a module you do not have, found in the MIB Library (`Ctrl + 7`) with *With the sources*, or from an OID no loaded MIB names, is downloaded with every module it imports that you lack.
- **A folder where it is** — *Settings → MIBs* adds a folder that loads in place, with every folder under it and without copying anything; on Linux, net-snmp's folders are offered when they hold MIBs. What is not a MIB in it is left alone.
- **Switch on and off** — any module can be switched off in the Library without being deleted. What is loaded is what the MIB tree shows, and what names OIDs everywhere else; the Library names a module another one imports and nobody has, and draws what imports what.
- **Diagnose** — when a MIB does not load, SnmpLens says why: the stage it stopped at (read, content, parse, imports, build, semantic), the line and column with an excerpt, and the chain followed to its root when a dependency fails too. A module can also load *and* be broken — an import you do not have resolves to nothing — which is why **Diagnose** is offered on successes too.
- **Edit** — the MIB tab's Editor edits the MIBs in your directory, or opens one from anywhere and saves it in, with highlighting, syntax and semantic checks as you type, an outline, and fixes for missing IMPORTS. A bundled MIB is backed up before it is overwritten and can be restored.

MIBs live in `mibs/` in the configuration directory, which is the single source of truth once SnmpLens has started.

---

## Simulated Devices

The **Simulator** indicator in the header opens the simulated devices: SNMP agents running on this machine, at loopback addresses only — `127.x.x.x` or `::1` — answering v1, v2c and v3 (the whole USM) from a catalogue of models, or from your own (below). A device can be started and stopped, **restarted** (uptime and counters from zero, and `coldStart` if it sends one on starting), **duplicated**, made to send any of its notifications on demand, and **added as a target** in one click, with its port and identifiers.

A bench moves as a file. **Export all…**, or a device's export button, writes JSON, and SnmpLens asks every time whether to put the passwords in it — the communities and passphrases, which otherwise stay in the system keychain. The file says which (`"secrets": "included"` or `"omitted"`). **Import devices…** makes each device new on this machine: its own ID and engine ID, and another address when its own is taken. A device that cannot be made here — of a custom model that is not installed, say — is refused on its own; devices imported without their passwords start once they are given them in the editor.

**A device has a page of its own.** **Adjust…** opens it, and what is changed there is changed at once, without a restart: on the HPE server, the temperatures, each fan, power supply, disk and memory module, the load. The states it gives of itself follow from those, as they do on the real one. **Breakdowns** change several things together, at once or little by little — a fan stops, and the processors heat up over five minutes — and the device sends the notifications the real one would. **Create a breakdown…** makes one without writing a file.

**It lives by itself when you tick Autopilot.** What it is asked goes with the day, its air with the hours, and the rest comes after, each at its own pace: more work heats up the processors, the fans go faster because of that, and the power drawn follows. A slider you move stays where you put it, and everything that depends on it goes after. A time server switched on warms up its oscillator, finds its satellites, and its error falls from milliseconds to nanoseconds. The values may go sixty or six hundred times faster than time, while the uptime and the counters stay the real ones; breakdowns may come by themselves and bring others; and **What just changed, and why** says the reason of each change. A device's file says all of this, so one you import does too.

**SNMP answers**, on the same page, make a device misbehave, without restarting it either — its uptime and counters are what a fault is tested against: a latency (with jitter), a share of requests lost, a device silent now and then or that answers nothing at all, a share answered with `genErr` or `tooBig`, and counters running 10, 100 or 1000 times faster, so that a Counter32 wraps in minutes. They are what SnmpLens's reachability alerts, overload guardrail and counter-wrap arithmetic are tested against, and they are kept with the device. A device can also be given its own sysLocation and sysContact, and set to start with SnmpLens.

**A device can be written to.** Give it a write community (v1 and v2c — a password, kept in the keychain like the community), or tick **Can write (SET)** on an SNMPv3 user, and a SET changes what it answers until it restarts, as a running configuration does until it is saved. A table row is created and destroyed through its `RowStatus`, as the MIBs loaded in SnmpLens describe it, so the row editor works against a simulated device as it does against a real one. A manager that only reads is answered `noAccess`, and **Add as target** uses the write access when the device has one. The editor is in tabs — the device, its access, its notifications, its data — and a tab holding something to fix is marked.

**A device's data can be shaped.** The **Data** tab gives a model its size where it has one — the ports of a Catalyst, the disks of the Synology, the outlets of the rack PDU, the processors of the Linux server — and takes values of the device's own, OID by OID, in the types a model file uses: each takes the place of the model's value at its OID, or adds an instance the model does not have. A **preview** below shows what the device would answer, from the settings as they are on screen, saved or not: each object with its name from the loaded MIBs (`IF-MIB::ifDescr.3`) and how its value behaves — static, counter, gauge, uptime… — read again every few seconds so that what moves is seen moving, filtered by OID subtree or by MIB name, in columns whose width can be dragged. The communities and passphrases are masked in the editor, and shown by the eye beside them — except in Anonymous Mode.

---

## Custom Simulator Models

The simulator's catalogue can be extended with models of your own: a JSON file saying what a device answers, imported from the model picker (**Import models…**) on its own, or in a ZIP archive that also carries the model's icon — PNG, JPEG or GIF, up to 512 × 512 px. An archive may hold several models. A model imported again replaces the one kept, and the devices made from it restart.

```json
{
  "kind": "snmplens-simulator-model",
  "formatVersion": 1,
  "id": "acme-crac",
  "name": "Acme CRAC-40 cooling unit",
  "vendor": "Acme",
  "category": "environment",
  "icon": "acme-crac.png",
  "system": { "descr": "Acme CRAC-40 controller, firmware 3.2.1", "objectId": "1.3.6.1.4.1.32473.1.40" },
  "interfaces": [{ "descr": "eth0", "speedMbps": 100, "up": true, "inOctetsPerSec": 400, "outOctetsPerSec": 900 }],
  "objects": [
    { "oid": "1.3.6.1.4.1.32473.2.2.1.1.{#}", "instances": [1, 2, 3], "type": "Integer32", "value": "{#}" },
    { "oid": "1.3.6.1.4.1.32473.2.2.1.2.{#}", "instances": [1, 2, 3], "type": "OctetString", "value": "Sensor {#}" },
    { "oid": "1.3.6.1.4.1.32473.2.2.1.3.{#}", "instances": [1, 2, 3], "type": "Integer32", "gauge": { "min": 180, "max": 260 } },
    { "oid": "1.3.6.1.4.1.32473.2.4.0", "type": "Counter64", "counter": { "perSecond": 1, "start": 31536000 } },
    { "oid": "1.3.6.1.4.1.32473.3.1.0", "type": "OctetString", "value": "Return air above 27 °C", "notifyOnly": true }
  ],
  "notifications": [
    { "name": "acmeHighTemperature", "oid": "1.3.6.1.4.1.32473.0.1",
      "objects": ["1.3.6.1.4.1.32473.2.2.1.3.2", "1.3.6.1.4.1.32473.3.1.0"] }
  ]
}
```

| Field | What it says |
| ----- | ------------ |
| `id` | Lower-case letters, digits and hyphens; the model is listed as `custom:<id>` |
| `category` | `server`, `network`, `security`, `wireless`, `storage`, `power`, `printing`, `environment` or `other` |
| `icon` | A file in the same ZIP; a model imported alone keeps the icon it already had |
| `system` | `descr` and `objectId` (sysDescr, sysObjectID) are required; `contact`, `location`, `services` are not. sysName is the device's name |
| `interfaces` | IF-MIB's tables: `descr`, `name`, `alias`, `type` (IANAifType), `mtu`, `speedMbps`, `up`, `adminDown`, and the rates `inOctetsPerSec`, `outOctetsPerSec`, `errorsPerSec` the counters move at |
| `objects[].type` | `Integer32`, `OctetString`, `ObjectIdentifier`, `IpAddress`, `Counter32`, `Gauge32`, `Unsigned32`, `TimeTicks`, `Counter64`, `Opaque` |
| `objects[]` behaviour | Exactly one of `value`, `hex` (octets), `uptime`, `secondsUp`, `gauge` (`min`, `max`, `periodSec`) and `counter` (`perSecond`, `start`, `swing`, `periodSec`) |
| `instances` | A table's rows: `{#}` in the OID, and in a string value, becomes each; `"value": "{#}"` is the row's own index |
| `notifyOnly` | An accessible-for-notify object: carried by notifications, never answered to a request |
| `notifications` | The model's own, beside `coldStart`, `warmStart` and `authenticationFailure`, which every device sends |

Some OIDs are the agent's own and no model may answer them: SNMPv2-MIB's snmp group on every device, and for SNMPv3 snmpEngine, the MPD and USM statistics and snmpUnknownContexts. They are read live from what the agent counts as it answers — requests, varbinds, a refused community, notifications sent.

A file is checked in full when it is imported — unknown fields, types, ranges, an OID given twice, an OID the agent keeps — and a refusal names the field or the OID. A file of the second version also says what is set on the device's page and what it breaks down with: see [the documentation](https://snmplens.com/snmp-simulator.html#simulator-live), whose example is `pkg/simulator/testdata/custom-model-live.json`. The one above is `pkg/simulator/testdata/custom-model.json`; 32473 is the enterprise number RFC 5612 reserves for documentation.

### Model packages

A model can also be spread over the files of one folder — a **package** — so that each file says one thing, and so that a device can answer what a real one answered, recorded:

```
acme-gateway/
├── model.json         what the device is: the format above, "system" optional once a walk records one
├── oids.json          objects, as { "objects": [ … ] } — or several files in oids/
├── traps.json         notifications, as { "notifications": [ … ] }
├── walks/             what a real device answered: snmpsim .snmprec, or snmpwalk -On output
│   └── gateway.snmprec
└── acme-gateway.png   the icon model.json names
```

Zip the folder and import it; one archive may hold several packages and lone models. Record a walk with `snmpwalk -v2c -c public -On -Ox <host> .1.3.6.1 > walks/device.walk` — plus a walk of `.1.0.8802` if the device answers LLDP — or with snmpsim's recorder. `-On` keeps the OIDs numeric, which is how a walk is read; `-Ox` keeps an OCTET STRING's octets rather than the text a MIB's DISPLAY-HINT makes of them, so a MAC address stays six octets.

Three rules put the files together:

- **What is written wins over what was recorded**, OID by OID: an object in an oids file replaces the value a walk recorded at the same OID — which is how a recorded constant is made to move, or a recorded value corrected. An OID written twice is still an error. When `model.json` gives `interfaces`, IF-MIB is made from them and the walks' own is left out.
- **The agent's own objects stay behind.** The snmp group and everything under `1.3.6.1.6.3` — the recorded device's engine, its USM users, VACM groups and community strings — are never served, and the import says how many were left out.
- **The system group is made, never replayed.** sysName is the simulated device's name and sysUpTime its own uptime; sysDescr, sysObjectID, contact, location and services are what the walks recorded, except where `model.json`'s `system` says otherwise.

**Recorded counters move.** Each starts at the value recorded and grows at the rate it had averaged since the device booted — its value over the sysUpTime recorded beside it — swinging around that rate as traffic does. hrSystemUptime and hrSystemDate are the device's own; everything else answers what was recorded. A line of a walk that cannot be read is left out and counted, and the import says where the first one was. A walk is at most 16 MB, and a package's walks record at most 65 536 objects between them. The example is `pkg/simulator/testdata/package`.

### Recording a device

**Record a device…** in the model picker walks a real device — `.1.3.6.1`, then `.1.0.8802` for LLDP — with the identifiers its target uses, and keeps what it answered as a package: a model like any other, from which a device answers what the real one did, its counters moving. The recorded device's own agent — its snmp group, engine, USM users, VACM groups and community table — is never written. A recording can be stopped, and then keeps nothing; a device answering more than 65 536 objects is refused rather than cut short.

**Export** (beside a custom model's delete button) writes any custom model to a ZIP as a package folder, with its icon. It is how a recording is edited — add an `oids.json` beside its walk to make a recorded constant move, or a `traps.json` to give it notifications — and imported again, or passed on.

---

## License

[MIT](LICENSE) — Geoffrey Lecoq
