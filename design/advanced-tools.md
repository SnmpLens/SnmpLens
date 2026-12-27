# The tools that look deeper

The Network tab had tools that ask one question: does it answer, what is its address, which way does it go. NTP is
now analysed (`design/ntp.md`); this is the same for the rest. **A tool that exists is made better, and none is added
beside it under another name**: the path is the traceroute's, the delegation the DNS lookup's, the banners the IP
scanner's. Only what nothing did is new: the SNMP diagnostic, TLS, RADIUS, the DHCP servers and the syslog test.

## What they have in common

- **A verdict first, then what it rests on.** `pkg/finding` is a grade, a code and its values; the window words it
  (`internal/native/tool.go`: `toolRun`, `toolView`, `u.verdict`). A finding says what to do about it when there is
  something to do. What could not be known is said, and never guessed: silence is not a refusal.
- **As it goes, and stopped at any time**, with what it has so far. Nothing in a report that was given out is written
  again.
- **Copied as a text, saved whole as JSON.** Neither has a password, a community, a key or a shared secret in it.
- **From this computer or from the team's server** (`NetTools`), since what one reaches and the other does not is often
  the answer. An operator who sees every target has them leave from the server, and each is in the record without what
  it was given of secrets.
- **One thing asked is one thing sent.** No list of usual communities or passwords, no trying again with another guess,
  no flood: a load is the NTP tool's alone, on a server of the person's own. Each says in its section how much it sends
  at most.
- **A password typed in a form is kept nowhere**: not in the state, not in the report, not in the log, not in what an
  agent is told.
- **Each is tried against the real thing**, a server that somebody else wrote, and against one that is wrong in each of
  the ways the tool is there to find.

## SNMP diagnostic

*Why does it not answer?* `pkg/snmpdiag`. Given an address, or a target of the list with what it has of its own.

What it asks, each apart so that one failing says nothing of the others:

1. **The way there**: the name's addresses, the address of this computer the question leaves from (an access list on
   the device names that one), an echo, and whether the port is closed (ICMP says so) or silent.
2. **SNMPv3's engine**, which answers with no identifiers: it tells a device that is there and refuses from one that
   is not reached. Its engine ID, whose it is, its boots and its clock.
3. **Each version the identifiers are for**: a community in v1 and in v2c, a user in v3 at its level, and below it. A
   wrong community is met with silence, so it is said as what it is, "silent, while the engine answers", never as a
   wrong community found. In v3 the Report names it: unknown user, wrong password, out of the time window, level
   refused. Two things no Report names on every agent: net-snmp says nothing to a wrong privacy password, nor to a
   context it has not. The user is asked again without its context, and signed without encryption, and what answers
   there says which it is.
4. **What the identifiers open**: which of the usual subtrees answer, so that a view limited to `system` is seen as
   one, and whether 64-bit counters are there. The tables of users and communities are not asked.
5. **How fast, and how large**: the time of ten answers and how many were lost; then answers made larger until none
   comes back, against the size SNMPv3 says it accepts, up to 8 000 octets or 400 values, a walk asking for a hundred
   at most. Answers past 1 472 octets that never arrive are fragments a firewall drops, which is a walk that stops
   half way through a table. It ends with the number of values a walk should ask for, worked out from the longest
   values the device was found to have and not from the average: the walk stops at its longest rows. Tried on net-snmp
   behind a filter that drops fragments, it says 20, and `snmpbulkwalk` stops at 30 and ends at 25.
6. **An answer from another address** than the one asked. SnmpLens never hears it, nor does any program whose socket
   is tied to the address it asked; `snmpget` does, which is why the two disagree about such a device.

A device that answers later than SnmpLens waits is waited for, and said to be late: after three of its answers the
rest is not asked.

What it warns of: communities in clear, a v3 user accepted below its level, MD5 and DES. At most a hundred requests,
beside three echoes. It never writes to a device. The identifiers are the target's own, a profile, or what is typed;
in a team those of a target stay on the server, and typing some is an administrator's, as trying one is already.

