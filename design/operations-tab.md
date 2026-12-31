# The Operations tab of the native window

What the tab is made of since the walk is read by instance and its buttons were put away. Before,
eleven buttons and four lines of settings came between the query and what it brought back, and a walk
of `ifTable` was three hundred lines of one list.

## Two lines, then the results

- **The query**: the operation, the OID, Execute, and one button for everything else.
- **What is shown**: which device, which table, how it is read, and in grey what came back; at its end,
  read again, and one button for everything else.

The rest of the page is the results, which fill it: they are what a person is there for. Nothing was
taken away. What is behind each of the two buttons is one panel (`opPanels`): an operation's own
numbers, the saved queries, the recent ones and a walk kept in a file behind the first; the exports,
reading again at a period and what the view at hand can do behind the second. A panel shows only what
applies to what is on screen.

Three rules hold for whatever is added:

1. **A setting is a line of a panel, never one of the page.** One that changes the request and is not at
   its usual value lights the first button, whose tip says it (`unusual`), so that nothing put away
   changes an answer unseen.
2. **An action on one thing is in that thing's menu**: an instance's, a cell's, a value's.
3. **One place for one choice.** Which targets are asked is the header's to say, and the page has no
   second list of them.

## By instance

A row of a table is a thing: an interface, a disk, a sensor. The view lists them by the name the device
gives them, and shows everything that was read of the one chosen.

- **Which column names a row** is worked out from the MIB (`TableColumn.NamesRows`): a text whose name
  ends in Name, Descr, Label, with what a person wrote (Alias) beside it. A table with none lists its
  rows by their index, decoded.
- **Tables that speak of the same things are read together** (`IndexKey`, `TablesAlike`): `ifXTable`
  with `ifTable`. Two tables are alike when their INDEX is the same objects; an interface's index is
  one whatever it is called.
- **Empty and zero values are folded** into a line that says how many. They are values all the same:
  one press shows them, and what is exported has them all.
- **Several instances ticked are compared**, an object a line, only those that differ until asked.
- The same for the agent: `snmp_table` takes the rows wanted by what the device calls them, `joined`
  adding what the other tables say (`internal/mcpserver/tools.go`).

What is no table, or is walked with no MIB for it, is under "Other values" in the list of the tables and
is read as a list. The view, the table and the instance chosen are kept from one reading to the next.

## Several devices

The list of the devices says which one is shown, then has what is about all of them: one table of every
answer when a GET, a GETNEXT or a SET went to several (`eachView`), side by side, and the differences.

## Isolating targets

With hundreds of targets, asking one meant disabling the others, which is another thing: a target that
is disabled is left out of the map's rounds and of whatever asks "every target", and has to be put back.

Isolating is a state of the window (`targetIsolation`, `isolate.go`): what is asked by hand goes to
these alone, and nothing of the targets changes. It is chosen in the Targets window, by the menu of a
row or of those ticked, or their panel. **One place says it, the header**, whose button turns orange on
every tab and has the cross that ends it. It is written nowhere: a window that starts asks everybody.
A tool of the Network tab opens on what is isolated, once, and the person chooses others from there.
A target isolated is asked although it is disabled, since it was named.

What goes on by itself does not know of it: the supervision, the map's rounds, the traps, the agent,
which is told only that the person has isolated some (`assistantscreen.go`).
