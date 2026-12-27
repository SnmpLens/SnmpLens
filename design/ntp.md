# The NTP analyser

Asked for on 2026-12-26: a tool that says everything about a time server, in every version of the protocol, signed and
encrypted included, tries its NTS, and loads it. The clocks view (`design/clocks.md`) says what DEVICES say of their
clocks over SNMP; this one speaks NTP to one server. It is *Time servers* in the Network tab's list, on one page: a
server, a box to test its NTS too, and a button for the load. This computer answering as one is in the Simulator.

| Part | What it does |
| --- | --- |
| Analysis | Asks one server in every version, with a key or not, and says what it is worth |
| NTS | The key exchange, the certificate, the cookies, then answers that are authenticated |
| Load | Many requests, at a rate or climbing until answers are lost |
| Listen | SnmpLens answers as a time server: who asks, in what version, and how often |

`pkg/ntp` speaks the protocol and knows nothing of the window. It is written here and not taken from a library: what is
wanted is what a client throws away (the mode that came back, a kiss, a digest that is wrong, a field nobody knows), and
a client's library answers with an offset or an error.

## Analysis

- **Versions 1 to 4**, each asked by itself (RFC 1059, 1119, 1305, 5905). Version 1 has no mode: it is asked with the
  field at zero, as its clients do. What comes back is said: the version, the mode, or silence.
- **Several readings**, spaced: the offset, the delay, the jitter, and the best of them, which is the one of the
  smallest delay. The transmit timestamp sent is random, so nobody who does not see the traffic can answer in the
  server's place, and it says nothing of this computer's clock.
- **What the server is**: leap, stratum, precision, poll, root delay and dispersion, root distance, the reference and
  how old it is. A reference is a clock's name at stratum 1, an address below it, or four octets of a digest when that
  address is IPv6, which cannot be told from an address: both readings are said.
- **A key**: MD5, SHA-1, SHA-256, SHA-384, SHA-512, AES-128-CMAC (RFC 8573), AES-256-CMAC. The answer's digest is
  checked, then the same request is sent with a key that is wrong: a server that answers it the same way checks nothing.
- **What it tells strangers**: its variables and its peers by control messages (mode 6, what `ntpq` asks), and `monlist`
  (mode 7), one request each. How many octets come back for one sent is said, since that is what an amplification attack
  uses.
- **What is wrong**, first: not synchronised, its own clock as reference, a reference older than a day, a distance
  nobody would accept, an answer to another question, a kiss.

What is not offered: Microsoft's signed SNTP (MS-SNTP). A domain controller signs with the password of the account the
request names, whoever asks, so a tool that asks for signatures collects passwords to break.

## NTS

RFC 8915. TLS 1.3 to port 4460 with the protocol `ntske/1`, then NTPv4 with cookies.

- The connection: the version of TLS, the cipher, the certificate, who signed it, its names, how long it is good for. A
  certificate that is refused is said with why, and the test can go on without trusting it, which is in the verdict.
- The exchange: what the server negotiated, each algorithm asked for by itself, the cookies, the server and port it
  sends to.
- The answers: authenticated or not, the cookies that come back, and what the server does with a cookie that is
  damaged (it must say NTSN) and with a request whose seal is broken.

AES-SIV-CMAC (RFC 5297) and AES-CMAC (RFC 4493) are written here over Go's AES, and held to the RFCs' vectors.

## Load

A load test sends real requests, from this computer's own address, and counts what comes back: the rate asked, the rate
answered, what was lost, the kisses, and how long the answers took, each second. It holds a rate, or climbs by steps
until answers are lost and says the last rate that held.

**It has limits, and they are not settings.** It is a test of a server of one's own:

- Only an address of a private network, of this computer, or of a network this computer is on. Anywhere else is
  somebody else's server, or one a whole country uses, and is refused.
- At most 100 000 requests a second and five minutes, stopped at any time.
- Never another source address than this computer's.
- It says what it is about to send, and to whom, before it sends it.

## Listen

SnmpLens answers as a time server, on a port chosen (123 needs rights on Linux and macOS), so that clients can be tried:
who asked, in what version and mode, with what key, how often. It can answer as a server that is wrong does: not
synchronised, a time shifted, a kiss, one request in so many lost. It listens on this computer alone unless told
otherwise, answers private addresses only, goes on when the Simulator is closed, and stops with the window.

## In a team

As the other tools: what is sent leaves from the server, or from this computer when chosen. An analysis is an
operator's, a load test an administrator's, and both are written in the record, without the key. Listening is always
this computer's.

A key typed is kept nowhere, and is in no report: what is copied or saved names its kind and its number.

## Around it

- A server that limits its clients (ntpd's `restrict limited`, chrony's `ratelimit`) drops what comes too fast without
  a word. One that is silent is therefore asked once more, two seconds later, then eight, before it is said to be
  silent, and the report says that it was hurried.
- *Clocks* leads here: each time server a device was given has a button that analyses it.
- An agent asked about what is on screen is told the server and the findings, never the key.
- In the browser demo a page has no UDP: only this computer's own answers can be asked, and anything else says so.
- Tried against chrony, ntpsec and ntpd: every version, every kind of key each of them has, NTS with chrony, and the load
  test until chrony lost answers. Not tried: a server of Windows, and a hardware clock.

Later, if asked for: NTPv5, which is still a draft.

## Steps

1. The protocol, the analysis.
2. NTS.
3. The load test.
4. Listening.
5. The pages, in five languages, then one page.
