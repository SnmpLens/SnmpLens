# One SnmpLens for a team

Issue #376 asks for a server several people share: the same targets, one supervision, who is handling what, and rights.
This is the plan, and what became of its first step, which is built: the server, and the native window working on it.
How the code holds together is in `CLAUDE.md`, **The server**; this file says what was decided and why.

Somebody alone changes nothing: no server, no account, no port open. Team mode is a choice, and in it the computer's own
supervision is off. The classic window has none of it.

## The shape

```
 window (Windows, macOS, Linux) ──TLS──┐
 window in a browser (step 3) ──HTTPS──┤── snmplens server ── SNMP ── devices
 light web interface (step 4) ──HTTPS──┘        │
                                    accounts, roles, targets, identifiers,
                                    supervision, journal, history, record
                                          (SQLite, or PostgreSQL)
```

- **The server is this program** (`snmplens server`), the whole application with no window, and not the engine alone: it
  needs the settings, the secrets and the targets. One code asks the devices, whether a person is alone or not.
- **The API, the accounts and every check are in this repository.** An API kept elsewhere would need full access to this
  one, and a second set of checks beside the first. Another repository holds an interface and nothing else.
- **A window names a target. The identifiers are found on the server and never leave it**, as for the agent (`mcp.md`).

## Weighed and set aside

- **A shared file, or a shared folder**: two programs writing one SQLite database over a network share can corrupt it,
  and whoever reads the file has every credential.
- **SSH to the machine that runs the service**: quick to make, but everybody there is an operator with full rights, and
  each person needs an account on that system.
- **A bridge to Grafana**: dashboards, and nothing of the rest. It can still be done beside this.
- **Read-only web pages**: too little for whoever handles an alert, who needs to acknowledge it.
- **The whole interface again in HTML**: some 43 000 lines of the native window's 95 000 are screens the old Svelte
  interface never had. Two complete interfaces is one too many for one maintainer.

## Where it is cut

Five things go to the server. Everything else — naming, layout, drawing — stays in the window.

1. **The supervision**, through the `Switch` that already sends the window's calls to the system service (`service.go`,
   `internal/remote`).
2. **The documents a team shares**: the settings without their credentials and the network maps. The window keeps a
   copy, so reading them never waits.
3. **What is asked of a device**, by its target: no address, no community, no user goes with the question.
4. **The files everybody works with**: the MIBs, the pictures under the maps, the presets. A window has a copy of them.
5. **What the network's tools send**: a ping, a traceroute, the IP scan, a DNS question, a magic packet.

**What changed is sent, never the document.** The settings are one document written whole, so the last of two people
would undo the first. A change carries its fields, and the target list its lines, one by one. It is shown at once and
taken back if the server refuses it.

**So is a form.** One account may be used from several computers, beside others, and two administrators may have the
same form open: each save carries what was changed in it, so the passphrase one has just typed is not undone by the
other's save of a name. A dashboard is one thing, and half of one arrangement and half of another is neither: whoever
saves second is told that it was saved meanwhile, by whom, and chooses. What somebody deleted is not made again by a
save that did not know, unless they say so. Of two people who take an event at once, the second is told that they were
too late.

**What is a person's own stays on their computer**: the theme, the language, the notifications of the desktop, the
timeouts of their operations, which targets they have switched off, and of a map how they look at it — the grouping, the
layers, the folds, the traffic. Where its devices are, what it is called and its period are the team's. A reader's
arrangement of a map is on their screen only, and the line under the map says so.

## Who may do what

| | Reader | Operator | Administrator |
| --- | --- | --- | --- |
| See devices, dashboards, events, history; read a device; delete an entry of their own from the history | yes | yes | yes |
| Acknowledge, take an event in charge, make, start and stop a session, name and arrange targets, draw maps | | yes | yes |
| Add or remove a target, choose its identifiers or its port, look for devices | | | yes |
| Destinations, rules, trap listener, accounts, deleting a session, events or anybody's history | | | yes |
| Add or remove a preset, or a picture under a map | | yes | yes |
| Ping, from the server, a target one sees | yes | yes | yes |
| Try a port of one, from the server | | yes | yes |
| Ping, trace, scan, look up or wake anything else from the server | | yes | yes |
| Change the MIBs everybody has | a right of its own | a right of its own | yes |
| Write to a device (SET) | a right of its own, given to nobody by default, administrators included | | |

- **Refused unless listed.** Each method says the least role it needs, and one nobody listed is refused to all.
- **Whoever may add an address may be given the community.** The server asks the address with the identifiers it holds,
  and SNMPv1 and v2c send theirs in clear: add your own computer, listen, and you have it. So only listed targets are
  asked, whatever for, and listing one is the administrator's. A map asks the neighbours that are no target only when an
  administrator has said so (Settings › Server).
- **Whoever made a session may delete it for a minute**, which is what undoes a dashboard half made. A session read for
  longer has a history, and that is an administrator's to delete.
- **Groups of targets come on top of the role**: somebody held to some sees the sessions, events, maps, history and
  targets of those and nothing else. A session over two groups is seen by whoever sees both. An administrator is held to
  none. What somebody held to a group sees is decided by an administrator: an operator arranges the targets, but not in
  or out of a group an account is held to.
- **"Taken by"** is beside acknowledged, and is what #376 asked for most: an event says who sees to it. Anybody who may
  acknowledge may take it, give it back, or take it over from somebody else.
