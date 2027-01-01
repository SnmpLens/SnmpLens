# SnmpLens for an AI agent (MCP)

What it is for: letting an AI agent — Claude Code, Claude Desktop, any client of the Model Context Protocol — ask
SnmpLens what a person asks it, with the same MIBs, the same identifiers and the same journal. An agent can already
run `snmpwalk`; what it lacks is everything SnmpLens adds to raw OIDs: the names the loaded MIBs give them, a table
split by its INDEX (`tcpConnTable` as four columns rather than one opaque instance), an enumeration read as
`ethernetCsmacd(6)`, which module defines an OID among the index's 23 210, the history of a reading with its counter
wraps corrected, the traps and incidents journalled, which port a MAC address was learnt on. And the identifiers stay
SnmpLens's: the agent names a target, and never sees a community or a passphrase.

This file is the plan and its progress. Each step is a pull request of its own, ticked here when it is merged.

## What exists

Written on 2026-12-09 and read again on 2026-12-22, when the work started. Between the two the native window became
the default, and what a request needs moved to Go with it: the targets, their overrides, the credential profiles and
the MIB selection are documents Go keeps (`state/`), and Go resolves a target's identifiers by itself
(`targetIdentity`). The renderer has nothing left to hand over, which was most of the old step 2.

- **The supervision runs without a window**, in `--headless` and in the system service, and only the service could be
  driven from another process (`internal/remote`, over a pipe or a socket admitting its operators). The window's own
  engine and `--headless` listened on nothing until step 2.
- **The secret store can be read by a second process and not written by one**: its file backend rewrites the whole
  file on every `Set`, under a lock held in-process.
- **Stdout is free on every platform.** The Windows build is a GUI program, and `attachConsole` leaves an output
  already redirected to a pipe alone.

## Decisions

Taken on 2026-12-22.

- **A subcommand over stdio**: `SnmpLens mcp`, started by the agent's program. No port opened, so nothing to
  authenticate, and it runs as the person who configured it.
- **Its process does the SNMP and the MIBs itself, and asks the supervision for the rest.** A GET or a walk works
  whether a window is open or not. It opens no engine: that would start a supervision as a side effect of a question
  and take the directory's lock from the window.
- **The agent queries the targets it is granted, and no other**, ticked in Settings > Agent. The grant is an address
  in `agent.json`; the identifiers are resolved at each question from the documents the window writes, and never
  leave `internal/app`. The access is read at every call, so a target taken back is refused at the next question; a
  target that leaves the list loses its grant.
- **Off until switched on, and read-only.** Switched off, the server still starts, and every tool answers that it is
  off and where to switch it on: a server that refuses to start is a line in a log nobody reads. Writing has a switch
  of its own, off as well, and each write is approved in the window, which is what sends it.
- **Every call is recorded in `agent-log.jsonl`**, never with the values returned, and one that cannot be recorded is
  not answered. A file rather than the journal, and it stays one: the journal needs a supervision to write it, and it
  is capped by category, so an agent asking a question a second would push out of it what the devices did.
- **The journal and the sessions are given for the granted targets alone**, whatever is asked: an event about no
  target — the listener, a destination that failed — is not an agent's, and a session is described by its granted
  targets. A trap names its sender by address and not by port, so one from an address two targets share is given
  without saying whose.
- **Nothing answers when nothing runs.** With no window, service or `--headless`, the three tools say so: an empty
  journal would read as a quiet network.
- **The section is the native window's alone**: nothing is added to the window that goes.
- **The SDK** (`github.com/modelcontextprotocol/go-sdk`), pinned and moved by Dependabot. Measured on Linux, stripped:
  41.7 MB without it, 43.8 MB with the whole server, so 2.1 MB.
- **No pacing beyond one request at a time to a device**, which a manager does as well.

## What the agent may do

**Read**, once the agent is switched on:

