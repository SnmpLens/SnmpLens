# Monitoring, by device

On 2026-12-27 the user found the Monitor tab hard to work with: "a page where one scrolls for twenty-five years". It
is a card a session, in the order they were made, each with a tile and a chart for every value, under the form that
starts another; and what the map, a device's sheet and the traffic view keep watching ends there as well. Somebody
comes to it with a device in mind, or with what is wrong, and never with a session. This is the plan agreed on
2026-12-28, over seven drawings.

| # | What |
|---|---|
| 1 | The page: a line a device, the device beside it, and the same list by what is watched. Nothing polled changes |
| 2 | "Watch…": several devices at once, by a model that fits them or for one object; and from the map |
| 3 | The models: changed in one place, then applied to those that follow them |
| 4 | A model given by itself to the devices that are found next |

A **model** is what a preset was: what to read, how often, within what limits, how its rows are found and which devices
it is for. It is one notion and one file; "preset" stays its name in the files and in the code. The format is 3: which rows
are taken, the several ways a figure is given, the states that are wrong, one value made of many rows, and the devices a
model is for by what they have. A preset that needs none of it keeps the format it had. A **dashboard** is a view somebody chose. **Monitoring** is all that is watched, sorted by itself. A **profile**
is SNMP identifiers and nothing else.

A session stays what is polled and stored: one for a device and a model, or for what was asked by hand. No page is
about one any more.

## 1. The page

- [x] Merged (#413).

**A line is a device**: its state, its name, the worst of what is read of it in words ("Gi1/0/24 at 94 % of its speed
for 12 min"), the last hour of that value with its limit, what is watched, and when it was last read. What is wrong
comes first, the worst before the rest, and then the others by site, by group, by kind of device or by nothing, each
folded on one line that counts its states.

**The states**, the worst first: does not answer, in alert, attention, normal, paused, and not read yet. In alert is
what the supervision has raised and not closed: it is asked for it (`MonitorStanding`), since a window that worked it out
from the readings would say alert before the time the limit has to hold for. Attention is a value past its first level,
or past its limit for less than that time, or past a limit that raises nothing.

**What a value is about is read from its OIDs** (`pkg/watch`): a port, a disk, memory, a processor, a sensor, a UPS, an
access point. Nothing has to be filed by hand, and what is not known goes with the others. A port has one line, with
its use both ways, its errors and its state under it.

**The device opens beside the list**, a line for each port, disk or figure, what is wrong first and then what is used
the most; a chart is drawn once its line is opened. Over 24 hours, 7 or 30 days it is read from the database, a
question for a session as on a dashboard.

**The same list by what is watched**: every disk of every device, the fullest first. What is ticked is drawn in one
chart under it, and its limit is changed for all at once.

**What a page of five hundred devices reads** is the last value of each series when it opens, then what the supervision
says as it polls. The curve of a line is asked for once the line is on screen.

**A limit may be a device's own**, over the one of its model (`Thresholds.Own`): arranging the dashboard or applying the
model leaves it.

The classic window keeps its page, which reads the same sessions, and its document.

## 2. Watch

- [x] Merged (#413).

**With a model.** The devices are chosen by group, by site or one at a time. Each is asked what it is, and the models
that fit are proposed with what each reads, for how many devices and how it knew them: the sysObjectID, or a table the
device answers. Which devices none fits is said. A device that follows a model already is not given it twice, and the
cost is said before anything starts.

**One object.** Devices, an object by its name, its OID or some words, the rows found on the device, raw or by the
second, an alert above a value for a time, and what it reads now. A value computed from several is written there too.

**From the map.** What nothing watches is said on the line under the map, with the list of them and a button that leads to
this dialog; the menu of a device opens what is watched of it, or this dialog, and a link that is watched shows its chart.
A dashed ring was drawn for "not watched" at first: on the map it already means "only heard of".

## 3. The models

- [x] Merged (#413).

A model that was changed changes nothing by itself: the page says for how many devices it would, what would be read
that is not, how many would be in alert now, and does it when it is asked. The history is kept, and so is each limit
that is a device's own. What came with a file and what somebody imported are listed together: nothing tells them apart.

The library that was in the settings is this page; the settings keep the pictures under the maps.

A window and a server of two versions: what a limit or a widget holds that one of them does not know is not dropped in
silence. Each says the format it keeps whole, and what needs a later one is refused.

## 4. The next ones

- [x] Merged (#413).

A model may be given to the devices it recognises as they are added, by a discovery that repeats or by hand, all of
them or those of a group; one that recognises no device, to all those of a group. It is said in the journal. It is
switched on from the page of the model, or by a tick as others are being watched. A device that does not answer is asked
again for some days, then given up, which is said too. On a server it is the server's to do and an administrator's to
decide.