- **What a role may not do is not hidden from the page's own buttons**: they are off, with the reason. It is hidden from
  rows, menus and small buttons, which would be a wall of things that are off.

## What it keeps, and where

Everything a server knows is in one relational database: the accounts and their computers, who did what, the targets,
the groups and the maps, the identifiers, the MIBs, the sessions with their readings, the events, the history. Two
things are kept out of it, because whoever has the database must not have them with it: **the key its identifiers are
sealed with, and the key of its certificate**.

- **SQLite, in a file of its directory**, when nothing is said: a small team has nothing to install and nothing to look
  after.
- **PostgreSQL, 14 or later**, when it is given an address: for whoever has one already, backs it up and watches over
  it, or wants the readings of thousands of ports kept for years. The link is in TLS and the certificate is checked,
  unless the address says otherwise or is this computer's.

One code, one list of tables, one list of changes for both, and every test of what is kept runs on the two. **Not
MySQL**: a change of its tables cannot be undone when it fails half way, which is exactly when it has to be, and a third
database is a third of every test for nothing the second does not do.

**What a team shares is in rows, and not in a document**: a target, a group, a map, the place of a device are a row
each, so renaming one target among five thousand writes one row, in the time of one.

**A reading takes about a hundred bytes** in PostgreSQL: a thousand of them a minute are four gigabytes a month. What is
older than the days chosen in the settings, thirty at first, is deleted once a day.

**The tables change by numbered steps** (`pkg/database`). A server that starts applies those its database has not had,
in order, however many versions were skipped, each whole or not at all, and the database keeps the list: what was
applied, when, by which version (`snmplens server database`). A step that was released never changes: what is wanted
next is another one after it. A database of a later version is refused rather than guessed at. A window alone goes
through the same steps, so a database of v1.0.0 comes to today's by the one path the tests walk with a real one of each
shape.

**The identifiers are sealed before they reach the database** (AES-256-GCM), with a key that is not in it. Where that
key is decides what a stolen disk is worth:

| The key is | Made by | Who opens a copy of the disk |
| --- | --- | --- |
| a file of the directory, `secrets.key` | the server, at its first start | whoever has the whole directory |
| a file given apart, a container's secret | you | whoever has that as well |
| a credential of systemd, sealed by the TPM | `snmplens server key seal` | nobody, away from this computer |

Another key in the place of one is all that a change is: the server that starts finds its identifiers sealed with the
one before, which is kept beside it as `.old`, and seals them again. With the TPM no other computer ever opens it, not
even one with this disk in it: that is what it is for, and why a backup carries the key, under a passphrase.