It leads somewhere: a walk that would stop is mended by one button, which sets how many values the walks of that
target ask for. And it is led to: a target that did not answer, in the Targets window, has "Find out why" beside its
test.

## The path: traceroute

The traceroute sent once and ended. It goes on, as `mtr` does: a round a second until it is stopped, or once as
before. All the steps of a round are asked at the same time, 30 at most, and only as far as the host once it was
heard.

- **For each step**: sent, lost, last, average, best, worst and how much it varies, and every address seen there,
  since a network that balances has several. Its name by reverse DNS, unless that is switched off. A step that is
  pressed shows its times as a chart, with what was lost shaded.
- **What a loss means**: a router that answers little of what it is asked while all beyond it answer is protecting
  itself, not losing. The verdict is about the host, and names the steps between which a loss, or a delay, begins and
  goes on to the end. A Linux router tells one computer about once a second that a packet ran out of time, and a Linux
  host no more often that nothing listens on a port. With less than that between two rounds every router seems to
  lose, and over UDP the host as well, which is said as what it may be.
- **The way that changes** during the test, when, and from which step on. A network with several ways uses them in
  turn, which is no change: the way has changed when those before no longer answer.
- **The largest packet that goes through**, and the step that says it is too big; or that nobody says it, which is the
  black hole of a VPN. By halves, each size tried three times before it is said not to go through: 165 packets at
  most, a handful when a router says it.
- **Over ICMP, UDP or TCP to a port**, for a firewall that lets one through and not another. Who refuses is told from
  who is not there: a host that closes its port, a firewall that says so, a router with no way to go on.

No system gives all of this without rights, and what each gives was found out:

| | ICMP | UDP | TCP to a port | The largest packet |
| --- | --- | --- | --- | --- |
| Linux | yes, if `net.ipv4.ping_group_range` has the account | yes | yes | with ICMP |
| macOS | yes | yes | yes | no |
| Windows | yes | no | no | IPv4 only |

On Linux the socket's error queue says who answered and what (`IP_RECVERR`), of an echo, of a datagram and of a
connection alike. On Windows it is `IcmpSendEcho2Ex` and `Icmp6SendEcho2`, which know nothing but echoes. On macOS a
socket for ICMP that takes no rights is given the routers' messages as well as the echoes, those about datagrams and
connections included, which XNU's sources say and no Mac of ours has shown. A mode a system has not is not offered
there. In a browser there is none.

**The ping** has a button beside its size that finds the largest one, by the same search, and a chart of the round
trips of the echoes its table keeps.

## DNS lookup

`pkg/dnscheck`, on `github.com/miekg/dns`. A name and Enter is one question to each server, as it always was; the rest
is asked for by four boxes on the same page, and the verdict says it before the tables do.

- **Every type**, those of before and CAA, DS, DNSKEY, TLSA, SVCB, HTTPS, NAPTR and SSHFP, or all the usual ones at
  once: eight questions to each server. Texts are cleaned of what a terminal or a window would obey, and a name in
  punycode is given as it reads as well.
- **Several servers beside each other**: those typed, sixteen at most, and when they are compared the system's and the
  zone's own as well. They are put together by what they answer, and the odd one is named; the order of the records
  and how long they hold are no difference. The zone's servers are asked for its serial number: one that is late is
  named, and what the up-to-date ones say is then what counts, however many repeat the old answer. Other addresses
  from servers that are not the zone's are a note and not a fault, since many sites answer each network with the
  nearest.
- **The way down from the root**, 60 questions at most: each server on the way, how long it took, a server that is
  named and does not know the zone, a parent and a child that do not name the same ones, glue that is missing, names
  that have no address, and zones that can only be found through each other. Three servers of a zone at most are tried
  on the way, and eight of the last one, asked beside each other: it is said when they do not agree, and a server that
  repeats what one of them says is not the one to blame.
