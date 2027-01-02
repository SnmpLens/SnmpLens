# What SnmpLens costs the computer

Issue #441 asked for a page that says what SnmpLens runs, uses and stores, and a text to paste in a report: when a computer is
slow or a disk fills up, nothing told whether SnmpLens was why. The mock-up was approved on 2027-01-01.

## Where it is

**Settings › Diagnostic**, the last section. Every other page is about the devices, and this one is about SnmpLens. The button
of the SNMP debug panel, which was at the foot of every section, is there too: it is what one looks for when something is wrong.

It is of the computer the window is on. On a team server the section says that the server watches the devices, on another
computer, and the server refuses the two questions (`refused`, in `internal/server/rights.go`).

## What is measured, and how

- **A share is of the whole computer**, every core together: 100 % is all of them, as Windows' task manager says it. The same is
  said in cores under it, since 5 % of twelve cores is more than half of one.
- **Memory is what the process holds** (resident set, working set): neither what it reserved nor what Go counts.
- **What the system does not say is "unavailable"**, never 0, and a total that would leave something out is not given.
- A share is the difference between two readings, two seconds apart. Since a page has just been opened when somebody wonders what
  happened a moment ago, the average since each process was started is given beside the peak, in the tip and in the text.
- **Read only while the page is drawn.** There is no clock to stop: a frame asks for the next reading. What was read is forgotten
  when one leaves, and nothing is written anywhere.

`pkg/vitals` asks each system: `/proc`, `proc_pidinfo` and `host_statistics` on macOS, `GetProcessTimes` and the like on Windows.

**Which processes.** This account's, by the name of their program (`SnmpLens…`), and what each was started for is read from its
command line. The agents' accesses are one line: there is one for each conversation, and what matters is what they cost together.
The service belongs to another account, which a window may not read, so it reads itself (`SupervisionVitals`, across its pipe). A
service that does not let the window in is listed all the same, as unavailable.

## What it does, and what it keeps

`SupervisionWork` says how much is polled, at the pace the sessions really have, which are late, the traps of the last hour and the
alerts that have not left. Those a rule's pace holds are not "waiting": they are said in the text alone.

The directory is weighed by what each file is part of, in three seconds and 100 000 files at most, and says that there is more when
it stopped there. A link is not followed. A service's database is in a directory the window may not read: it says its size.

## The text

English whatever the window speaks, since it is for whoever helps. It is shown before it is copied, and is the very text that is.
It has no address, no name and no identifier because nothing it is made of has: `app.Diagnosis` holds counts and sizes. The home
directory is written `~`, and the account's name is taken out of any other path.

An agent reads the same text (`diagnostic`): it takes the access to be on, and no grant, being about no device.

## What was left out of the issue

- No "Refresh" button: the page reads itself, and opening it again begins again.
- No log's size: SnmpLens keeps no log file.
- The example of its first criterion does not add up: 2 s of processor in 10 s on 4 cores are 20 % of one core and 5 % of the
  computer. The test has the right figures.
- Not in a browser's page, which knows nothing of the computer it is on.