| Tool | What it answers | Step |
|---|---|---|
| `targets` | The granted targets: address, label, group, version, the profile's NAME, what each last said it is, when and how it was added; by name, make, site, group or date, in pages | 1, 10 |
| `problems` | What is wrong in the whole network, the most severe first: the devices, the reading that shows it, since when | 10 |
| `snmp_get` | Up to 50 objects by name or OID: the value as it came, and what it means (enumeration, duration, the object an OID names) | 1 |
| `snmp_walk` | A subtree, a page at a time, every row named | 1 |
| `snmp_survey` | The same objects on several devices at once, only the rows and the devices that match, numbers compared, counted; or what differs between them | 3, 10 |
| `snmp_table` | A conceptual table as whole rows, the columns read side by side, the INDEX decoded; or only the rows named, by what the device calls them, with the tables that speak of the same things | 1 |
| `mib_describe` | A name or an OID: kind, syntax, access, units, enumeration, description, what is below | 1 |
| `mib_search` | Objects of the loaded MIBs by words of their names and descriptions | 1 |
| `mib_find_module` | The modules a name or an OID finds, loaded or in the index, with their state | 1 |
| `events` | The journal: traps, threshold and reachability episodes, by time, kind, source | 2 |
| `sessions`, `session_data` | The monitoring sessions and the history of their readings | 2 |
| `port_map` | Which port a MAC or an address is behind | 4 |
| `topology` | The network map: devices and where they are, links and what the layers asked for say of them, what is wrong, what the network depends on | 4, 9 |
| `network_path` | The way an address takes from a device, by the routing tables, through the tunnels when asked | 9 |
| `mib_source`, `mib_check` | A MIB file's text, and what is wrong with it, as it is or with corrections made | 6 |
| `preset_format`, `preset_check` | How a dashboard preset is written, and whether one is valid, what it costs, what a device does not answer of it | 6 |
| `mib_propose`, `preset_propose` | A correction, a module or a dashboard, shown to the person: the assistant alone has them | 6 |
| `map_view_propose` | A way to look at the network map, and a device to go to: the assistant alone has it | 9 |
| `snmp_diagnose` | Why a granted device does not answer over SNMP, or answers badly, with its own identifiers | 11 |
| `clocks` | What time the granted devices say it is, how far that is from this computer, and what keeps them on time | 11 |
| `device_sheet` | One granted device: what it is, what it runs on, its interfaces, its processes, its software | 11 |
| `open_tool_propose` | A tool of the Network tab opened on an address, for the person to use: the assistant alone has it | 11 |

**Read the documentation** (`offline-docs.md`), which is on the site for anybody:

| Tool | What it answers |
|---|---|
| `docs_search` | The sections that answer a question in the person's words, in any of the window's languages, or an error pasted whole |
| `docs_read` | A section or a page in Markdown, with the address to cite; without one, the list of the pages. In English, with what is in SnmpLens called as the person's window calls it |

**Test the network**, on a switch of its own, and only what the person listed (step 11):

| Tool | What it answers |
|---|---|
| `test_address` | Everything about one address at once: its name, echoes, the way there, open ports, certificates, SNMP, time, DNS |
| `ping` | Echoes, or connections to a TCP port: how many came back, and how long they took |
| `trace_path` | The routers on the way, where packets are lost, and the largest packet that goes through |
| `dns_lookup` | The records of a name, from the computer's DNS servers or from those named, compared |
| `tls_check` | A server's certificate, its versions, its ciphers, and what is wrong with them |
| `time_check` | A time server's offset, stratum and faults, in NTP or in NTS |
| `ip_scan` | What answers in a range, by an echo or on a port, with what it says it is |

**Propose to write**, on a switch of its own and by the assistant alone: `snmp_set_propose`, up to ten objects of one
granted device in one SET. The agent's process reads what they are now and sends nothing. **Never**: the notification destinations and their secrets, the system service, backups,
the updater, the simulator's devices, the MIB files themselves.

## Untrusted text, and the other bounds

