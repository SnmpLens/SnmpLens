---
paths:
  - "pkg/incidents/**"
  - "pkg/storage/incidents*.go"
  - "internal/engine/incidents*.go"
  - "internal/app/teamincidents.go"
  - "internal/native/incident*.go"
  - "design/incidents.md"
---

# The incidents

**One is opened and ended by somebody, never by SnmpLens** (`design/incidents.md`): what comes into it by itself is counted and
moves the time of the last event, and changes neither its status nor its severity. All it is about being back to normal is
said (`RecoveredAt`) and resolves nothing. An alert that begins and ends is an episode of the journal; keep the word
"incident" for these, in the interface as in the documentation.

- `pkg/incidents` is pure. `SubjectOf` is what decides that two events are of the same kind, over the rules' own
  `notify.IncidentOf`, so the pairs of traps a rule names are pairs here too.
- **An event is put in one where it is routed** (`eng.takes`), never on the trap listener's goroutine, and an error there never
  holds an alert back. What came between the moment somebody chose the events and the moment the incident was there is looked
  for afterwards (`Draft.After`).
- **An incident has its own copy of its events**: the journal drops them, and it says so (`Member.Gone`). The first 100 and the last
  400 that came by themselves are kept; `Incident.Events` counts them all, so nothing is worked out from the length of a list
  (`storyOf` says how many are lost, and numbers no occurrence then).
- A change gives what it was (`Edit.Was`): two people at once, and the second is told (`ErrOvertaken`).
- **They are methods of `remote.Host`, not bound**, so they follow the supervision to the service and to a server. There
  `internal/app/teamincidents.go` answers: somebody held to some groups sees those of their devices alone, and none that also has an
  event of another. Whoever is given one is asked of the accounts (`People`).
- The window is told by `incidents:changed` and reads again what it shows (`incidentsFollow`), at most every `eventsPause`: a
  storm must not have it read the database at each trap. Out of the Events tab a team alone is followed, since somebody may be
  given one.
- The dialogs and the menu are drawn by the shell (`incidentsOverlay`): a `kit.Menu` places itself in the window.
- A window's backup does not carry them; a server's does, with the whole database.
