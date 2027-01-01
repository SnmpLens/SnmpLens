# Operations under way

Asked for in [#367](https://github.com/SnmpLens/SnmpLens/issues/367): a walk of a large device showed "Working…" for
minutes, nothing said whether it was going on, nothing could stop it, and one timeout near its end lost all of it.

## What the page says

Nothing for 400 ms: most operations are over by then, and a button that became Stop under a double click would stop what
the first one asked. Then a card, refreshed four times a second:

- the operation, its OID, how long it has been running, and for a walk how many objects were read and how many a second;
- with several devices, how many are done and how many failed;
- a line a device, those still asked first, eight at most: where its walk is, or that it has not answered and which
  attempt this is, or how it ended; with its objects, its requests and its time;
- the last six objects a walk read, named by the MIBs.

Reading is not the whole of a large walk: what was read is named and laid out after it. The card then says that they are
being prepared, and there is nothing left to stop.

Writing it in the history is nobody's to wait for ([#511](https://github.com/SnmpLens/SnmpLens/issues/511)), and is done
behind, each operation in its turn (`internal/app/history.go`), with the results on screen and everything there to be
pressed. Measured on 130 000 objects of twenty simulated switches: 0.14 s instead of 0.28. It is in a team that it was waited
for, since the entry goes back to the server the objects came from: over a line of 50 ms and 20 Mbit/s, a walk of 26 000
objects is there after 1.0 s instead of 2.1, and a GET after 52 ms instead of 125. The entry has its name from the start, and
what reads the history or takes something out of it waits for what is being written, as closing SnmpLens does.

## Stopping

Execute becomes Stop, and each device has a stop of its own. A stop takes effect at once: gosnmp looks at its context
between two attempts and not while it waits for an answer, so the socket is closed under it (`dial`, `pkg/snmp/watch.go`).

What it means depends on what was asked:

- a **walk** keeps what it read;
- a **GET**, a **GETNEXT** or a **GETBULK** has nothing to keep;
- a **SET** may have been taken by the device before the stop, and no answer will say so. The page says that it is not
  known, and to read the value.

## A walk that did not reach its end

Stopped, out of time or cut by an error, it is shown with what it read, marked incomplete, with the reason. Then:

- **Go on** asks each device that was cut for what follows the last object it gave. A device read whole, or one that gave
  nothing, is not asked again. The two parts are one walk, and one entry of the history in the place of the first's.
- **Discard** drops what was read and its entry.

A part is never taken for the whole. It is left out of the comparisons between devices, where what it did not reach would
read as what the device has not; the comparison of two entries of the history says that one of them is incomplete; an
export says so, and a file saved from it is named so. Only an operation somebody follows gives a part
(`BulkResult.Partial`): the classic window, the presets and the agent's server still get a walk whole or an error.

## Timeouts

Settings › General has a timeout for each of the five operations. Left empty, it is the general one. A device with a
timeout of its own keeps it, whatever the operation's is. A walk may also have a longest time, in minutes, for each
device: what it read by then is kept, as above.

They are kept in the settings document (`operationTimeouts`), which the classic window carries along and does not read.
They are the Operations tab's alone: a monitoring session has its own.

## Later

- Going on with a walk from its entry of the history, after SnmpLens was closed.
- The same card for the scans of the Network tab, which have a progress of their own.