**A key that is lost takes the identifiers with it and nothing else.** A TPM that is replaced, or reset, as an update of
the computer's firmware may do, opens what it sealed no more, and systemd then does not start the server. `key restore
FILE` has the key of a backup back and leaves all the rest as it is today; `key forget`, when no backup has it, forgets
the identifiers, which are typed again. Neither does anything while a key that is there opens them, or cannot be read.

**Readings, events and names are not sealed.** They are searched and added up by the database, which cannot do it on
what it cannot read. Whoever wants them hidden from a stolen disk encrypts the disk, or has a PostgreSQL that does.

**When the database does not answer**, what is read from the devices waits in memory, an event waits ten seconds, and
what would be written in the record is refused rather than done unrecorded. Windows stay connected and go on reading.
The first thing journalled once it is back is that it was away.

**Moving from one to the other** (`server database use`) copies every row, all from one instant, and keeps the one it
came from. A copy that was stopped is begun again, never worked from.

**A backup is one file** (`server backup`), made while the server runs: all of the above from one instant, with the key
and the certificate, sealed under a passphrase. It is the same whichever the database, and comes back in either, in the
same version or a later one. With the certificate comes the fingerprint, so no window has anything to compare again.

**Nothing is to be changed in the tables by hand while the server runs**: it has read the shared ones when it started
and does not read them again.

## The MIBs, for everybody

A server needs no MIB to do its work, and no Internet: it asks and keeps numbers, and it is each window that names them.
So that they all name them alike, **the server keeps the MIBs, the standard ones and those people add, and every window
has a copy of them all**. A window that comes in is told what changed, fetches that alone, holds each file to its
checksum, and goes on with its copy when the server is away. A MIB somebody adds, corrects in the editor, renames,
switches off or deletes is so for everybody a moment later: the names in every page, and the file somebody else has
open, which is shown as it is now, or left as they are writing it, with a word that says who changed it.

- **Changing them is a right of its own**, as writing to a device is. An administrator has it, and gives it to whoever
  looks after them. Whoever has it not reads them all the same, and what they write in the editor stays on their
  computer.
- **The twenty versions before are kept**, with who wrote each, and a file that was deleted comes back the same way.
  Saving over what somebody else has just written asks first, and says whose it is.
- **A person's own MIBs stay theirs**, for when they work alone. They are not mixed with the team's: one object under
  two names is two people who no longer talk of the same thing. The page says how many the team has not, and offers to
  give them.
- **One that is found on the Internet** is fetched by the computer of whoever asks, when it has the Internet, and shared
  from there. The server never goes out.
- **The pictures and the presets** go the same way, for the operators. Somebody held to some groups is given the
  pictures of what they see, and is not told of others.
- **From the server's own computer**, `snmplens server mib add` takes files, folders and ZIP archives, by the rules an
  import has in a window: a file goes under the name of the module it declares, of several versions one is kept, and the
  standard ones are not replaced.

They are in the database with everything else, so a backup has them. Each kind has its own room, so that none takes
another's: twenty thousand MIBs and four gigabytes with what they were before, two thousand pictures and 512 MB, five
thousand presets and 64 MB. When there is no more, the oldest versions go first.

**A window holds what it is given to the server's own rules**: a file's kind, its name and its size are looked at on
both sides, and one a computer would open as something else than what it is (a shortcut, a program, a page) is refused
by both. A server that is not what it was has nothing to give that ours would not have taken.

## The network's tools, from the server

A ping from somebody's desk says nothing of what the server reaches, and the server is what asks the devices. So in a
team the ping, the traceroute, the IP scan, the DNS question and the magic packet leave from the server, unless the
person chooses their own computer, and each result says where it left from.

- **From the server means from inside its network**, its own computer included. So what is asked there about anything
  but a target one sees is for an operator who sees every target, and is written in the record with its address.
- **Eight at once for a person, and one scan**, from all their computers together. One ends when its window stops asking
  for it.
- **Nothing to install and no right to give, on Linux**: the echoes go through the socket the system has for everybody,
  and the traceroute is SnmpLens's own. Where the system refuses that socket (`net.ipv4.ping_group_range`) it is said,
  and a ping over TCP, the traceroute and a scan by ports go on.
- **Which machines one wakes is a list of one's own**, and not the team's.

## Coming in

- **TLS 1.3 and nothing else.** The server makes its certificate the first time and says its fingerprint, which each
  person compares once with what their window shows; the window then takes that certificate and no other. One from an
  authority the computer knows needs no comparing, and is read again when it is renewed.
- **No default password.** The first start, or `server install`, makes one administrator, `admin`, with a password drawn
  at random and said once on the terminal, or the one it is given on its standard input or in a file. Where nobody reads
  what it says, as in a container, it does not start without one: a password said there would stay in a log.
- **Accounts of its own**, in its database (Argon2id). A person may stay signed in on a computer, which keeps
  a token of its own, ended by a new password or by an administrator, and thirty days after the password was given
  unless an administrator says otherwise.
- **An account taken away is out at once**: who somebody is, is read again at each call.
- **Both sides show a key.** The window shows the server that of its computer, made by SnmpLens the first time, and what
  stays signed in there is worth nothing without it. An administrator may let in only the computers they gave a code
  for.
- **More than a password**, for whoever wants it or whoever is told to: a code from an application of their telephone,
  or a security key they touch.
- **Guessing is slowed by address and by name, and ends.** Ten wrong tries in a row lock the account for whoever tries,
  not for its owner on a computer they come from: anybody could otherwise keep a colleague out.
- **A window left alone locks**, when an administrator says after how long, and Ctrl+L locks it at once.
- **Strangers wait among strangers.** A password takes time to check, by design. The computers that stay signed in do
  not wait behind passwords, and those tried from an address somebody has come in from do not wait behind the others.
- **Whoever says nothing holds nothing.** One has ten seconds to say who they are, 512 may be doing so at once and eight
  from one place, and one more takes the place of the oldest that has said nothing, never of one from an address
  somebody has come in from.
- **An account has ten windows at most**, and what is long to answer is answered four at a time for each.
- **The directory of a company** (step 2, "A directory" below): LDAP and Active Directory, whose groups give the roles.
  Or its provider (step 2, "OpenID Connect" below): Entra ID, Google, Keycloak, whose second factor is theirs. RADIUS if
  asked. One local administrator stays for the day either is down.

## When the server is away

The window says so and since when, shows what it had, asks nothing, and tries again by itself: after a second, then two,
up to thirty. A map being arranged is written once it is back. Leaving a server, or closing the window, sends first what
was not sent, for three seconds at most.

## Who did what

The person, where from, the action and what it was done to, never the values: a table of the database, kept two years
and a million lines at most, read in Settings › Server by the administrators. Those who were not let in are counted
apart, ninety days and a hundred thousand lines: whoever tries passwords for an evening would otherwise push the rest
out. So is what somebody asks and may not do, a hundred lines an hour for each; and when there are too many lines, the
oldest of whoever has the most go, so nobody hides what they did under what they do next. What is done at the server
itself is in it too, with who ran the command: an account given, a backup made, a key changed.

It is written before the answer is given. Whoever can write in the database can change it, administrators of the machine
included: a record nobody there can touch is one sent elsewhere as it is written, which `--syslog` does (below).

## What it says of itself

A service that says nothing is looked into by guessing. The server's log says that it starts and what of (its version,
its database, how its identifiers are sealed, the fingerprint of its certificate), once an hour that it runs, who comes
and goes, each line of the record, what is refused, the events it finds, what does not answer, that its certificate ends
soon, and why it stops.

- **It is written on the standard error, and kept by whoever keeps those**: journald, which is given the level of each
  line, or Docker. It makes no file: turning files over, deleting the oldest and giving somebody the right to read them
  is done there already, and better.
- **Four levels** (`debug`, `info`, `warn`, `error`) and two forms: a line to read, or an object a line for a program
  that collects them (`json`).
- **It never says a value that is a secret**, nor what was written to a device, as the record does not.
- **A syslog collector is sent it as well** (RFC 5424, over TLS, or in clear when one says so), with the record. The two
  are not held alike: the log waits in memory while the collector is away, ten thousand lines, and says how many were
  lost; the record waits in the database, and misses no line of what was done meanwhile.
- **An administrator reads it in their window** (Settings › Server › Activity), the newest five thousand lines since the
  server started, with whether the collector has all of it. Whoever runs a container is not always whoever may type
  `docker logs`.

## Versions

A window and the system service must be of one version, since they are one executable. With ten windows that would be an
update made everywhere the same day. So what a window and a server say to each other has a number of its own
(`team.Number`), and versions that share it work together; a window that does not says which side is behind and which
version to install, which it takes from the server itself (`design/updates.md`). A test lists every call, event and field that crosses, and fails on one that goes or changes while
the number is the same. Adding one is free.

## Running one

- **To try it**: `snmplens server --demo`, in a terminal, with simulated devices.
- **On Linux with systemd**: `snmplens server install`, as root: a service of its own, under an account of its own, with
  its data in `/var/lib/snmplens-server`. Port 7161 unless told; installed again, for another version, it keeps the one
  it had. The `.deb` and the `.rpm` restart it when they are updated. `snmplens server update` does the whole of an
  update, with or without the Internet, and goes back from one (`design/updates.md`).
- **On a machine with no desktop**: the server alone, one static file of some 38 MB, for amd64 and arm64.
- **In a container**: see below.
- **Elsewhere** it runs in a terminal, or under whatever starts programs there: `server install` is for systemd alone.
- **What it is told** is a flag or a variable, a flag first, so a container needs no file of settings:
  `SNMPLENS_DATA_DIR`, `SNMPLENS_LISTEN`, `SNMPLENS_DATABASE` and `SNMPLENS_DATABASE_PASSWORD_FILE`,
  `SNMPLENS_KEY_FILE`, `SNMPLENS_CERTIFICATE_FILE` and `SNMPLENS_CERTIFICATE_KEY_FILE`,
  `SNMPLENS_ADMIN_PASSWORD_FILE`, `SNMPLENS_BACKUP_PASSPHRASE_FILE`, and those of its log, `SNMPLENS_LOG_LEVEL`,
  `SNMPLENS_LOG_FORMAT`, `SNMPLENS_SYSLOG`. Installed with systemd, it reads them in `/etc/snmplens/server.env`, which
  an update leaves alone. A secret is always a file, never the variable
  itself: `docker inspect` and `/proc` show those to whoever may look. A name typed wrong is said. What it was given
  that its directory does not hold, where its database is and where its key was, it writes there (`server.given`): one
  that is told it no longer, as by a Compose file whose variable is empty, says so rather than begin again beside all
  it keeps.
- **With PostgreSQL**, its directory holds what can be made again and the two keys, and those too can be given apart.
  The address holds a password, in a file only the server reads; with systemd it can be sealed as the key is:
  `systemd-creds encrypt --name=snmplens-database database.address /etc/credstore.encrypted/snmplens-database`, in the
  server's directory, then `snmplens server install` again, and that file is deleted once the server answers. systemd is
  asked for what is sealed and for nothing else, since a service that asks does not start where it can give nothing, in
  some containers for one; `key seal` tries that first, and changes nothing there.
- **To know that it is well**: `snmplens server check` says whether it answers where it said that it listens, with the
  certificate of its own directory, and until when that one is good. It ends with 1 when it does not.

## In a container

`build/docker` has the image and an example with PostgreSQL, `compose.yaml`, whose head says the few commands to begin,
to give an account, to back it up while it runs and to bring it back. The image is the server and nothing else: 15 MB to
fetch, no shell, an account that is not root, no right, `/data` to write in and the rest read only. A server nobody uses
yet takes 40 MB of memory, 13 of them its own. It is in no registry: a release has it as a file for `docker load`, and it
can be built from this repository. PostgreSQL is a service of its own, from its own image, and is not in the server's.

- **Its key and its passwords are files given apart**, so whoever has the volume and the database has no way to read the
  identifiers.
- **Its health is `server check`**, and says nothing of the database: a server whose database is away goes on, and
  starting it again would bring nothing back.
- **A trap says which device it is from by the address it comes from.** Docker keeps that address over IPv4, and over
  IPv6 when the container's network has IPv6, which the example asks for.
- **It is on a network of its own.** A ping, a traceroute and a scan go out of it as they would from the computer. MAC
  addresses and magic packets do not cross a router: they are for `network_mode: host`, where the trap port has to be
  above 1024, or opened to everybody by the system (`net.ipv4.ip_unprivileged_port_start`).
- **What alerts run** is in `/etc/snmplens/programs`, a folder of root's mounted read only. For a script, the image
  needs a shell: another one of two lines, `FROM snmplens-server` and `COPY --from=alpine:3 / /`, has it.

## What the prototype measured

A prototype was made before any of this, to answer one question: does the window stay fluid when what it shows is far
away? It was driven page by page against a server on the same computer, over TLS, everything held back to pretend a
distance: eight simulated devices, 23 pages, 920 frames. The time is that of laying a frame out, without the graphics
card.

| There and back | Median frame | 99 % under | To open, connected and read | WALK of 8 devices, 2 332 objects |
| --- | --- | --- | --- | --- |
| 50 ms | 1.0 ms | 7.2 ms | 0.65 s | 0.25 s |
| 100 ms | 1.2 ms | 8.1 ms | 1.3 s | 0.24 s |
| 200 ms | 1.2 ms | 6.0 ms | 2.4 s | 0.45 s |

- **No frame waits for the server.** The window already asked everything aside but five methods, which read the settings
  or the computer itself. Distance shows when something is opened, not while it is used.
- **The slowest frames, up to 100 ms, were a target being renamed**, and were the disk: the settings were written and
  synced in the frame that changed them, alone as well. They are written aside now, for everybody.
- **Opening a large server was too heavy.** With 65 sessions and a day of readings, the window was sent 72 MB in 11 to
  18 s, at any distance. It is given the newest 450 readings of each curve and no more, session by session: 2.5 MB in
  1.5 s, the first session after 0.1 s. A session's are asked for when it is first drawn, since then: a line that loses
  packets had been taking a minute to bring them all.
- **The map followed no neighbour that is not a target**, since a window may not have one asked. Its round is the
  server's now, one for all the windows that look at the same devices.

## What is not known, and what is left

**Tried, beside the tests**, each with simulated devices:
- **A bad line** (100 devices, 40 sessions). With 1 % of the packets lost and 25 ms each way, the window is ready in 0.3
  s and the map is there in 1.4 s; with 5 % and 60 ms, it is ready in 0.8 s; with 15 % and 100 ms in 2.5 s, cut once and
  back six seconds later. A line cut for 45 s is said to be after 25, and the window is back within a second of the
  line, with the changes made meanwhile.
- **Ten windows for forty minutes**, a hundred of their connections cut and 37 gone silent. It found webhooks that kept
  their connections, and writes the database refused rather than have them wait; both are put right. Then a quarter of
  an hour on each database, with MIBs being changed and pings and scans sent from the server: ten thousand requests, and
  every window had in the end what the server has.
- **Three hundred devices, 50 ms away, page by page**: connected in 0.2 s, the map in 3.7 s, a GET of them all in 0.5 s,
  half of the frames under 2.5 ms.
- **Debian 13, with a TPM**: installed, updated, started with the computer, backed up, moved to PostgreSQL and back,
  its key sealed, removed; from the archive and from the `.deb`. **The `.rpm`** on Red Hat's 8 and 9, in containers with
  their systemd (239 and 252): installed, updated, removed, put back. **Docker 26 and 29**, with traps from another
  machine.

**Never tried**: a window on macOS or Windows, real equipment, a server used for days, a server on arm64, Podman, Docker
without root, Kubernetes.

**Known, and left as it is**:
- Somebody who HAS an account can slow the server down, and have it hold some hundred megabytes while they do: what one
  question reads is bounded, what one connection holds, and how many windows an account has. They cannot write anything
  their role does not let them, and it is written who came in and from where.
- A MIB of tens of thousands of objects each hanging from the one before takes seconds and a gigabyte or two to load, in
  every window that has it. One whose text is nested past reason is refused at the door, since reading it ended the
  window; this one only makes it slow, and whoever may change the MIBs is who can add it.
- A reader has the server's DNS asked for the names of private addresses, targets or not: it is how the machines behind
  the switches get theirs. For any other address, nothing is asked.
- Two names that differ only in how an accent is written are two files here and one on a Mac.
- The names of the maps and of the ways to look at them are seen by everybody, those held to some groups included. What
  is on a map is not.
- The history keeps the newest two thousand operations of everybody, four gigabytes at most, so one person who sends
  many pushes the others' out. Who did what is not in it, and is not pushed out by that.
- What a colleague adds to the history is seen when the History tab is opened again: nothing tells the windows.
- An administrator sees the users the devices are asked as, and never a community or a passphrase: one typed again
  replaces the one there is, and no page reads it back. But SNMPv1 and v2c send their community in clear, so an
  administrator who has their own computer asked with it has it. A passphrase is never sent, and the server uses it as
  nothing else.
- `server install` is for Linux with systemd. Nothing is made for Windows or macOS until somebody asks.

## Steps

Each is several pull requests, and each is useful if the others are never made.

1. **The server and the window.** Done: accounts, roles, groups of targets, shared targets and maps, "taken by", who did
   what, coming back after a lost connection, the newest readings alone, the map's round on the server, a page to
   connect, one for the accounts and one for what was done. Then, from the questions asked of it: a database that is
   one, the MIBs for everybody, the network's tools from the server, its key and its backup, a container.
2. **The directory**: LDAP and Active Directory ("A directory", below), then OpenID Connect. Built.
3. **The window in a browser**, compiled to WebAssembly as the demo is (`wasm-demo.md`), against the same server with
   the same rights. 19 MB to load the first time, no screen reader, awkward on a telephone.
4. **A light web interface, in a repository of its own**, if step 3 is not enough: dashboards, events, the state of the
   devices; a telephone, a screen reader, a wall. It starts from the classic window's Svelte code, which is moved there
   with its history when it leaves this repository, and does not try to equal the native window.
5. **An AI agent, in a team** (`mcp.md`). Built, before step 2: it was the one thing a person lost by joining a
   server. What it is held to is below.
   - [x] **The server**: the right to have one, what an agent comes in with, what it may call, its questions in the
     record.
   - [x] **`SnmpLens mcp` on a server**: the same tools, asked of the server, and the MIBs of the copy this computer
     has.
   - [x] **Settings › Agent** in a team's window, and the right beside the others of an account.
   - [x] **The Assistant** in a team's window, whose cards are applied with the rights of the person.
6. **The record, sent elsewhere as it is written** (syslog, RFC 5424 over TLS, as the alerts already go): the one way to
   have a record that whoever holds the server cannot rewrite. Built, with a log ("What it says of itself", above).
7. **The image, published** with each release (ghcr.io), so that nobody has to build it. The site's pages for whoever
   installs a server are written (`docs/team-server.html` and the four after it).
8. **A second server that takes over from the first.** Two never work from one database at once, the second is refused:
   they would ask every device twice and send every alert twice. One that waits for the first to fall is a small step
   from there with PostgreSQL.

9. **Who comes in, made sure of**: second factors, what a password is held to, a lockout, a key of each computer, a
   window that locks. Before step 2, and below: an account kept here is what works when a directory does not, so it has
   to stand by itself.

The numbers are names and not an order: 5 first, then 9, then 2.

### An AI agent, in a team

- **An administrator allows it, person by person**: a right of the account, as writing to devices is, which no role has.
  What a device answers goes to whoever runs the model behind the agent, and that is a decision of the team's.
- **It is the person's own agent, on their own computer.** The tools stay in `SnmpLens mcp`, which asks the server what
  a window would. Run on the server, they would load the MIBs there for each question, and there would be a second way
  in to hold to what each person sees.
- **It comes in by itself, with less than the person has.** The window has the server make it a token of its own when
  the person switches it on. A connection made with that one reads, and does nothing else, whatever their role: no
  change, no value written to a device, no address that is no target. So a window need not be open, and what the agent
  holds is not what the person holds.
- **Taking it back is at once**: by the person, who switches it off, by an administrator, who takes the right or the
  account away, and by a password that changes.
- **It sees what the person sees, and of that what they ticked**, on this computer, as without a server.
- **Each question is written in the record** before it is answered: who, which program, which tool, of which device. It
  is counted apart from the rest, or an agent asking all day would push out of it what people did.
- **A server that is away is said to be**, and a reading is never answered from this computer instead: the two may see
  different networks, and an agent would take the one for the other.
- **Its MIBs are the copy this computer has**, which the window keeps as the server's. With no window open since one was
  changed, it is the one from before.
- **What it proposes is applied by the window**, as without a server, so with the rights of the person and in their
  name.

### Who comes in, made sure of

Read for this: NIST SP 800-63B-4 (July 2025) and the ANSSI's guide on multifactor authentication and passwords (2.0,
October 2021), named here by their sections (3.2.2) and their recommendations (R10).

**What there was**: TLS 1.3 alone, with a certificate compared once (R11); passwords of 12 characters at least, kept as
Argon2id leaves them (R28, R29); tokens drawn at random and kept hashed (R13); guesses slowed by address and by name
(R10); one answer to a wrong name and to a wrong password (R14); a record of who came in and who did not (R9). **What
was missing** is what follows, in the order it is made.

- [x] **A key of each computer.** TLS shows the server's certificate to the window; from now on it shows the window's to
  the server as well (mTLS). SnmpLens makes the key itself, keeps it with its other secrets, and nobody has a
  certificate to install. What stays signed in on a computer is worth nothing without that computer's key, so a token
  that is copied, or that somebody in the middle was shown, brings nobody in. The computers a person came from are known
  by their key and no longer by their address, which everybody behind one router has.
- [x] **Only the computers that were let in**, when an administrator chooses so. Any other needs a code, good once and
  for a week, which an administrator gives with the account. Without it nothing is asked, so there is nothing to guess
  at. The computers people came from before the rule stay in; one that is forgotten needs a code again.
- [x] **What a password is held to.** 15 characters unless an administrator says otherwise, and never under 12: NIST
  asks for 15 where a password is all there is (3.1.1.2), the ANSSI for as many where it matters most (R21). Never one
  that is known to be common, that is a row of keys, or that is the name of the account (R27); nor one of the last five.
  No rule on capitals and digits: NIST forbids them, and length does more. It expires only if an administrator says so
  (R24), for everybody or for the administrators alone (R25). **One that somebody else chose is changed when its owner
  first comes in.**
- [x] **A lockout.** After ten wrong tries in a row, whoever tries is locked out for a quarter of an hour, then twice as
  long each time, up to a day; or until an administrator opens it. A wrong code counts as a wrong password does, and
  only coming in for good begins the count again. It locks out the computers that were never let in as that person, and
  each of theirs on its own count: anybody could otherwise keep a colleague out by typing their name ten times.
- [x] **A second factor**, for whoever wants one, for the administrators, or for everybody. A code from a telephone
  (TOTP, RFC 6238), which every such application gives; each is good once (3.1.4.2). Ten recovery codes, each good once,
  for the day the telephone is lost, and `snmplens server user factors NAME --remove` on the server itself for the day
  they are lost too. No SMS, which the ANSSI advises against (R8). Asked of somebody who has none, it signs them out,
  and they add it on their way in.
- [x] **A security key** (FIDO2 and U2F: a YubiKey and its like), as a second factor. It is the one that cannot be
  relayed: what it signs names the certificate the window is connected to, so what a false server is given is refused by
  the true one (3.2.5). It is touched, and its PIN is not asked for: the password is the other factor. On Linux SnmpLens
  speaks to it over USB; on Windows Windows does, and takes there what else it knows. Read against the examples of
  WebAuthn (Level 3) and a key made of software; **no real key was tried yet, nor a Windows computer**.
- [x] **A window that locks** once nobody has touched it for as long as an administrator says, and at once with a key.
  The server stops answering it, whatever the window does, until its owner says again who they are: their password, on
  the computer whose key and token they still have. A window that cannot reach the server locks all the same. The
  window tells the server that it is used, at most every thirty seconds; a server that starts again has forgotten how
  long each was left, and locks them. An AI agent is not concerned: it has a token of its own, and only reads.
- [x] **How long a computer stays signed in**, which an administrator chooses: 30 days at first, counted from the
  password and no longer from the last time (R12).
- [x] **Asked again before what matters**: an account, what coming in takes, a key that is taken away. A window left
  open is not enough for it: the password again, and the code of whoever has one, good for ten minutes.

**Left out, and why.** *Certificates from a company's own authority* for the windows: a key each computer makes itself
does the same with nothing to install, and it can be added for whoever has such an authority. *A key that the computer's
TPM keeps*: it would hold against somebody who has the whole disk; the key above is made so that it can move there.
*Security keys and passkeys on a Mac*: Apple keeps the way to them for programs tied to a web site, which SnmpLens is
not, so a Mac takes a code; nor in a Flatpak, which is not shown the devices. *A passkey in place of the password*: it
would have to ask for the key's PIN or a finger, or whoever finds the key comes in; it can come later.

### A directory

A company has its people in Active Directory, or in another directory that speaks LDAP. The server asks it who somebody
is and which groups they are in, and keeps nothing of their password. What follows was read off two directories that
run, a Samba domain controller and an OpenLDAP, before it was written.

**Who comes in, and as what**

- **Somebody comes in with the name and the password they have there.** `CORP\jane` is `jane`, and so is
  `jane@corp.example` where the directory knows her by it. The server looks them up with an account of its own that only
  reads, then asks the directory whether the password is theirs. Their account here is made the first time they come, or
  before by an administrator who wants to invite their computer, and is known by what the directory never changes of
  them (`objectGUID`, `entryUUID`): somebody who is called something else one day keeps all that is theirs, and somebody
  else who is given the name they had begins with nothing of it.
- **Groups give the rights.** An administrator says what a group of the directory may do here: a role, the devices, the
  MIBs, an agent, the groups of targets. Whoever is in several has all that each gives; whoever is in none does not come
  in. A group in a group counts, and so does the main group of an Active Directory account, which it lists apart. A
  group is known by what does not change of it too, so it may be renamed. None of that is changed here for one person,
  whom an administrator may only switch off.
- **All the rest is as for any account**: the second factor, the lockout, the computers that were let in, how long one
  stays signed in, who they are asked again. LDAP says that a password is right, and nothing of a second factor.
- **An account of this server comes first.** Nobody becomes `admin` here by being called so there, and one administrator
  who is not of the directory always stays, for the day it is down.

**What it may not become**

- **Never in clear.** TLS from the first byte (LDAPS), or before the first word (StartTLS); there is no box for neither,
  nor one to take any certificate. One signed by a company's own authority is shown, to be compared and trusted.
- **Never an empty password**, which LDAP takes for somebody who does not say who they are, and lets in (RFC 4513,
  5.1.2).
- **Never a door to guess at the directory through.** Ten wrong tries lock the account here, and most directories lock
  theirs sooner, for everything it opens. Trying the directory says after how many it does when it tells, and to have
  fewer here.
- **Its password goes nowhere else.** That of the account that reads is sealed as the others are and is never given
  back; whoever changes where the directory is types it again, or it could be sent to a server of theirs.
- **Never a way to ask who is there.** A name the directory does not know, a wrong password and somebody in none of the
  groups who gives a wrong one are answered alike, and what is particular to somebody is said once their password is
  right. What is left is time: a name that is an account of this server is answered without asking the directory, and
  whoever measures it may tell the two apart.
- **Whoever leaves is out within five minutes**: those who are signed in are looked up again, and one that is switched
  off, over, in none of the groups any more, or whose password was changed there, is signed out.

**When the directory is away**, whoever is signed in stays so for a day at most since it last answered for them: a
network that is down is when they are needed here. Nobody comes in by a password meanwhile, but the accounts of this
server; their last password is not kept to be compared with.

- [x] **Asking a directory** (`pkg/directory`): finding one's way in it, somebody, their groups.
- [x] **The accounts that come from it**, and what its groups give (`internal/accounts`).
- [x] **The door**, the looking up again, the record (`internal/server`).
- [x] **Settings › Server › Directory**: where it is, its certificate, its groups, trying somebody; and the accounts,
  which say where they come from.
- [x] **The command line**, for the day the window does not open: `server directory` shows it, `check` asks it
  and says why somebody does not come in, and `off` does without it.

Tests run on the directory they make in memory, and again on a Samba domain controller and an OpenLDAP that are started
for them (`pkg/directory/directorytest/run.sh`). **Not tried: a domain controller of Microsoft's**, nor one of the other
directories that speak LDAP.

**Left out.** *Coming in without typing anything* (Kerberos): OpenID Connect gives it, below. *Changing one's
password from here*: it is changed where it is kept. *The groups people are in by a rule* (`memberOf` alone,
`memberURL`): a directory that computes them does not list their members, and what somebody may change of their own
entry is not to say what they may do here.

### OpenID Connect

A company may rather have its people sign in where they sign in to all the rest: Microsoft Entra ID, Google, a Keycloak
of its own. They type their password there and nowhere else, with whatever second factor is asked of them there. What
follows was read off a Keycloak that runs, and off what Microsoft and Google write of theirs.

**How somebody comes in**

- **The window opens their browser, and hears the answer.** The provider sends the browser back to an address of the
  computer itself, `http://localhost` with a port that is chosen each time (RFC 8252), where the window listens for one
  answer and closes. That address is the one thing to register at the provider: Entra ID takes any port of it for a
  desktop application, and so does Keycloak, which wants it written without a slash at its end.