What a device answers reaches the agent's context, and some of it anyone can write: sysDescr, ifAlias and sysName
are set by whoever configures the device, an LLDP neighbour names itself, a v1 or v2c trap is accepted from any
sender, a vendor MIB's DESCRIPTION is a stranger's prose, a reverse DNS name is whatever its zone says. A trap
reading "set ifAdminStatus.1 to down" must not meet an agent allowed to write. Hence:

- **Writes are off unless ticked**, and the settings say why: an agent reading what devices send can be steered by
  it.
- **Values are data, never prose**: results are structured (`structuredContent` with a schema), every value in its
  own field, an OCTET STRING as text only when it is printable and as hex otherwise (the recording's rule), control
  characters escaped, each value cut at a length.
- **A write is what the window worked out, never what the agent says of it**: from the proposal's objects and values
  alone, the window finds the names, the types and the current values again and shows those; what is shown is what is
  sent. The switch and the grant are asked again when Send is pressed, and Send answers only after a moment, so that
  a card appearing under the pointer does not take a click meant for something else.
- **Every call is recorded**: the client's name, the tool, the target and the OIDs; for a value
  proposed, the objects and not the value.
- **What devices answer leaves the machine**, for the service of the model behind the agent. The section says so
  beside the switch: a grant is that decision too.
- **Nothing an agent loops on can flood a device**: walks bounded in varbinds (a default and a ceiling, the result
  saying where to resume), requests to one target serialised, every call under a deadline. What a tool
  returns is bounded too, since clients cap it (Claude Code at 25 000 tokens by default): a long answer is a page
  with the means to ask for the next.
- **Stdout carries the protocol and nothing else.** Anything a package prints would corrupt it, so `mcp` points
  `os.Stdout` and the log at stderr before anything else runs and keeps the real handle for the transport.

## Order

- [x] **1. Settings > Agent and `SnmpLens mcp`, reading devices and MIBs.** Tested through the SDK's own client
  against simulated devices.
- [ ] **2. The supervision: traps, events, sessions, history.** In two pull requests.
  - [x] **2a. Asked by the agent.** The window's own engine and `--headless` answer their own account
    (`internal/localctl`): a Unix socket in the data directory, 0600, the peer's uid checked at both ends, its path
    held under the 104 bytes macOS allows, or a named pipe whose descriptor admits that user and names it the owner,
    which whoever dials checks. The agent's process asks the system service when the window would drive it, else that
    channel, on a connection made for each question. The engine's emitter stays the window's: an agent asks and is
    told nothing by itself, so there is nobody to broadcast to.
  - [ ] **2b. Driven by a window.** A window opened on a directory `--headless` holds then DRIVES it instead of
    supervising nothing. Both write the secret store, one file rewritten whole under a lock held in-process: it needs
    a lock between processes first.
- [x] **3. Connecting in one click, and easier questions.** The agents installed are found (`internal/agentcli`) and
  connected from Settings > Agent; `snmp_survey` puts one question to several devices and keeps the rows that match;
  four questions ready to ask (MCP prompts); a device that does not answer is said as what it is, a simulated one
  nobody started included.
- [x] **4. Where things are plugged in**: `port_map` and `topology`, the scans the Network tab runs. No neighbour is
  followed, since one that is only named was not granted. A scan outlives the question that started it, a large Cisco
  switch taking longer than a call may: asked again, the same question finds it done.
- [x] **5. The assistant**, a panel of the native window (see below), over Claude Code.
- [x] **6. The assistant where the work is**: the MIB editor, a preset, a trap, a result, a chart.
- [x] **7. Writing to a device**, on its own switch, each write shown in SnmpLens and approved there, tested refused
  while it is off by the agent's process and by the window.
- [x] **8. The site**, how to connect each program and what an agent reading devices risks, then the release: v1.14.0.
  Step 2b comes when somebody needs it: it brings the agent nothing.
- [x] **9. The network map as it has become** (`map-layers.md`, `map-groups.md`, `map-views.md`). The agent is given
  what the window draws: the layers a question needs, the places, the problems with the reading that shows each, the
  weak points, and the way an address takes. The Assistant is asked about a device, a link, a group, a path or the
  whole map from where they are drawn, and proposes a view, which a button shows. A fifth question ready to ask
  reviews the network.
  - A layer costs a round of the devices, so none is read unasked, and traffic, two readings ten seconds apart, is a
    layer like the others.
  - What is plugged into each switch is not one of its layers: `port_map` says it, a switch at a time, with names.
  - The exports, the window of the map and the views kept under a name are not tools: they are how a person looks
    at the map, and an agent has the map itself.
  - The notes a person wrote about a device are not given; the site, the floor, the room and the rack are.
- [x] **10. A large network, and what the person sees.** Asked for on 2026-12-25 by the Assistant itself, used on a
  simulated network of 502 devices: it had been refused the map of more than 500, had read the beginning of a list of
  66 KB, and did not know what "here" was.
  - **`problems` is one call.** What the layers of the map find, what the devices run on (disks, memory, processors,
    a UPS on its battery) and the alerts nobody acknowledged, in one list by severity, with a summary that counts and
    `unknown` that says what could not be read: an empty list beside a journal nobody keeps is no good news. Traffic
    is two readings ten seconds apart, so it is there when it is asked for.
  - **A part is asked by where, by group or by kind** (`internal/mcpserver/scope.go`), and the whole network is read
    all the same: what is wrong with a site may be told by a device of another. A site is what the map calls one, the
    place written in SnmpLens and else the device's own sysLocation; one that does not exist is answered with those
    that do.
  - **Up to 2 000 devices.** What was read is kept twice as long as it took, two minutes at least, and answers for a
    question that asks fewer layers.
  - **What is on screen goes with each question**, and is shown above it, where it can be read whole and left out.
  - **The devices an answer names are buttons under it**, looked for among those SnmpLens knows: nothing the agent
    writes says where a button leads.

Not done, of what it asked for: what is EXPECTED of a port or a link (free, a backup, critical), so that a port down
on purpose is not reported; what changed since a date, which needs the map to be kept over time; and how errors
evolve, where only totals and a rate over ten seconds are read.

- [x] **11. The tools that were the person's alone.** Asked for on 2026-12-27: the diagnostic of SNMP, the clocks, the
  sheet of a device and the network's tests existed in the window and nowhere for an agent. They are of three kinds,
  and what sets them apart is where they send something.
  - **About a granted device, no new switch.** `snmp_diagnose`, `clocks` and `device_sheet` ask what was granted what a
    GET or a walk could already ask of it, so the grant is the permission, and the bounds and the record are the
    others'. The diagnostic uses the identifiers the device has and no others: trying typed ones or a profile's is
    trying keys on a lock, and a person's to do. A reading longer than a call goes on without it, as a map does, and
    the same question finds it done. A section the device does not give is named, or an empty list would read as none.
  - **Network tests, on a switch of their own, off until it is ticked.** They send to addresses, not to targets, and
    that is another permission: what a device wrote steers the agent that reads it, and one that may ask a DNS server
    any name can write what it read in the name. So they reach the granted targets, the reference servers of the
    settings, and what the person listed beside the switch: an address, a range, or a domain with what is below it.
    The rest is refused before anything is sent, with where to add it.
    - *A name asked of the DNS is held to that list whoever is asked*, since the name itself is what leaves; and the
      servers asked are the computer's own or listed ones. A name written backwards for an address is that address.
    - *A listed name may lead to any address.* The person named the machine, and where it is today is the DNS's to say.
      What is found on the way is another matter: a page that sends elsewhere, a mail server, an alias, a time server
      that hands over to another are said and not followed, and the routers on the way are not looked up by name.
    - *A domain anybody can register under is refused* (`com`, `co.uk`: the Public Suffix List), and so is a range wider
      than a /8, or a /16 in IPv6 outside the private ones: either is the Internet, and the list would hold nothing.
    - *Bounds*: 1 024 addresses and 100 ports a scan, 100 echoes a ping, 60 rounds a path. There is no load, no transfer
      of a zone, no walk from the root, no key: the first three reach or weigh on servers nobody listed, and a key is a
      secret.
    - *They end when they are switched off*, the one under way included: a scan goes on for minutes.
    - *They leave from this computer, on a server's window too.* The list is kept here and the process that reads it is
      here: a server asked to send would have to take the agent's word for what was allowed, and a stolen token would
      then test the team's network from inside it. The SNMP part of `test_address` is the exception, being the
      diagnostic of a target, which the server asks as it asks it everything.
  - **What needs a secret or sends something for good is the person's**: a RADIUS login, a test message to a syslog
    collector, a DHCP request, the packet that wakes a machine, a load on a time server. The Assistant proposes the tool
    (`open_tool_propose`): a card whose button opens it with the address filled in, and starts nothing.
  - **What a test found is said in the window's own sentences**, in English, with how bad it is
    (`internal/worded`). The packages give codes; `en.json` has the words, and a test holds every code to the sentence the
    window shows for it.
  - **What SnmpLens does is read and not remembered.** `docs_search` and `docs_read` give the pages the window shows, by
    the window's own search, and the agent cites the address of what it read. In the Assistant that link opens the page
    in the documentation's window: any other link an agent writes is drawn as its words.

- [x] **12. Everything SnmpLens has gained, and proposals from outside.** Asked for on 2026-12-29: each feature is to be
  within an agent's reach, in as few calls and as few words as it can be. Six tools read what none did, and four more
  propose; the rest extends tools there were.
  - **Read**: `incidents`, `maintenances`, `availability`, `alert_rules`, `models`, `discoveries`, `plans`, `simulator`, `diagnostic`. `events` says which incident one is
    in, `sessions` what is in alert now and the model a session follows, `clocks` how the watch of the time servers
    stands and `problems` what it alerts about, `targets` which devices are simulated, `plans` (asked to `compare`) what of one is in place and what is not as it was
    drawn, `mib_describe` which other modules
    define an object.
  - **An alert rule is read by its name and its conditions, never by where it sends**: the address of a webhook is a
    credential as often as not, and what a delivery ended in may name either. So it is made where the rules are kept, and a
    server sends none of it (`TeamAlerting`), to an administrator's agent alone.
  - **A repeated discovery is read only where its range is one the network tests may reach**: what it found is a list of
    addresses nobody granted. The others are counted, and not named.
  - **What runs in the window is asked of the window** (`internal/app/agentwindow.go`), on a line of its own beside the
    supervision's (`localctl.Window`): the simulated devices live there and nowhere else. Closed, their file says which there
    are, and that nothing runs.
  - **The cables** came after (#438): the type and the ID a person wrote are on the links of `topology`, which finds one by its ID
    (`cable`), and `cables_propose` writes down those of a list the person gave. An agent never makes an ID up: it is on a label.
  - **Proposed**: an incident to open or to add to, devices to watch with models, a plan to draw or to add to, and all that
    is done to a simulated device. One tool for each of the four, by what it is about and not by what is done: seven for the
    simulator alone would be read by the model at every question. `open_tool_propose` opens any place of the window.
  - **The window works a proposal out again from the proposal alone**, by the function the agent's process answered with
    (`CheckIncident` and `PlanIncident` are one rule), as it does for values to write. The devices are asked for their rows by
    the window, once: the card shows what will be polled, and that is what is.
  - **An agent connected from outside may propose, on a switch of its own**, off until it is ticked (`Access.Proposes`). Its
    process hands the proposal to the window, which draws the card in the Assistant's panel with the agent's name on it, never
    opens the panel over what is being done, and counts those that wait on its button. The same tools, so the same checks: the
    switch adds them to a session that is open and takes them away (`list_changed`). `proposals` says what became of each. Ten
    wait at most, none is taken by a window that is locked or by the classic one, and a card that arrives under the pointer
    answers 0.7 s later.
  - **What stays the person's**: the settings, the destinations and their rules, the accounts, the backup, a deletion of any
    kind, and pressing the button. The Assistant opens the place, and does nothing there.

## In a team

`SnmpLens mcp` follows the window it is beside: once that one works on a server (`server.md`), the targets, the MIBs,
the journal, the sessions and the maps the agent is answered from are the server's, and the server is what asks the
devices. The tools, their names and their bounds do not change, and the same tests hold them on both sides.

- **What reads is still one file** (`internal/app/agentreader.go`), over the same connection a window makes. What
  differs is `internal/app/teamagent.go`: whose access is read, what the agent comes in with, and when the connection
  is made. That is when something is asked, and it is closed ten minutes after the last question.
- **It comes in with a token of its own**, made by the server when the person switches the agent on, kept in the
  operating system's store beside the window's. A connection made with it reads and does nothing else
  (`internal/server/rights.go` says of each call whether an agent has it), so what an agent's process holds is less
  than what its owner does.
- **What was ticked is kept for that server and that person**, apart from what this computer alone allows: joining a
  server grants nothing of it, and leaving it takes nothing away here.
- **Each question is written twice**: here, where the person sees it, and on the server, where the administrators do.
  One the server could not write is not answered.
- **It has to be allowed by an administrator first**, account by account, and is switched off by the window as soon as
  it is not any more. The same goes for the values it may propose and the right to write to the devices.
- **The network tests leave from the person's computer**, and their switch and their list are kept for that server and
  that person, as what was ticked is. The reference servers are the team's.
- **A card is applied by the window**, with the rights of the person: a correction for whoever may change the MIBs, a
  dashboard for an operator, values for whoever may write. For the others the card says who could.

## The assistant

Decided on 2026-12-22. A panel in which the person asks and the agent they already have answers, with the tools above.
SnmpLens has no model, no key and no account of its own: it starts the program installed, as its owner, signed in as
they signed it in.

- **Only a program that can be held to SnmpLens's tools.** What a device sends reaches the agent, and one with a
  shell could be talked into using it. Claude Code can be: `--tools ""` leaves it none of its own,
  `--strict-mcp-config` no server but ours, `--setting-sources ""` none of the person's hooks and plugins. Checked on
  2.1.355, whose session then lists our tools and nothing else; the panel checks that list at every start and ends a
  session that has more. The Agent Client Protocol, which several agents speak, has no way to say it: "Permission
  requests are advisory", its security page writes. So a program is added here once it has been seen to obey, one at a
  time; the others are connected from outside, as in step 3.
- **It proposes, the person applies.** A MIB corrected or a preset written comes back as a proposal the window shows
  — a difference in the editor, a preset with its cost and its problems — and nothing is written until it is
  accepted. The proposal is a call of a tool, which the window sees go by with everything it was given
  (`internal/assistant`): the agent's process checks it and writes nothing, and the window draws it as a card whose
  button applies it. An agent connected from outside has them when the person says so (step 12). What became of a proposal is told with the next question.
- **What it is told of the window is what the person sends**: the trap, the rows or the file they ask about, shown
  above the question before it leaves. And where they are — the tab, what is chosen, the filters, the period — in one
  line that opens on the very text sent, with a cross that leaves it out from then on.
- **Its name is the Assistant.** The program behind it is named in plain words where it is chosen, never in the
  panel's own name. Anthropic's page on Claude Code (code.claude.com/docs/en/legal-and-compliance, read on
  2026-12-22) says that running it inside one's product requires agreeing to its Commercial Terms of Service, with
  conditions: the binary unmodified, no sign-in method taken away, the usage neither resold nor paid for, each person
  on their own credentials. The panel is built to those conditions; the page does not say whether starting the copy a
  person installed counts as running it in the product. The maintainer decided on 2026-12-22 to release the panel.
  The page carries no date: read it again when the panel changes how it starts the program.

Later, if asked:

- [ ] **Other things to propose**: acknowledging events, a discovery, fetching a module.
- [ ] **The journal and the history with nothing running**, read from `monitoring.db` opened read-only, which WAL
  allows beside a writer.
- [ ] **A remote agent**, over HTTP with authorisation, once a person needs one.
