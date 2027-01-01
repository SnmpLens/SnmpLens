---
paths:
  - "pkg/maintenance/**"
  - "pkg/storage/maintenance*.go"
  - "internal/engine/maintenance*.go"
  - "internal/app/{team,agent}maintenance.go"
  - "internal/mcpserver/maintenance*.go"
  - "internal/native/maintenance*.go"
  - "design/maintenance.md"
  - "pkg/topology/outage.go"
  - "internal/app/*outage.go"
  - "internal/native/outage.go"
  - "internal/mcpserver/outage.go"
  - "design/outage.md"
---

# The maintenances

**Only what is sent stops** (`design/maintenance.md`): the polling, the journal, the incidents and every state shown are what they
would be. What is not sent is never sent afterwards; what is still wrong at the end is said once, in one message to each
destination that would have been told.

- `pkg/maintenance` is pure and is given the time. A window keeps the hours of an IANA zone, whose data the package embeds:
  Windows has none, and names its own otherwise (`zone_windows.go`, a table held to the registry's names).
- **An event is marked as it is inserted** (`Event.Maintenance`), since that is when the device was in one or was not. Whether
  it is withheld is the router's, a rule at a time (`withholds`, `Route.Always`), and is written with the event's routing,
  in its transaction.
- **An end leaves when its beginning had been told** before the device's maintenance began. Two that touch or overlap are one for a
  device (`goingBack`): no message in between, and what is left goes with the last (`keptByAnother`).
- The runs are begun and ended by one loop from the database (`pass`), so a computer that was off catches up. The end of
  one and its messages are one transaction, under an ID that a second pass would make the same.
- What is shown as not over (`left`) is all that is, sent or not; what the message says is only what had not been sent.
- **A new way for something to be told must ask**: the desktop's notifications and the toasts do (`Event.Maintenance`, and
  `maintenance` in a trap's payload, put there by `heard`).
- They are methods of `remote.Host`, not bound. On a server `teammaintenance.go` answers: somebody held to some groups plans for
  their devices alone, and changes none that is also of another's (`theirMaintenance`).
- A device is known by its target's address and by the addresses its traps come from (`maintained`), looked for when the window
  is kept. A target whose address changes is not followed, as sessions are not.
- **What its devices cut off is worked out in one place** (`design/outage.md`): `topology.Remember` is the network as every device
  last described it, `Remembered.Outage` what stops, and `Lifecycle.Outage` the one door, here or on a server, asked aside and
  never in a frame. The form, the map's "if it stops", the weak points and the agent go through it. What is not known is said
  (`Outage.Sure`), and with no map a maintenance is planned as it was before there was one.
- **The supervision knows nothing of the map**: `Device.Why` says whether one is worked on (everything is withheld) or `Cut` (only
  that it does not answer), and `Window.Near` which ports of which neighbours go down. All is settled when it is kept, `Near` and
  `Senders` by `App.maintained` and never by a form. `Device.Takes` and
  `Near.Takes` decide of an event.
- The window reads them again when `maintenance:changed` says so, once a second at most, wherever it is: their wrench is beside
  every state of a device (`maintenanceMark`). The dialogs are drawn by the shell, over the targets' window.
- A window's backup has those planned, not the times they were.
