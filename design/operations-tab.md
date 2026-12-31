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

## An OID, or a name

Nobody knows an OID by heart, and the tree is a long way to an object one can name. The field takes both
(`oidhints.go`, `oidfield.go`):

- **By figures it is a path**: what may come next, with the number and the name of each, and where one is above
  the list. Tab goes into a branch, as a shell goes into a folder.
- **By a name it is a search**, filed by what the objects are, since that is what one is looking for: values,
  columns, tables, branches. The order is the operation's, a walk being asked of a table, and a SET is proposed only what
  can be written. The descriptions are read when the names do not suffice, on their own and after them.
- **What was typed whole is what was meant.** A numeric OID that is one has nothing chosen under it, so that a
  pasted one runs at Enter as it always did. A name has its first line chosen.
- **Taking one is choosing it in the tree**: the form follows as it does a click there, and the instance is what is
  left to say. The field then holds the OID, which is what is sent, and says the name beside it.
- **A name nobody has is not sent.** It says so, and leads to the sources where a MIB may have it.

The operation chosen has its colour of the history, and the button that runs it keeps its own: it is what is pressed, and
its place and its look do not change with what it does.

**The tree is found as it was left** (`mibkept.go`): the same few objects are asked for day after day. The node is chosen,
its OID is in the field, and nothing is sent. With everything unfolded, only the way to the node is kept.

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

A GET, a GETNEXT or a SET that went to several is one table of every answer (`eachView`), and the list over it
has them side by side and the differences.

A walk's devices are a list of their own (`opdevices.go`): hundreds of them, so it opens on a search. Pressed, a
name is the device looked at; ticked, two or more are compared, and stay ticked for the next walk. The
comparison has the same three views as one device (`opcompared.go`), or whoever reads one would have to learn
another page:

- **Instances**: what differs first, and of the one chosen only the objects that differ. Rows are the same one
  when the devices call them the same, since two switches rarely number their ports alike; by their index when no
  name is shared, as between two makers, whose names are then no difference.
- **Table**: the rows of all of them, the device in the first column. It takes any number, where side by side stops
  at eight: a column a device is no longer read past that.
- **Raw**: OID by OID, and how far apart two numbers are.

What a difference is belongs to `pkg/compare`, which the agent's `snmp_survey` reads too: a counter, an uptime or
the address of a card is a device's own, and is never one.

## Writing where it is read

A SET used to be asked on its own operation, by an OID, after which the walk was run again. Somebody reading a
table wants to change the value they are looking at (`writehere.go`):

- **A pencil says what can be written**, the green one the MIB tree has for the same thing. A mark on the value
  itself and not a colour of the row: in `ifTable`, one column of twenty-two can be. A value that can be written is
  never folded away for being empty, or an alias nobody filled could not be found.
- **A small panel asks beside the value**: what it is, of what, on which device, what it is now. That is everything
  a confirmation would say, so there is no second question, and what is already there cannot be sent.
- **It goes to that device alone**, whoever else is a target, through the same `RunOperation` as a SET: the history,
  the timeout and the refusal's event are a SET's.
- **A refusal is said there, in words**, with what was typed still in the field. A silence is not a refusal: the value
  may have been taken.
- What is shown in hexadecimal is not offered: typed back, it would be written as the letters it is shown with.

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
