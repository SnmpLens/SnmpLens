# Incidents: who is on it, what was tried, how it ended

Issue #400 asks for it. The journal says what happened; nothing says that somebody is looking into it, nor how it was
solved. An incident is that record: a few events of the journal put together, and what people write of them.

It is no other journal and no other page. It is in the Events tab, over the journal, and the journal stays what it was:
the events are not changed, and acknowledging them, taking them, how long they are kept and what is sent of them have
nothing to know of it.

## What was decided

- **An incident is opened by somebody, and ends by somebody.** Nothing opens one, resolves one or opens one again by
  itself. What the network says of its own recovery (a link that is back, a reading back in its band) is a line of the
  incident, which stays open.
- **The next events of the same kind come into it by themselves**, while it is open and unless the box is unticked: the
  same trap of the same device, the same port, the same reading. They count, and move the time of the last one. They
  change neither the status nor the severity.
- **What comes after it was resolved or closed is not in it.** The next incident about the same thing says which one was
  before it, when it is opened, and is linked to it.
- **An event is in one incident at most.** Put in another one, it leaves the first, and both say so.
- **What an incident holds outlives the journal.** It keeps its own copy of what its events said. Once the journal has
  dropped one, it is said to be gone from there and stays readable here. A device that sends the same trap for days
  must not fill the database: the first hundred and the last four hundred that came by themselves are kept, all of
  them are counted.
- **Each change is written down** with when, who, what it was and what it became. Two people changing the same thing at
  once: the second is told, and changes nothing unawares.
- **Alone, there is no assignee**: the field is a team's.

## What is of the same kind

`incidents.SubjectOf`. Something that begins and ends is known by what it is about and not by the correlation of one
time: the reading of a session, a device that stopped answering, the port a `linkDown` or a `linkUp` names, the
pairs of traps the rules give. Any other event is known by what the journal already repeats it by (`DedupKey`), and one
that is of no device is of the same kind as nothing.

## Where it is

- `pkg/incidents` is pure: what an incident is, what may be changed of it, what is of the same kind.
- `pkg/storage/incidents.go` keeps them in the monitoring database, a step of its tables: `incidents`, their events
  with a copy of each (`incident_events`), what they are about (`incident_subjects`), what was done and written
  (`incident_entries`). `events.incident` says which one an event is in, for the journal to show it.
- `internal/engine/incidents.go`: an event is put in an open incident where it is routed, off the trap listener's
  goroutine, before its alerts are written and apart from them, since an alert must never wait for this. What came between
  the moment a person chose the events and the moment the incident was there is looked for afterwards.
- `remote.Host`, so it is the service's when a service supervises, and the server's in a team. A server lets a reader see
  them, an operator open, change and annotate them, an administrator delete them, writes down who did, and shows somebody held to some
  groups the incidents of their devices alone: one that is also of a device they do not see is not shown.
- `internal/native/incidents.go` and the files beside it are the tab's part: the open ones over the journal, the one
  that is open at its right, all of them in the place of the journal.

A window's backup does not carry them, since they are history; a server's does, being the whole database.

## Steps

- [x] 1. The model, the tables, what comes in by itself
- [x] 2. The server: rights, groups of targets, the record
- [x] 3. The window: the open ones, the panel, opening one, all of them
- [x] 4. The report, the documentation, the five languages

## Left out of the first version

Opening one by a rule, resolving one when the network has recovered, escalation, an incident in what is sent, the
agent's tools, the classic window.
