# The Targets window

The native window's list of targets was the webview's dialog: 640 dp wide, one row a target with nine buttons, and four
forms that opened under one another. With twenty targets nothing could be compared, and nothing said where a device is.
It is a window over the whole application now, of three columns. The classic window keeps its dialog.

## What it shows

- **On the left**, what there is, and how many of each: the groups, the states (does not answer, never tested, switched
  off), and the sites once one is named. One choice at a time; what it narrows is the table.
- **In the middle**, the table: state, name, address, type, location, asset ID, group, identifiers, the day it was added.
  A column nobody has anything to say in is not there, and those that do not fit go, the least needed first. Which are
  shown may be chosen instead (see **The columns**). The search reads the notes and the whole of a
  location too.
- **On the right**, the target that is open; or those chosen, from the second one on; or those being added.

The two sides are widened by the line between them and the table, as the MIB panel is, by the pointer or the arrows, and
the table keeps room for its first columns. Its columns are widened by the line at the end of their header. One made
narrower leaves room for those that had none; one made wider makes the table scroll. All of it is kept from one session
to the next.

A click opens a target and a box chooses it, and the two are apart: ticking four must not choose five. A click elsewhere
lets go of those chosen, and so does Escape.

A state is told by a shape as well as by a colour: a disc answers, a cross does not, a ring was never asked, a dash is
switched off. It is what the last test gave, since the window asks nothing by itself; it outlives the window and goes
when the address or the identifiers change, since it is then about something else.

## What is written, and when

- **One target**: as each field is left, or at Enter. There is no Save to forget. Escape in a field gives back what was
  written. An address the list holds, or that nothing could be asked at, is said and not written.
- **Its own identifiers and transport**: by their own Save, in a form that takes the place of that part of the panel. A
  credential half typed must not be sent. Giving the defaults or a profile to a target that has identifiers of its own
  opens that form on the choice, since they would be lost by it.
- **Several**: by Apply, and only the fields filled in. The boxes stay ticked: it may not be the last thing to do.
- **Deleting** always asks. The dashboards and the history of what is deleted stay.

## Where a target is

Asked for in [#370](https://github.com/SnmpLens/SnmpLens/issues/370): site, building, floor, room, rack, position and
notes, each optional. It is kept with the settings (`targetLocations`), by address, and so carried by a backup; a target
renamed keeps it and one deleted loses it. The values other targets have are offered under the field being typed in,
those of the same site first asked for, so that one room is not written three ways.

The location the device declares (sysLocation) is shown apart, dashed, and can be copied: it is often years old, and it
is not SnmpLens's to correct. In a line, a location is its site and the two closest things known of it; in the device's
sheet, the whole of it. Anonymous Mode masks it, and offers none.

## What a register of assets calls it

Asked for in [#429](https://github.com/SnmpLens/SnmpLens/issues/429), so that a device can be matched to its record elsewhere:
one short text, with the fields of the location and apart from the notes. It has a column as soon as one target has one,
is found by the search of the window and of the map, and is in the device's sheet, in the map's table of devices and in the
list of targets saved as CSV. A device of a plan has one too, which its target is given.

It is kept in a field of its own, `targetAssets`, by address. In `targetLocations` it would have been lost: a version that
does not know a field of a location writes them all without it as soon as one target is changed, and in a team the windows
are not all updated the same day. It lives as a location does otherwise: an operator's to write, moved with its target,
gone with it, cut to the groups of whoever asks.

## Adding

Addresses are pasted or read from a file, one a line with the name after it, and given together a group, identifiers, a
location and a dashboard. **Detect** asks each address who it is with every identifier the person keeps, as a discovery
does, the SNMPv3 users before the communities. Then each target is added with the one it accepted, the name it gives when
none was typed, and the preset closest to it when that is what was chosen. Past twenty devices no dashboard is chosen by
itself: each one polls from the moment it is bound.

## Operations on one target

"Operations" in the panel opens the tab on that target alone, which it says above the form until its × is pressed.
Switched off, it is asked all the same, since the person named it; gone from the list, the next operation is refused and
said, never sent to every target instead.

## The columns

Nineteen of them, too many for a table: a few are shown, and the button at the end of the headers lists the others. Until
somebody chooses, they are those there is something to say in and room for; chosen, they are all there and the table
scrolls across. The choice is kept with the widths.

Half of them nobody writes:

- **When and how a target came** (`targetSince`, `internal/app/targetsince.go`), in the settings beside its place, by
  address: when it was added, when what a person wrote of it last changed, and whether it came by hand, from a discovery, a
  scan, the map, a plan or the simulator. `TargetBook.Dated` compares the book before and after a change, so whatever writes
  the targets dates them and nothing else has to. Switched off, a target is not changed. Those added before this was
  written down have no date, which is said by an empty cell, last whichever way the column is sorted.
- **What the device says** (`TargetSaid`): its type, its make, its model, how long it has been up. A test asks for it, in one
  or two short questions after the one every agent answers (`devicesheet.AsksWho`, `AsksWhoMore`), whose time is the
  response time. It is a document of its own, one on this computer and one for each server, since it is no setting: nobody
  should have to test five hundred targets at each start to read what they are.
- **What goes on**: the last answer is the newest of a test, a round of the map and a reading of the supervision; the alerts
  are asked of the journal while their column is shown; what is watched is the Monitoring page's own count.
