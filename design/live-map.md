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

## What is seen changing

A device goes to its place, one that is new appears, one that is gone fades, one that stopped or began to answer is
ringed, and so is every device that was read once Refresh was pressed. Under a second, and nothing is drawn again once
it is over. It can be switched off.

## Finding one's way

A field finds devices by name, address, vendor or network: the others stand back, and Return goes from one to the next.
A device chosen has its links in the accent colour with the port at each end. Buttons zoom, for whoever has no wheel.

## One's own picture

A PNG, JPEG or GIF of the backgrounds folder, through the gate the dashboards' pictures face (`pkg/imagegate`). The map
takes its shape, and the devices are placed on it by hand.

## Progress

- [x] 1. The map that stays: several maps, the period, the state and the lost links
- [x] 2. Alerts: orange, the details, acknowledging
- [x] 3. The picture
- [x] 4. Networks, their names, following as far as the neighbours go, the search, the motion

Not done: a device that announces nothing (no LLDP, no CDP) is on the map with no link. The tables of the switches that
learnt its address say which port it is on, as the port map reads them; the map could draw that link as a guess.