- **DNSSEC**, 60 questions at most: the chain from the root's two keys (tags 20326 and 38696, their digests held here)
  to the answer, each link checked here and not taken from the resolver, with what breaks it: a signature that expired
  or is about to, a DS that matches no key, an algorithm nobody should use. That a zone is not signed, or that a name
  is not there, has to be proven too (NSEC, NSEC3), or "not signed" would be what anybody could say of a zone that is.
  The keys are asked of the server that answered; one that gives no signatures is left for the zones' own servers. It
  says as well whether that server refuses what is broken. NSEC3 hashed more than 50 times over is a fault, and past
  500 is not worked out.
- **DNS over TLS and over HTTPS**, `tls://` and `https://` before a server, with the time the connection took and the
  certificate: whose, by whom, until when and what is wrong with it. One that is wrong is said, and the answer shown
  all the same: it is only a name, and which server gave it is what is being looked at.
- **The server itself**, when it is asked for, three at most by four questions each: whether it answers over TCP, how
  large a datagram it takes, whether it has cookies, whether it looks up the names of others for this computer, which
  is a warning from a public address alone, since from here nobody can tell for whom else it does. A whole zone is
  asked for only when its name is typed, is counted and not kept, and is left after 10 000 records or 5 seconds. DNS
  over HTTPS says nothing of the server behind the page, which is not examined.

In a team it is an operator's, and the record has the name, the servers and what was looked into; the path of a DNS
over HTTPS address is left out of it, since some providers put the customer's own identifier there.

## TLS and certificates

*What does this server offer, and until when?* `pkg/tlscheck`, and `pkg/certificate` for what is said of a
certificate, which the time servers' NTS uses too. TLS from the first octet, or after the words of the protocol, which
follows the port unless one is chosen: SMTP, IMAP, POP3, FTP, LDAP, PostgreSQL, RDP.

- **The certificate**, first and at once: its names against the one asked, its dates, its key, its signature, the
  chain that was sent, what is missing from it or out of order, and whether an authority of this computer or the one
  given vouches for it. The missing one is named, with the address the certificate gives for it, and not fetched. A
  server that shows another certificate to other clients, RSA beside ECDSA, has that one described too. Saved as PEM.
- **What is accepted**: every version from SSL 3 to TLS 1.3, and in each the ciphers, in the order the server prefers
  when it is the server that chooses; the groups, post-quantum included, and the size of a Diffie-Hellman prime. Asked
  with hellos of our own, since no library offers any more what is to be found, and none of those goes past the
  server's first answer. Every cipher of IANA's registry is asked for, except those that need a key or a password
  agreed on beforehand, Kerberos or GOST.
- **What is wrong**: an old version, RC4, 3DES, NULL, export or anonymous ciphers, no forward secrecy, a short key or
  prime, SHA-1 in the chain, compression, a certificate its authority took back. A mail server is judged as one:
  anonymous ciphers are usual between them. The 1024-bit prime that OpenSSL takes for those by itself is no fault of
  the others.
- **What else it says**: ALPN, a certificate asked of the client and from which authorities, a stapled OCSP answer,
  HSTS on a web server.

**How much is sent.** A cipher is one connection, since the server chooses one of a list, which is asked again without
it. So a server of today takes about 25, and one that takes everything as many as are allowed: 100, four at a time,
all ended by Stop. A list has 100 ciphers at most, or some servers hang up. When the connections run short, an older
version is only asked for what the newer one has not, and is said to have "those of TLS 1.2"; that some may be missing
is said as well. A connection that ends without an answer is asked again, after one that was taken before: a busy
server drops some, and a cipher it has would be missing for that. It is a refusal when it ends so twice, three times
from a server that has refused something in an alert. One that no longer takes what it took is cutting us off, which
is said.

Nothing is asked of a third party: no revocation list is fetched, and an OCSP answer is read only when the server
gives it. No attack is tried, only what the server accepts.

## IP scanner