- **The server does the rest.** It draws what the answer is known by (`state`, `nonce`, PKCE), holds the secret of the
  application, exchanges the code and looks at what is signed. A window is given an address to open and hands back what
  came; no token of the provider's ever reaches it, and what it hands back is worth nothing without what the server
  kept.
- **No code to type on another device** (the "device flow"): whoever sends somebody such a code by mail has them sign in
  for the sender, and nothing on the page says so.
- **An account is made the first time they come**, known by what the provider never changes of them (its address and
  their `sub`). A name that somebody else has here is refused, whoever has it: providers do not promise that a name is
  one person's.
- **What the provider says of them gives the rights**: a claim and its value, as `groups` = `net-admins`, gives a role
  and the rest, as a group of the directory does. A provider that is only a company's own may give something to
  everybody it lets in. Google may not: anybody has an account there, so the company's domain (`hd`) is named.
- **The second factor is the provider's**, unless an administrator says that it does not see to one ("Also of those who
  sign in by the browser", in the rules). SnmpLens then asks for its own, as of anybody else. One that somebody added
  here is asked for either way.
- **All the rest is as for any account**: the computers that were let in, how long one stays signed in, the window that
  locks, and saying again who one is before what matters: the provider is asked to ask again, not to say that they are
  signed in there. The browser opens because somebody pressed a button: a window that locked alone waits, or it would
  open a page in front of whoever is at that computer.

