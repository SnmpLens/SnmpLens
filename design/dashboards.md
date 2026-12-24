# Dashboards worth looking at

On 2026-12-24 the user found the Dashboard poor: few widgets, and little to set on each. This is what the code says
of it, and the plan agreed the same day. Each step is a pull request of its own, ticked here when it is merged.

| What is poor | Why |
|---|---|
| Six kinds of widget: value, rate, status, chart, grid, map | The vocabulary of the first presets |
| A title, a unit, state words, one band and a place, and nothing else to set | Nothing more is in the format |
| A change is a text editor, then a rebind | The snapshot is never written again, so a change is a new session with no history |
| A chart shows five minutes, five points at the cadence of "Port traffic", and does not zoom | `chartWindow`, a constant of the prototype |
| A state is coloured by its English word: "on battery" has no colour | `goodRE` and its two siblings |
| The native window draws less than the classic one: no picture under a map, no several devices together, a rate without its average and maximum | It was the prototype's page, and no step ported the rest |

| # | What |
|---|---|
| 1 | A widget is set where it is drawn, its history kept; what the classic window does and this one does not |
| 2 | More widgets: gauge, ranking, table, states over time, availability, latest events, text |
| 3 | A dashboard made in the application: from nothing or from a preset, objects picked in the tree, moved and sized with the mouse, saved as a preset |
| 4 | Several devices on one dashboard |

As for `network-tools.md`, everything new is drawn by the native window alone; the classic one reads the same
sessions, and each step says what it does with what it does not know.

## 1. A widget is set where it is drawn

