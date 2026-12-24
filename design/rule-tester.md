# Trying the rules

Issue #366 asks to see which rules an event would match before relying on them. Until now the only way to know was
to cause the alert, or to press a destination's Test button, which says that the destination works and nothing of
the rules.

## What it does

An alert is made up, or taken from the journal, and the window says what would become of it:

- **each rule, in the order they are read**: it takes the alert, it does not and what it asks for that is missing, it
  is off, or it is not read because a rule before it matched and stops there;
- **each destination**: by which rule, when it would leave (at once, after a wait, in a message with others), or why it
  is sent nothing (off, deleted, only sent traps, the alert is about that very destination);
- **the message itself**, as it goes on the wire.

Then a test may be sent to one destination, or to each.

It opens from the rules in Settings > Notifications, from the rule being written, before it is saved, and from an event
of the Events tab.

## The alert

Thirteen examples cover each kind the journal holds: the usual traps and any other one, a reading out of its band and
back, a device that stops and responds again, a delivery given up, a poll, a MIB and a SET that failed. Everything a
rule may ask about can be changed: the device, the severity, the OID by name or number, what the trap carries (an
object a line, as `snmpwalk` prints it), the value, the session, the text, and the time of day, for the quiet hours.

## Nothing happens

A trial writes nothing: no event in the journal, nothing in the delivery log, no incident opened or ended, nothing
remembered of what was relayed. What the window says is worked out by the code that routes: one table of conditions
says whether a rule matches and what is missing, so the explanation cannot differ from the decision.

## A test says it is one

Every message sent from here, and by a destination's Test button, says that it is a test where whoever reads it will
see it, and again where a program will:

| Destination | What says so |
| --- | --- |
| E-mail | `[TEST]` first in the subject, a line above the text or a banner above the HTML, the header `X-SnmpLens-Test: 1` |
| Webhook | `[TEST]` in the subject, the text and the summary, `"test": true`, the header `X-SnmpLens-Test: 1` |
| Webhook whose template is the whole request | `[TEST]` in the summary, or `{{test}}`; one that shows neither is refused |
| Syslog | `[TEST]` in the message, `test="1"` in the structured data |
| Program | `[TEST]` in the subject and the text, `"test": true` on its input, `SNMPLENS_TEST=1` |
| Another manager | A trap of SnmpLens's own whose first object says it is a test, then what the alert's trap carried |

The other manager is never sent the trap tried: it would open an incident for a link that is up, and nothing it shows
would say otherwise. The trap sent is under an OID reserved for documentation (1.3.6.1.4.1.32473).

A test leaves at once, whatever the rule's rhythm, dated now, with the credentials kept for the destination, and only
to a destination a rule chose. A program is really run.

## Later

- Trying a rule over the last days of the journal, to see how many messages it would have sent.
