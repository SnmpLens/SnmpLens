---
paths:
  - "pkg/mib/{writing,units}.go"
  - "pkg/textual/**"
  - "pkg/snmp/{client,pdu,kept,wire}.go"
  - "internal/native/{format,operations,opcompare,historydiff,history,traps}.go"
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

The classic window has none of this, and shows a value as it did.
