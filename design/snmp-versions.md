# The allowed versions of SNMP

Asked for in #440 by @WhosHM: a network where SNMPv1 and v2c are not to be used any more needs a tool that cannot
use them by accident, whatever a target, a profile or a person says.

## What it is

Settings › SNMP has three boxes, v1, v2c and v3, all ticked until somebody unticks one. A version that is off is
neither spoken nor heard:

| Where | What happens |
| --- | --- |
| An operation, a SET, a test, a map, a tool, the Assistant, an agent | nothing is sent: "SNMP version disabled by policy" |
| A discovery | what would be tried in that version is left out; refused when nothing is left |
| A monitoring session | it waits, and is held: no reading, no alert, and it goes on when the version is allowed |
| A trap or an INFORM received | refused, an INFORM unanswered, and the journal says so once for a device and a version |
| A trap sent, or sent on to another manager | refused, and said in the delivery log |
| A list of versions to choose from | the version is there, faded, with the reason |

**Nothing is tried in another version instead.** Falling back to v3 for a target nobody gave a v3 user would ask it with
something nobody chose, and falling back the other way is what the rule is there against.

**A device that is not asked is not a device that does not answer.** Its target is said to be barred, the map does not draw it
silent, the Monitor has it paused, and the agent's `problems` does not count it. Every place that turns an error into a state
asks `snmp.DisabledVersion` first (`unasked`, `silentWhy` in the window).

## Where it is held

One field of the settings document, `snmpVersionsOff`, a list of what is OFF: absent is everything allowed, so a document
written before there was such a thing says nothing new, and a fourth version one day would be allowed.

It is refused where a socket is opened (`snmp.Client.dial`, the trap sender, the discovery), by a function that reads the
settings as they are then, and never where a page asks: whatever is written later goes through there. What is under way in a
version that is switched off is ended (`Enforce`). The interface only says it earlier.

**The supervision has its own copy**, since it runs with no window: `SetDisabledVersions` gives it to the engine, which keeps it
beside its database. A window tells it at each change, and when it begins to drive one. An account whose settings say nothing
of versions tells a shared system service nothing: opening a window must not allow what another account forbade.

**It is never loosened by accident** (`neverLooser`): a restored backup, or the classic window, which writes the settings whole and
knows nothing of this field, may add a version that is off and never take one away. Allowing one again is done where it is
chosen. Resetting the settings does allow every version again: it says that it forgets everything.

**In a team it is the server's** (`rights.go`: an administrator's), and it is written down in the record as a change of the
settings. What a person's own computer sends for the Network tab's tools follows it too, from this version on: a window of an
earlier version does not know it. An earlier server would drop the field, so the boxes are off there, with the reason.

## What it is not

A lock against the person at the keyboard. Alone on a computer, whoever unticked the box can tick it again. A rule set by
the computer's administrator, read from a place an ordinary account cannot write, is possible and is not done: it was offered in
the issue, to be asked for.
