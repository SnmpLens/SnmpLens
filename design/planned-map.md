# Plans: a network that is not there yet

Asked for in #404: a place to draw what is about to be installed, on the maps, without SnmpLens taking it for something
that answers.

## What it is

A **plan** is a map among the others, chosen from the same list, whose devices were drawn by a person and not read from a
network. It has the maps' canvas, search, gatherings, pictures and exports; it has none of what asks a device: no round, no
alert, no layer, no traffic, no path. Nothing is sent because a plan is open or changed, and nothing on it is counted in
what is wrong anywhere.

Three kinds of device, never drawn as one that answers or not:

| | Drawn | What it is |
| --- | --- | --- |
| Planned | dashed, in the accent | a name and a kind; a place, a group, a make, a model, an address, a subnet, a VLAN and notes if known |
| Existing | plain, in grey | already there: one of the targets, by its address, or a device nothing asks |
| Created | plain, in the accent | planned, and its target was created from the plan since |

A cable has two ends, a port at each if known, what it is made of, its type, its ID (`map-layers.md`, "What the cables
are") and notes. Green, orange and red say how a device
answers, and are on no plan.

## Where it is kept

`netMap` with a field of its own, `Plan`, so that all that draws a map draws this one. The document is another one
(`snmplens_native_plans`), an object with a field a plan: an earlier version rewrites the maps' document from what it
knows of it, and would write one that knows nothing of plans. On a server it is then a row a plan, with no table to add.
Both are read into one list and taken apart when written, each written only when it changed.

A plan, a device and a cable have IDs that are drawn at random: two people of a team who each add one at the same moment
add two.

It is read as a map's document is, what is out of bounds taken as absent: 64 plans, 500 devices and 1 500 cables each.
A credential has nowhere to be written in it.

## Drawing

- A strip of tools at the foot of the canvas: choose, cable, then a kind each, then "existing". A click puts the device
  there and goes back to choosing; with Shift the tool stays. A cable is one device then the other, or dragged from one to
  the other.
- A device moved moves alone, on a grid, and nothing makes room for it: a plan is drawn, and a map lays itself out. An
  outline is dragged with all that is in it. Near the edge the sheet grows, and what is on the screen stays where it is.
- What is chosen is described at the right by the form that changes it.
- Undo and redo, sixty steps, a text typed being one. They are forgotten once somebody else has changed the plan.
- A plan has one arrangement: what its devices are gathered by changes the outlines and moves nothing. "Lay out" does, by
  the shapes of the maps, and is a step as another.
- Gathered by where they are, by group or by subnet, what is not written is not guessed: a plan says what a person said.

"New plan" begins with an empty sheet, with a copy of the map shown (its devices there already, at their places) or with
a list, pasted or from a file: a name a line, then a kind, a place, an address and a VLAN.

## From the plan to the targets

"Create targets" lists the devices planned: which are ticked, their address, which may be typed there, the identifiers and
the group. One with no address, or whose address is a target already, cannot be ticked and says why. Nothing is written
before the button, which adds the targets as the Targets window does (`ChangeTargets`), with their names, their groups and
their places, and starts no monitoring. The devices stay on the plan, as created. It is an administrator's on a server.

A target that is deleted since leaves the device on the plan, planned again: the plan keeps the address, and what is
drawn is worked out from the list at each reading.

## In a team

Everybody sees the plans and whoever may arrange a map may change one. Somebody held to some groups sees of a plan the
devices of those groups, with the cables between them, and changes none: what they would draw without a group they would
not see afterwards. A plan with nothing of theirs is not told of.

A server says which documents it keeps when a window comes in (`Shares`). One from before the plans says nothing, and there
"New plan" answers that the server is of an earlier version: a plan drawn first would be gone once it refused it.

## On a file

A picture, an SVG and a draw.io drawing are stamped "Plan · not a live map", whether or not they are given a title, since a
file is read by somebody who has no window around it. The CSV of the devices has the columns a list is read by, then the state
of each, and so begins another plan; that of the cables says the ports, the medium and which are in place.

## Not now

- Comparing a plan with the network once it is there.
- Making simulated devices of a plan.
- A plan of a part of a plan; a plan with several views.
