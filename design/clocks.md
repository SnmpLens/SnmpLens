# The clocks view

Asked for in #386: whether the devices of a network agree on what time it is. *Network → Clocks*, on the model of the
Routes and VPN views: the devices chosen, read when asked, kept nowhere, nothing written to a device. It is the native
window's alone.

## What is read

A device says what time it is in one of three objects (`pkg/clocks`, `First`), asked together in one GETNEXT, with
whether it has either MIB about how it keeps it:

| Object | MIB | What it gives |
| --- | --- | --- |
| `hrSystemDate` | HOST-RESOURCES-MIB | the date, by the second or its tenth, with its offset from UTC or without |
| `cntpSysClock` | CISCO-NTP-MIB | an NTP timestamp, in UTC |
| `ntpEntStatusDateTime` | NTPv4-MIB | an NTP date, in UTC, none while it is not synchronised |

The first that gives a time with a zone is taken. Then, only where one of the two NTP MIBs answered, its tables are
walked: how the clock is kept, the stratum, the servers, which one is followed and the offset the device measures of
each. What they mean is the map's (`layers.ReadTime`), so the view and the Services layer cannot disagree.

SnmpLens sends no NTP request to a device: only to a time server the network refers to, when one is compared with.

## What is compared

The difference is with the clock of the computer that asks, which for a window joined to a server is the server. Or it is
with a time server of the network, among those named in the settings: it is asked how far that computer's own clock is,
and the difference of each device is corrected by as much, its doubt added to theirs. One that does not answer is said,
and nothing is then compared with it.

- **It has a doubt, which is said** (`Date.Within`): half of the time the answer took, and half of the second most
  devices give the time by. The time is asked in a request of its own, so that nothing else is waited for in between. A
  difference no larger than its doubt is written `< 1s`, and a clock is off only when it is by more than the limit and
  the doubt together.
- **A time with no zone is shown and never compared.** It is neither this computer's zone nor UTC: a clock an hour off
  and one in the next country look the same.
- **This computer may be the one that is wrong** (`ItIsYou`). At least three devices that follow a server, three in four
  of them within two seconds of each other, all as far from this clock: that is said first, or a computer that is late
  would be read as a network that is ahead.

## What is shown

One row a device, those that failed included.

- *Its time* as the device gave it, in its own zone.
- *Clock*: synchronised, not synchronised (it was given servers and follows none), or not said. Not said is a device
  with neither MIB: it may follow a server all the same, and nothing here reads as healthy.
- *Follows* and *Stratum*, the device's own; a server's stratum is in the details, beside its server.
- *Read at*: what a device said before it stopped answering stays, with a warning and the reason.

The details of a row name the object that was read, the doubt, and every server the device was given: whether it
answers, its stratum, and its offset as the device measures it. The CSV has the rows shown, in their order, with an
explicit offset for each time and `unknown` for a zone nobody gave.

## The clock that dates the events is watched

Asked for in #385: a warning when a time server is down, or when the clock is wrong by more than some seconds. It is no
other tool. The time servers are those the settings name already, and ticking a box under them has whoever supervises ask
them every few minutes; nothing is sent until then. What the supervision found is over the devices' clocks.

- **It is the supervision's** (`internal/engine/timewatch.go`), so it goes on with the window closed, in the system
  service and on a server, whose clock is then the one checked: it dates the events. What decides is `pkg/timewatch`,
  pure: a round's answers in, what changed out. The settings say what is watched and the supervision is told
  (`App.followTime`); it keeps it with how things stand, in its database, so that an alert ends in the next run.
- **Every server is asked at every round**, and none is the first and the others its spares: one that is only asked when
  another fails is found dead that day.
- **One miss is no alert.** Three in a row are, asked again a minute apart once one is missed. After a sleep, or when the
  system puts its clock right, what was counted is forgotten and a minute is left to the network to come back.
- **Who is wrong is a majority.** While at least as many servers agree with the clock as agree with each other against it,
  those that differ are accused. Otherwise it is the clock, and when no two servers agree none of them is accused beside
  it. The doubt of each answer, half of the time it took, is counted.
- **With no server left there is one alert**, and not one more for each server. An alert about the clock ends under three
  quarters of the limit, or a clock on the edge would alert at every other round.
- **What nobody looks at is not said to be well**: once a round is two minutes late the strip says since when the clock
  was not checked, and colours nothing green.
- The alerts are events of the system, each with its end (`CorrID`), so the rules, their pace and the destinations have
  nothing to know of them.
- The clock is never changed. Servers with a key and NTS are the analyser's.

`pkg/again` is what does something again and again, and sees that the computer slept: a discovery
that is repeated (`design/repeat-discovery.md`) goes by it too.

## Later

- Reading again by itself, while the view is on screen.
- The time from other makes' MIBs.
- An expected server, to say that a device follows another.
- The same reading for the assistant.