- **What answers on each port**: the banner of SSH, SMTP, FTP, IMAP, POP3, Telnet, VNC and MySQL, the title and the
  server of a web page or where it sends, the names of a certificate and when it ends. The protocol is told by what is
  said and never by the port's number. Three seconds each, on one connection more.
- **What is sent goes by the port**: a page is asked for on those the web is on, TLS begun on those it is on, and
  nothing at all said on any other, because a printer prints whatever comes to its 9100. Telnet's options are refused,
  or some servers never say who they are.
- **A name for what the DNS does not know**: NetBIOS, which has the workgroup as well, and multicast DNS, both asked of
  the machine itself and of nobody else.
- **What changed since an earlier scan of the same range**: machines that came, that answer no more, that only changed
  address (one card, one address before and one now), an address another card has, and ports that opened or closed among
  those both scans asked. The last five of twenty ranges are kept on this computer (`snmplens_native_scans`), a server's
  apart from its own. A scan that was stopped, or that could send no echo, is neither compared nor kept: it did not find
  what is there.
- **Beside the table, the machine pressed**: all of it, with its certificate one press away from the tool that looks at
  one.

Tried on 2026-12-27 on a Debian with OpenSSH, nginx, Samba, Avahi, vsftpd, MariaDB, Postfix, Dovecot, telnetd and
x11vnc, where it names each as `nmap -sV` does.

## RADIUS test

*Does it let this account in, and with what?* `pkg/radius`.

- **PAP, CHAP, MS-CHAPv2**, and what Wi-Fi and 802.1X use: PEAP with MS-CHAPv2, TTLS with PAP or MS-CHAPv2, EAP-TLS
  with a certificate; over UDP or TLS (RadSec). `Status-Server` asks only whether it is there, and a server may be
  told not to answer it.
- **What it answers**: accepted or refused, in how long, and every attribute by its name: the VLAN, the filter, the
  length of the session, the message, Cisco's and Microsoft's own. A key is said to be there, and is not shown. When
  the server asks for something more, a code of a telephone, it is typed and sent as another try.
- **The certificate a phone would be shown**, which is what most Wi-Fi that stopped working comes down to. One that is
  not trusted ends the try before the password, or the account's own certificate, has left. Whoever has compared its
  fingerprint goes on with that certificate and no other, until another server is named or the window is closed.
- **What is wrong**: silence, which is a client the server does not know or another shared secret, and it is said as
  either; a silence in the middle of an exchange, once packets are large, which is a path that loses fragments; an
  answer signed with another secret; an answer with no `Message-Authenticator`, which can be forged (CVE-2024-3596);
  encryption keys that are not those of the exchange, with which the account comes in and nothing works.

One account, tried once a press: a directory locks an account after a few. Nothing is written in the server's
accounting. What is typed is kept nowhere: neither the password, the secret nor a key is in a file, in what is copied,
in what a server writes down of who did what, or in what the agent is told.

## DHCP servers

*Who gives addresses here?* `pkg/dhcp`. A `DISCOVER` is broadcast on every card that is up, every `OFFER` is listened
for, and nothing is ever requested: no address is taken. A card that is a part of another, a port of a bridge, is asked
through that one.

- **Each server that answers**, once a card: the address it answered from, its MAC and who made it, the relay that
  passed it on, how long it took, the address it offers with its mask, the gateway, the DNS and time servers, the
  domains, the lease, the routes, the proxy, the MTU. Options are read wherever RFC 2131 lets them be, those that go on
  in the fields of the boot file included.
- **What a machine that starts by the network is told**, by a second question that says it is one: some servers answer
  it alone, beside the one that gives the addresses.
- **What is wrong**: a server that is not one of ours, two of one network that do not say the same thing, a gateway that
  is out of the network, no mask, no DNS server, no lease or one of a few minutes, addresses of a network this computer
  is not in, a route that takes a large part of the Internet away from a VPN (CVE-2024-3661).
