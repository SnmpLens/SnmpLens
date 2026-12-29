---
paths:
  - "pkg/simulator/**"
  - "internal/app/sim*.go"
  - "internal/native/sim*.go"
  - "frontend/src/utils/simulator.js"
  - "design/simulated-devices.md"
---

# Simulated devices as files, and the page of each

`design/simulated-devices.md` says why. The format is `custom.go` (what a file may hold) and `controls.go`
(what is new in format 2); `docs/snmp-simulator.html#simulator-live` is what a person reads of it, and its example is a test's.

**A device's behaviour is in its file, and no model is in Go.** A shipped one (`devices/*.json`, embedded, `shipped.go`) is read by the code an
imported one is, and has no privilege over it. What a file cannot say yet is added to the format, for everybody, and never
to Go for one device. A v1 file that uses something of format 2 is refused, so that a version that does not know it says so.
Its texts are in the file, `translations` included, and `modelName` and its neighbours read them in both windows: no key of
`en.json`. `TestTheShippedFilesReadAndAreTranslated` wants every text in the four other languages, and its name in all of
them or in none. The classic window's demo and captures read the same files (`frontend/screenshots/models.js`).

**What it is set to is one immutable state, replaced whole** (`live.go`), as its tree is. A request reads one from its first
varbind to its last, so an overall state and the fan it follows from agree. A value is a function of the state and the time
(`formula.go`), and nothing ticks unless a state may change by itself. A counter that follows a formula is an integral,
settled at each change: it never goes back, which a manager reads as a wrap. So `since`, which changes with the time alone,
is refused in what a counter counts by (`rateFormula`), and allowed anywhere else.

- **Computed states are never set by hand**, or the device would contradict itself.
- **A notification follows a STATE** (`notify` on a control or a computed value), whatever brought it there: a slider, a
  breakdown or the end of one. A step of a breakdown sends one only for what is no state.
- **A breakdown lies over what the person set** and is taken off; it ends with the device. What a person set is kept
  (`Device.Controls`, only what differs from the start), and only while the model stays the same.
- **A formula is a stranger's** and bounded: its length, its brackets, and what it costs over the rows it reads.
- What needs a restart (address, identifiers, parameters) is the editor's, and nothing of the page restarts the device.

**The autopilot** (`pilot.go`, `curves.go`, `cause.go`; `design/simulated-devices.md`, The autopilot).

- `follows` always works; `auto`, `chance` and the shapes a person gave only while `Pilot.On`. Ticking the box gives back
  every held row that has a law, unticking leaves what went by itself where it is, set by hand.
- Two times: the device's OWN (`ownAt`, faster when asked) for the curves, the noise, the breakdowns' delays and what the page
  says; the real one for `since`, the uptime and the counters. A time compared with `gtx.Now` in the page goes through `simPage.own`.
- Followers are stepped (`pilotTick`, `liveTick` while the page is open or time goes faster), a step ahead, so that a request between
  two steps reads a value on its way. Nothing ticks once `still`. `beginAt` is a live with no goroutine, for the tests.
- Why something changed is found in the formula (`asked.because`). One compared by its number and that has states is said
  by its state. In a `when`, "and" is a product, and the first comparison is the reason given: `(inlet > 38) * ({#} > 1)`.
- A threshold on what trembles needs its way back, `over(x, 70, 67)`: without it the device sent a trap a minute.
- `laws_test.go` holds every shipped file: at rest what follows is where the file starts it (`start` in its formula says so,
  row by row), and a week alone brings no alert.
- What a formula is made of is said by `formula.said`: a computed value by its name, without what it is itself made of.
- A network's box (`pilotSimulatedNetwork`) shares its breakdowns out: each device's `Every` is the network's times their number.

**The blocks** (`blocks.go`, `netblock.go`, `bgpblock.go`, `ipsec.go`, `hostblock.go`, `ports.go`, `template.go`,
`retable.go`) give a file ports, VLANs, neighbours, hardware, addresses and routes, BGP, tunnels and a machine's own (disks,
processes), answered by `stack.go`, `hostres.go` and `ucd.go`. A row of a parameter `per` another is a `Spot`, its place and its member's, and a text
naming one goes through it (`NameAt`), never through the row's number alone. A step that names no row is about what goes
with the chosen one (`meant`).

- What depends on a state and is a ROW, not a value (what is learnt, a neighbour, a route), is made again by
  `Agent.retree`, which keeps the counters and what a SET wrote. Locks: `live.mu`, then `Agent.swap`.
- A line that is there `while` something holds stays in the tree as one only a notification carries (`NotifyOnly`): a trap
  about a disk that is gone still names it. What goes with it goes too: the file system of an area, the count of processes.
- A device whose ports follow a control tells its bench (`Fleet.LinksChanged`), planned again a tenth of a second later.
- A SET of what a control says moves the control (`set.go`); one it cannot mean is refused, and the page says so.
- ENTITY-MIB's own indexes go above every interface's: a stack numbers its ports by the thousand.
- What is a device's own is in its texts by `{name}`, `{address}`, `{line}`, `{provider}` and `{serial …}`
  (`template.go`), never written: two devices of a file are two devices. A bound on a text counts the longest it may be.
- A neighbour named `core-sw-01` is the invented core, one chassis whichever file names it.
- A router of a generated network keeps its provider's session alone and has the bench's tunnels in the place of its file's.
- `linkDown` and `linkUp` are about the first port whose state follows something and starts so (`linkNotes`): one about
  a port that was up said the contrary of what a GET says.

**A shipped model is never changed** (`modeledit.go`): a breakdown made in the window goes into the person's own copy,
`custom:<slug>`, found again when it is a copy of the same device, and the device passes to it without a restart.

**The page** (`internal/native/simpage.go`, `simpageview.go`, `simbreak.go`, `simpilot.go`, `simshape.go`) is drawn from `Page` and knows no device. A
slider dragged gives a value a frame: one call is under way at a time and only the latest value of each control waits.
The classic window has no page, shows the file's names, and sends back what it does not show (`under`).

**Facts of a make come from its MIB**, and a recording found elsewhere is read for facts only: nothing of it is copied,
nor an address, a name or a serial number.
