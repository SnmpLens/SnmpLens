# What a maintenance cuts off, and where that is worked out

Issue #468 asks that a maintenance say, before it starts, what stops with its devices. The mock-up was agreed on 2027-01-01, and
so was looking at the structure first: this joins the map, the maintenances, the alerts, a team's server and the agent, which
have known little of each other so far. Each fault below was seen happening, in the window or in the supervision, and not only
read in the code.

## What is sound, and stays

- **The supervision knows nothing of the map.** It runs in a service, in `--headless` and on a server, where no window is. A
  maintenance holds all it needs to withhold an alert, and goes on without a map.
- **What the devices said last is kept**, whatever a map shows of it: a document of this computer, a table of a server's database.
  A map opens as it was left, and a device that stopped keeps its links.
- **`pkg/topology` and `pkg/maintenance` are pure**, and neither knows of the other.

With no map, nothing is worked out and nothing else changes: a maintenance is planned as it is today.

## What was not

The only thing that says what stops with a device is a method of the map's page. Asked from there, for a maintenance:

| Situation | What it said |
| --- | --- |
| The Network tab was not opened since the start | nothing at all |
| The map shown is a plan, or one of some devices | the device is on no map |
| The switch and what hangs from it have already stopped | nothing is cut off: nobody reports their links any more |
| Two sites joined by a tunnel, its layer not drawn | nothing is cut off; drawn, four devices are |
| Two sites nothing known joins | **nothing is cut off**, when it is not known |
| A device that is a target at two addresses | the other address is left out, and its alerts leave |
| SnmpLens is in the smaller part | the part it is in is "cut off", and the one it loses is not |

And of the alerts, with a switch in maintenance: the access point behind it is not in it, and its alert leaves; so does the
neighbour's, whose port went down.

Three more, of the structure:

- The network is drawn in four places (the map's page, the Monitor's sites, the agent's map, a round of the map), each putting
  together by itself what was said.
- The document of what devices said has two types, one in `internal/app` without the layers and one in the window with them. A
  server keeps the first: it forgets the tunnels and the routing sessions.
- A window of a team is not given that document: it knows nothing until its map is opened.

## What is decided

**One network, as it is when all is well** (`topology.Remember`): every device ever read, what it said when it last answered,
with its tunnels and routing sessions, whatever a map draws. What is cut off is asked of it (`Remembered.Outage`), and of
nothing else: the form, the map's "if it stops", the weak points, a server and the agent say the same thing.

**What is not known is said.** An outage has, beside what is cut off: the devices nothing was ever read of, those no cable is
known of, and how many devices nothing known joins to these. "Nothing else is cut off" is said only when none of the three is
there.

**It is seen from where SnmpLens is**: the part with the addresses it asks from, else with the devices of its network, else the
largest. In a team it is the server's addresses, since it is the one that asks.

**One door in the application** (`Lifecycle.Outage`), which is this computer's memory or a server's, as for all the rest. A server
answers of the devices the person may see, and says how many others there are. The window asks it aside, never in a frame.

**The list is settled when the maintenance is kept**, and the supervision is given it. It is not worked out again when the
maintenance begins: that would take a map where there is none. The form says when something more hangs from its devices.

**A device of a maintenance is in it for a reason**, which says what is withheld:

| | What is withheld |
| --- | --- |
| It is worked on | everything, as today |
| It is cut off | that it does not answer, and that it does again. A fault of its own still leaves |
| Its neighbour stops | what it says of that port, and of no other |

The reason is a field of `maintenance.Device` (`Why`) that an earlier version does not know: it reads the device as one that is
worked on, and withholds more, never less. The neighbours are in a list of their own (`Window.Near`) and not among the devices: they
are not in maintenance, nothing marks them, and an earlier version, which leaves the list out, sends what they say.
Each has the ports that lead to those worked on, an aggregate's with its members' (`Sighting.Over`, from `ifStackStatus`), and the
addresses its traps come from. Nobody chooses them: they are worked out when the maintenance is kept (`App.maintained`), where the
network is known, which is on the server in a team.

## Not done

- **Alerts tied to each other outside of a maintenance** (a switch that fails, and forty devices that no longer answer): the same
  network would say it, but the supervision would need the map. It is worth an issue of its own.
- **What a stopped server takes with it** (DNS, RADIUS, DHCP). The map's services layer knows some of it.
- **Reading the map by itself.** It is read while it is drawn. The form says when what it knows is more than a day old, and "See on
  the map" is where it is read again.
- **A computed value of a port** (`calc:`) is not known for one of a neighbour's port, and its alert leaves; so does the coldStart of
  a device that the switch powered.

## Steps

- [x] 1. The network remembered and what stops with some devices, pure, with a test for each situation above
- [x] 2. One type for what a device said; a server keeps its layers; the door, here and on a server
- [x] 3. The supervision: why a device is in a maintenance, and what is withheld of it
- [x] 4. The form, the list, and the map for several devices at once, all through the door
- [x] 5. The agent: `topology` (`ifStopped`, `ifMaintenance`) and `maintenance_propose` (`withCutOff`), with no new tool
- [x] 6. The documentation
