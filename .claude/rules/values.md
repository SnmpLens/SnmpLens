---
paths:
  - "pkg/mib/{writing,units,typed,numbers,ports,form}.go"
  - "pkg/textual/**"
  - "pkg/snmp/{client,pdu,kept,wire,setmulti}.go"
  - "internal/app/{meant,agentset}.go"
  - "internal/native/{format,operations,opset,opsetas,opcompare,historydiff,history,traps,valuefield,valuehelp,writehere,optable}.go"
  - "internal/native/kit/cells.go"
  - "internal/mcpserver/tools.go"
---

# How a value is written

**The MIB says it, and nothing is guessed where it does** (#477): `mib.Writing` is an object's `UNITS`, its `DISPLAY-HINT`,
whether it is a set of BITS, an address, or a share known by its range or its description. It is set once, where an OID is
resolved (`OidInfo.Writing`), and read by the window and by the agent alike. A name is looked at in one case, octets, since
IF-MIB gives `ifInOctets` no unit. The word "usage" in a name is no percentage, nor "bandwidth" octets: most are in bits.

- **Octets** are read by `OidInfo.Octets`: a date, bits by their names, an address, a text, or the hint itself. What the hint
  cannot read is refused and shown as it came, as is a date that is none (agents say "I do not know" by zeros).
- **Figures** are measured by `Writing.Measure`: a symbol, a power of ten and nothing else. `UNITS` is free text, and
  `readUnits` was held to 1 022 spellings of netdisco-mibs: one it does not understand is written beside the figure, in
  brackets (`Aside`), never made into something. A `d-1` hint is the scale only when `UNITS` gives none, or it would be
  applied twice.
- **A figure in tenths is shifted by its digits** (`mib.Shift`), never divided: 64 bits do not go through a float.

**What was sent is kept, always.** `resultText` is what is drawn; `walkRow.raw` is what is exported, sorted, compared, copied
and put in the field of a SET. Whoever adds a place that reads a value back takes the raw one. Where one value is looked at, the
GET and the raw view, the octets are after it in hexadecimal (`walkRow.full`).

**What is shown of octets does not always give them back**: one octet `0xA0` is shown `A0`, as two letters are. `snmp.Result`
says them beside it then, and only then (`Sent`, `octets` in JSON), so that the history and a server's window read what the
window that asked read. A history from before has no such field: `Octets` refuses the two-letter case rather than choosing.

**A chart's figures are not scaled** (`countedBy.figure`): `-235 × 0.1 dBm`. What is drawn is what a limit is compared with and
what a person types as one, and a session holds the number the device sent. An agent is told the same by `units`
(`Writing.Counted`, `0.1 dBm`), and a row it reads keeps the number (`value.figure`), since it counts with it.

**What is typed is read by the same rule backwards** (`pkg/mib/typed.go`, #491), and every road that writes goes through it
(`App.meant`: the SET form, a cell, a row, the agent's card, both windows), before anything is sent. What an object shows can be
typed back, the declared size is checked, and what cannot be read is refused (`TypedError`, worded by `notTyped`), never sent as
its letters. The type is the object's (`WireType`); one a person gave counts only for an object no loaded MIB describes. A text
that may be octets as well, of an object its MIB says nothing of, is not guessed: `TwoWays`, which the SET form alone asks about.
What a GET filled goes back as the octets read, `SetVar.Octets`. Those have no JSON, a string losing them: a server is given them
beside (`DeviceWrite.Octets`), and one from before, which would write the letters, is refused them (`team.TakesOctets`).

**One field writes a value, wherever one is written** (`valueField`, `valuefield.go`: the SET form, the panel beside a value
read, a new row): what it takes at its end, what it goes as under it, and a panel for what is easier pressed than typed
(`valuehelp.go`: a date, a set of ports, BITS, TimeTicks). Something new for a kind of value goes there, never in one of the
three. What an object takes is `ObjectInfo.Form()`.

- **The field is the value.** A panel writes the text a person could have typed and reads it back from there: it keeps nothing of
  its own but the month or the ports it shows.
- **What is begun is no mistake** (`Begun`): half an address says how much is there, and is red once it was sent (`tried`). What
  is wrong has the button off, and Enter says why.
- **A figure is typed in its unit in this window alone** (`Writing.Scaled`, `Raw`): `23.5` dBmV, sent as 235, which is said.
  Everywhere else, the agent, the classic window, a kept query, a server, it is the whole number the object counts, so what
  leaves the field is always that one (`setValue.text`). TimeTicks typed as digits are hundredths of a second, as they always
  were.
- **A set of ports is one only when its MIB numbers them as RFC 4363 does**, the first octet for ports 1 to 8, the highest bit the
  lowest port (`portList`): some vendors number theirs the other way round, and a port list drawn wrong shuts the wrong port.
  It is sent as long as the device's own, which is read when the panel opens.
- **The range is the MIB's and a device may take less**: what is refused here is what the MIB refuses, and nothing more.

The classic window shows a value as it did.