**What the providers do otherwise than each other**

- **Asking again.** A Keycloak and Entra ID are told to (`prompt=login`, `max_age=0`). Google has no such thing: it can
  only have somebody choose their account, and says when it asked them (`auth_time`) only when its settings have it do
  so.
- **The same person.** Entra ID gives each application another `sub`: with another application, people are new here, and
  their accounts are made again. Saving another provider or another application signs out whoever came by the one
  before.
- **The secret.** A desktop application of Entra ID has none, and refuses one; Google gives one that is no secret; a
  Keycloak does as it is set.
- **Renewing.** `offline_access` is asked of a Keycloak and of Entra ID, `access_type=offline` of Google, which then
  says of whom it is by another question (UserInfo).

**What it may not become**

- **Never in clear**, and never a certificate nobody vouches for: one of a company's own authority is shown, compared
  and trusted, as the directory's.
- **Never a claim that people write themselves.** What somebody may change of their own profile gives nothing here:
  their name, or an address the provider does not say that it checked.
- **Never another's answer.** One that comes with another `state` is dropped, one that says that it is of another
  provider (`iss`, RFC 9207) is refused, and so is one signed for another application, for another question, or by a key
  that is a secret both sides know.
- **Its secret goes nowhere else**: sealed, never given back, and typed again when the provider is another.
- **Whoever leaves is out within a quarter of an hour.** The server keeps what renews their sign-in, sealed, and uses it
  so often: refused there, they are signed out here; with other groups, they may do what those give. Where the provider
  gives nothing to renew by, or is away, they stay for a day and sign in again.