- [x] Merged (#356).

**What can be set** is a frozen vocabulary beside the widget kinds (`pkg/preset/view.go`), for the reason the kinds
are one: a preset is a file somebody else wrote, and it picks from a list. A preset may carry it, so a dashboard set
by hand can become a preset (step 3) with nothing lost.

| Field | On | What |
|---|---|---|
| `view.size` | all but map | `small`, `normal`, `large`: the figure, the cell or the height of the chart |
| `view.periodSec` | chart, value, rate | What a chart shows and what an average is of: 5 minutes to 30 days. Absent, sixty readings, five minutes at least |
| `view.style`, `view.stacked`, `view.log`, `view.fromZero`, `view.legend` | chart | `area` as today, `line` or `bars`; one on another; a logarithmic scale; the axis from zero; the names over it |
| `view.colours` | chart | The place in the palette of each reading, in order |
| `view.decimals` | value, rate, chart, grid | 0 to 6 |
| `view.spark`, `view.trend`, `view.stats` | value, rate | The curve under the figure, how it moves, and which of average, minimum, maximum and 95th percentile |
| `view.sort`, `view.problems` | status, grid | The device's order, by name, the worst first or the highest first; only what is wrong |
| `states` | what takes labels | The colour of each state: `good`, `warn`, `bad` or `none`. Absent, read off the word as before |
| `threshold.warnMin`, `threshold.warnMax` | what takes a band | A first level, drawn in the warning colour |

An option on a kind that has no use for it is refused, as labels are, or an author waits for something that never
comes. **The first level colours and does not alert**: the incident stays the band's, one per reading, or every
crossing would be two notifications and every route would have to choose between them. `formatVersion` does not move:
a version that does not know an option draws the widget without it, which is what it did before.

**A change is written into the session's snapshot** (`MonitorSetBoard`, on `Host`: the renderer cannot reach it),
and nothing polled moves, so nothing restarts: a restart throws away the samples the deltas and the rates are worked
out from. The bands are the one thing an option tells the running session, in place, and what they open and close
follows from the next round. The preset's file is not touched, and the snapshot rule stands: what is bound follows neither the file nor another device.

**A period past what the window holds is read from the database**, for the widget's own readings
(`MonitorLoadSeries`), in at most three hundred steps, each with its average, its lowest and its highest: an average
over an hour and a half says nothing of the minute the port was full, so the two are drawn as a band behind the
curve. The newest readings continue it as they come. A zoom reads its own span again, finer. A drag zooms and Shift
moves, as in the Monitor tab; the wheel scrolls the page, since the page is taller than the window and is made of
charts.

**Several devices bound from one preset are drawn together**, as `dashboardGroup.js` merges them, by the same rule:
the same file and the same drawing, options included. Setting a widget there sets it on each of them, or on
none when one refuses. What a widget
draws is a list of readings, each with its device, its name and its band, and no longer a list of OIDs, because port
3 is one OID on eight switches; step 4 needs the same.

**The classic window** ignores the options and the colours, and draws the widget as it always did.

## 2. More widgets

- [x] Merged (#357).

| Kind | What | Options of its own |
|---|---|---|
| `gauge` | A figure between two ends, with its levels drawn beside it | `view.shape` (`arc`, `bar`), `view.min`, `view.max`: 0 and 100 for a percentage, else as far as it went |
| `ranking` | The ten busiest ports, a bar each | `view.top`, `view.by` (`last`, `avg`, `max`, `p95`), `view.sort` |
| `table` | A line per instance and a column per object: ports with their state, traffic and errors | `columns` (name, OID or formula, unit, decimals, words, colours, band, bar), `rows`, `view.top`, `view.sort`, `view.problems` |
| `timeline` | What each state was over time: when a port went down | `labels`, `states`, `view.periodSec`, a day unless said |
| `availability` | How much of the time it was well, in percent | `view.goal`, `view.sort`; without words for its states, whether the device answered |
| `events` | The device's latest traps and incidents | `view.only` (`traps`, `incidents`), `view.top` |
| `text` | A few lines, or a heading when there is a title alone | `text` |

They need `formatVersion` 2, the one computed values brought and no release has carried yet: a version that does not
know a kind must say so rather than draw nothing. The table is made of GETs of instances the discovery settled, and is
not a walk.

**What a state was is counted, not averaged.** The database answers how many readings said what in each step
(`MonitorLoadStates`), so a step half up and half down is drawn as both. What nobody read, SnmpLens closed or the
session stopped, is a gap and counts neither way.

**The classic window** says that the other one draws them, and polls and alerts on them all the same.

## 3. A dashboard made in the application

- [x] Merged (#358).

**The page is arranged as a draft.** "Edit" turns the dashboard shown into one: its widgets are moved by their card
and sized by their corner, added, duplicated and taken out, and nothing is polled or stored until it is saved; undo
goes back a step at a time and leaving gives up the lot. A draft is drawn by the page itself, over the readings there
are, so what is arranged is what will be seen. While something is moved it pushes down what it lands on, worked out
each time from where everything was when the drag began, or passing over three widgets would scramble them; a row left
with nothing on it goes. A new dashboard is a draft over a device, with no session until it is first saved.

**A widget is made of objects and rows.** The object is found by its name, by its OID, or by the node chosen in the
MIB tree, whose menu adds it too; a computed value is written as in the Monitor form. An object that is a column has
rows, which are read from the device then: every row, or the ones ticked, each under the name one of the table's
columns gives it. That is what a preset already says (`discover`, `{#}`), so a widget made here is one, bound to the
device at once. What it was made of is kept beside it in the snapshot (`Widget.From`), and a preset saved from the
dashboard finds every row again on the next device, where the ones ticked stay these.

**What is polled follows the widgets, and the history stays.** `MonitorSetBoard` takes the widgets, the values they compute, the name and the cadence, checked by the very rules of a
preset (`preset.Unbind`, then `Validate`), so no dashboard can be made here that a file could not hold. The session
keeps its identifier, so its samples; the poll clock is handed what to ask from its next round
(`Scheduler.Change`), which keeps the last samples of what is still polled, or every rate would lose a round to each
edit. A threshold whose reading is no longer polled would stay open for ever: it is closed, and said to be no longer
watched rather than back in range.

**What it costs is said before it is saved**: how many readings, and how often. Several devices drawn together are
arranged together, each finding its own rows.

**The classic window** draws the result, as it draws any preset's.

## 4. Several devices on one dashboard

- [x] Merged (#360).

**No document of its own: every device's session carries its part.** A dashboard is one session, and a session one
device: the cost, the credentials, the history, the incidents and the guardrail against overruns are each a session's.
A document naming readings of other sessions would have to make them read what it needs, and would be broken by
whoever deletes one. So the sessions of a dashboard share its identifier (`SessionPreset.Board`), each holds the
widgets its device is in, and a widget over several devices is in each of them under one number (`Widget.Part`). Put
side by side they are the page, by what step 1 already draws for one preset bound to several devices: a widget draws
readings, each with its session and its device.

**A device comes with a widget.** "Add a widget" says which devices it is of: those of the dashboard, and any other
target, which joins it then. One widget over several devices compares them; a widget of one says whose it is on its
card. A device whose last widget goes leaves the dashboard: its session is stopped and stays by itself, with what it
showed and its history, since saving a page must not delete readings. The devices one preset was bound to stay what
they are, the same page for each, and take no other device.

**Saved together or not at all**: what was written is put back and what was created is deleted when one of them fails.

**The classic window** draws each device's part as a dashboard of its own.
