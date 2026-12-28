---
paths:
  - "internal/native/tool.go"
  - "internal/native/pane.go"
  - "internal/native/net{list,page}*.go"
  - "internal/native/{time,dns,syslog,dhcp,tls,radius,snmptool,snmpreport,trace,nettools,certificates,all}*.go"
  - "internal/native/ipscan*.go"
  - "internal/app/*tool.go"
  - "internal/app/{nettools,teamtools,teamdns,references,timetools}*.go"
  - "pkg/{finding,moment,ntp,dnscheck,syslog,dhcp,tlscheck,certificate,radius,snmpdiag,network,ipscan}/**"
  - "internal/{app,engine}/timewatch.go"
  - "pkg/timewatch/**"
  - "internal/app/*repeats.go"
  - "internal/native/repeats*.go"
  - "pkg/{again,scanplan}/**"
  - "design/{advanced-tools,network-tools,network-list,ntp,clocks,repeat-discovery}.md"
---

# The tools of the Network tab

They are the native window's alone (`design/advanced-tools.md`, `design/ntp.md`). One question has one tool: what looks
further is an option of the tool that is there, never a second one under another name.

**What they share.** `pkg/finding` is what a tool concludes: a grade, a code and its arguments, worded by the window
alone, so a package never writes a sentence. Each tool has a test that reads the codes out of its package's source and
fails on one with no words. An agent is told the same findings in the same English (`internal/worded`): a code that is
worded in more than one key there needs its line, and the same test holds the two together. `internal/native/tool.go` is
what goes on until it is stopped, the verdict above the details, the report copied as a text or saved whole as JSON;
`toolForm`, `toolBar` and `toolList` are the same in pieces, for a page that shows something else beside it, as the
syslog test's does. A tool with a file of its own is a `netPage` (`netpage.go`) and a line of `netKinds`; `u.takeTo`
opens one on what another found. `pane.go` is the table with the details of the row chosen at its right, and its handle.
**A finding's `count` stays a number** (`findingArgs`): made a text, every `{count, plural…}` says "0" without a word
anywhere.

**What is measured is measured with `pkg/moment`**, and never with `time.Now`: on Windows Go reads the clock Windows
writes at each tick, so that an answer of this very network took 0 ms, and a clock was off by a tick. A UDP socket with
one other end calls `netaddr.HearRefusals`: Go switches off on Windows what says that nothing listens on a port, and
`netaddr.Refused` is then the same question everywhere.

**What is typed is often pasted**: a page's address stands for its machine (`pasted`), and a password in it goes no
further, not in a report, an error or a server's record. What cannot be asked is said before anything is asked, and in
the window's language: a refusal that may come from a package or a server has an `ErrorCode` with its words in
`refusals`. A tool that was stopped concludes nothing from what it had not waited for, and a time is "-" when nothing
answered, never 0. In Anonymous Mode what the system or a machine says goes through `anon.shownSaid`, which hides the
names in it as well as the addresses.

**They leave from this computer or from the team's server** (`NetTools`, `internal/app/nettools.go`): a tool is a method of
`ownTools`, a `Team…` one of `Answerer` within `anywhere`, one of `serverTools`, and a line of `rights`. What crosses is
listed in `protocol.txt`; a `Team…` method in no line of `rights` fails its test. Listening is
always this computer's (the NTP server of the Simulator, the syslog test).

**The servers a network refers to are named once** (`internal/app/references.go`, Settings › General): the time and DNS
servers are offered by the tools that ask one, and by Clocks; the DHCP servers are those that are ours, any other being a
stranger. In a team they are the team's, an administrator's to change.

**The time servers may be watched** (`design/clocks.md`): the supervision asks them all again and again
(`internal/engine/timewatch.go`), `pkg/timewatch` decides who is wrong, and the journal has the alerts, each with its end.
The settings say what is watched, and `App.followTime` tells whoever supervises, each time either changes: nothing else
calls `SetTimeWatch`, which no window may on a server. Whatever else is to be done at a pace of its own with no window is
a `pkg/again`, which sees that the computer slept.

**A discovery may be repeated** (`design/repeat-discovery.md`): `pkg/scanplan` decides, pure, when one is due and what becomes
of what it found; `internal/app/repeats.go` does it, in a window or on a team's server and never in the system service, which
has neither the targets nor the profiles. One whose profile or group is gone is not done, and never with other identifiers. A
target is never changed by a scan, and what may be one that is there already waits for somebody even where the others are
added by themselves. What was done is a document of its own, which no backup carries.

