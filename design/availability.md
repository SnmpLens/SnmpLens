# How available the devices were

Issue #442 asked for an availability report: how much of the last month each device answered, which ones are under 99.9 %, and
what the outages were, apart from what nobody measured. The mock-up was approved on 2027-01-01.

## What it is, and what it is not

The share of the time a device **answered over SNMP**. It is no proof that it worked: a switch whose agent hangs still
forwards, and one that answers may have lost every user port. The card says so.

Time is in one of four states, and the four make up the period to the millisecond:

- **answered**, **did not answer**: what was read;
- **not measured**: nobody asked it anything. SnmpLens was closed, the session was paused, the device was not watched yet. It
  counts neither way, and is said, with its reason where it is known;
- **maintenance**: in one that was planned for that device (`pkg/maintenance`). It is out of the count. A device that the
  maintenance only cuts off is in it; one that is merely near goes on counting.

`available = answered / (answered + did not answer)`, and `measured = (answered + did not answer) / (the period − maintenance)`.
Two figures, because one alone lies: 100 % over two days out of thirty is not 100 % over thirty. Under the least that is to be
measured, the figure is given and the goal is not judged.

**Nothing is rounded up.** 99.895 % is under 99.9 %, and is written 99.89 %; 100 % is written only when there was no outage
(`Goal.Shown`).

## What is kept

Not the readings: they go after thirty days by default, and a month of a hundred devices is millions of them. What is kept is
**stretches** (`pkg/availability`, `reach` in the database): this session found this device answering, or not, from one
moment to another. A device that always answers is one line, made longer in place.

- A stretch is written every two minutes and when it ends, so a power cut loses two minutes at most, and they are unknown.
- What a round found stands for three rounds, and a minute at least (`Held`), or the moment between two rounds would be
  unknown.
- They are kept 400 days, whatever becomes of the readings.
- **What was read before this existed is worked out from the readings that are still there** (`FillReach`), a day at a time in
  the background, once. `Answer.Filling` says that it goes on.

The issue proposed a table of hours and one of outages. Hours cannot be cut where a day begins in another time zone, nor by a
maintenance that is planned afterwards, and a table of outages would be a second account of what the first one says.

## What one question does

The window asks with the edges of its own days (`Query.Edges`): only it knows where they begin, and a day the clocks change is
23 or 25 hours long. One question is for every device. What was seen is merged at the time of the question:

- several sessions read the same device. It **answers when one of them has its answer**; it does not when one stopped having
  any, unless another goes on hearing it meanwhile, for longer than it waits between two rounds. A session with the wrong
  password is not a device that is down;
- an outage is never carried over a time nobody measured, and a maintenance in the middle of one does not make two of it;
- an outage is linked to the event of the journal that said it, and to the incident that **holds this event**, never to one that
  only overlaps it.

Two hundred devices, two hundred changes each, over ninety days: about half a second.

## Where it is

In the Monitoring page, which is where the devices are, and not in a page of its own: **now is one of the periods**, beside
24 h, 7, 30 and 90 days. The search, the grouping and the device's panel are the same. Over a period the list begins with what is
under the goal, the least available first, and a device is a row of bars, one a day or an hour. The panel's card lists the
outages, the incidents, the maintenances and the unmeasured times, each leading to what it is about.

The goal (`availability` in the settings) is one for all, and in a team an administrator's.

- **No PDF**: the page as a picture, the table to paste in a document, and two CSV files, whose first three lengths make up the
  fourth on every line.
- **The agent has the same figures** (`availability`), so "which devices were under 99.9 % this month" is one call.
- In a team, somebody held to a group is answered for its devices alone (`Answerer.MonitorAvailability`).
- The classic window shows none of it, and keeps the goal it does not know.

## Known

An address given to another device is one history. A device whose agent refuses whoever asks (a wrong community, a right taken
away) has not answered, unless another session hears it.
