---
paths:
  - "pkg/watch/**"
  - "pkg/preset/{follow,fit,shows,bound,threshold,discover}*.go"
  - "pkg/calc/**"
  - "pkg/availability/**"
  - "pkg/storage/reach*.go"
  - "presets/**"
  - "internal/engine/{monitor,standing,availability}*.go"
  - "internal/app/{models,follow,nextmodels,formats,dashboards}*.go"
  - "internal/native/{watch*,availability*,models*,modelwords*,topowatch*,chartparts,calcdialog}.go"
  - "docs/snmp-monitoring.html"
  - "design/{monitoring,availability}.md"
---

# The Monitor, by device

**No page is about a session** (`design/monitoring.md`). One is what is polled and stored, for a device and a model or for what
was asked by hand (`SessionPreset.Hand`); the page shows devices, what is watched of them, and models.

**A model is a preset.** One notion and one file: "model" in the interface, "preset" in the files, the code and the classic
window. A profile is SNMP identifiers and nothing else, a dashboard a view somebody chose. Never a second name for one of them.

- **What a value is about is read from its OIDs** (`pkg/watch`, pure): a port, a disk, a sensor. Nobody files anything, and what is
  not known goes with the others. `internal/native/watching.go` keeps a book of devices, parts and values from the RAW sessions
  (`f.monitor`); only `dashview.go` puts them in the window's words.
- **In alert is what the supervision says** (`MonitorStanding`), never worked out from the readings: a window would say it before the
  time the limit has to hold for.
- **A limit is a band, or the states that are wrong** (`Threshold.Is`, by their numbers, among the widget's `Labels`), and may be a
  device's own (`Thresholds.Own`), which neither its dashboard nor its model takes away (`limitsOf`). Two limits are compared
  by `sameBand`: what a state is called depends on the window.
- **A session remembers which model it follows, and how it was then** (`SessionPreset.Model`, `Followed`). A model that is changed
  changes no device: `DraftUpdate` works out what would, `FollowModel` does it, the history kept. A widget a person arranged on the
  dashboard is theirs (`Arranged`), and a model gives limits and new values around it.
- **What every make keeps somewhere else is `variant`**: the first widget the device answers is kept. A binding asks for them once
  (`Choose`), so one that did not answer that day is looked for again only when asked (`watchAgain`).
- A model says which devices it is for by what they HAVE (`match.answers`) rather than by a list of makes, and `Fit` ranks those that
  fit: the more a match says, the more it is the device's own.
- **The devices added next** (`internal/app/nextmodels.go`) are found by comparing the targets with those that were known when the rule
  was written, whoever adds them; the baseline is taken before the rule is written (`knowing`), and the targets a backup brings are
  not new ones (`restoring`). On a server it is the server that does it.
- **A window and its server may be of two versions**, and what one of them does not know of a dashboard it would drop without a word: a
  limit gone, and nothing watched. Each says which format it keeps whole (`Board.Format`, `Welcome.Format`,
  `internal/app/formats.go`), so a new field of a widget or of a limit is part of a format (`preset.Needed`).
- The dialogs and the menus are drawn by the shell (`watchOverlay`), and "Watch…" opens from the map too: what asks where it is asks
  `u.watching`, never the tab.
- **A page of five hundred devices** reads the last value of each series, then what the supervision says. A line's curve is asked for once it
  is on screen (`watchcurves.go`), and a chart is laid out when its line is opened.
- **How available a device was is the same list over a period** (`availability*.go`, `design/availability.md`), never a page beside it. What
  is kept is stretches, what a session found from one moment to another, and everything else is worked out when asked: a time
  nobody measured is unknown and never counted, never "up". A share is never rounded up to the goal or to 100 % (`Goal.Shown`),
  which the page, the exports and the agent all go through. Whatever polls in another way must tell the tracker
  (`Scheduler.Reached`), or its time is a hole.