- **Ours are named once**, with the servers the network refers to (Settings › General), or by a button beside what was
  found. The report is judged again then, and nothing is asked again. With none named, no server is called a stranger.
- **Who gave this computer its address**, as the system says it, which takes no right: NetworkManager and
  systemd-networkd, `ipconfig getpacket` on macOS, the cards' own addresses on Windows.
- **As a computer nobody knows**, on request: a MAC made up for the question tells a server that has no address left, or
  gives none to strangers, from one that is stopped. By default this computer's own is used, so that a server only
  offers again the address it already keeps for it.

Two questions a card every two seconds, for six seconds unless more is asked, a minute at most, on 16 cards at most: a
server that stands by for another lets a few seconds go first.

Port 68, where the answers come, takes a right on Linux, which the team's server has (`CAP_NET_BIND_SERVICE`) and a
desktop does not: it is said, with what can be done, and nothing is worked around. A server in a container hears its
container's network, not the building's, unless it is on the host's. IPv6 is not looked at: an address is given there by
the routers as much as by DHCPv6, and a router's word takes a raw socket to hear.

## Syslog test

*Does it arrive?* Both ends, on what `pkg/syslog` already does.

- **Sent to a collector**: over UDP, TCP or TLS, as RFC 5424 or 3164, lines that say they are a test and carry a mark to
  look for, of a facility, a severity and a size of one's own. Nothing in syslog answers, so what is told is what can be
  seen: over UDP a closed port, and otherwise that nothing says it arrived; over TCP and TLS whether the connection is
  ended. Each way of telling a line from the next (RFC 6587) is sent on a connection of its own, since a collector takes
  one or the other, or both, and SnmpLens's alerts leave counted. Over TLS its certificate is looked at, and one that is
  not trusted is said and does not stop the test. A collector that asks for a certificate of ours is said to; the key of
  one is not asked for here, and the Test button of a syslog destination has it.
- The collectors the alerts go to are offered.
- **Received here**: this computer listens on one port, for UDP, TCP and TLS at once (a TLS connection is told by its
  first octet, and answered with a certificate made for the moment), and shows what devices send with what is wrong
  with each line: no priority, a clock that is out or was never set, a date of another time zone or of none, no host
  name, an address that is not the one it came from, a line cut or too long. It is always this computer that listens,
  never the team's server, and nothing is kept. The port offered is 514, and 5514 on Linux, where 514 takes a right.
- Up to a hundred lines a press, at most a hundred a second. What is heard is bounded: 64 KB a line, 200 senders at
  once, the newest 2000 lines.

## What each was tried against

On 2026-12-27, each with configurations that are right and that are wrong, in boxes on one computer:

- **SNMP diagnostic**: net-snmp behind filters that drop questions, answers or fragments, and beside snmpget and
  snmpbulkwalk.
- **Traceroute**: five routers of a lab with two ways between them, beside mtr 0.96, traceroute 2.1.6 and tracepath.
- **DNS lookup**: servers of one's own beside what dig says of them, and the way down from the real root.
- **IP scanner** and **syslog**: in their sections, and rsyslog, syslog-ng and logger for the second.
- **TLS and certificates**: nginx, OpenSSL 0.9.8, 1.0.1 and 3.5, Postfix, Dovecot, vsftpd, slapd, PostgreSQL 17, xrdp,
  and the examples of badssl.com.
- **RADIUS**: FreeRADIUS 3.2.8, hostapd 2.11 and pyrad 2.6.0, beside radclient and eapol_test, and a relay that drops
  what is large.
- **DHCP**: dnsmasq with every option, ISC and Kea that contradict each other, a relay, a server that only boots
  machines, one with no address for a stranger, and nobody.

Then the packages were read again by somebody who had written none of them, and the pages used with the real tools.

Not tried: any of them run on Windows or macOS outside the tests, NPS, Cisco ISE and ClearPass, a DHCP server of
Windows, and equipment of any make.
