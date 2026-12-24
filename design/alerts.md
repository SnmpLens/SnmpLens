# Fewer messages, and each one says more

Issue #361 asks for it: a burst of traps is a burst of e-mails, and an e-mail says neither when an alert began nor
how long it lasted. This plan takes with it "wait before alerting" (`network-tools.md`, step 6), since both hold a
delivery back in the outbox before it leaves.

Nothing here touches the journal. Every event is recorded as it is today; only what is SENT changes.

## What a rule says

A rule gets a `pace`, empty in every rule that exists, which then sends each alert at once as it does now.

| Setting | What it does |
| --- | --- |
| Wait (up to 1 h) | An alert that can end waits, and is not sent if it ends, or is acknowledged, before that. Its end is not sent either |
| One message at most every (1 min to 24 h) | What arrives meanwhile is gathered into one message that lists it |
| Gather by | One message per device, per device and kind of alert, or for everything together |
| Send sooner once so many are waiting | The message leaves before its time |
| Send the first at once | The first alert leaves, what follows is gathered. Without it everything waits for the message |
| Also send the end | The end of an incident goes where its beginning would, whatever the severity asked |

"Per device and kind of alert, the first at once" is the collapse of repeats #361 describes: the first `linkDown`,
then "53 others between 14:02 and 14:07".

**The end** is there because a rule that asks for `major` receives the beginning of an incident and never its end: a
threshold back within range is `info`. New rules have it on, those that exist keep what they do.

What can end: a threshold, a device that stopped answering, `linkDown` by the `linkUp` of the same interface, and the
pairs of traps written in the rule. A pair may name the object whose instance says which one is meant (a BGP peer),
or the end of one would drop the alert about another. Anything else never waits: there is nothing to wait for.

Two rules that name one destination: the first in order of priority decides, as it does today. So an alert that must
not wait has a rule of its own, read first.

**A trap forwarded to another manager is never held nor gathered.** That destination gets notifications, and a list
of them is not one.

## Where it is held

In `notify_outbox`, so that nothing is lost when SnmpLens is closed. New states beside `pending`, `sent` and `dead`:

- `waiting`: may still be dropped. Looked at again at `next_try_at`.
- `held`: belongs to a message that has not left. `notify_windows` has a row for each group being gathered: when it
  closes, how many it holds.
- `grouped`: was sent as a line of another delivery. Kept a day, since a replay must find it.
- `dropped`: was not to be sent, with the reason.

Everything is decided in the transaction that routes the event, which is what the watermark covers. A group keeps two
thousand alerts, and counts the ones past that. No address is written in the new columns: a destination that masks
them must not find them there, so a group and an incident are named by a hash.

A wait that is over asks the journal whether the alert was acknowledged. Two events a few milliseconds apart can be
routed in the wrong order, so the router remembers which incidents have just ended.

## What a message says

- **An end says when it began and how long it lasted**: `startedAt`, `endedAt` and `duration` in the vocabulary of the
  templates, and in the messages SnmpLens writes itself.
- **A gathered message** is a line for each alert, repeats counted on one line, by device: 200 lines at most, 20 for
  syslog, and how many more there are. `count` and `digest` are in the vocabulary. A template that does not name
  `digest` was written for one alert: its subject is used, and the body is SnmpLens's own, except in a webhook whose
  template is the whole request, where `summary` carries the list.
- **E-mails of one incident are one conversation**: they share a `References` header. Thunderbird, Outlook and Apple
  Mail go by that. Gmail also wants the same subject, which a subject template can give.

## Progress

- [x] 1. The rule, the holding, the messages
- [x] 2. The rule's editor and the delivery log
