# Simulated devices are files, and each has a page

A simulated device used to be Go code. Seventeen of them are, and the file format a person may write (format 1) can only
say what a device answers: no parameter, no state to change, no breakdown. This makes the file able to say all of it, and
draws a page from it. Nothing of a device's behaviour belongs in the program any more: a new device is a file, shipped in
`pkg/simulator/devices/` or imported, read by the same code either way.

## The file: format 2

Format 1 files go on working and mean what they meant. A file that uses anything below says `"formatVersion": 2`, so
that a version of SnmpLens that does not know it refuses it with a sentence rather than half reading it.

- `parameters`: numbers chosen when the device is made (`fans`, 1 to 7). They say how many rows a table has.
- `controls`: what is adjusted while it runs. A `level` is a number between two bounds, a `states` one of several, each
  with the number the MIB gives it. `each` makes one per row of a parameter: `Fan {#}`.
- `computed`: what follows from them, by a formula, and is never set by hand. It is why a device cannot contradict
  itself: the overall state is the worst of the fans, not another switch to remember.
- `objects`: what SNMP answers. `formula` in the place of `value`; `each` in the place of `instances`; `values` to answer
  a text for a number; a counter whose rate is a formula.
- `breakdowns`: several controls changed together, at once, later (`after`) or little by little (`over`), for a time
  (`for`) or until stopped, and again every so often (`every`).
- `notify`, on a control or a computed value: the notification sent on coming into a state, whatever brought it there.
  A step of a breakdown may send one too, for what is no state.
- `network`: which interface has the address. The standard tables (IP, TCP, UDP) are then made as they are for any model,
  and the device can be cabled.
- `parts`: subtrees with a name, which a fault may be limited to.
- `translations`: the texts above in other languages, by the text itself. An `en` block says better what a MIB writes as
  one word (`predictiveFailure`).

A formula is numbers, `+ - * /`, brackets, names, `max min sum mean`, `over under is if round`. It has no loop, no text
and no way out, and everything is bounded: a stranger wrote it. Inside `max`, `min`, `sum` and `mean` a control there are
several of stands for all of them; elsewhere for the row's own. A division by zero is 0, since a device answers something.

What is not in it, on purpose: a script, a path, an address. Only SNMP is simulated: a device made mute still answers a
ping, being this computer.

## While it runs

What a device is set to is one immutable state, replaced whole (`live.go`), as its tree is: a request reads one state from
its first varbind to its last. A value is worked out from the state and the time and nothing ticks, but for a device whose
state may change by itself (a level on its way, or one that swings across a limit), looked at once a second.

A counter follows a formula by its integral, settled at each change: whatever is done to its rate, it never goes back,
which a manager reads as a wrap.

A breakdown lays its settings over the person's, and taking it away gives those back. Of two that set the same thing the
last one wins. Something set by hand during a breakdown is the person's from then on. What a person sets is kept with the
device, as its faults are; a breakdown ends with the device.

## The page

One per device, drawn from its file, in the simulator's window: the state it gives of itself, the controls by group, the
breakdowns, the faults of its answers, and what changed as a manager reads it. What needs a restart (address, identifiers,
parameters) stays in the editor.

A breakdown can be made there without writing a file. A shipped model is never changed: the breakdown goes into the
person's own copy of it, which their device then uses and which can be exported.

## Order

1. The format, the engine, the page, and one device entirely made of a file: an HPE server's iLO 5.
2. Ready-made blocks for what a table alone cannot say (ports, VLANs, neighbours), so that a file's device can be cabled;
   with a Juniper EX and a stack of PoE switches.
3. VMware ESXi, pfSense, then the rest of the list.
4. The seventeen moved into files, each held to what its Go code answers.
