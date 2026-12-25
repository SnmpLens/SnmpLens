# A part of a map as a map (issue #381)

A map of three hundred devices is read a part at a time. What is seen alone (behind a switch, the links of a device, a
group) could only be looked at and left. Now it can be kept: "Keep as a map" beside "Show all", "Make a map of it" in the
menu of a device or a group and in a group's panel.

## What it is

**A question, not a list.** The map keeps which map it comes from and which part of it: `{"of": "1", "kind": "behind", "id":
"d:10.2.1.10", "up": "d:10.2.1.1"}`. Which devices those are is found again on the map it comes from each time either is
drawn (`topochild.go`, `partOf`). So a telephone plugged in behind the switch is on it at once, one that left is no more, and
no device is ever kept twice or forgotten on one of the two.

**The rest is its own**: the places, what it is gathered by, its shape, what is folded, its layers, the background. A map is
made as it was seen, places included; that of a site opens gathered by network, since one outline around everything says
nothing.

**It asks its own devices.** Refresh, by hand or at its period, asks the devices that are on it and nobody else, and what
they say is known to both maps. Following neighbours stays with the whole map, and so do the switches' MAC tables, which
mean something only when all of them are read: a few of the switches would put what hangs from the others on themselves.

**What its layers lead to is on it**: a tunnel with the router of another site shows that router, and not what is behind it.

## The way back

Over the map is where it comes from (`Network › Paris › Behind sw-3`), each a button, with "Back to …", which Alt+Left does
too. In the list of maps a part is under the map it comes from. Both keep their places and what is folded while one goes from
one to the other. Making a map of a part that has one opens it. Deleting a map deletes those made from it, after saying how
many they are: they are parts of nothing without it.

## Two cases that would go wrong

- **A map that comes to be read from the other end.** "Behind" is read from the root of the network, the device nearest to
  all the rest, which moves when a site is added. So what the device hung from is kept (`up`), and when it is found behind
  the device, the part is everything but the way to it.
- **A part that is no more**: the switch was replaced, the site has nobody left. The map says so and has its way back;
  nothing is deleted, since the device may only have been off when the map was read.

A document written by hand may hold a part of itself, or of a map that is not there: those are left out when it is read
(`readParts`), as is anything more than eight maps deep.
