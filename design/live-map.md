# A map that stays

The network map was drawn when asked and forgotten: a device that had stopped answering was not on it at all, and a
device moved by hand was back in its place at the next drawing. Asked for in #359: every target on it, its links kept
up to date, the state of each device in colour, and one's own drawing underneath.

It is the native window's. The classic one keeps the map drawn once.

## What a map is

A name, the devices chosen (every target unless some are), how far their neighbours are followed, whether the devices
that are only heard of are shown, a picture, and the place of each device. There may be several: a site, a floor, a
rack. They are a document of the window's (`snmplens_native_maps`), carried by a backup. What the devices said the last
time is another (`snmplens_native_map_seen`), which is not: it is read again.

So a map opens as it was left, at once, and is then asked whether it still holds.

## What is read, and when

- **By hand** at first: opening a page must not question a whole network. Then every 30 seconds, 1, 5, 15 or 60
  minutes, chosen once for every map, counted from the END of the round before, and only while the map is shown.
- A round asks each device for its uptime, with its own identifiers. The neighbours are walked again every five minutes
  at most, and only on the devices that answered: a table of neighbours costs a hundred times the question.
- A device that does not answer keeps the name, the place and the links it had. A link is lost when only
  devices that no longer answer reported it; reported by nobody while both ends answer, it is gone.
- Neighbours are followed none, one, two or three hops further, or **as far as they go**. Three hops and 64 devices
  were the classic window's bounds, for a map drawn while one waits. Here 500 devices are, and what is asked is bounded
  as well: a target always, and otherwise a private address or one on a network a device of the map is on. Without that
  a map would follow what the provider's router names into the provider's network, with the person's community. A
  neighbour that did not answer is counted, says why in its details, and is not asked again by a round of its own, only
  by Refresh: it costs a timeout each time.
- The map itself offers to follow the neighbours that gave an address, one hop further each time.

## Colours

- **Green**: it answers.
- **Orange**: it answers, and has an alert nobody acknowledged: a trap, or a reading out of its band. An alert that
  ended by itself is none: the port whose linkUp followed its linkDown, the reading back in its band.
- **Red**: it does not answer, and the reason is in its details.
- **Grey**: only heard of, or not asked yet.

Never by the colour alone: a mark at the corner of the device says it as well, with the number of alerts.

A trap is known by the address it came from, which is any of the device's, so all of those it gives are looked for.
The details list the alerts and acknowledge them.

## Networks

A map of forty devices linked by lines says who is plugged into whom, and not where one is. So the devices of one
network are gathered and circled, with its name on the line.

- **Found, not typed.** Each device gives its own addresses with their masks (`ipAdEntTable`, `ipAddressTable`). It is in
  the network of the address it is asked at, or was heard at; its other networks are in its details. A neighbour whose
  mask nobody gave is in the narrowest network known around it, or in a /24 (a /64 in IPv6) that is said to be assumed
  and drawn dashed. A /30 between two routers is a link and not a network.
- **Named by hand**, by clicking it on the map: a name belongs to the prefix, so it is the same on every map, and it
  finds the network's devices.
- Its name carries how many of its devices do not answer and how many have alerts, readable from as far as the map is
  seen: a floor that is down is seen before any of its devices.
- Its details list its devices, say who routes it, and look for more of them, by discovery or by the IP scanner.
- Its colour is none of those a state is said in, and not that of the networks beside it.
- It can be switched off in the map's settings. The devices then stay where they are.

**The places.** Each network is laid out by itself, then the networks as whole blocks by the links between them, none
over another, wide as the window is, the one everything hangs from in the middle; then each is turned, and its devices
exchanged, so that a floor's switch is on the side of its floor. A map laid out so is laid out again when its networks
change, unless somebody placed a device by hand: from then on, a device that is new goes among those of its network, and
nothing else moves.

**The shapes.** The same map as a star, a tree or rings instead, for whoever looks for something else in it: what hangs
from what, how far from the middle a floor is. The one everything hangs from is the nearest to all the others. A shape
is the map's, and is undone as laying out again is.

**Moved by hand.** A network is taken from anywhere in its circle, and what is linked to it follows a part of the way,
as if by a spring; the others make room, and none is left over another. A device alone does the same among those of its
network. What is let go of settles in under a second. Only what was held is said to be placed by hand.