**Everything about one address** (`internal/native/alltool.go`) is a page that asks each tool with the least it needs
(`app.AskAddress`, which the agent's `test_address` is too), a line each (`allParts`), and gives the report to its tool
when a line is opened (`found`). A tool that comes later and needs nothing from the person is a line there. The target's
identifiers are sent to a target alone (`device`). Of TLS the certificates alone are read, of the open ports that have
one, and the tool looks at the rest when it is opened.

**The SNMP diagnostic says why a device does not answer** (`pkg/snmpdiag`, `internal/app/snmptool.go`,
`internal/native/snmptool.go`, `snmpreport.go`). It has its own sockets and reads an SNMPv3 header itself, since gosnmp
hides what matters: a socket connected to the device hears the refusals of the way (`hearWay`) and never an answer
from another address, which only an unconnected one hears. Silence is never called a wrong community: it is silence while
the engine answers, or while nothing does. net-snmp sends no Report for a wrong privacy password nor for an unknown
context, so a silent user is asked again without its context, then under its level. How many values a walk should ask for
is worked out from the longest values found, since a walk stops at its longest rows. It asks a hundred questions at most
(`MaxAsked`), writes nothing, never asks for the tables of users or communities, and names no user in its report. In a
team `DeviceDiagnose`, an operator's, takes a listed target, whose identifiers stay on the server, and `TeamDiagnose`, an
administrator's, the rest.

**The DNS lookup looks into who answers** (`pkg/dnscheck`, `internal/native/dnstool.go`, `dnsreport.go`), on miekg/dns,
because Go's `net.Resolver` gives neither the TTL, nor the server, nor the response code; the system's servers are still
read by Go, through the address a `Resolver` hands its `Dial`. A name alone is one question; each box adds its own,
bounded. Answers are compared by what they say (`saying`: the code, the alias, the records without order or TTL), never as
sent. A zone's late server never decides: the group holding an up-to-date one comes first however many repeat the old
answer, two SOA are told apart by their serial, and a resolver is held to every server at the end of the way, or it is
blamed for repeating the late one. DNSSEC is checked here from the root's two keys (`roots.go`: another key-signing key
means a digest there, checked against IANA's file), asked with CD so that a resolver gives what it refuses. "Not signed"
has to be proven by NSEC or NSEC3, or anybody could say it of a signed zone. `Root` is given whole by a test: its
servers, its keys, the clock. In a browser `Check` answers `ErrBrowser`, which keeps miekg out of the demo.

**The IP scanner says what answers** (`pkg/ipscan/service.go`, `ownname.go`, `compare.go`, `internal/native/ipscan*.go`): a
port that took the connection is asked what it is, with a question of its own protocol and nothing that logs in, and a
machine with no name in the DNS is asked for its own, by NetBIOS and mDNS. The last scans of each range are kept
(`snmplens_native_scans`), and one is compared with any of them: a machine that came or went, a port that opened, and an
address that has another card, which is said apart. What a scan did not ask for is no change.

**The syslog test has both ends** (`pkg/syslog/try.go`, `listen.go`, `read.go`, `internal/native/syslog*.go`). Nothing in
syslog answers: what is told is what can be seen, and a line carries a mark to look for in the collector. Each way of
telling a line from the next is sent on a connection of its own, since what a collector does with the wrong one is to
drop the connection, join the lines or take both. A collector that takes lines in clear says nothing to a TLS hello and
waits, so a handshake that times out is "no TLS here". `Read` takes a line as devices write them and not as the RFCs say
(Cisco's, FortiGate's, MikroTik's), and `Judge` says what is wrong with it. One port hears UDP, TCP and TLS, told by the
first octet. A date without its year is taken for the year nearest to now.

**The DHCP servers are found by a question that is never followed up** (`pkg/dhcp`, `internal/native/dhcptool.go`): a
DISCOVER a card and never a REQUEST, with the broadcast flag, so that an offer comes to whoever listens. Port 68 is
shared with the system's own client (`SO_REUSEADDR`), one socket a card (`SO_BINDTODEVICE`, `IP_BOUND_IF`, the card's
address on Windows): a broadcast leaves by one interface otherwise. Without the right to it, on Linux, that is said and
nobody is asked, and who gave this computer its address is still read (`given_*.go`), which takes none. The report is
judged again (`Report.Judge`) when the servers that are ours change, with nothing asked again.

**The traceroute follows a path as `mtr` does, and what it concludes is not what its table suggests**
(`pkg/network/path*.go`, `internal/native/traceroute.go`, `NetTools.Path` and `Largest`). `FollowPath` says what becomes
of each probe and `PathTally` makes the report from it, in the window, so that a server sends a few numbers a round. A
step that answers little while the host answers is a router limiting itself: a Linux one says "time exceeded" about once
a second to one computer, so under a second everything on the way seems to lose (`path.limits`, `path.lossOften`). A loss
begins at the first step where all those past it lose as well. A change is when those before no longer answer, since
equal ways are used in turn. A port-unreachable from a router already heard as a step is a firewall and not the host.
What a system allows without rights is `PathOffered`: on Linux the error queue, for ICMP, UDP and TCP, which Go's poller
refuses to wait on when a socket has only an error to give, so `hear` reads it directly; on macOS one ICMP datagram
socket hears for every probe (`path_listen.go`); on Windows `IcmpSendEcho2Ex`, echoes alone. The classic window keeps
`Traceroute`.

**TLS and certificates** (`pkg/tlscheck`, `internal/native/tlstool.go`): an ordinary connection gives the certificate
first; the rest is asked with hellos of our own, since crypto/tls no longer offers what is to be found, and none goes past
the server's first answer. A cipher is one connection, the list being asked again without it, so 100 at most and four at
a time: `Partial` says that some may be missing. **A dropped connection is no refusal** (`ask`): a busy server drops some,
and a cipher it has would be missing with nothing said, so the hello is sent again after one known to be taken, and one
that ended before TLS began (`notAsked`) never counts. A mail server is judged as one, anonymous ciphers being usual there.
**`pkg/certificate` is the one description of a certificate**, for NTS, TLS and RADIUS: a chain is judged there and not by
the handshake, or a bad one could not be described; one that is missing is named with its address and never fetched.

**The RADIUS test tries one account, once a press** (`pkg/radius`, `internal/native/radius*.go`), since a directory locks one
after a few. Nothing of the account leaves before the server's certificate is trusted: `judged.look` decides in
`VerifyConnection`, so that what is wrong is told and not only refused, and `Accepted` is one fingerprint and no other. The
password, the secret and the keys are in `Request` alone, never in `Report`, an error or the record, and tests look for
them. Silence is an unknown client OR another secret, a server being silent for both. In TLS 1.3 hostapd draws PEAP's
cryptobinding from 64 octets where RFC 9427 has 128, so both are tried. The groups are named so that the hello has no
post-quantum share, which would make it two packets, as a telephone's is not.
