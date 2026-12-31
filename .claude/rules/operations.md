---
paths:
  - "internal/native/op*.go"
  - "internal/native/{oidhints,oidfield,mibkept,panelhead}.go"
  - "internal/native/{operations,operationsview,walktables,isolate,targetmenu}.go"
  - "internal/app/op*.go"
  - "internal/mcpserver/{tools,survey,differences}.go"
  - "pkg/compare/**"
  - "pkg/mib/{table,gomibtables}.go"
  - "design/{operations-tab,operations}.md"
---

# The Operations tab, and what it asks

**The page is two lines, then the results** (`design/operations-tab.md`, `opbar.go`): the query, and what is shown. Everything else
is in the panel of one of the two buttons (`opPanel`, `askRows`, `readRows`). Something new is a line of one of them, shown only when
it applies, or an entry of the menu of the thing it acts on; never a button of the page, which is there for what was read.

- **What is put away there is said when it changes a request** (`unusual`): the button is lit and its tip names it.
- **The page's height is the results'.** The list, the sheet and the tables fill what is left (`readBody`), 240 dp at least, and past
  that the page scrolls. What is given a height of its own there leaves a hole under it.
- **An action read from a panel needs the panel drawn**: `done` closes it and says whether it was pressed. In a test, open it first.
- **What is looked at is `opShown`'s**: `across` (one device, each, side by side, the differences), `at`, the table and the instance.
  `take` puts the next reading in place of the last without moving any of it, so whatever is added there is carried by `take`.

**The field of an OID takes a name as well** (`oidhints.go` finds, pure and tested; `oidfield.go` is the list under the field).

- It opens on what is TYPED (`propose`), never on what SnmpLens writes there: `o.filled` and `hints.put` are how the two are told apart,
  since Gio says of both that the text changed. A whole numeric OID has nothing chosen in the list, so that Enter asks for it.
- Whatever runs an operation goes through `inFigures` first: a name is made an OID there, and an unknown one sends nothing. A SET
  whose object was only named stops once the form is that object's, since the value on screen was another's.
- What is looked through is an index made once a load (`hintNames`); the descriptions, megabytes, are read on a goroutine that gives up
  as soon as something else is typed (`asked`).
- The tree is found as it was left (`mibkept.go`, `MibOpen` and `MibAt` of the layout document), and Auto GET does not ask for the node
  gone back to (`wentBack`): opening SnmpLens sends nothing.

**An instance is a row of a table, by the name the device gives it** (`opinstance.go`).

- What names the rows is the MIB's to say (`TableColumn.NamesRows`), and which tables speak of the same things too
  (`TableInfo.IndexKey`, `TablesAlike`): never a list of tables here. `ifXTable` with `ifTable` is the case, not the rule.
- An empty value or a zero is folded and never dropped: it is counted on the page, one press shows it, and an export has it.
- One read again is a GET of its own columns, put in the walk it came from (`reread`, `renewed`), which is not a walk of the history.
- The agent's `snmp_table` does the same by `rows` and `joined`; what one learns to read, the other must.

**A value is written where it is read** (`writehere.go`, `design/operations-tab.md`). `mayWriteAt` alone says whether, by the loaded
MIBs, and whatever draws a value goes through `writable`, which puts the pencil before it. The panel is a popover beside the press,
is its own confirmation, and what is sent belongs to its `writePlace`: closed or opened on another value meanwhile, how it went is
still said, and nothing else waits. A new way of a device to refuse is a line of `refusalSaid`.

**The devices of a walk are compared by ticking them** (`opdevices.go`, `opcompared.go`), in the three views of one. What a difference
is, and which rows are the same ones, is `pkg/compare`'s to say, for the window and for `snmp_survey`'s `differences` alike.
Hundreds are ticked at once: whatever is worked out at each frame is by a set, and what is worked out once is in `make`.

**Isolating changes nothing of the targets** (`isolate.go`). It is the window's, in memory, and says who is asked by hand:
`Operation.Targets`, and where a tool of the Network tab opens (`opensOn`, once each time it changes).

- **The header alone says it and ends it**, orange on every tab, map window apart. No page has a second list of whom it asks.
- A target isolated is asked although it is disabled, and stays disabled. One deleted leaves it, and with none left it is over, which
  is said: what is asked next would go to everybody.
- Nothing that goes on by itself reads it: the supervision, the map's rounds, the traps, what the agent asks.
