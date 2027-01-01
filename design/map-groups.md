# What the devices of the map are gathered by

The outlines of the map were the IP networks and nothing else. What the devices say, and what the layers read
(`map-layers.md`), is enough to gather them by something else: a map of three sites is read by site, a question about
telephones by VLAN, a cupboard by switch.

The native window's alone.

## The rules

- **One thing at a time.** "Group by" in the *View* panel gives the map its outlines and its places. Two sets of outlines over
  each other would be read by nobody.
- **Each has its own arrangement**, kept with the map: going to the sites and back finds the networks as they were left. The
  infrastructure has its own as well, for each. "Nothing" begins with the arrangement it was asked from, without the
  outlines.
- **A group is named** by what makes it, and can be given a name by hand, the same on every map.
- **Nothing is asked of a device for it**, but for the VLANs, which are read as their layer reads them, and not drawn.
- **A device in no group is drawn beside**, not in a group of leftovers.
- **What changed group goes to its new one**, unless somebody put it where it is. When many did, or when what they are
  gathered by was read after they were placed, the map is laid out again.

## By what

**IP network.** As before: the network of the address a device is asked at.

**Site.** The first of these that says something:

1. the site written on the target, in the Targets window;
2. what the device says of where it is, sysLocation. That is free text: "Paris, 3rd floor, rack 12", "Rack 4 - PARIS" and
   "Paris DC1" are met on one network. Floors, rooms and racks are taken out, in the languages SnmpLens speaks, then the
   site is at one end of what is left: the end that says the same thing on both sides of the cables, or else the one with
   fewer names. An end that is the same everywhere is a country or a company, and is not it. A site a person wrote is looked
   for first in what the others say;
3. what the device is plugged into, a link between two routers and a tunnel leading elsewhere. Where nobody says anything,
   what the cables join is a group, told by the device in the middle of it.

The panel says how many of its devices are there by which of the three, and writes the site on its targets in one press,
under the name given to the group. That fills in the Targets window's field where it is empty, and nothing else.

**Floor, room, rack.** Where in its site a device is (`pkg/topology/places.go`, `topofloor.go`), from the same two places:
the fields of the target's location, part by part, then what sysLocation says that the site was not in. "2e étage", "2nd
floor" and "floor 02" are one floor; "Server room" is a room by its name; a rack is counted in its row; "U38" is a position.
A person who wrote another floor than the device says is right about the floor, and the room it says is of where it was. A
rack whose room one device alone says is in that room for the others, unless two rooms have a rack of that number.

What a telephone is plugged into says its floor, and neither its room nor its rack: the switch is in a cupboard and it is
not. A device nobody says the floor of is in a group that says so, in dashes, one for each site, and those that are targets
are opened in the Targets window from there, ticked, where the place is written on all of them at once. It is not guessed
from the core switch, whose cables go to every floor.

A title says what tells a group from the others: on the map of one site, "Floor 2" and not "Paris · Floor 2". A rack is
drawn as one: its devices under each other from the top unit down, eight to a column, and the layout neither turns it nor
exchanges what is in it. The rack's units are places in a list and not to scale: a map says what is where, and a drawing of
a rack is another tool.

The map a site is given (`design/linked-maps.md`) opens on its floors, a floor's on its rooms, a room's on its racks: the
next of them that tells some of its devices from the others.

**VLAN.** The VLAN of the port a device is plugged into: where what it sends without a tag goes, or the voice VLAN for a
telephone. Switches and routers carry several and are in none.

**Switch.** A switch and what hangs from it.

**Role.** Backbone switches, those other switches hang from; access switches; routers and firewalls; Wi-Fi; telephones;
printers; power supplies; servers and computers. LLDP has no word for a printer nor for a UPS: they are known by a table
nothing else has (Printer-MIB, UPS-MIB).

**Target group.** The groups of the Targets window.

**Nothing.**

In the infrastructure view, a grouping by VLAN or by switch has nothing to draw, since what it gathers is folded into the
switches: the page says so.

## Folded

A group can be drawn as one bubble, whatever the devices are gathered by (`topofold.go`): how many devices it is, a ring in
proportion to how they are, and beside it a figure for those that do not answer and one for those with alerts, since a
colour alone says nothing to some and one device among a hundred is a sliver nobody sees. The links that leave its devices
leave the bubble, one line for all those that go to the same place, as when links are joined.

- **Only the drawing changes.** Paths, weak points, counts, the search and the rounds are about all the devices. What goes
  to one that is folded goes to its bubble, and says which group to open.
- **What is folded is kept with the map**, for every gathering, in the infrastructure view as in the whole one.
- **The devices keep their places**, from each other, while the bubble is moved. Opened, a group is as it was left, where the
  bubble is now, and what is around makes room for it.
- **"Fold the groups where all is well"** leaves open whatever has a device that does not answer, one with an alert, and one
  that was never asked or is only named by a neighbour: it is not known to be well.
- A part of the map seen alone is seen open, but for what is behind a device, which may be most of the map.
- A device in no group, and a group of one, are not folded.

The traffic of the links within a folded group is not asked for: nothing of it is drawn.

## The problems, one after the other

The button that counts them, beside the states, lists the devices that do not answer, then those with alerts nobody
acknowledged, a switch before what hangs from it (`topoproblems.go`). F8 goes to the next and Shift+F8 to the one before,
the list open or not; one in a folded group is shown by its bubble. One that is well again by the time of the next press is
followed by what has its place in the list, not by the first. What depends on a device (weak points) and what is about to be
full (hot spots) are other questions and stay lists of their own.

## The networks as a layer

When the outlines are not the networks, these are a layer like the others: a halo in the colour of its network around each
device, the list in the panel, and a press on one lights all its devices wherever they are. Two networks met in one outline
do not have the same colour, for as long as there are colours.

## How a large group is laid out

The forces between forty devices of one site left most of them against the edges of the square they were given. What hangs
from one device alone is now around it, in rings, and these fans are placed by the links between them (`fans`).

## How hundreds of devices are laid out

Gathered by nothing, each device is a block of its own, and every block was compared with every other at each step and at each
round that parts them: 0.8 s for 500 devices, 3.5 s for 1,000 and 6.4 s for 2,000, the window held meanwhile (#472). Past
`manyBlocks` the blocks far away push as one (`farField`, a drawing cut in four again and again) and only those beside each
other are parted (`partedMany`): 0.1, 0.4 and 0.8 s, and the same drawing. Below it nothing changed.

Two drawings were wrong and are not any more. In one network where each switch has two ways up, the forces left the two at the
top all but on each other, and hundreds of devices in a heap: where making the whole wider would not part them, they are placed
as the networks are. And where many are one behind the other, each twice as far as the one before,
the drawing began hundreds of times larger than its devices need and stayed so (`starRoom`).

Two other things went through the whole map from each of its devices, at every redraw: which one is the nearest to all the
others (`farness`) and which devices are joined (`pieces` in `pkg/topology`).

## Not done

- Two switches of one number of VLAN at two sites that nothing joins are two VLANs. They are one group here, as they are one
  line in the layer, which says that it is in parts.
- A group drawn in a group, a site around its floors: a site is given a map of its own instead, which opens on them.