**What somebody placed stays there.** Dropped over a device or a network placed by hand, what was held is put beside it,
and the other does not move: arranging thirty devices one by one moved those done first. What goes by still pushes it, for
as long as it is held there. Two things move it: laying the map out again, which Undo brings back, and opening a folded
group that was itself placed by hand, which has to have the room.

**What is arranged is kept, and the map says so** (`topokeep.go`). The line under it says "Saved", "Saving…" when that
takes more than a second, and "Not saved" with why and "Try again" when a write failed: it is tried again every ten
seconds by itself, and said aloud once. What is not written yet when the window closes is written then, after the write
under way.

**One line instead of many.** Fifteen telephones on a switch of another network are fifteen lines saying one thing.
"Join links" draws a line between two networks instead, with how many links it is, how many of them are lost ("12/15"),
and each of them with its ports in its details. It goes round the networks that are between the two.

**Where it starts can be chosen**: "Lay out from here", in the menu of a device or a group (`topostart.go`), for the core
the person thinks of, or the router the lines come in by. The map is laid out again from it, in any shape, and Undo brings
back what was there. The start is marked on the drawing, in the accent colour when it was chosen; one that was found is
marked in the shapes that show it, and pinned the same way. Each part of the map that no link joins to the others has its
own, and the last chosen of two that are linked is the one. It is the drawing's and nothing else's: what is behind a device,
what stops with it and which switch holds what are read from the links, as before. A device in a group has its group start,
and one a switch holds in the infrastructure view has that switch start.

## What a network stands on

A switch that stops takes a floor with it, and a telephone takes nothing: they are not drawn alike.

- **Shapes**: a diamond for a router, a square for a switch, a disc for everything else, whatever its colour says.
- **Sizes**: a switch or a router is as large as what is behind it, on a scale that is not the count's: one with 200
  devices is half as large again as one with 5. Seen from far it is never smaller than what can be pointed at.
- **Names**: those of the switches and the routers are written from as far as the map is seen, the one with the most
  behind it first, where the names of the others would be a grey mass.
- **Infrastructure** draws them alone, each with how many devices it holds ("+15"), in the colour of the worst of them:
  a telephone that does not answer is seen there all the same. The devices of one of them can be drawn among the others.
  A search, or an alert, finds what is held where it is held. This view has places and a shape of its own: arranged by
  hand, it takes nothing from the whole map, and the other way round.

## What a right click offers

The button that moves the map, pressed and let go of in the same place, opens a menu about what is under it.

- **A device**: centre on it, only what it is linked to, only what is behind it, the path from it or to it, what is lost
  if it stops, its sheet, a ping, its events, its own devices shown or hidden.
- **A link**: centre on it, alone, keep watching it, its ports and its real speed.
- **A network**: alone, its name, look for other devices.
- **The map**: fit it, the infrastructure, the weak points, lay out again.

**A part alone** keeps every place: it is the same map with the rest not drawn, and a bar says so with how many devices
there are. Escape, or "Show all", brings the rest back. It is not kept: a map opened the next day is whole.

**What is lost if it stops** colours what no other way leads to, as it would be, and the rest stands back. **Weak
points** lists the devices that would cut others off, the one that would cut off the most first. Both are worked out
from the links of the map: what is counted is what no longer reaches the largest part that is left, a link that is lost
is no way, and one that nobody reported is not known. The list says so.

## What a line says

- **Its width**: how many devices are behind it. It thins out as the network branches, and is narrower at the end that
  is farther from the middle.
- **Its colour**: the network it goes to. A link that is lost is red whatever it goes to.
- **Its dashes**: whole when both ends told of it, dashed when one did, dotted when nobody did and it is supposed.
- **What runs along it**: what goes through it, when "Traffic" is on.

**Traffic.** Read as a road map is: a link has two sides, one a direction, each in the colour of how full it is, green,
amber from half of its speed and red from 80 %, which is then written on it. Lights run along each side, few and quick
when it is free, close together and slow when it is full. It is what the ports count and nothing else: where nothing
was read, nothing runs.

- The octets and the speed of the ports at the ends of the links, every 15 seconds, only while the map is shown. A link
  is asked at one end, that of the device with the most links, so that a switch answers for all that is plugged into it;
  at the other when this one counts nothing.
