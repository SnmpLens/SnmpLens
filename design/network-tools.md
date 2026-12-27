# What a network administrator still leaves SnmpLens for

On 2026-12-23 SnmpLens was compared with the tools people use beside it or instead of it (iReasoning MIB Browser,
MG-SOFT MIB Browser, SolarWinds Engineer's Toolset, NETworkManager), from their own documentation. This is the plan
for what the user chose to add from that comparison. Each step is a pull request of its own, ticked here when it is
merged.

| # | What | Why a person leaves today |
|---|---|---|
| 1 | Small tools: DNS lookup, Wake-on-LAN, subnet calculator | Three things asked for daily that need another program |
| 2 | Several OIDs in one GET, a table that refreshes itself, a walk opened from a file | A walk a colleague sent can only be read in a text editor |
| 3 | Several sets of identifiers tried by the discovery | A network with three communities is scanned three times |
| 4 | Computed values, and the traffic of each port in percent | A counter says 48 000 000; the question is "is this port full" |
| 5 | A device's sheet in one click | System, interfaces, disks and processes are four walks today |
| 6 | Actions on traps: forward, run a program, wait before alerting | A link that flaps for two seconds sends an e-mail |

Not chosen, and not planned here: OAuth for e-mail, a command line, MAC vendors, Linux on ARM64.

**Everything new is drawn by the native window alone.** The classic one stays until it is removed and gets nothing
new, but it reads the same database and the same documents, so each step says what the classic window does with what
it does not know. What Go does (polling, routing, sending) serves both.

## 1. Small tools

A seventh view of the Network tab, **Tools**, with a switch between the three, since each has a table that wants the
height. Three more tabs beside the six there would not fit a window of 900 dp. (Since `design/network-list.md` each is
a tool of its own in the list.)

**DNS lookup** (`pkg/dnscheck`; what it looks into beyond the answer is `design/advanced-tools.md`). A name or an
address, a type, a server or the system's. Go's `net.Resolver` gives neither the TTL, nor the server that answered,
nor the response code, which are what somebody asks a lookup tool for, so the question is SnmpLens's own: UDP, then
TCP when the answer is truncated. The system's servers are read by Go itself: a `Resolver` that prefers Go's own
client calls its `Dial` with the address of the server it read, from `resolv.conf` or from Windows' adapters, so no
platform code is ours. An address typed is asked as its PTR.

**Wake-on-LAN** (`pkg/network/wol.go`). The magic packet, six `FF` and sixteen times the MAC, over UDP to port 9. A
broadcast to `255.255.255.255` leaves by one interface only, so the packet goes to the broadcast address of every
IPv4 network this machine is on, or to the one address typed. A machine that sleeps answers no scan, so the machines
woken are kept in a document of the window (`snmplens_native_wol`: a name, a MAC, an address), and the IP scanner's
rows offer to add one while it is awake. Nothing answers a magic packet: the window says it was sent, never that the
machine woke.

**Subnet calculator** (`pkg/netaddr/subnet.go`, pure). `10.1.2.3/20`, an address and a mask, or IPv6: the network,
the first and last host, the broadcast, the number of hosts, the mask and the wildcard, what the range is reserved
for, and its division into smaller networks. The network it finds can be sent to the discovery or to the IP scanner.
/31 and /32 have no broadcast (RFC 3021), and an IPv6 network has none at all.

## 2. Operations

**Several OIDs in one GET.** The OID field takes several, separated by commas or spaces, and "Add to the request" in
the tree's menu appends one. They go in one request (`Client.GetMany`, which already cuts at `MaxVarbindsPerGet` and
reads the error-status of each), so what comes back is one instant of the device. A target's answer is drawn as a
walk's is, one line per OID. The history keeps it as a GET whose value is a list, a shape both windows' history
already reads. An OID in error is a line that says so and does not cost the others.

**A table that refreshes itself.** A walked table gets a period (off, 5, 10, 30, 60 s). The next walk starts a period
after the last one ENDED, so a slow device is never asked twice at once; it goes on only while the table is on
screen, and nothing of it is written to the history, which it would fill. A cell whose value changed is marked until
the next refresh.

**A walk opened from a file, and saved to one.** `.snmprec` and what `snmpwalk -On` prints, read by the reader the
simulator already has (`pkg/simulator/walk.go`), which counts and locates the lines it cannot read. The result is a
walk like another: named by the loaded MIBs, drawn as a table when it holds one, compared with a live one in the
history. It has no device behind it, so nothing in it can be written or sent again: a SET offered on a row of a file
would go to a target named after the file. Saving writes `.snmprec`, the format that keeps the types.

## 3. Several identifiers in the discovery

The identifiers field becomes a list of the person's own: the defaults and each credential profile, ticked. This is
not a dictionary of communities and will not become one: SnmpLens tries what the person already holds.

An SNMP device says nothing to a wrong community, so an address that is silent costs a timeout per attempt. Two rules
keep the scan short and quiet:

- **SNMPv3 users first, together; communities only where no user answered.** A v3 message does not carry the
  passphrase, a community travels in clear: a device that answers a user is never shown the communities.
