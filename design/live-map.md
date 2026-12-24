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

## Colours

- **Green**: it answers.
- **Orange**: it answers, and has an alert nobody acknowledged: a trap, or a reading out of its band. An alert that
  ended by itself is none: the port whose linkUp followed its linkDown, the reading back in its band.
- **Red**: it does not answer, and the reason is in its details.
- **Grey**: only heard of, or not asked yet.

Never by the colour alone: a mark at the corner of the device says it as well, with the number of alerts.

A trap is known by the address it came from, which is any of the device's, so all of those it gives are looked for.
The details list the alerts and acknowledge them.

## One's own picture

A PNG, JPEG or GIF of the backgrounds folder, through the gate the dashboards' pictures face (`pkg/imagegate`). The map
takes its shape, and the devices are placed on it by hand.

## Progress

- [x] 1. The map that stays: several maps, the period, the state and the lost links
- [x] 2. Alerts: orange, the details, acknowledging
- [x] 3. The picture