**What an administrator is told when they try it**: they sign in by it themselves, with the settings as they are typed,
and see what it says of them, each claim with a button that has it give something, what they could do here, and
whether it gives what is needed to follow them. A provider that never says when somebody signed in (`auth_time`) cannot
be held to having asked them again, and that is said there too.

- [x] **Asking a provider** (`pkg/openid`): where it is, the way to it, what comes back, and who that is.
- [x] **The accounts that come from it**, and what its claims give (`internal/accounts`).
- [x] **The door**, following those who are here, the record (`internal/server`).
- [x] **The window**: the browser and the answer, at the door, when it is locked and before what matters.
- [x] **Settings › Server › Browser sign-in**: where it is, its secret, what gives what, trying it.
- [x] **The command line**: `server provider` shows it, `check` asks it, `off` does without it.

Tests run on the provider they make in memory, and again on a Keycloak that is started for them
(`pkg/openid/openidtest/run.sh`). **Not tried: Entra ID nor Google themselves**, whose own pages were read instead.

**Left out.** *The groups of somebody who is in more than two hundred*, which Entra ID does not put in what it signs: it
is said to them, and their administrator has the application be told of its own groups or roles alone. Asking Microsoft
Graph would take rights over the whole company's directory. *Signing out of the provider as well*: their browser is
theirs. *Several providers at once.* *A window in a page*, which cannot listen on the computer (step 3).

## What it costs

A server holds the access to every device of its owner, and is reachable. It needs its updates applied quickly, its
defaults to be right, and somebody other than its author to read the parts that let people in (`internal/server`,
`internal/accounts`, `internal/team`, `internal/remote`) before it is called ready.

They were reviewed twice, from the code alone and by trying to misuse a server that runs: those parts first, then what
came after, the moving, the backup and the key, the MIBs, the network's tools and the container. Nobody without an
account got in, read anything or learnt which names exist. What was found is put right and tests hold it: what somebody
who has an account could do beyond it, how strangers could keep others at the door, and a MIB that ended every window
that opened it. Neither review was on Windows or macOS, nor with PostgreSQL. A person's eyes are still wanted on all of
it.