- **Attempts of one phase are sent at once**, so an address costs at most two timeouts whatever the number ticked.

A device that answers v3 with a Report (unknown user, wrong digest) is listed as "answers SNMPv3, none of these
users is accepted", which a scan cannot say today. Each result names the identifiers that worked, and adding it to
the targets gives it that profile. The window says before a scan with several communities that each device tried will
see them, and may send an authenticationFailure.

## 4. Computed values, and the traffic of each port

### The computation

A computed value is a name and a formula over readings of the same device:

```
rate(ifHCInOctets.3) * 8 / (ifHighSpeed.3 * 1000000) * 100
```

Numbers, `+ - * /`, brackets, an OID, and three functions: `rate(x)` per second, `delta(x)` since the last poll,
`max(x, y)`. Nothing else: no variable, no condition, no text. It is an arithmetic expression, not a language, so it
is bounded by its length (4000 characters, since a row's instance is put in it) and its number of OIDs (16), always ends, and can be read in a preset
written by a stranger. A person picks from a list first (percent of a total, sum, difference, bits per second) and
writes one only if none fits.

**It is worked out in Go, on the poll clock** (`pkg/monitor/tick`), after the fetch and before anything is stored.
The result is a reading under a key of its own, `calc:<hash of the formula>`, stored as any other. So a threshold, a chart, the CSV,
the minimum and maximum, the agent's `session_data` and the alerts sent with no window open have it with no change of
their own. Worked out in the window instead, it would stop being watched when the window closes.

Four rules:

- **`rate` and `delta` go through `CorrectedDelta`**, so a counter that wraps, or a device that restarts, reads as it
  does everywhere else.
- **A computed value never counts for reachability or for the overload guardrail.** `Ingest` calls a device down when
  every sample failed: a division by a zero speed is not a device that stopped answering. Samples carry `Derived`.
- **An operand is polled but not shown** unless it is asked for itself. Only what is shown is stored: a 48-port switch
  is 96 percentages stored each round, and not the 336 readings behind them. The cost shown before binding counts all
  of them.
- **No value is said to be no value.** The first round has no rate; a missing operand is an error naming it.

`sessions` gets a column `calcs` (added as `preset` was, and read only when it is there).

### In a preset

A widget may name computed values beside its OIDs, with `{#}` where the instance goes, so the discovery expands them
as it expands OIDs. A preset that uses one declares `"formatVersion": 2`: version 1.14 ignores a field it does not
know and would draw the raw counters under a title that says percent, where a version it does not know is refused with
a sentence. A preset without one stays at 1. `preset_format`, which the assistant reads, follows, and
`snmplens-community`'s checker builds through the same package.

### The traffic of each port

A view of the Network tab, **Traffic**: a device, a period, and a line per port with its name and alias, its state,
its speed, in and out in bits per second and percent of the speed, and errors in percent of packets, over 70 % and
90 % coloured. In and out are apart: a full-duplex port has its speed both ways.

- 64-bit counters where the device has them, 32-bit ones otherwise; `ifHighSpeed`, or `ifSpeed` when it is 0.
- A speed that is unknown gives bits per second and no percentage, never 0 %.
- While the view is open the window polls and stores nothing. **"Keep watching"** creates a session of the ports
  ticked, with their computed values and a threshold: that is when it becomes a history and an alert.

Two presets come with it, "Port traffic" and "Disk space", since `hrStorageUsed` over `hrStorageSize` is the same
computation.

## 5. A device's sheet

From a target, a discovery row or a port map's neighbour: one page about one device, read in one go and shown as it
arrives.

| Section | From |
|---|---|
| System: name, description, location, uptime, vendor | SNMPv2-MIB, IANA's registry |
| Interfaces: state, speed, addresses, traffic | IF-MIB, IP-MIB |
| Processors and memory | HOST-RESOURCES-MIB; Cisco's own tables when it is a Cisco |
| Disks: used, size, percent | hrStorageTable |
| Processes, by memory or processor time | hrSWRunTable, hrSWRunPerfTable |
| Installed software | hrSWInstalledTable |

`pkg/devicesheet` reads the tables and is pure, as `pkg/portmap` is; `internal/app` walks them, one device at a time
and cancellable. A section the device does not answer is left out and named at the end, so that "no disk" is not read
as "no disk space". The two long tables, processes and software, are read when their section is opened. Refresh reads
it again; the sheet exports to CSV. From it: watch a disk, watch the ports, open the port map.

## 6. Actions on traps

A destination and a rule are what SnmpLens already has (`pkg/notify`), with a queue that survives a crash, retries,
and says what failed. All three actions are built on it rather than beside it.

### Wait before alerting

A rule gets a delay, up to an hour: "send only if it is still there after 2 minutes". What it queues is held, and is
cancelled if one of these comes first:

- the same incident ends (a threshold back within range, a device that answers again: `CorrID` ties them);
- the event is acknowledged;
- for a trap, another trap from the same device says it is over. `linkDown` and `linkUp` are known, for the same
  interface; any other pair is written in the rule.

The end of an incident nobody was told about is not sent either. A held delivery is a row like the others
(`notify_outbox`, state `held`, its time in `next_try_at`), so a restart loses none, and it is cancelled in the
transaction that routes the event ending it. Two events a few milliseconds apart can be routed in the wrong order, so
a delivery being held also looks in the journal for an end that is already there. The delivery log shows what was
cancelled and by what.

### Forward

A destination of a new kind, **SNMP trap**: an address, v1, v2c or v3, a community or an SNMPv3 user (secrets, kept
as the others are), and "wait for an acknowledgement" for an INFORM, whose answer is what makes the delivery sent or
retried.

- **It forwards traps, and nothing else.** An alert of SnmpLens's own has no OID to be sent under: SnmpLens has no
  enterprise number and must not borrow one. The rule's editor says so when such a rule is written.
- **The varbinds go as they came**, types included. The journal keeps a value formatted for reading, which loses the
  octets of a binary string, so the payload also keeps those octets, and the delivery carries them.
- `snmpTrapAddress.0` carries the device's address (RFC 3584), or the next collector believes SnmpLens sent it. It is
  an IpAddress: a device heard over IPv6 is forwarded without it.
- **No loop**: never back to the address it came from, never to SnmpLens's own listener, and the same notification
  (device, OID, uptime, varbinds) is forwarded once in a minute. Two collectors that forward to each other would
  otherwise fill both.
- **In v3 the direction decides**, as for the simulator's notifications: a trap leaves under SnmpLens's own engine ID,
  which the receiver must be told and the editor shows; an INFORM under the receiver's, discovered when none is given.
- In v1 a notification holding a Counter64 has no form (RFC 3584) and is given up at once, said in the delivery log.
- **A burst leaves at once.** The queue read twenty deliveries every fifteen seconds, for all destinations together.
  Each now has its own worker, which goes on until nothing is due, and writes what it sent down in batches.

### Run a program

A destination of a new kind, **program**: a file and its arguments. This is the one item here that can harm the
machine, so its limits come before its features:

- **No shell, and nothing of the event in the arguments.** They are the fixed text the person wrote. The event comes
  as JSON on the standard input and as `SNMPLENS_*` environment variables. What a trap carries is written by whoever
  sent it, and on Windows even a quoted argument is read again by a `.bat`.
- **One at a time per destination, 30 seconds at most** (settable to 5 minutes), then it is stopped. What it prints is
  kept, 4 KB, in the delivery log. A code other than 0 is a failure, retried as any other.
- **Never from a file somebody sent.** A preset cannot name one. A backup restores it switched OFF, to be switched on
  by the person after reading it.
- **The service runs only what an administrator put there.** The service has its own account and holds every
  credential, and an ordinary user can be allowed to drive it: a program of their choice would give them that account.
  So it runs only programs from a folder administrators alone can write (`%ProgramData%\SnmpLens\programs`,
  `/etc/snmplens/programs`), checked at each run, and the window says so when the service supervises.
- Not in a Flatpak, whose sandbox would have to be opened to the whole system, and not in the browser demo.

What writing it settled:

- **The classic window cannot make, change or start one.** Its renderer draws what devices send, so the calls it has
  refuse the kind; its Test button runs the destination that is kept, and only one that is on.
- **On Windows the variables lose the characters `cmd.exe` acts on** (`" & | < > ^ % ! ( )` and the backtick), and
  everywhere the control characters: a `.bat` reads a variable as if it had been typed in the script. The JSON on the
  standard input has every value as it came.
- **A program is stopped with everything it started** (a process group on Linux and macOS, a job on Windows). One that
  leaves something running and ends well is a success.
- **A message that gathers several alerts is one run**, with each of them in `alerts`.
- **The service's folder takes programs, not interpreters**: the arguments are written by whoever may drive the
  service, so `python` in it would run whatever they write. On Linux the program is held by the service's own sandbox
  (no home directories, a file system it cannot write to).
- A program still running when SnmpLens closes is left to finish, and its delivery is tried again at the next start.

### What the classic window does

Its destination editor draws any kind it does not know as an e-mail, and saving would write it as one. Before a new
kind exists, it must refuse to open one and say that the new window edits it. A rule's delay is a field it does not
know and would drop on save, so it keeps what it was given.

## Order

1. Small tools. 2. Operations. 3. Discovery. 4. Computed values, then the traffic view and its presets. 5. The
device's sheet, which shows what step 4 computes. 6. Forwarding, asked for first, then waiting, then programs.

Steps 1 to 3 depend on nothing and on each other in nothing.

## Decided

1. **Programs**: kept, with the limits above, the service only running what an administrator placed (2026-12-24).
2. **Forwarding**: v1, v2c and v3 at once (2026-12-23).
3. **Releases**: steps 1 to 3, forwarding and the MIB import went out first, in v1.15.0; the rest in a later one.

## Progress

- [x] 1. Small tools
- [x] 2. Operations
- [x] 3. Discovery
- [x] 4. Computed values and port traffic
- [x] 5. Device's sheet
- [x] 6. Actions on traps: forwarding, waiting (`alerts.md`) and programs
