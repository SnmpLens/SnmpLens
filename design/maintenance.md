# Maintenances: planned work during which nobody is alerted

Issue #443 asks for it. Whoever replaces a switch knows that it will stop answering, and so do its neighbours' ports, the
sessions that read it and the traps it sends while it starts again. Each of these is an alert, and each leaves. Switching the
rules off is done by hand, for every device, and forgotten afterwards. A maintenance says which devices, why, and until when.

## What was decided

- **Only what is sent stops.** The devices are read as before, everything is in the journal, a device that is down is shown
  down. What does not leave is the e-mail, the webhook, the syslog message, the trap to another manager, the program, and
  the notification of the desktop.
- **An alert that was not sent is never sent afterwards.** At the end, what is still wrong is said once, in one message to each
  destination that would have been told. When all is back nothing leaves: the count is in the journal's list.
- **The end of an alert that had left still leaves.** One that began before the maintenance is known to somebody, who would
  otherwise go on believing it.
- **One that has begun is ended, and never deleted.** Those that are over stay in the list, with what had not been sent and what
  was still wrong.
- **It is no acknowledgement, and it closes no incident.** What happens during one is put in the open incidents as ever.
- **An operator plans one.** It asks nothing of a device, so the right to write to them has nothing to do with it. A reader sees
  them; deleting one that is planned is an administrator's.
- **A rule may be told to send all the same**: a collector that keeps everything is not somebody who is woken up.

It departs from the issue on three points: the list is in the Events tab, beside the incidents, where one looks when an alert
did not come; no message says that all went well; and an alert's end leaves when its beginning had.

## What is planned

`pkg/maintenance` is pure and is given the time. A window has a reason, devices, a first time and how it comes again: every
day, some days of the week, a day of the month or the last one. It keeps the hours of a time zone, by its IANA name: what
begins at 23:00 begins at 23:00 on both sides of a change of hour. An hour the change skips is the first there is after it, and
one that comes twice is its first. A month without the day is skipped and not moved. One that comes again is shorter than a day.

A run is a time a window is. It is written when it begins, with the reason and the devices as they are then, so that changing
the window later changes no run. While a run is in progress its hours are changed by ending it or making it longer; its reason
and its devices are changed at once for one that comes once, and for the next times for one that comes again.

A device is the address the list of targets has. A trap says only which address it comes from, so the window has those the
device sends from: what its name resolves to and what the network map knows of it, less those another target has. They are
looked for when the window is kept. A device that is no target any more keeps the name it had.

Two maintenances of a device that touch or overlap are one for it: what is over with the first is told when the last is.

## Where it is

- `pkg/storage/maintenance.go`: a step of the monitoring database's tables, `maintenances` and `maintenance_runs`, and two columns of
  the events: `maintenance`, the run the device was in when it was journalled, and `withheld`, that a rule would have
  sent it.
- `internal/engine/maintenance.go`. The event is marked as it is inserted. The router asks of each rule whether what it takes is
  withheld, and writes that in the transaction that routes the event. A loop begins and ends the runs, from the
  database alone: a computer that was off begins at its start what is in progress, and ends what ended meanwhile. The end of
  a run and the messages it sends are one transaction, under an ID made from the window and the time it began, so
  that a stop between the two sends nothing twice.
- `remote.Host`, so it is the service's when a service supervises and the server's in a team. `internal/app/teammaintenance.go` is the
  server's side: somebody held to some groups of targets sees the maintenances of their devices, plans some for those alone, and
  changes none that is also of a device they do not see.
- `internal/native/maintenance.go` and the files beside it: the banner over the journal, the list in its place, the form.
- What its devices cut off, which are then in it for that alone, and the neighbours whose ports go down: `design/outage.md`.
- An agent reads them (`maintenances`), is told of them where it looks at what is wrong (`problems`, `targets`, `events`), and proposes one
  (`maintenance_propose`), which the person accepts.

A window's backup carries those that are planned, which are settings like the rules, and not the times they were, which are
history. A server's has the whole database.

## Steps

- [x] 1. The model, the tables, the time zones
- [x] 2. What is withheld, and the message at the end
- [x] 3. The server: rights, groups of targets, the record
- [x] 4. The window: the menu of the targets, of the Monitor and of the map, the form, the banner, the list
- [x] 5. The agent: reading them, proposing one
- [x] 6. The documentation, the five languages

## Left out

The hours of a maintenance in an availability (#442 needs them), correcting one that is over, SnmpLens itself as what is being
worked on, a maintenance per interface, asking somebody to approve one, and the classic window, which shows none of it: its
alerts are held back all the same.
