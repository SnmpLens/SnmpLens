# The Network tab's list

The Network tab had eleven views in a row, one of them called Tools and holding a row of its own, one of which, the
time servers', held a third. On 2026-12-26 the user asked for no more tabs inside tabs, no new tab in the bar at the
top, which is full, and no column at the left, which takes its width from the map. Six layouts were drawn; the one
chosen is a list that drops over the page.

## The list

- **A press on Network shows every tool, by what it is for**, over the tool that is open: its icon, its name, a line of
  what it does, and what is going on in it. It leaves when one is chosen, by Escape, or by a press beside it.
- **Nothing of it stays on the page.** The row of views is gone. The page begins with the tool's name, which opens the
  list as the tab does; on the map the name is in the map's own bar, so the map has all the height as well.
- **It opens by itself once**, the first time the tab is opened. After that the tab opens on the tool it was left on,
  which is kept from one start to the next (`snmplens_native_layout`), and a second press shows the list.
- **It is searched from the keyboard**: the field has the focus, the arrows move, Enter opens. An address typed there
  goes with the person to the tool they choose.
- **The MIB tree is folded on this tab**, to its rail. None of these tools starts from the tree, and it had more of the
  map's width than any column would. Unfolded there, it stays unfolded there.

| See the network | Test | Find | Handy |
| --- | --- | --- | --- |
| Topology, Port map, Traffic, Routes, VPN, Clocks | Test an address, Ping, Traceroute, SNMP diagnostic, DNS lookup, Time servers, TLS and certificates, RADIUS test, Syslog test | Discovery, IP scanner, DHCP servers | Subnets, Wake-on-LAN |

A tool that comes later has a place already: it is a line of one of the four, and nothing else moves.

## Steps

1. **The list**, and the four Tools as tools of their own.
2. **The time servers on one page.** What it does was in four pages: NTS is a box to tick beside the server, the load
   test a button that opens its form under the server's, and this computer answering as a time server goes to the
   Simulator, where the other things this computer pretends to be are.
3. **The servers one refers to are in the settings**: the time servers and the DNS servers of the network, named once,
   offered by the tools that ask one, and compared with by the Clocks. The DHCP servers that are the network's
   own are beside them, any other that answers being a stranger.
4. **Everything about one address**: an address typed in the list can be tested by all that applies to it, a line a
   tool, each leading to the tool with its details.

## Everything about one address

- **It is what Enter does on an address or a name typed in the list**, and it asks at once: whoever chose it has said
  all there is to say. It is a page as well, with a field, for the next address, and is opened from the menu of a device
  on the map and from the details of a machine the IP scanner found.
- **It asks nothing of its own.** Each line is what a tool answers with the least it needs, all of them at once: the
  name in the DNS, four echoes, the way there in three rounds, thirty ports with what they say, the certificates of up to
  four of them, the SNMP diagnostic, two readings of the clock, whether it answers DNS questions. What nothing there answers to is named on one line, since a missing service is no fault.
- **Identifiers are sent to a target and to nobody else.** An address that is none has a line that says so, and leads
  to the diagnostic, where some are chosen.
- **A line opens its tool with what was found in it**, so nothing is asked twice; the ping and the scan open on the
  address, their pages being of what is under way. Of a server's TLS its certificate alone was read, and its tool looks
  at the rest.
- **A certificate signed by itself is said in orange and not in red**: equipment is delivered so. An address that has the
  certificate of a name is held to that name, or every server asked by its address would be said to be another's.
- **A machine that drops echoes is not said to be off** when anything else answered.
- What needs a secret or writes something somewhere is left to its tool: the RADIUS test, the syslog test, a load.
