# What the devices of the map are gathered by

The outlines of the map were the IP networks and nothing else. What the devices say, and what the layers read
(`map-layers.md`), is enough to gather them by something else: a map of three sites is read by site, a question about
telephones by VLAN, a cupboard by switch.

The native window's alone.

## The rules

- **One thing at a time.** "Group by" in the toolbar gives the map its outlines and its places. Two sets of outlines over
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

## The networks as a layer

When the outlines are not the networks, these are a layer like the others: a halo in the colour of its network around each
device, the list in the panel, and a press on one lights all its devices wherever they are. Two networks met in one outline
do not have the same colour, for as long as there are colours.

## How a large group is laid out

The forces between forty devices of one site left most of them against the edges of the square they were given. What hangs
from one device alone is now around it, in rings, and these fans are placed by the links between them (`fans`).

## Not done

- Two switches of one number of VLAN at two sites that nothing joins are two VLANs. They are one group here, as they are one
  line in the layer, which says that it is in parts.
- A group in a group: a site and its floors.
