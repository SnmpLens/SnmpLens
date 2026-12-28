# Simulated devices are files, and each has a page

A simulated device used to be Go code, seventeen of them, and the file format a person could write (format 1) could only
say what a device answers: no parameter, no state to change, no breakdown. The file says all of it now, and a page is drawn
from it. Nothing of a device's behaviour is in the program any more: a device is a file, shipped in
`pkg/simulator/devices/` or imported, read by the same code either way.

## The file: format 2

Format 1 files go on working and mean what they meant. A file that uses anything below says `"formatVersion": 2`, so
that a version of SnmpLens that does not know it refuses it with a sentence rather than half reading it.

- `parameters`: numbers chosen when the device is made (`fans`, 1 to 7). They say how many rows a table has.
- `controls`: what is adjusted while it runs. A `level` is a number between two bounds, a `states` one of several, each
  with the number the MIB gives it. `each` makes one per row of a parameter: `Fan {#}`.
- `computed`: what follows from them, by a formula, and is never set by hand. It is why a device cannot contradict
  itself: the overall state is the worst of the fans, not another switch to remember.
- `objects`: what SNMP answers. `formula` in the place of `value`; `each` in the place of `instances`; `values` to answer
  a text for a number; a counter whose rate is a formula.
- `breakdowns`: several controls changed together, at once, later (`after`) or little by little (`over`), for a time
  (`for`) or until stopped, and again every so often (`every`).
- `notify`, on a control or a computed value: the notification sent on coming into a state, whatever brought it there.
  A step of a breakdown may send one too, for what is no state. An object of a notification may have a text of its own
  there (`{ "oid", "text" }`): several makes say every event through one object, which no request reads.
- `network`: which interface has the address. The standard tables (IP, TCP, UDP) are then made as they are for any model,
  and the device can be cabled. Its address is drawn for each device (`host` says which machine of its network it is), or is
  the way out of a VLAN of the bench (`vlan`), or one every such device has (`address`). It may have others, one of them its
  `provider`'s, and a `router` has routes. A port listened on and a connection may be there `while` something holds.
- `bgp`, `tunnels`: whom a router speaks with, and what goes over that. A session that falls takes the routes it brought,
  and a line that is cut takes the tunnels over it, in every table that says any of it.
- `interfaces`, `switching`, `neighbours`, `hardware`: the blocks. What no list of objects can say of a device that has
  ports (which bridge, in which VLANs, who is heard on them, what they are screwed into) is written once, and answered in
  every standard MIB that says any of it. They take rows and formulas.
- `host`, `ucd`: a machine, said once and answered by HOST-RESOURCES-MIB and by net-snmp's own. A printer among its
  devices has what it is doing and what is wrong with it, by name: `"errors": { "noPaper": "under(paper, 1)" }`.
- `while`, on an object or a line of a machine: it is answered only while the formula is not 0. A service that stops is not
  a state in most MIBs, it is a process that is no longer listed, and a datastore whose network is lost is a disk that is gone.
- `parts`: subtrees with a name, which a fault may be limited to.
- `translations`: the texts above in other languages, by the text itself. An `en` block says better what a MIB writes as
  one word (`predictiveFailure`).

A formula is numbers, `+ - * /`, brackets, names, `max min sum mean`, `over under is if round`, `draw`, and `since`, for how long
a control has been in a state. It has no loop, no text and no way out, and everything is bounded: a stranger wrote it. Inside `max`, `min`, `sum` and `mean` a control there are
several of stands for all of them; elsewhere for the row's own. A division by zero is 0, since a device answers something.

A text may hold what is the device's own: `{name}`, `{address}`, its line's two ends (`{line}`, `{provider}`), and
`{serial 5A9999E?}`, drawn for it, the same wherever the device says that pattern. `macOf` is the address of one of its
interfaces, or of a neighbour. Without them two devices of a model had one serial number, and a table that names the device
named the model.

A size goes by the parameters and by nothing that changes: a manager reads a disk's size once.

A parameter may be counted for each of another (`per`: 48 ports a member). Its rows are numbered one after the other, and a
name or an OID says where one is: `{#}` within its member, `{##}` its member, `{#members}` by name, `{100*#+10}` with the
arithmetic a make numbers its ports by. A step of a breakdown that names no row is about what goes with the row chosen: a
fan's member, a member's ports. Without that rule, a fan that stops heated every switch of the stack.

What is not in it, on purpose: a script, a path, an address. Only SNMP is simulated: a device made mute still answers a
ping, being this computer.

## While it runs

What a device is set to is one immutable state, replaced whole (`live.go`), as its tree is: a request reads one state from
its first varbind to its last. A value is worked out from the state and the time and nothing ticks, but for a device whose
state may change by itself (a level on its way, one that swings across a limit, a time that passes one), looked at once a
second.

A counter follows a formula by its integral, settled at each change: whatever is done to its rate, it never goes back,
which a manager reads as a wrap. It does not follow `since`: a rate that changes with the time alone is settled by nothing.

A port that goes down takes its rows with it: what was learnt behind it, its neighbour, the routes through it. A
line that is there `while` something holds goes the same way. Those tables
are made again and swapped in, and the counters and what a SET wrote stay. The device at the other end of a cable hears of
it too: the bench is planned again a moment later, once for however many ports moved. A SET that means something (shutting
a port down by `ifAdminStatus`) moves the control that says it, so the page and the manager see one device.

A breakdown lays its settings over the person's, and taking it away gives those back. Of two that set the same thing the
last one wins. Something set by hand during a breakdown is the person's from then on. What a person sets is kept with the
device, as its faults are; a breakdown ends with the device.

## The page

One per device, drawn from its file, in the simulator's window: the state it gives of itself, the controls by group, the
breakdowns, the faults of its answers, and what changed as a manager reads it. What needs a restart (address, identifiers,
parameters) stays in the editor.

Rows by the dozen are a wall: one square a port, a line a member, coloured by the state, and only the chosen one has its
settings beside it. Two hundred sliders are nobody's page.

A breakdown can be made there without writing a file. A shipped model is never changed: the breakdown goes into the
person's own copy of it, which their device then uses and which can be exported.

## Order

1. The format, the engine, the page, and one device entirely made of a file: an HPE server's iLO 5.
2. Ready-made blocks for what a table alone cannot say (ports, VLANs, neighbours), so that a file's device can be cabled;
   with a Juniper EX and a stack of PoE switches.
3. VMware ESXi, pfSense, then the rest of the list.
4. The seventeen moved into files, each held to what its Go code answered: what it had is there, object by object, but for
   what is drawn for each device. Each gained its page and its breakdowns.
