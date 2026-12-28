# A discovery that is done again and again

Asked for in #384: look at a network regularly, and be told of the devices that appear on it. It is the discovery, done
again by itself, and no other tool: **Repeat…** is beside **Scan**, takes over what was just set, and what is repeated and
what it found are on the same page.

## What was decided

- **A new device waits for somebody, unless the scan says otherwise.** Waiting is the default. Added by itself, a device goes to
  the group of the scan with the identifiers it answered to, 500 at most a run.
- **Only what answered SNMP with these identifiers is taken.** A target is never changed, moved nor watched because of a scan.
- **What may be a device that is there already is never added by itself**: another address of one (the addresses it says it
  has, or the same name, the same model and the same start), and a target somebody took away. They wait, with the reason.
- **Ignored is ignored for that scan**, until somebody says otherwise. A device found again updates its line: there is one for
  each scan and address.
- **A time at which SnmpLens was not there is missed, and said**; it is not made up for, or opening a laptop on Monday would
  scan the network it is on then. Five minutes late is not missed.
- **One scan at a time**, those that are due wait for their turn. A time that comes while the same scan is not over is skipped.
- **One whose profile or group is gone is not done**, and never with other identifiers nor for another group.
- **One event a run, and only for something**: new devices (a warning, or information when all of them were added), a failure, a
  time that was missed. The rules, their pace and the destinations have nothing to know of it.
- The last 30 runs of each are kept: done, stopped, failed, skipped, missed.

## Where it is

- `pkg/scanplan` is pure: when a scan is due (`When`, `History`), and what becomes of what was found (`Plans.Take`). The times
  are the clock's of the computer that scans, and the number of hours between two divides a day, so that they fall at the
  same hours every day.
- `internal/app/repeats.go` does them, where the settings and the identifiers are: in a window, background mode included, or
  on the server of a team. **Not in the system service**, which has neither the targets nor the profiles, and not from the
  command line's `--headless` for the same reason. `pkg/again` is the clock, and sees that the computer slept.
- Two documents: `snmplens_native_repeats`, the scans with what waits and what is ignored, which a backup carries, and
  `snmplens_native_repeat_runs`, what was done, which it does not. A scan holds the ID of a profile and never what is in it.
- A server gives them to its administrators alone (`internal/app/teamrepeats.go`), who are the ones to scan: a scan asks
  addresses that are no target.
- `internal/native/repeats.go` and `repeatsview.go` are the page's part.

## Left out

Repeating the IP scanner, addresses to leave out of a scan, starting a monitoring session by itself, and the classic window.
