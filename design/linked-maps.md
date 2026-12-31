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

## From one map to another (`topowhere.go`, `topofind.go`)

A cable that leaves the map of a site ends on a device of another one, which is on it for that alone. Five things follow
from it.

- **The panel of a link says where its two ends are**, under each: "Paris · Floor 2 · Room B2 · Rack 3 · U12", whatever
  the map is gathered by. It is worked out over the whole network, since a site is told by what the others say, when a
  panel asks for it, and kept until the network or the target list changes.
- **The far end leads to the map of its own place** ("Open the map: Paris", in the panel of the link, of a joined line and
  of the device, and in its menu), made if there is none. From the map of a floor a cable to another site leads to that
  site and not to a floor of it: the outermost map the two are apart on is the one taken (`farPart`).
- **A path is followed over the whole network** and drawn on the map shown. An end that is not on it has the path shown on
  the nearest map with both; one that only goes through elsewhere says so and offers that map.
- **What is looked for is looked for on every map.** The devices that are not on the one shown are listed under the
  field with the maps they are on, those most like it first, and Return goes to the first. A target that is on none is
  said to be, with its sheet: nothing is added to a map by a search. The maps are read a few at a frame, on a page of their
  own (`readPage`), only while something is looked for.
- **What stops with a device is counted on the whole network** (`cutWith`), and so is what the network depends on. Counted
  on the part, the router of a site cut nothing off: what is behind it is on another map. The line says how many of those
  cut off are on the map shown, which is what is drawn as such. A device is said to be one the network depends on only
  where it is drawn, on the map it is on.

**Going back is to where one was**, with what was chosen there: a jump (a cable, a path, a search) remembers the map it
left (`mapCame`), and "Back to Lyon" and Alt+Left go there before they go up. The names over the map still say what it is
a part of. A jump is forgotten once a map it does not lead to is chosen in the list, and going back by the same cable is
going back, not a third step.

## Two cases that would go wrong

- **A map that comes to be read from the other end.** "Behind" is read from the root of the network, the device nearest to
  all the rest, which moves when a site is added. So what the device hung from is kept (`up`), and when it is found behind
  the device, the part is everything but the way to it.
- **A part that is no more**: the switch was replaced, the site has nobody left. The map says so and has its way back;
  nothing is deleted, since the device may only have been off when the map was read.

A document written by hand may hold a part of itself, or of a map that is not there: those are left out when it is read
(`readParts`), as is anything more than eight maps deep.