- Off at first: with it a map asks every switch four times a minute.
- **Packets thrown away** (ifInDiscards, ifOutDiscards) are red whatever the share is: a port drops them when more
  comes than it can send on, and a burst does it on a link that is a quarter full on average.
- **Hot spots** lists the links that drop packets, then the fullest, with the highest share each reached since the
  traffic is shown, and when. A click goes to the link.
- **The real speed** of a link is written by hand, each way: a 100 Mbit/s subscription behind a port of 1 Gbit/s is
  full at 10 % of what its port says. It is the port's, so the same on every map.
- **Keep watching** makes a monitoring session of a link, of its real speed when it has one: the map shows what goes
  through now and keeps nothing, a session has a history and alerts.
- Links that were not drawn are read at once when they appear, not at the next round.
- A device's details, a link's and a joined line's have the figures.
- A map kept from before has no port numbers, and reads its links once more.

**The path** of an address is a light that goes along it, from where it leaves to where it arrives.

With the animations switched off the path has arrows, and the lights stand still.

## Links nobody names

A device without LLDP or CDP names nobody and is named by nobody: it was on the map with no link. The switches have
learnt its MAC address all the same, each on the port that leads to it, so the map supposes where it is plugged in.

- **Whose address it is** is what the devices say of themselves (ifPhysAddress, dot1dBaseBridgeAddress). One that two
  devices give is neither's.
- **The nearest switch** is the one with no other between it and the device: a switch is between the two when it is on
  the same port and has learnt them on two ports of its own. Of those that are left, a port that leads to another
  switch comes last, then the port with the fewest addresses comes first.
- **Behind a telephone, an access point or a switch that was not asked**, when one is named on that port: the link is
  from it, and has no port.
- **Only between parts of the map that no link joins.** What a device says of its neighbours is believed first, and a
  part with several devices is joined once.
- Drawn dotted, and the details say how sure it is: alone on the port, or with how many others.
- The tables are read on Refresh and every half hour at most, and only while some part of the map is apart: a Cisco
  switch answers its own a VLAN at a time. One that leaves three VLANs in a row unanswered is not asked the others.
- A place holds until its switch's table is read again without the device. It can be switched off in the map's settings.

Not done: a device that does not answer SNMP gives no address of its own. A router's ARP cache would give it.

## What is seen changing

A device goes to its place, one that is new appears, one that is gone fades, one that stopped or began to answer is
ringed, and so is every device that was read once Refresh was pressed. Under a second, and nothing is drawn again once
it is over. It can be switched off.

## What is lit

- **What is chosen**: a device has a glow and a ring of its own outside the one that says its state, and its name in
  full, however far the map is seen. A link has a glow along it, and its two ends are ringed and named. A network has its
  outline.
- **What the map goes to**, from the weak points, the hot spots, the search or "Centre on it", is shown for two seconds:
  a ring closes on it while the map moves, others leave it once there, and the rest stands back. With the motion off it
  is lit as long and nothing runs.
- **What a row of a list is about** is lit while the pointer is on the row, and the map does not move.

Nothing else is dimmed for as long as something is chosen: a device that stops meanwhile must be seen.

## Finding one's way

A field finds devices by name, address, vendor or network: the others stand back, and Return goes from one to the next.
A device chosen has its links in the accent colour with the port at each end. Buttons zoom, for whoever has no wheel.

## Layers

What is not a cable, such as the VPN tunnels between two sites, is drawn over the map when a person asks for it:
`map-layers.md`.

## One's own picture

A PNG, JPEG or GIF of the backgrounds folder, through the gate the dashboards' pictures face (`pkg/imagegate`). The map
takes its shape, and the devices are placed on it by hand.

## Progress

- [x] 1. The map that stays: several maps, the period, the state and the lost links
- [x] 2. Alerts: orange, the details, acknowledging
- [x] 3. The picture
- [x] 4. Networks, their names, following as far as the neighbours go, the search, the motion
- [x] 5. Links nobody names, supposed from the switches' MAC tables
- [x] 6. The shapes, networks moved by hand, joined links
- [x] 7. Widths and colours of the links, their traffic, the path in motion
- [x] 8. The infrastructure: shapes, sizes, names, and alone
- [x] 9. The menu, a part alone, what is lost with a device
- [x] 10. Traffic as a road map: hot spots, dropped packets, real speeds, a link watched
- [x] 11. The layers, the VPN tunnels first (`map-layers.md`)
